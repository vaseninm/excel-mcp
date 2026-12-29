//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"testing"
)

func TestJournalledMacSSLTrustNativeEvidenceAndNoReplay(t *testing.T) {
	for _, mode := range []string{"success", "reuse", "denial", "partial import", "ineffective reply", "cancel after dispatch"} {
		t.Run(mode, func(t *testing.T) {
			platform, snapshot, journal, _, consent, clock := trustEffectFixture(t)
			target := journal.Target()
			native := &macTrustFixture{current: MacTrustObservation{Fingerprint: target.Fingerprint, UserID: target.UserID, Domain: "user"}}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "reuse":
				native.current = macTrustedObservation(target)
			case "denial", "partial import":
				native.applyErr = errors.New("private OS authorisation details")
				if mode == "partial import" {
					native.applyHook = func(TrustTarget, TrustProof, TrustConsent) {
						native.current.Proof = TrustProof{CertificatePresent: true, CertificateIdentity: "native:partial-import"}
					}
				}
			case "ineffective reply":
				reply := macTrustedObservation(target)
				reply.SystemSSLVerified = false
				native.reply = &reply
			case "cancel after dispatch":
				native.applyHook = func(TrustTarget, TrustProof, TrustConsent) { cancel() }
			}
			oldHook := native.applyHook
			native.applyHook = func(nativeTarget TrustTarget, before TrustProof, approval TrustConsent) {
				loaded, err := journal.Load()
				if err != nil || len(loaded.Journal.Trusts) != 1 || loaded.Journal.Trusts[0].Phase != EffectIntent ||
					loaded.Journal.Trusts[0].Target != nativeTarget || loaded.Journal.Trusts[0].Before != before || approval != consent {
					t.Fatal("native dispatch was not bound to durable approved intent", err)
				}
				if oldHook != nil {
					oldHook(nativeTarget, before, approval)
				}
			}
			adapter, err := NewMacSSLTrustAdapter(platform, target, consent, clock, native)
			if err != nil {
				t.Fatal(err)
			}
			result, err := ApplyJournalledSSLTrust(ctx, snapshot, platform, adapter, journal, consent, trustFixtureID, clock)
			if mode == "reuse" {
				if err != nil || !result.Unchanged || !result.Proof.NarrowSSL || native.writes != 0 || result.Journal != nil {
					t.Fatal(result, err)
				}
				if _, err := journal.Load(); !errors.Is(err, ErrStateMissing) {
					t.Fatal("reuse adopted native ownership", err)
				}
				return
			}
			if mode == "success" {
				if err != nil || result.Journal == nil || result.Journal.Journal.Trusts[0].Phase != EffectCommitted || !result.Proof.NarrowSSL {
					t.Fatal("verified evidence was not committed", result, err)
				}
			} else if !errors.Is(err, ErrTrustOutcome) || result.Journal == nil || result.Journal.Journal.Trusts[0].Phase != EffectIntent {
				t.Fatal("native uncertainty became success", result, err)
			}
			if native.writes != 1 {
				t.Fatal("native dispatch repeated", native.writes)
			}
			expected := EffectUnknown
			if mode == "success" {
				expected = EffectCommitted
			}
			if mode == "denial" {
				expected = EffectNotApplied
			}
			_, decision, err := ReconcileJournalledTrustEffect(context.Background(), adapter, journal, trustFixtureID, clock())
			if err != nil || decision.Phase != expected || decision.RetrySafe || native.writes != 1 {
				t.Fatal("reconciliation retried/adopted unknown native operation", decision, err, native.writes)
			}
		})
	}
}
