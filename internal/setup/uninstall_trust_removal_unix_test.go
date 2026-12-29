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
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

type sslRemovalWriterFixture struct {
	*macTrustFixture
	t     *testing.T
	after func()
	err   error
}

func clearFixtureSSL(native *macTrustFixture) {
	native.current.Proof.RecordPresent = false
	native.current.Proof.RecordIdentity, native.current.Proof.RecordSHA256 = "", ""
	native.current.Rules, native.current.SystemSSLVerified = nil, false
}

func (writer *sslRemovalWriterFixture) removeOwnedSSL(ctx context.Context, approval *ApprovedSSLTrustRemoval) (MacTrustObservation, error) {
	writer.t.Helper()
	record, _, err := readSSLTrustRemoval(approval.state)
	if ctx.Err() != nil || err != nil || record.Phase != EffectIntent || record.After != nil || record.Before != writer.current.Proof || record.Consent.Target != approval.review.target {
		writer.t.Fatal("native removal dispatched without exact durable intent")
	}
	writer.writes++
	clearFixtureSSL(writer.macTrustFixture)
	if writer.after != nil {
		writer.after()
	}
	return cloneMacObservation(writer.current), writer.err
}

func approveRemovalFixture(t *testing.T, state *PrivateState, observer UninstallSSLTrustObserver, clock func() time.Time) *ApprovedSSLTrustRemoval {
	t.Helper()
	session, preview, digest, err := BeginSSLTrustRemovalConsent(context.Background(), state, observer, clock, distinctAdditionRandom())
	if err != nil {
		t.Fatal(err)
	}
	approval, err := ApproveSSLTrustRemoval(context.Background(), state, session, trustRemovalChoice(preview, digest), clock)
	if err != nil || approval == nil {
		t.Fatal("fixture removal approval", err)
	}
	return approval
}

func TestSSLTrustRemovalWritesExactDurableReceiptWithoutPrivateOrInstallMutation(t *testing.T) {
	for _, expired := range []bool{false, true} {
		t.Run(map[bool]string{false: "valid", true: "historical-expired"}[expired], func(t *testing.T) {
			_, state, before, store, native, target := uninstallTrustFixture(t)
			at := before.Installation.UpdatedAt
			if expired {
				at = target.NotAfter.Add(time.Hour)
				native.current.SystemSSLVerified = false
			}
			clock := trustRemovalClock(at)
			writer := &sslRemovalWriterFixture{macTrustFixture: native, t: t}
			approval := approveRemovalFixture(t, state, writer, clock)
			protected := firstPreparationProtectedFiles(t, before)
			journalBefore, _ := store.Load()
			result, err := RemoveApprovedSSLTrust(context.Background(), state, approval, clock, distinctAdditionRandom())
			if err != nil || !result.IntentRecorded || !result.NativeDispatched || !result.RemovalCommitted || result.EffectPending || !result.OwnershipPending || native.writes != 1 {
				t.Fatal("exact removal phase did not commit its own receipt", err)
			}
			record, _, err := readSSLTrustRemoval(state)
			if err != nil || record.Phase != EffectCommitted || record.After == nil || !removedSSLProof(record.Before, *record.After) || record.Consent.ExpiresAt != approval.expiresAt {
				t.Fatal("durable exact removal proof missing", err)
			}
			after, _ := state.Load()
			journalAfter, _ := store.Load()
			if !reflect.DeepEqual(after, before) || !reflect.DeepEqual(journalBefore, journalAfter) {
				t.Fatal("removal phase fabricated ownership repair or changed install history")
			}
			checkPairProtected(t, protected)
			if info, err := os.Stat(path.Join(before.Runtime.StateDir, sslTrustRemovalFile)); err != nil || info.Mode().Perm() != 0o600 {
				t.Fatal("removal receipt permissions", err)
			}
			copy := *approval
			if _, err := RemoveApprovedSSLTrust(context.Background(), state, &copy, clock, distinctAdditionRandom()); err == nil || native.writes != 1 {
				t.Fatal("copied approval replayed removal")
			}
		})
	}
}

func TestSSLTrustRemovalFailuresRetainTruthfulIntentWithoutReplay(t *testing.T) {
	for _, mode := range []string{"before-removal-intent", "removal-intent-committed", "before-native-removal", "native-removal-returned", "before-removal-commit", "removal-committed", "lost-reply", "certificate-replaced", "expired-after-native"} {
		t.Run(mode, func(t *testing.T) {
			_, state, before, _, native, _ := uninstallTrustFixture(t)
			baseClock := trustRemovalClock(before.Installation.UpdatedAt)
			expired := false
			var approval *ApprovedSSLTrustRemoval
			clock := func() time.Time {
				if expired {
					return approval.expiresAt
				}
				return baseClock()
			}
			writer := &sslRemovalWriterFixture{macTrustFixture: native, t: t}
			approval = approveRemovalFixture(t, state, writer, clock)
			approval.dispatch.checkpoint = func(point string) error {
				if point == mode {
					return errors.New("DO-NOT-ECHO")
				}
				return nil
			}
			switch mode {
			case "lost-reply":
				writer.err = errors.New("DO-NOT-ECHO native reply")
			case "certificate-replaced":
				writer.after = func() { native.current.Proof.CertificateIdentity = "native:replacement" }
			case "expired-after-native":
				writer.after = func() { expired = true }
			}
			result, err := RemoveApprovedSSLTrust(context.Background(), state, approval, clock, distinctAdditionRandom())
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("fault claimed success or leaked payload")
			}
			wantWrite := mode != "before-removal-intent" && mode != "removal-intent-committed" && mode != "before-native-removal"
			if (native.writes == 1) != wantWrite || result.NativeDispatched != wantWrite || result.RemovalCommitted != (mode == "removal-committed") {
				t.Fatal("fault hid/invented removal progress")
			}
			record, _, recordErr := readSSLTrustRemoval(state)
			if mode == "before-removal-intent" {
				if !errors.Is(recordErr, ErrStateMissing) || result.IntentRecorded || result.EffectPending {
					t.Fatal("preflight failure invented intent")
				}
			} else if recordErr != nil || record.Phase != map[bool]EffectPhase{false: EffectIntent, true: EffectCommitted}[mode == "removal-committed"] || result.EffectPending != (mode != "removal-committed") {
				t.Fatal("partial intent/commit receipt lost", recordErr)
			}
			approval.dispatch.checkpoint = nil
			if _, err := RemoveApprovedSSLTrust(context.Background(), state, approval, baseClock, distinctAdditionRandom()); err == nil || native.writes > 1 {
				t.Fatal("failed native attempt acquired replay authority")
			}
		})
	}
}

func TestSSLTrustRemovalPreflightRefusesStalePublicOrUnsupportedAuthority(t *testing.T) {
	for _, mode := range []string{"zero", "cancelled", "expired", "rewind", "changed-record", "changed-generation", "no-writer", "no-entropy", "symlink-record", "foreign-record"} {
		t.Run(mode, func(t *testing.T) {
			_, state, before, _, native, _ := uninstallTrustFixture(t)
			clock := trustRemovalClock(before.Installation.UpdatedAt)
			writer := &sslRemovalWriterFixture{macTrustFixture: native, t: t}
			approval := approveRemovalFixture(t, state, writer, clock)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			entropy := distinctAdditionRandom()
			switch mode {
			case "zero":
				approval = &ApprovedSSLTrustRemoval{}
			case "cancelled":
				cancel()
			case "expired":
				clock = func() time.Time { return approval.expiresAt }
			case "rewind":
				clock = func() time.Time { return approval.createdAt }
			case "changed-record":
				native.current.Proof.RecordIdentity = "native:edited"
			case "changed-generation":
				rt, install := nextPrivatePair(t, before, before.Installation.UpdatedAt.Add(time.Minute))
				if _, err := state.PublishJournalled(before, rt, install, install.UpdatedAt); err != nil {
					t.Fatal(err)
				}
			case "no-writer":
				approval.observer = native
			case "no-entropy":
				entropy = bytes.NewReader(nil)
			case "symlink-record":
				if os.Symlink(path.Join(before.Runtime.StateDir, runtimeFile), path.Join(before.Runtime.StateDir, sslTrustRemovalFile)) != nil {
					t.Fatal("fixture symlink")
				}
			case "foreign-record":
				writeFixture(t, path.Join(before.Runtime.StateDir, sslTrustRemovalFile), []byte("DO-NOT-ECHO"))
			}
			result, err := RemoveApprovedSSLTrust(ctx, state, approval, clock, entropy)
			if err == nil || result.NativeDispatched || result.IntentRecorded || native.writes != 0 {
				t.Fatal("refused approval dispatched native removal", err)
			}
		})
	}
}

func TestSSLTrustRemovalCopiedApprovalsDispatchAtMostOnce(t *testing.T) {
	_, state, before, _, native, _ := uninstallTrustFixture(t)
	clock := trustRemovalClock(before.Installation.UpdatedAt)
	writer := &sslRemovalWriterFixture{macTrustFixture: native, t: t}
	approval := approveRemovalFixture(t, state, writer, clock)
	copy := *approval
	var group sync.WaitGroup
	for _, current := range []*ApprovedSSLTrustRemoval{approval, &copy} {
		group.Add(1)
		go func(current *ApprovedSSLTrustRemoval) {
			defer group.Done()
			_, _ = RemoveApprovedSSLTrust(context.Background(), state, current, clock, distinctAdditionRandom())
		}(current)
	}
	group.Wait()
	if native.writes != 1 {
		t.Fatal("copied consent did not share one-shot dispatch")
	}
}

func TestSSLTrustRemovalLocalHelperHasExactSeparateConsentAndNoKeys(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native helper intentionally Mac-only")
	}
	platform, state, before, _, fixture, target := uninstallTrustFixture(t)
	trace := newFirstFixtureTrace(t, platform)
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	helper := path.Join(before.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName)
	if err := os.MkdirAll(path.Dir(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, helper, []byte("fixture helper never executed"))
	if os.Chmod(helper, 0o700) != nil {
		t.Fatal("fixture helper permissions")
	}
	native, err := NewLocalMacSSLTrustNative(platform, before, target)
	if err != nil {
		t.Fatal(err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	removals := 0
	native.run = func(_ context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
		var request macTrustRequest
		if json.Unmarshal(raw, &request) != nil || executable != helper || len(request.CA) == 0 || len(request.Leaf) == 0 || bytes.Contains(raw, []byte("PRIVATE KEY")) {
			t.Fatal("native removal escaped fixed public-certificate boundary")
		}
		if request.Action == "remove_ssl" {
			trace.event("native-SSL-remove")
			record, _, err := readSSLTrustRemoval(state)
			if err != nil || record.Phase != EffectIntent || !applying || request.Consent != nil || request.RemovalConsent == nil || request.Before == nil ||
				*request.Before != record.Before || *request.RemovalConsent != record.Consent {
				t.Fatal("native removal used generic consent or no durable receipt")
			}
			removals++
			clearFixtureSSL(fixture)
		} else if request.Action != "observe" || applying || request.Before != nil || request.Consent != nil || request.RemovalConsent != nil {
			t.Fatal("unexpected native action")
		} else {
			trace.event("native-SSL-observe")
		}
		observed := cloneMacObservation(fixture.current)
		return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &observed})
	}
	var previous time.Time
	clock := func() time.Time {
		now := time.Now().UTC()
		if !previous.IsZero() && now.Before(previous) {
			trace.event("SSL-fixture-clock-rewind")
		}
		previous = now
		return now
	}
	state.directory = sslMetadataDiagnosticDirectory{CheckpointStateDirectory: state.directory.(CheckpointStateDirectory), trace: trace}
	approval := approveRemovalFixture(t, state, native, clock)
	approval.dispatch.checkpoint = trace.sslRemovalCheckpoint
	result, err := RemoveApprovedSSLTrust(context.Background(), state, approval, clock, distinctAdditionRandom())
	if err != nil || !result.RemovalCommitted || removals != 1 {
		trace.fault("SSL-native-removal-phase", err)
		trace.event(fmt.Sprintf("SSL-removal-progress:intent=%t,native=%t,committed=%t,pending=%t", result.IntentRecorded, result.NativeDispatched, result.RemovalCommitted, result.EffectPending))
		t.Fatal("local helper removal contract", err)
	}
	metadata, preview, sha, err := BeginSSLTrustOwnershipRepair(context.Background(), state, native, clock, distinctAdditionRandom())
	if err != nil {
		t.Fatal("local lock-held metadata observation", err)
	}
	metadata.native.checkpoint = trace.sslOwnershipCheckpoint
	result, err = RepairApprovedSSLTrustOwnership(context.Background(), state, metadata, sslRepairChoice(preview, sha), clock)
	if err != nil || result.OwnershipPending || result.NativeDispatched || removals != 1 {
		trace.fault("SSL-ownership-repair", err)
		pair, rt, installation, pairErr := state.InitialPublicationStatus()
		trace.fault("SSL-ownership-pair-status", pairErr)
		trace.event("SSL-ownership-pair-committed=" + map[bool]string{true: "true", false: "false"}[pair.Phase == EffectCommitted])
		trace.event("SSL-ownership-runtime-committed=" + map[bool]string{true: "true", false: "false"}[rt.Phase == EffectCommitted])
		trace.event("SSL-ownership-installation-committed=" + map[bool]string{true: "true", false: "false"}[installation.Phase == EffectCommitted])
		t.Fatal("local helper metadata repair dispatched removal or recursively locked state", err)
	}
}
