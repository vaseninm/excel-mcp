//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func removalGuardFixture(t *testing.T) (*PrivateState, Snapshot, *LocalClientFiles, *PrivateFileEffectJournal, ClientTarget, *UninstallClientRemovalSession, SetupApplyChoice, *time.Time) {
	t.Helper()
	state, snapshot, files, store, target, _ := uninstallReviewFixture(t, ClientCodex)
	now := snapshot.Installation.UpdatedAt.Add(time.Minute)
	session, preview, digest, err := BeginUninstallClientRemoval(context.Background(), state, func() time.Time { return now }, distinctAdditionRandom())
	if err != nil {
		t.Fatal(err)
	}
	choice := SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: digest, ApproveEffects: true}
	return state, snapshot, files, store, target, session, choice, &now
}

func TestUninstallClientRemovalRejectsSlowOrChangedEntropyBeforeEffects(t *testing.T) {
	for _, mode := range []string{"expiry", "cancel", "backward", "changed-target", "collision", "entropy-failure", "changed-journal"} {
		t.Run(mode, func(t *testing.T) {
			state, snapshot, files, store, target, session, choice, now := removalGuardFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			before, _ := files.Read(target)
			head, _ := store.Load()
			directory := filepath.Join(snapshot.Runtime.StateDir, "backups/clients")
			backupsBefore, _ := os.ReadDir(directory)
			reader := pairRandomReader(func(data []byte) (int, error) {
				switch mode {
				case "expiry":
					*now = session.native.preview.ExpiresAt
				case "cancel":
					cancel()
				case "backward":
					*now = session.native.preview.CreatedAt.Add(-time.Second)
				case "changed-target":
					writeFixture(t, target.Path, changedUnrelatedClientData(t, ClientCodex, before.Data))
				case "collision":
					value, _ := hex.DecodeString(clientEffectFixtureID[len("effect-v1."):])
					return copy(data, value), nil
				case "entropy-failure":
					return 0, io.ErrUnexpectedEOF
				case "changed-journal":
					next := head.Journal
					next.Generation, next.Sequence, next.UpdatedAt = snapshot.Runtime.Generation, next.Sequence+1, *now
					effect := head.Journal.Effects[0]
					effect.ID, effect.Generation = manifestEffectFixtureID, snapshot.Runtime.Generation
					effect.Before, effect.Desired = *effect.After, *effect.After
					effect.Desired.Identity = ""
					effect.Desired.SHA256 = clientDigest([]byte("unapplied fixture journal intent"))
					effect.Backup, effect.Prepared, effect.After, effect.Phase = nil, nil, nil, EffectIntent
					effect.CreatedAt, effect.UpdatedAt = *now, *now
					next.Effects = append(append([]FileEffect(nil), next.Effects...), effect)
					if _, err := store.Publish(&head, next); err != nil {
						t.Fatal(err)
					}
				}
				return distinctAdditionRandom().Read(data)
			})
			result, err := ApplyApprovedUninstallClients(ctx, state, session, choice, func() time.Time { return *now }, reader)
			if err == nil || len(result.Removed) != 0 || result.OwnershipPending {
				t.Fatal("stale entropy authorized removal", mode, result, err)
			}
			actual, _ := files.Read(target)
			if mode != "changed-target" && !sameClientFile(actual, before) {
				t.Fatal("refusal wrote config")
			}
			if mode == "changed-target" && !bytes.Contains(actual.Data, []byte("DO-NOT-DISPLAY")) {
				t.Fatal("external edit lost")
			}
			loaded, _ := state.Load()
			journal, _ := store.Load()
			backupsAfter, _ := os.ReadDir(directory)
			if !reflect.DeepEqual(loaded, snapshot) || !reflect.DeepEqual(backupsAfter, backupsBefore) || mode != "changed-journal" && !reflect.DeepEqual(head, journal) {
				t.Fatal("refusal changed private state")
			}
			if _, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, func() time.Time { return *now }, distinctAdditionRandom()); err == nil {
				t.Fatal("failed session replayed")
			}
		})
	}
}

func TestUninstallClientRemovalPublicationCheckpointsRetainHonestProgress(t *testing.T) {
	for _, stage := range []string{"before-file-publish", "after-file-publish", "before-ownership"} {
		for _, mode := range []string{"expiry", "cancel", "error", "external-edit"} {
			t.Run(stage+"/"+mode, func(t *testing.T) {
				state, snapshot, files, store, target, session, choice, now := removalGuardFixture(t)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				before, _ := files.Read(target)
				session.native.checkpoint = func(point string) error {
					if point != stage {
						return nil
					}
					switch mode {
					case "expiry":
						*now = session.native.preview.ExpiresAt
					case "cancel":
						cancel()
					case "error":
						return errors.New("fixture interruption")
					case "external-edit":
						actual, err := files.Read(target)
						if err != nil {
							t.Fatal(err)
						}
						writeFixture(t, target.Path, changedUnrelatedClientData(t, ClientCodex, actual.Data))
					}
					return nil
				}
				result, err := ApplyApprovedUninstallClients(ctx, state, session, choice, func() time.Time { return *now }, distinctAdditionRandom())
				if err == nil {
					t.Fatal("interruption became success")
				}
				actual, _ := files.Read(target)
				_, present, parseErr := discoveryEntry(ClientCodex, actual.Data)
				if parseErr != nil || present != (stage == "before-file-publish") {
					t.Fatal("wrong target outcome", stage, parseErr)
				}
				if mode == "external-edit" && !bytes.Contains(actual.Data, []byte("DO-NOT-DISPLAY")) {
					t.Fatal("external change overwritten")
				}
				if stage == "before-file-publish" && mode != "external-edit" && !sameClientFile(actual, before) {
					t.Fatal("early interruption wrote target")
				}
				wantRemoved := 1
				if stage == "before-file-publish" {
					wantRemoved = 0
				}
				if len(result.Removed) != wantRemoved || result.OwnershipPending != (wantRemoved == 1) || result.Pending != (stage != "before-ownership") {
					t.Fatal("misreported durable progress", result)
				}
				loaded, _ := state.Load()
				journal, loadErr := store.Load()
				if loadErr != nil || !reflect.DeepEqual(loaded, snapshot) || len(journal.Journal.Effects) != 2 {
					t.Fatal("receipt/ownership lost", loadErr)
				}
				receipt := journal.Journal.Effects[1]
				wantPhase := EffectIntent
				if stage == "before-ownership" {
					wantPhase = EffectCommitted
				}
				if receipt.Phase != wantPhase || receipt.Backup == nil || (stage == "after-file-publish" && receipt.Prepared == nil) {
					t.Fatal("missing private provenance")
				}
				if _, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, func() time.Time { return *now }, distinctAdditionRandom()); err == nil {
					t.Fatal("interrupted removal replayed")
				}
				if stage != "before-ownership" {
					if _, err := ObserveUninstallClients(context.Background(), state); err == nil {
						t.Fatal("pending effect became a fresh write plan")
					}
				}
			})
		}
	}
}

func TestUninstallClientRemovalConcurrentChoicesShareOneNativeConsumption(t *testing.T) {
	state, _, files, store, target, session, choice, now := removalGuardFixture(t)
	copySession := *session
	var wait sync.WaitGroup
	results := make(chan error, 2)
	for _, current := range []*UninstallClientRemovalSession{session, &copySession} {
		wait.Add(1)
		go func(current *UninstallClientRemovalSession) {
			defer wait.Done()
			_, err := ApplyApprovedUninstallClients(context.Background(), state, current, choice, func() time.Time { return *now }, distinctAdditionRandom())
			results <- err
		}(current)
	}
	wait.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	actual, _ := files.Read(target)
	_, present, _ := discoveryEntry(ClientCodex, actual.Data)
	journal, err := store.Load()
	if successes != 1 || present || err != nil || len(journal.Journal.Effects) != 2 {
		t.Fatal("native session did not serialize choices", successes, err)
	}
}

func TestUninstallClientRemovalPreviewEntropyCannotRefreshTTL(t *testing.T) {
	state, snapshot, files, store, target, _ := uninstallReviewFixture(t, ClientCodex)
	now := snapshot.Installation.UpdatedAt.Add(time.Minute)
	before, _ := files.Read(target)
	head, _ := store.Load()
	reader := pairRandomReader(func(data []byte) (int, error) {
		now = now.Add(15 * time.Minute)
		return distinctAdditionRandom().Read(data)
	})
	session, _, _, err := BeginUninstallClientRemoval(context.Background(), state, func() time.Time { return now }, reader)
	if err == nil || session != nil {
		t.Fatal("slow entropy refreshed preview lifetime")
	}
	actual, _ := files.Read(target)
	journal, _ := store.Load()
	loaded, _ := state.Load()
	if !sameClientFile(actual, before) || !reflect.DeepEqual(journal, head) || !reflect.DeepEqual(loaded, snapshot) {
		t.Fatal("failed preview caused effects")
	}
}

func removalManyFixture(t *testing.T) (*PrivateState, Snapshot, *LocalClientFiles, *PrivateFileEffectJournal, func() time.Time) {
	t.Helper()
	environment, request, _, _, sourceClock := additionFixture(t)
	approval := approvalForAddition(t, environment, request, sourceClock)
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	added, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, sourceClock, distinctAdditionRandom())
	if err != nil || len(added.Changed) != 3 || len(added.Snapshot.Installation.Resources) != 6 {
		t.Fatal("fixture addition", err)
	}
	targets := []ClientTarget{}
	for _, resource := range added.Snapshot.Installation.Resources {
		if resource.Kind == ResourceClient {
			targets = append(targets, ClientTarget{Client: resource.Client, Path: resource.Stamp.Path})
		}
	}
	files, err := NewLocalClientFiles(environment.Platform.UserID, targets)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	now := added.Snapshot.Installation.UpdatedAt.Add(time.Minute)
	return state, added.Snapshot, files, store, func() time.Time { return now }
}

func removalDistinctRandom() *bytes.Reader {
	data := make([]byte, 64)
	for index := range data {
		data[index] = byte(index + 100)
	}
	return bytes.NewReader(data)
}

func TestUninstallClientRemovalAllThreeKeepNonClientResourcesAndKeys(t *testing.T) {
	state, snapshot, files, store, clock := removalManyFixture(t)
	for _, resource := range snapshot.Installation.Resources {
		if resource.Kind == ResourceClient {
			target := ClientTarget{Client: resource.Client, Path: resource.Stamp.Path}
			before, _ := files.Read(target)
			writeFixture(t, target.Path, changedUnrelatedClientData(t, target.Client, before.Data))
		}
	}
	session, preview, digest, err := BeginUninstallClientRemoval(context.Background(), state, clock, removalDistinctRandom())
	if err != nil || len(preview.Items) != 3 {
		t.Fatal("multi-client preview", err)
	}
	result, err := ApplyApprovedUninstallClients(context.Background(), state, session, removalChoice(preview, digest, "approve-effects", true), clock, removalDistinctRandom())
	if err != nil || len(result.Removed) != 3 || result.Pending || result.OwnershipPending {
		t.Fatal("multi-client removal", result, err)
	}
	loaded, err := state.Load()
	expectedRuntime := snapshot.Runtime
	expectedRuntime.Generation++
	if err != nil || loaded.Runtime != expectedRuntime || !reflect.DeepEqual(loaded.Installation.Resources, snapshot.Installation.Resources[:3]) {
		t.Fatal("non-client resources changed", err)
	}
	for _, resource := range snapshot.Installation.Resources[3:] {
		actual, err := files.Read(ClientTarget{Client: resource.Client, Path: resource.Stamp.Path})
		_, present, parseErr := discoveryEntry(resource.Client, actual.Data)
		if err != nil || parseErr != nil || present || !bytes.Contains(actual.Data, []byte("DO-NOT-DISPLAY")) {
			t.Fatal("client data lost", err, parseErr)
		}
	}
	for _, folder := range []string{"auth", "recovery", "tls"} {
		data, err := os.ReadFile(filepath.Join(snapshot.Runtime.StateDir, folder, "retained-fixture"))
		if err != nil || string(data) != "unchanged fixture" {
			t.Fatal("keys/TLS changed", err)
		}
	}
	journal, err := store.Load()
	if err != nil || len(journal.Journal.Effects) != 6 {
		t.Fatal("multi-client receipts lost", err)
	}
}

func TestUninstallClientRemovalMixedEditedAndMissingClientsAreRetained(t *testing.T) {
	state, snapshot, files, _, clock := removalManyFixture(t)
	var edited, missing ClientTarget
	for _, resource := range snapshot.Installation.Resources[3:] {
		target := ClientTarget{Client: resource.Client, Path: resource.Stamp.Path}
		switch resource.Client {
		case ClientCodex:
			before, _ := files.Read(target)
			writeFixture(t, target.Path, append(before.Data, []byte("disabled = true\n")...))
			edited = target
		case ClientClaudeCode:
			if err := os.Remove(target.Path); err != nil {
				t.Fatal(err)
			}
			missing = target
		}
	}
	editedBefore, _ := files.Read(edited)
	session, preview, digest, err := BeginUninstallClientRemoval(context.Background(), state, clock, removalDistinctRandom())
	if err != nil {
		t.Fatal(err)
	}
	result, err := ApplyApprovedUninstallClients(context.Background(), state, session, removalChoice(preview, digest, "approve-effects", true), clock, removalDistinctRandom())
	if err != nil || !reflect.DeepEqual(result.Removed, []Client{ClientClaudeDesktop}) || len(result.Retained) != 2 || result.Pending || result.OwnershipPending {
		t.Fatal("mixed removal", result, err)
	}
	actual, _ := files.Read(edited)
	if !sameClientFile(actual, editedBefore) {
		t.Fatal("edited own entry overwritten")
	}
	if _, err := os.Lstat(missing.Path); !os.IsNotExist(err) {
		t.Fatal("missing config recreated")
	}
	loaded, err := state.Load()
	expectedResources := []OwnedResource{}
	for _, resource := range snapshot.Installation.Resources {
		if resource.Kind != ResourceClient || resource.Client != ClientClaudeDesktop {
			expectedResources = append(expectedResources, resource)
		}
	}
	if err != nil || !reflect.DeepEqual(loaded.Installation.Resources, expectedResources) {
		t.Fatal("retained ownership lost", err)
	}
}

func TestUninstallClientRemovalSecondClientInterruptionKeepsFirstOutcome(t *testing.T) {
	state, snapshot, files, store, clock := removalManyFixture(t)
	session, preview, digest, err := BeginUninstallClientRemoval(context.Background(), state, clock, removalDistinctRandom())
	if err != nil {
		t.Fatal(err)
	}
	prepares := 0
	session.native.checkpoint = func(point string) error {
		if point == "before-file-publish" {
			prepares++
			if prepares == 2 {
				return errors.New("second client interrupted")
			}
		}
		return nil
	}
	result, err := ApplyApprovedUninstallClients(context.Background(), state, session, removalChoice(preview, digest, "approve-effects", true), clock, removalDistinctRandom())
	if err == nil || len(result.Removed) != 1 || !result.Pending || !result.OwnershipPending {
		t.Fatal("partial outcome hidden", result, err)
	}
	for index, resource := range snapshot.Installation.Resources[3:] {
		actual, readErr := files.Read(ClientTarget{Client: resource.Client, Path: resource.Stamp.Path})
		_, present, parseErr := discoveryEntry(resource.Client, actual.Data)
		if readErr != nil || parseErr != nil || present != (index != 0) {
			t.Fatal("partial file outcome changed", readErr, parseErr)
		}
	}
	loaded, _ := state.Load()
	journal, err := store.Load()
	if !reflect.DeepEqual(loaded, snapshot) || err != nil || len(journal.Journal.Effects) != 5 || journal.Journal.Effects[3].Phase != EffectCommitted || journal.Journal.Effects[4].Phase != EffectIntent {
		t.Fatal("partial receipts lost", err)
	}
}

func TestUninstallClientRemovalPrivatePairInterruptionNeverReplaysOrClaimsCommit(t *testing.T) {
	for _, point := range []string{"pair:intent", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:prepared", "pair:installation.json:after", "pair:commit:before", "pair:commit:after"} {
		t.Run(point, func(t *testing.T) {
			state, snapshot, files, store, target, session, choice, now := removalGuardFixture(t)
			session.native.checkpoint = func(stage string) error {
				if stage == "ownership:"+point {
					*now = session.native.preview.ExpiresAt
				}
				return nil
			}
			result, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, func() time.Time { return *now }, distinctAdditionRandom())
			if err == nil || len(result.Removed) != 1 || result.Pending || !result.OwnershipPending {
				t.Fatal("private interruption falsely committed", result, err)
			}
			actual, _ := files.Read(target)
			_, present, parseErr := discoveryEntry(ClientCodex, actual.Data)
			if parseErr != nil || present {
				t.Fatal("client removal rolled back", parseErr)
			}
			if _, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, func() time.Time { return *now }, distinctAdditionRandom()); err == nil {
				t.Fatal("private interruption replayed")
			}
			_ = state.Close()
			recovery, err := OpenPrivatePublicationRecovery(state.platform, nil)
			if err != nil {
				t.Fatal("private recovery unavailable", err)
			}
			defer recovery.Close()
			restored, err := recovery.ResumePrivatePublication(*now)
			if err != nil || restored.Runtime.Generation != snapshot.Runtime.Generation+1 || len(restored.Installation.Resources) != 0 {
				t.Fatal("exact ownership recovery failed", err)
			}
			recoveredStore, err := NewPrivateFileEffectJournal(recovery)
			if err != nil {
				t.Fatal(err)
			}
			journal, err := recoveredStore.Load()
			if err != nil || len(journal.Journal.Effects) != 2 || journal.Journal.Effects[1].Phase != EffectCommitted {
				t.Fatal("removal receipt lost", err)
			}
			_ = store // old locked capability is closed, never used for replay.
		})
	}
}
