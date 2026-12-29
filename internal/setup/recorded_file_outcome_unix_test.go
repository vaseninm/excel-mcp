//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

func recordedFileOutcomeFixture(t *testing.T, role string, applied bool) (*PrivateState, Snapshot, string, *time.Time) {
	t.Helper()
	if role == "manifest" {
		state, before, files, secret := manifestEffectFixture(t)
		points, err := NewJournalledManifestCheckpoints(state, files.Target(), manifestEffectFixtureID, testNow)
		if err != nil {
			t.Fatal(err)
		}
		if applied {
			points.Commit = func(ManifestFile) error { return errors.New("fixture commit acknowledgment lost") }
		} else {
			prepared := points.Prepared
			points.Prepared = func(target ManifestTarget, file ClientPreparedFile) error {
				if err := prepared(target, file); err != nil {
					return err
				}
				return errors.New("fixture interrupted before target")
			}
		}
		if _, err := files.Install(context.Background(), before, secret, testNow, points); err == nil {
			t.Fatal("fixture not interrupted")
		}
		now := testNow().Add(time.Minute)
		return state, before, manifestEffectFixtureID, &now
	}
	if role == "service" {
		platform, before, files, journal, clock := serviceEffectFixture(t)
		if files.PrepareDirectory(func() error { return nil }) != nil {
			t.Fatal("fixture LaunchAgents")
		}
		fail := 2
		if applied {
			fail = 3
		}
		if _, err := InstallJournalledLaunchAgent(context.Background(), before, platform, files, &faultServiceJournal{ServiceEffectJournalAccess: journal, fail: fail}, serviceFixtureID, clock); err == nil {
			t.Fatal("service fixture not interrupted")
		}
		state, err := OpenPrivateState(platform, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = state.Close() })
		now := clock().Add(time.Minute)
		return state, before, serviceFixtureID, &now
	}
	client := Client(role)
	_, state, before, files, backups, store, file, edit, clock := resourceClientFixture(t, client)
	interrupted := &interruptedCheckpointFiles{CheckpointClientFiles: files, loseReceipt: applied}
	if !applied {
		interrupted.afterCheckpoint = func(ClientPreparedFile) error { return errors.New("fixture interrupted before target") }
	}
	if _, err := ApplyJournalledClientEdit(interrupted, backups, store, before.Runtime, file, edit, clientEffectFixtureID, clock); err == nil {
		t.Fatal("client fixture not interrupted")
	}
	now := clock().Add(time.Minute)
	return state, before, clientEffectFixtureID, &now
}

func TestRecordedFileOutcomeClassifiesOriginalWritesWithoutReplayOrOwnership(t *testing.T) {
	for _, role := range []string{string(ClientCodex), string(ClientClaudeDesktop), string(ClientClaudeCode), "manifest", "service"} {
		for _, applied := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/applied=%t", role, applied), func(t *testing.T) {
				state, before, id, now := recordedFileOutcomeFixture(t, role, applied)
				prior := maintenanceFixtureTree(t, state.platform.HomeDir)
				clock := func() time.Time { return *now }
				// The narrower missing-resource repair scope does not silently expand
				// to an original installation write without retained old ownership.
				if session, _, _, err := BeginResourceRepairOutcome(context.Background(), state, id, clock, nil); err == nil || session != nil {
					t.Fatal("repair-only scope adopted original write")
				}
				session, preview, digest, err := BeginRecordedFileOutcome(context.Background(), state, id, clock, nil)
				if err != nil || preview.Scope != "recorded-file-outcome-classification-only" {
					t.Fatal("original outcome preview", err)
				}
				wanted := EffectNotApplied
				if applied {
					wanted = EffectCommitted
				}
				if preview.Outcome != wanted {
					t.Fatal("unexpected native proof classification", preview.Outcome, wanted)
				}
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
				preview.Path, preview.Outcome, preview.ExpiresAt = "/foreign/config.toml", EffectConflict, preview.ExpiresAt.Add(time.Hour)
				choice := maintenanceChildChoice(preview.PlanID, digest)
				result, err := ClassifyApprovedResourceRepairOutcome(context.Background(), state, session, choice)
				if err != nil || result.Outcome != wanted || result.JournalPending {
					t.Fatal("fresh outcome consent", err)
				}
				current, err := state.Load()
				if err != nil || !reflect.DeepEqual(current, before) {
					t.Fatal("classification published/adopted resource ownership", err)
				}
				after := maintenanceFixtureTree(t, state.platform.HomeDir)
				if len(after) != len(prior) {
					t.Fatal("classification created/cleaned files or dirs")
				}
				for name, node := range prior {
					if name == path.Join(before.Runtime.StateDir, "setup", journalFile) {
						continue
					}
					actual := after[name]
					if !os.SameFile(node.info, actual.info) || node.info.Mode() != actual.info.Mode() || !bytes.Equal(node.data, actual.data) {
						t.Fatal("classification replayed external effect/changed keys")
					}
				}
				if _, err := ClassifyApprovedResourceRepairOutcome(context.Background(), state, session, choice); err == nil {
					t.Fatal("classification consent replayed")
				}
			})
		}
	}
}

func TestRecordedFileOutcomeFreshConsentRejectsChangedNativeEvidence(t *testing.T) {
	for _, issue := range []string{"cancel", "expiry", "rewind", "digest", "context", "target-replaced", "pair-replaced", "journal-replaced", "generation", "unknown-id"} {
		t.Run(issue, func(t *testing.T) {
			state, before, id, now := recordedFileOutcomeFixture(t, string(ClientCodex), true)
			clock := func() time.Time { return *now }
			if issue == "unknown-id" {
				prior := maintenanceFixtureTree(t, state.platform.HomeDir)
				if _, _, _, err := BeginRecordedFileOutcome(context.Background(), state, serviceFixtureID, clock, nil); err == nil {
					t.Fatal("unknown ID accepted")
				}
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
				return
			}
			session, preview, digest, err := BeginRecordedFileOutcome(context.Background(), state, id, clock, nil)
			if err != nil {
				t.Fatal(err)
			}
			choice, ctx := maintenanceChildChoice(preview.PlanID, digest), context.Background()
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "expiry":
				*now = preview.ExpiresAt
			case "rewind":
				*now = now.Add(-time.Second)
			case "digest":
				choice.PreviewSHA256 = contentDigest([]byte("foreign"))
			case "context":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "target-replaced":
				repairReplaceFixture(t, preview.Path)
			case "pair-replaced":
				name := path.Join(before.Runtime.StateDir, initialPublicationFile)
				raw, err := os.ReadFile(name)
				if err != nil || os.Rename(name, path.Join(state.platform.HomeDir, "retained-pair-fixture")) != nil {
					t.Fatal("retain pair", err)
				}
				writeFixture(t, name, raw)
			case "journal-replaced":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "setup", journalFile))
			case "generation":
				runtime, installation := nextPrivatePair(t, before, *now)
				if _, err := state.PublishJournalled(before, runtime, installation, *now); err != nil {
					t.Fatal(err)
				}
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			result, err := ClassifyApprovedResourceRepairOutcome(ctx, state, session, choice)
			if issue == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("cancel failed", err)
				}
			} else if err == nil || result.JournalPending || result.Outcome != "" {
				t.Fatal("changed evidence accepted", err)
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func TestRecordedFileOutcomeMatchingBytesWithoutPreparedInodeRemainUnknown(t *testing.T) {
	_, state, before, files, backups, store, file, edit, clock := resourceClientFixture(t, ClientClaudeDesktop)
	// Keep only the durable intent: the backup hook fails before preparation.
	if _, err := ApplyJournalledClientEdit(files, &verifiedFailingBackup{VerifiedClientBackups: backups}, store, before.Runtime, file, edit, clientEffectFixtureID, clock); err == nil {
		t.Fatal("fixture not interrupted")
	}
	writeFixture(t, file.Target.Path, edit.After)
	now := clock().Add(time.Minute)
	session, preview, digest, err := BeginRecordedFileOutcome(context.Background(), state, clientEffectFixtureID, func() time.Time { return now }, nil)
	if err != nil || preview.Outcome != EffectUnknown {
		t.Fatal("matching desired bytes became writer proof", err, preview.Outcome)
	}
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	result, err := ClassifyApprovedResourceRepairOutcome(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
	if err != nil || result.Outcome != EffectUnknown {
		t.Fatal("unknown classification", err)
	}
	loaded, err := store.Load()
	if err != nil || loaded.Journal.Effects[0].After != nil || loaded.Journal.Effects[0].Prepared != nil {
		t.Fatal("unknown acquired fabricated native proof", err)
	}
	// Only the journal may change; the manually written target is preserved.
	after := maintenanceFixtureTree(t, state.platform.HomeDir)
	for name, node := range prior {
		if name == path.Join(before.Runtime.StateDir, "setup", journalFile) {
			continue
		}
		actual := after[name]
		if !os.SameFile(node.info, actual.info) || !bytes.Equal(node.data, actual.data) {
			t.Fatal("unknown write replayed/removed")
		}
	}
}
