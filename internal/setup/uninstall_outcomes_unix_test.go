//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

func TestUninstallOutcomeQuarantineClassifiesWithoutMoveReplay(t *testing.T) {
	for _, stage := range []string{"intent-committed", "directory-created", "directory-prepared", "native-move-returned"} {
		t.Run(stage, func(t *testing.T) {
			state, before, source, observer, now := uninstallOwnedFilesFixture(t, ResourceManifest)
			_, err := quarantineOwnedFileWithHooks(context.Background(), state, ResourceManifest, quarantineFixtureID, func() time.Time { return *now }, func() error { return nil }, nil,
				func(point string) error {
					if point == stage {
						return ErrOwnedFileQuarantineOutcome
					}
					return nil
				})
			if err == nil {
				t.Fatal("fixture did not interrupt")
			}
			*now = now.Add(time.Hour)
			store, _ := NewPrivateFileEffectJournal(state)
			prior, _ := store.Load()
			review, err := ObserveUninstallOutcomes(context.Background(), state, nil)
			if err != nil || len(review.Items()) != 1 {
				t.Fatal("read-only review", err)
			}
			actual, _ := store.Load()
			if !reflect.DeepEqual(actual, prior) {
				t.Fatal("read-only review wrote journal")
			}
			expected := EffectUnknown
			if stage == "intent-committed" || stage == "directory-prepared" {
				expected = EffectNotApplied
			}
			if review.Items()[0].State != expected {
				t.Fatal("wrong classification", review.Items())
			}
			session, preview, digest, err := BeginUninstallOutcomeReconciliation(context.Background(), state, nil, observer, func() time.Time { return *now }, distinctAdditionRandom())
			if err != nil {
				t.Fatal("fresh classification", err)
			}
			choice := SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: digest, ApproveEffects: true}
			items, err := ReconcileApprovedUninstallOutcomes(context.Background(), state, session, choice, func() time.Time { return *now })
			if err != nil || len(items) != 1 || items[0].State != expected {
				t.Fatal("classification receipt", items, err)
			}
			journal, _ := store.Load()
			if journal.Journal.Quarantines[0].Phase != expected || journal.Journal.Quarantines[0].After != nil {
				t.Fatal("fabricated native commit")
			}
			after, _ := state.Load()
			if !reflect.DeepEqual(after, before) {
				t.Fatal("classification forgot ownership or changed generation")
			}
			if stage == "native-move-returned" {
				if _, err := os.Stat(source.Target.Path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("unknown move restored/replayed")
				}
			} else if raw, err := os.ReadFile(source.Target.Path); err != nil || !bytes.Equal(raw, source.Data) {
				t.Fatal("classification changed source")
			}
			if _, err := ReconcileApprovedUninstallOutcomes(context.Background(), state, session, choice, func() time.Time { return *now }); err == nil {
				t.Fatal("approval replayed")
			}
			if expected == EffectNotApplied {
				fresh, preview, digest := beginOwnedFiles(t, state, observer, now)
				result, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, fresh, ownedFilesChoice(preview, digest), func() time.Time { return *now }, distinctAdditionRandom())
				if err != nil || len(result.Quarantined) != 1 {
					t.Fatal("fresh independent removal refused", result, err)
				}
			}
		})
	}
}

func closeOutcomeBootstrapFixture(t *testing.T, state *PrivateState, before Snapshot, now time.Time) (*PrivateState, *uninstallFilesServiceFixture) {
	t.Helper()
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("fixture lock release")
	}
	store := PrivateEnrollmentStore{Platform: platform, Expected: before.Runtime}
	registry, err := NewEnrollmentRegistry(store, before.Runtime, func() time.Time { return now }, bytes.NewReader(bytes.Repeat([]byte{4}, 128)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path.Join(before.Runtime.StateDir, "auth/bootstrap")); errors.Is(err, os.ErrNotExist) {
		if err := registry.Initialize(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.CloseBootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	agent, _ := ManagedLaunchAgent(before.Runtime, platform)
	return state, &uninstallFilesServiceFixture{agent: agent}
}

func TestUninstallOutcomeSSLAbsenceNeverFabricatesCommittedRemoval(t *testing.T) {
	for _, stage := range []string{"removal-intent-committed", "native-removal-returned"} {
		t.Run(stage, func(t *testing.T) {
			_, state, before, _, fixture, _ := uninstallTrustFixture(t)
			clock := trustRemovalClock(before.Installation.UpdatedAt)
			writer := &sslRemovalWriterFixture{macTrustFixture: fixture, t: t}
			approval := approveRemovalFixture(t, state, writer, clock)
			approval.dispatch.checkpoint = func(point string) error {
				if point == stage {
					return ErrTrustOutcome
				}
				return nil
			}
			if _, err := RemoveApprovedSSLTrust(context.Background(), state, approval, clock, distinctAdditionRandom()); err == nil {
				t.Fatal("fixture interruption missing")
			}
			record, _, _ := readSSLTrustRemoval(state)
			now := record.Consent.ExpiresAt.Add(time.Hour)
			state, service := closeOutcomeBootstrapFixture(t, state, before, now)
			expected := EffectUnknown
			if stage == "removal-intent-committed" {
				expected = EffectNotApplied
			}
			session, preview, digest, err := BeginUninstallOutcomeReconciliation(context.Background(), state, fixture, service, func() time.Time { return now }, distinctAdditionRandom())
			if err != nil || len(preview.Items) != 1 || preview.Items[0].State != expected {
				t.Fatal("SSL classification preview", preview, err)
			}
			writes := fixture.writes
			choice := SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: digest, ApproveEffects: true}
			_, err = ReconcileApprovedUninstallOutcomes(context.Background(), state, session, choice, func() time.Time { return now })
			if err != nil {
				t.Fatal("SSL classification", err)
			}
			afterRecord, _, err := readSSLTrustRemoval(state)
			if err != nil || afterRecord.Phase != expected || afterRecord.After != nil || fixture.writes != writes {
				t.Fatal("SSL classification replayed or fabricated commit", err)
			}
			after, _ := state.Load()
			if !reflect.DeepEqual(after, before) {
				t.Fatal("SSL classification forgot ownership")
			}
		})
	}
}

func TestUninstallOutcomeSSLNotAppliedAllowsOnlyNewConsentWithPreservedHistory(t *testing.T) {
	_, state, before, _, trust, _ := uninstallTrustFixture(t)
	clock := trustRemovalClock(before.Installation.UpdatedAt)
	writer := &sslRemovalWriterFixture{macTrustFixture: trust, t: t}
	approval := approveRemovalFixture(t, state, writer, clock)
	approval.dispatch.checkpoint = func(point string) error {
		if point == "removal-intent-committed" {
			return ErrTrustOutcome
		}
		return nil
	}
	if _, err := RemoveApprovedSSLTrust(context.Background(), state, approval, clock, nil); err == nil {
		t.Fatal("fixture interruption")
	}
	prior, _, err := readSSLTrustRemoval(state)
	if err != nil {
		t.Fatal(err)
	}
	now := prior.Consent.ExpiresAt.Add(time.Minute)
	state, service := closeOutcomeBootstrapFixture(t, state, before, now)
	session, preview, digest, err := BeginUninstallOutcomeReconciliation(context.Background(), state, trust, service, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ReconcileApprovedUninstallOutcomes(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest), func() time.Time { return now }); err != nil {
		t.Fatal(err)
	}
	prior, _, err = readSSLTrustRemoval(state)
	if err != nil || prior.Phase != EffectNotApplied || trust.writes != 0 {
		t.Fatal("classification dispatched native removal")
	}
	fresh := approveRemovalFixture(t, state, writer, func() time.Time { return now })
	result, err := RemoveApprovedSSLTrust(context.Background(), state, fresh, func() time.Time { return now }, nil)
	if err != nil || !result.RemovalCommitted || trust.writes != 1 {
		t.Fatal("fresh removal", result, err)
	}
	after, _, err := readSSLTrustRemoval(state)
	if err != nil || after.ID == prior.ID || len(after.Previous) != 1 || !reflect.DeepEqual(after.Previous[0], prior) || after.validate(state.platform) != nil {
		t.Fatal("prior attempt overwritten", err)
	}
	if _, err := RemoveApprovedSSLTrust(context.Background(), state, approval, func() time.Time { return now }, nil); err == nil || trust.writes != 1 {
		t.Fatal("expired original authority replayed")
	}
}

func TestUninstallOutcomeChangedPreviewAndExpiredApprovalCannotWrite(t *testing.T) {
	for _, mode := range []string{"expiry", "loaded", "source-edit", "cancel", "wrong-digest"} {
		t.Run(mode, func(t *testing.T) {
			state, _, source, observer, now := uninstallOwnedFilesFixture(t, ResourceManifest)
			_, err := quarantineOwnedFileWithHooks(context.Background(), state, ResourceManifest, quarantineFixtureID, func() time.Time { return *now }, func() error { return nil }, nil,
				func(point string) error {
					if point == "intent-committed" {
						return ErrOwnedFileQuarantineOutcome
					}
					return nil
				})
			if err == nil {
				t.Fatal("fixture interruption missing")
			}
			session, preview, digest, err := BeginUninstallOutcomeReconciliation(context.Background(), state, nil, observer, func() time.Time { return *now }, distinctAdditionRandom())
			if err != nil {
				t.Fatal(err)
			}
			choice := SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: digest, ApproveEffects: true}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "expiry":
				*now = preview.ExpiresAt
			case "loaded":
				observer.value = ServiceObservation{Loaded: true, ProcessID: 7}
			case "source-edit":
				writeFixture(t, source.Target.Path, []byte("user edit"))
			case "cancel":
				cancel()
			case "wrong-digest":
				choice.PreviewSHA256 = contentDigest([]byte("unapproved"))
			}
			store, _ := NewPrivateFileEffectJournal(state)
			before, _ := store.Load()
			if _, err := ReconcileApprovedUninstallOutcomes(ctx, state, session, choice, func() time.Time { return *now }); err == nil {
				t.Fatal("invalid approval enabled classification")
			}
			after, _ := store.Load()
			if !reflect.DeepEqual(after, before) {
				t.Fatal("refused classification wrote journal")
			}
		})
	}
}
