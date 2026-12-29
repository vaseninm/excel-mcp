//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"runtime"
	"testing"
	"time"
)

func TestSSLTrustOwnershipFreshProcessFactoryHasOnlyHeldLockObservation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Mac-only native factory")
	}
	platform, state, before, fixture, clock := committedSSLRemovalFixture(t)
	metadata, preview, digest, err := BeginSSLTrustOwnershipRepair(context.Background(), state, fixture, clock, distinctAdditionRandom())
	if err != nil {
		t.Fatal(err)
	}
	metadata.native.checkpoint = func(point string) error {
		if point == "ownership:pair:runtime.json:after" {
			return ErrStateDurability
		}
		return nil
	}
	if _, err := RepairApprovedSSLTrustOwnership(context.Background(), state, metadata, sslRepairChoice(preview, digest), clock); err == nil {
		t.Fatal("fixture interruption missing")
	}
	if state.Close() != nil {
		t.Fatal("fixture lock release")
	}
	state, err = OpenPrivatePublicationRecovery(platform, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	helper := path.Join(before.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName)
	if os.MkdirAll(path.Dir(helper), 0o700) != nil {
		t.Fatal("fixture helper parent")
	}
	writeFixture(t, helper, []byte("fixture helper is never executed"))
	if os.Chmod(helper, 0o700) != nil {
		t.Fatal("fixture helper mode")
	}
	record, _, err := readSSLTrustRemoval(state)
	if err != nil {
		t.Fatal(err)
	}
	native, err := newLocalSSLTrustOwnershipObserver(state, before, record.Consent.Target)
	if err != nil || native.journal != nil || native.removalEnabled {
		t.Fatal("fresh read-only native factory", err)
	}
	observations := 0
	native.run = func(_ context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
		var request macTrustRequest
		if json.Unmarshal(raw, &request) != nil || executable != helper || applying || request.Action != "observe" ||
			request.Consent != nil || request.RemovalConsent != nil || request.Before != nil {
			t.Fatal("fresh factory dispatched a native writer")
		}
		observations++
		observed := cloneMacObservation(fixture.current)
		return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &observed})
	}
	if _, err := native.Observe(context.Background(), record.Consent.Target); err == nil {
		t.Fatal("ordinary pending runtime observation enabled")
	}
	if _, err := native.AuthorizeAndApplySSL(context.Background(), record.Consent.Target, record.Before, TrustConsent{}); err == nil {
		t.Fatal("fresh read-only factory granted trust")
	}
	// Even a shaped native dispatch object cannot turn this fresh observation
	// capability into removal authority. Check the consent error specifically,
	// before pending-state refusal could conceal an accidentally enabled writer.
	approvalTime := time.Now().UTC()
	approval := &ApprovedSSLTrustRemoval{state: state, observer: native,
		review:    UninstallTrustReview{snapshot: before, target: record.Consent.Target, proof: record.Before},
		createdAt: approvalTime, approvedAt: approvalTime, expiresAt: approvalTime.Add(15 * time.Minute),
		noConcurrentTrustEdits: true, dispatch: &sslTrustRemovalDispatch{consumed: true}}
	if _, err := native.removeOwnedSSL(context.Background(), approval); !errors.Is(err, ErrTrustConsent) || observations != 0 {
		t.Fatal("fresh observation factory enabled native removal", err)
	}
	metadata, preview, digest, err = BeginSSLTrustOwnershipRepair(context.Background(), state, native, clock, distinctAdditionRandom())
	if err != nil {
		t.Fatal("fresh pending pair native observation", err)
	}
	result, err := RepairApprovedSSLTrustOwnership(context.Background(), state, metadata, sslRepairChoice(preview, digest), clock)
	if err != nil || result.OwnershipPending || result.NativeDispatched || observations == 0 || fixture.writes != 1 {
		t.Fatal("fresh metadata recovery", result, err)
	}
	if _, err := state.Load(); err != nil {
		t.Fatal("recovered runtime unavailable", err)
	}
	// Nil selects this production factory, never a retained fixture capability.
	// The exact fixed helper is missing: refusal must precede any subprocess.
	if os.Rename(helper, helper+"-saved") != nil {
		t.Fatal("helper fixture move")
	}
	if session, _, _, err := BeginSSLTrustOwnershipRepair(context.Background(), state, nil, clock, distinctAdditionRandom()); err == nil || session != nil {
		t.Fatal("nil observer bypassed fresh helper validation")
	}
}
