//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func uninstallTrustFixture(t *testing.T) (Platform, *PrivateState, Snapshot, *PrivateFileEffectJournal, *macTrustFixture, TrustTarget) {
	return uninstallTrustFixtureAt(t, testNow())
}

func uninstallTrustFixtureAt(t *testing.T, now time.Time, ephemeral ...bool) (Platform, *PrivateState, Snapshot, *PrivateFileEffectJournal, *macTrustFixture, TrustTarget) {
	t.Helper()
	environment, approval, lease := firstPreparationAt(t, now, ephemeral...)
	first, err := PrepareApprovedFirstInstallation(context.Background(), environment, approval, lease)
	_ = lease.Close()
	if err != nil {
		t.Fatal(err)
	}
	platform, before, target, clock := environment.Platform, first.Snapshot, first.TrustTarget, environment.Clock
	journal, err := NewPrivateTrustEffectJournal(platform, nil, before, target)
	if err != nil {
		t.Fatal(err)
	}
	adapter := &fixtureTrustAdapter{target: target}
	consent := TrustConsent{Target: target, ApprovedAt: clock()}
	if _, err := ApplyJournalledSSLTrust(context.Background(), before, platform, adapter, journal, consent, trustFixtureID, clock); err != nil {
		t.Fatal(err)
	}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	owned, err := PublishCommittedTrustResource(context.Background(), state, before, trustFixtureID, adapter, clock())
	if err != nil {
		t.Fatal(err)
	}
	store, _ := NewPrivateFileEffectJournal(state)
	observation := macTrustedObservation(consent.Target)
	observation.Proof = adapter.proof
	observation.Proof.NarrowSSL = false // Native facts cannot supply a verdict.
	return platform, state, owned, store, &macTrustFixture{current: observation}, consent.Target
}

func TestUninstallTrustReviewUsesExactRecordedSSLProofWithoutWritesOrReadinessClaim(t *testing.T) {
	for _, effective := range []bool{true, false} {
		t.Run(map[bool]string{true: "effective", false: "expired-or-not-effective"}[effective], func(t *testing.T) {
			platform, state, before, store, native, target := uninstallTrustFixture(t)
			native.current.SystemSSLVerified = effective
			if !effective {
				if _, err := LoadManagedTrustTarget(platform, nil, before, target.NotAfter); err == nil {
					t.Fatal("ordinary install path accepted anchor at expiry")
				}
			}
			journalBefore, _ := store.Load()
			caBefore, _ := os.ReadFile(target.Certificate.Path)
			review, err := ObserveUninstallSSLTrust(context.Background(), state, native)
			items := review.Items()
			if err != nil || !review.derived || len(items) != 1 || items[0].State != "owned-ssl-record" || items[0].Fingerprint != target.Fingerprint || items[0].Path != target.Certificate.Path || !items[0].NotAfter.Equal(target.NotAfter) || review.proof.NarrowSSL || native.writes != 0 {
				t.Fatal("exact record review failed or claimed readiness/write", err)
			}
			items[0].State = "forged-display-copy"
			if review.Items()[0].State != "owned-ssl-record" {
				t.Fatal("public metadata changed native review")
			}
			var public []map[string]any
			raw, _ := json.Marshal(review)
			if json.Unmarshal(raw, &public) != nil || len(public) != 1 || len(public[0]) != 4 || strings.Contains(string(raw), "record_sha256") || strings.Contains(string(raw), "certificate_identity") || strings.Contains(string(raw), "rules") {
				t.Fatal("private native proof escaped review metadata")
			}
			loaded, _ := state.Load()
			journalAfter, _ := store.Load()
			caAfter, _ := os.ReadFile(target.Certificate.Path)
			if !reflect.DeepEqual(loaded, before) || !reflect.DeepEqual(journalAfter, journalBefore) || !reflect.DeepEqual(caAfter, caBefore) || native.observations != 2 {
				t.Fatal("read-only review changed data or omitted fresh observation")
			}
		})
	}
}

func TestUninstallTrustReviewPreservesEditedMissingForeignOrUnsafeTargets(t *testing.T) {
	for _, mode := range []string{"edited-record", "new-record-identity", "certificate-reimport", "broad-record", "extra-purpose", "foreign-domain", "wrong-fingerprint", "native-error", "missing-certificate", "missing-record", "changed-private-ca", "symlink-private-ca", "missing-private-ca"} {
		t.Run(mode, func(t *testing.T) {
			_, state, before, store, native, target := uninstallTrustFixture(t)
			wanted := "review-required"
			switch mode {
			case "edited-record":
				native.current.Proof.RecordSHA256 = strings.Repeat("e", 64)
			case "new-record-identity":
				native.current.Proof.RecordIdentity = "native:changed-record"
			case "certificate-reimport":
				native.current.Proof.CertificateIdentity = "native:reimported-certificate"
			case "broad-record":
				native.current.Rules = nil
			case "extra-purpose":
				native.current.Rules = append(native.current.Rules, MacTrustRule{Policy: "basic"})
			case "foreign-domain":
				native.current.ForeignDomainRecord = true
			case "wrong-fingerprint":
				native.current.Fingerprint = strings.Repeat("f", 64)
			case "native-error":
				native.observeErr = errors.New("private native exception text")
			case "missing-certificate":
				native.current.Proof, native.current.Rules, native.current.SystemSSLVerified = TrustProof{}, nil, false
				wanted = "certificate-missing"
			case "missing-record":
				native.current.Proof = TrustProof{CertificatePresent: true, CertificateIdentity: native.current.Proof.CertificateIdentity}
				native.current.Rules, native.current.SystemSSLVerified = nil, false
				wanted = "record-missing"
			case "changed-private-ca":
				writeFixture(t, target.Certificate.Path, []byte("unrelated private data"))
			case "symlink-private-ca":
				if err := os.Rename(target.Certificate.Path, target.Certificate.Path+".saved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target.Certificate.Path+".saved", target.Certificate.Path); err != nil {
					t.Fatal(err)
				}
			case "missing-private-ca":
				if err := os.Rename(target.Certificate.Path, target.Certificate.Path+".saved"); err != nil {
					t.Fatal(err)
				}
			}
			journalBefore, _ := store.Load()
			nativeBefore := cloneMacObservation(native.current)
			review, err := ObserveUninstallSSLTrust(context.Background(), state, native)
			if err != nil || len(review.Items()) != 1 || review.Items()[0].State != wanted || native.writes != 0 || !reflect.DeepEqual(nativeBefore, native.current) {
				t.Fatal("unknown/edited resource was not preserved", err)
			}
			loaded, _ := state.Load()
			journalAfter, _ := store.Load()
			if !reflect.DeepEqual(loaded, before) || !reflect.DeepEqual(journalAfter, journalBefore) {
				t.Fatal("manual-review classification adopted or erased ownership")
			}
		})
	}
}

func TestUninstallTrustReviewRequiresOwnershipAndCommittedReceipt(t *testing.T) {
	for _, mode := range []string{"unowned", "mismatched-ownership", "later-unresolved-receipt", "missing-journal"} {
		t.Run(mode, func(t *testing.T) {
			_, state, before, store, native, target := uninstallTrustFixture(t)
			switch mode {
			case "unowned", "mismatched-ownership":
				rt, installation := nextPrivatePair(t, before, before.Installation.UpdatedAt.Add(time.Minute))
				installation.Resources = append([]OwnedResource(nil), installation.Resources...)
				if mode == "unowned" {
					installation.Resources = nil
				} else {
					installation.Resources[0].Stamp.Identity = "native:unproven-record"
				}
				if _, err := state.PublishJournalled(before, rt, installation, installation.UpdatedAt); err != nil {
					t.Fatal(err)
				}
			case "later-unresolved-receipt":
				loaded, _ := store.Load()
				next := loaded.Journal
				next.Generation, next.Sequence, next.UpdatedAt = before.Runtime.Generation, next.Sequence+1, before.Installation.UpdatedAt.Add(time.Minute)
				effect := next.Trusts[0]
				effect.ID, effect.Generation = serviceEffectID("d"), before.Runtime.Generation
				effect.RuntimeSHA256, effect.After, effect.Phase = before.Installation.RuntimeSHA256, nil, EffectIntent
				effect.CreatedAt, effect.UpdatedAt = next.UpdatedAt, next.UpdatedAt
				effect.Consent.ApprovedAt = next.UpdatedAt
				next.Trusts = append(append([]TrustEffect(nil), next.Trusts...), effect)
				if _, err := store.Publish(&loaded, next); err != nil {
					t.Fatal(err)
				}
			case "missing-journal":
				if err := os.Rename(filepath.Join(before.Runtime.StateDir, "setup", "journal.json"), filepath.Join(before.Runtime.StateDir, "setup", "journal.saved")); err != nil {
					t.Fatal(err)
				}
			}
			review, err := ObserveUninstallSSLTrust(context.Background(), state, native)
			switch mode {
			case "unowned":
				if err != nil || len(review.Items()) != 0 || native.observations != 0 {
					t.Fatal("unowned desired trust was observed/adopted", err)
				}
			case "mismatched-ownership":
				if err != nil || review.Items()[0].State != "review-required" || native.observations != 0 {
					t.Fatal("receipt mismatch gained removal eligibility", err)
				}
			default:
				if !errors.Is(err, ErrResourceReceipt) || native.observations != 0 {
					t.Fatal("missing/pending receipt reached native observation", target.Fingerprint, err)
				}
			}
			if native.writes != 0 {
				t.Fatal("review changed native trust")
			}
		})
	}
}

func TestUninstallTrustReviewRejectsChangedEvidenceDuringObservation(t *testing.T) {
	for _, mode := range []string{"changed-native-record", "changed-ca", "changed-generation", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			_, state, before, _, native, target := uninstallTrustFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			native.observeHook = func() {
				calls++
				if calls != 2 {
					return
				}
				switch mode {
				case "changed-native-record":
					native.current.Proof.RecordIdentity = "native:changed-during-observation"
				case "changed-ca":
					writeFixture(t, target.Certificate.Path, []byte("changed public CA"))
				case "changed-generation":
					rt, installation := nextPrivatePair(t, before, before.Installation.UpdatedAt.Add(time.Minute))
					if _, err := state.PublishJournalled(before, rt, installation, installation.UpdatedAt); err != nil {
						t.Fatal(err)
					}
				case "cancelled":
					cancel()
				}
			}
			review, err := ObserveUninstallSSLTrust(ctx, state, native)
			if err == nil || len(review.Items()) != 0 || native.writes != 0 {
				t.Fatal("changed proof acquired removal eligibility", err)
			}
		})
	}
}

func TestUninstallTrustReviewLocalNativeUsesHeldLockAndObserveOnly(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("local native capability intentionally Mac-only")
	}
	platform, state, owned, _, fixture, target := uninstallTrustFixture(t)
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(owned.Runtime.AppBundle, "Contents", "MacOS", macTrustHelperName)
	if err := os.MkdirAll(filepath.Dir(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, helper, []byte("native helper fixture never executed"))
	if err := os.Chmod(helper, 0o700); err != nil {
		t.Fatal(err)
	}
	native, err := NewLocalMacSSLTrustNative(platform, owned, target)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	native.run = func(_ context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
		calls++
		var request macTrustRequest
		if json.Unmarshal(raw, &request) != nil || executable != helper || applying || request.Action != "observe" || request.Target != target || request.Before != nil || request.Consent != nil || len(request.CA) == 0 || len(request.Leaf) == 0 || strings.Contains(string(raw), "PRIVATE KEY") {
			t.Fatal("review dispatched write/arbitrary execution or private key")
		}
		observation := cloneMacObservation(fixture.current)
		return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &observation})
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	review, err := ObserveUninstallSSLTrust(context.Background(), state, native)
	if err != nil || len(review.Items()) != 1 || review.Items()[0].State != "owned-ssl-record" || calls != 2 || fixture.writes != 0 {
		t.Fatal("native read escaped public bundle or attempted recursive write", err)
	}
}
