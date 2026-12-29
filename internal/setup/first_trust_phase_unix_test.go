//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

func firstTrustFixture(t *testing.T) (DiscoveryEnvironment, *ApprovedSetupPreview, FirstInstallPreparation, *EndpointLease, FirstSSLTrustChoice, map[string][]byte) {
	t.Helper()
	environment, parent, lease := firstPreparationFixture(t)
	prepared, err := PrepareApprovedFirstInstallation(context.Background(), environment, parent, lease)
	if err != nil {
		t.Fatal(err)
	}
	choice := FirstSSLTrustChoice{Version: ModelVersion, Fingerprint: prepared.TrustTarget.Fingerprint, ApproveSSL: true, NoConcurrentTrustEdits: true}
	return environment, parent, prepared, lease, choice, firstPreparationProtectedFiles(t, prepared.Snapshot)
}

func firstTrustFixtureBoundary(native *macTrustFixture) firstSSLTrustBoundary {
	return firstSSLTrustBoundary{adapter: func(platform Platform, snapshot Snapshot, target TrustTarget, consent TrustConsent, clock func() time.Time) (TrustEffectAdapter, error) {
		native.current.Fingerprint, native.current.UserID, native.current.Domain = target.Fingerprint, target.UserID, target.Domain
		return NewMacSSLTrustAdapter(platform, target, consent, clock, native)
	}}
}

func TestFirstSSLTrustSeparateNativeConsentWritesOnlyTrustThenPrivateOwnership(t *testing.T) {
	environment, parent, prepared, lease, choice, protected := firstTrustFixture(t)
	approval, err := ApprovePreparedFirstSSLTrust(context.Background(), environment, parent, prepared, choice)
	if err != nil {
		t.Fatal(err)
	}
	readOnlyState, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := readOnlyState.Load()
	_ = readOnlyState.Close()
	if err != nil || !reflect.DeepEqual(unchanged, prepared.Snapshot) {
		t.Fatal("separate consent factory changed private state", err)
	}
	native := &macTrustFixture{}
	result, err := applyApprovedFirstSSLTrust(context.Background(), approval, lease, firstTrustFixtureBoundary(native))
	if err != nil || !result.SSLVerified || result.TrustPending || result.OwnershipPending || result.Unchanged || native.writes != 1 || result.Snapshot.Runtime.Generation != 2 {
		t.Fatal("first trust did not commit", err, result.Snapshot.Runtime.Generation, native.writes)
	}
	if len(result.Snapshot.Installation.Resources) != 1 || result.Snapshot.Installation.Resources[0].Kind != ResourceTrust || result.Snapshot.Runtime.TLS != prepared.Snapshot.Runtime.TLS || result.Snapshot.Runtime.Origin != prepared.Snapshot.Runtime.Origin {
		t.Fatal("trust phase modified another resource")
	}
	state, _ := OpenPrivateState(environment.Platform, nil, false)
	journal, _ := NewPrivateFileEffectJournal(state)
	loaded, err := journal.Load()
	_ = state.Close()
	if err != nil || len(loaded.Journal.Trusts) != 1 || loaded.Journal.Trusts[0].Phase != EffectCommitted || len(loaded.Journal.Effects)+len(loaded.Journal.Services)+len(loaded.Journal.Directories) != 0 {
		t.Fatal("first trust journal scope escaped", err)
	}
	value := *approval
	if _, err := applyApprovedFirstSSLTrust(context.Background(), &value, lease, firstTrustFixtureBoundary(native)); err == nil || native.writes != 1 {
		t.Fatal("copied approval replayed native trust")
	}
	for _, value := range []any{approval, *approval} {
		raw, _ := json.Marshal(value)
		if string(raw) != `"first SSL trust approval [INTERNAL]"` || !strings.Contains(fmt.Sprintf("%+v %#v", value, value), "[INTERNAL]") {
			t.Fatal("private trust capability serialized")
		}
	}
	checkPairProtected(t, protected)
}

func TestFirstSSLTrustChoiceAndProtectedPreparationRejectBeforeEffects(t *testing.T) {
	for _, mode := range []string{"decline", "restriction-not-accepted", "wrong-fingerprint", "version", "nil-parent", "json-parent", "expired-parent", "cancelled", "forged-preparation", "changed-CA", "missing-owner", "missing-recovery", "closed-lease", "changed-before-dispatch"} {
		t.Run(mode, func(t *testing.T) {
			environment, parent, prepared, lease, choice, protected := firstTrustFixture(t)
			ctx := context.Background()
			switch mode {
			case "decline":
				choice.ApproveSSL = false
			case "restriction-not-accepted":
				choice.NoConcurrentTrustEdits = false
			case "wrong-fingerprint":
				choice.Fingerprint = strings.Repeat("a", 64)
			case "version":
				choice.Version++
			case "nil-parent":
				parent = nil
			case "json-parent":
				parent = &ApprovedSetupPreview{}
			case "expired-parent":
				environment.Clock = func() time.Time { return parent.preview.Plan.ExpiresAt }
			case "cancelled":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "forged-preparation":
				prepared.TLS.LeafFingerprint = strings.Repeat("a", 64)
			case "changed-CA":
				writeFixture(t, prepared.Snapshot.Runtime.TLS.CA, []byte("foreign fixture CA"))
				delete(protected, prepared.Snapshot.Runtime.TLS.CA)
			case "missing-owner":
				filename := path.Join(prepared.Snapshot.Runtime.StateDir, "auth/pairing.json")
				if os.Remove(filename) != nil {
					t.Fatal("fixture owner removal")
				}
				delete(protected, filename)
			case "missing-recovery":
				for filename := range protected {
					if strings.Contains(filename, "/recovery/") {
						if os.Remove(filename) != nil {
							t.Fatal("fixture recovery removal")
						}
						delete(protected, filename)
					}
				}
			}
			approval, err := ApprovePreparedFirstSSLTrust(ctx, environment, parent, prepared, choice)
			if mode == "closed-lease" || mode == "changed-before-dispatch" {
				if err != nil {
					t.Fatal(err)
				}
				if mode == "closed-lease" {
					_ = lease.Close()
				} else {
					filename := path.Join(prepared.Snapshot.Runtime.StateDir, "auth/pairing.json")
					if os.Remove(filename) != nil {
						t.Fatal("fixture owner removal")
					}
					delete(protected, filename)
				}
				native := &macTrustFixture{}
				if _, err := applyApprovedFirstSSLTrust(ctx, approval, lease, firstTrustFixtureBoundary(native)); err == nil || native.writes != 0 {
					t.Fatal("stale preparation dispatched trust")
				}
			} else if err == nil || approval != nil {
				t.Fatal("unapproved/forged preparation gained authority")
			}
			state, _ := OpenPrivateState(environment.Platform, nil, false)
			journal, _ := NewPrivateFileEffectJournal(state)
			_, journalErr := journal.Load()
			_ = state.Close()
			if !errors.Is(journalErr, ErrStateMissing) {
				t.Fatal("rejected trust created effect intent", journalErr)
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstSSLTrustDenialReuseAndInterruptedOwnershipNeverReplay(t *testing.T) {
	for _, mode := range []string{"denial", "partial-import", "reuse", "trust-committed", "ownership-committed", "expiry-after-dispatch", "entropy-failure"} {
		t.Run(mode, func(t *testing.T) {
			environment, parent, prepared, lease, choice, protected := firstTrustFixture(t)
			now := environment.Clock()
			if mode == "expiry-after-dispatch" {
				environment.Clock = func() time.Time { return now }
			}
			if mode == "entropy-failure" {
				environment.Random = bytes.NewReader(nil)
			}
			approval, err := ApprovePreparedFirstSSLTrust(context.Background(), environment, parent, prepared, choice)
			if err != nil {
				t.Fatal(err)
			}
			native := &macTrustFixture{}
			boundary := firstTrustFixtureBoundary(native)
			switch mode {
			case "denial", "partial-import":
				native.applyErr = errors.New("DO-NOT-ECHO private native failure")
				if mode == "partial-import" {
					native.applyHook = func(TrustTarget, TrustProof, TrustConsent) {
						native.current.Proof = TrustProof{CertificatePresent: true, CertificateIdentity: "native:partial-import"}
					}
				}
			case "reuse":
				native.current = macTrustedObservation(prepared.TrustTarget)
			case "trust-committed", "ownership-committed":
				boundary.checkpoint = func(stage string) error {
					if stage == mode {
						return errors.New("DO-NOT-ECHO")
					}
					return nil
				}
			case "expiry-after-dispatch":
				native.applyHook = func(TrustTarget, TrustProof, TrustConsent) {
					now = parent.preview.Plan.ExpiresAt
				}
			}
			result, err := applyApprovedFirstSSLTrust(context.Background(), approval, lease, boundary)
			if mode == "reuse" {
				if err != nil || !result.Unchanged || !result.SSLVerified || native.writes != 0 || result.Snapshot.Runtime.Generation != 1 || len(result.Snapshot.Installation.Resources) != 0 {
					t.Fatal("healthy reuse adopted ownership", err)
				}
			} else if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("unknown/rejected trust reported success", err)
			}
			if mode == "trust-committed" && (!result.OwnershipPending || !result.SSLVerified || result.Snapshot.Runtime.Generation != 1) {
				t.Fatal("committed native trust lost partial receipt")
			}
			if mode == "ownership-committed" && (result.OwnershipPending || result.Snapshot.Runtime.Generation != 2) {
				t.Fatal("ownership progress lost")
			}
			writes := native.writes
			if _, err := applyApprovedFirstSSLTrust(context.Background(), approval, lease, boundary); err == nil || native.writes != writes {
				t.Fatal("interrupted phase replayed")
			}
			checkPairProtected(t, protected)
		})
	}
}
