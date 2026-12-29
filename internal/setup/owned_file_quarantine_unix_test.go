//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

const quarantineFixtureID = "effect-v1.876543210fedcba9876543210fedcba9"

func ownedQuarantineFixture(t *testing.T, kind ResourceKind) (*PrivateState, Snapshot, ClientFileSnapshot, func() time.Time) {
	t.Helper()
	var state *PrivateState
	var snapshot Snapshot
	var clock func() time.Time
	if kind == ResourceService {
		platform, owned, _, _, now := installedServiceEffectFixture(t)
		var err error
		state, err = OpenPrivateState(platform, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = state.Close() })
		snapshot, clock = owned, now
	} else {
		var files *LocalManifestFiles
		var invitation EnrollmentSecret
		state, snapshot, files, invitation = manifestEffectFixture(t)
		checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), manifestEffectFixtureID, testNow)
		if err != nil {
			t.Fatal(err)
		}
		file, err := files.Install(context.Background(), snapshot, invitation, testNow, checkpoints)
		if err != nil {
			t.Fatal(err)
		}
		snapshot = ownJournalledManifestFixture(t, state, snapshot, file)
		now := snapshot.Installation.UpdatedAt.Add(time.Minute)
		clock = func() time.Time { now = now.Add(time.Second); return now }
	}
	source, err := managedQuarantineSource(snapshot.Runtime, state.platform, kind)
	if err != nil {
		t.Fatal(err)
	}
	files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{{Path: source}: true}}
	file, err := files.Read(ClientTarget{Path: source})
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"auth", "recovery"} {
		if err := os.MkdirAll(path.Join(snapshot.Runtime.StateDir, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, path.Join(snapshot.Runtime.StateDir, folder, "quarantine-retained-key"), []byte("opaque "+folder+" fixture key"))
	}
	return state, snapshot, file, clock
}

func TestOwnedFileQuarantineKeepsExactInodeMetadataAndUnrelatedResources(t *testing.T) {
	for _, kind := range []ResourceKind{ResourceService, ResourceManifest} {
		t.Run(string(kind), func(t *testing.T) {
			state, before, source, clock := ownedQuarantineFixture(t, kind)
			foreign := path.Join(path.Dir(source.Target.Path), "unrelated.xml")
			writeFixture(t, foreign, []byte("unrelated fixture manifest"))
			store, _ := NewPrivateFileEffectJournal(state)
			prior, _ := store.Load()
			calls := 0
			result, err := quarantineOwnedFile(context.Background(), state, kind, quarantineFixtureID, clock, func() error { calls++; return nil })
			if err != nil || !result.intentRecorded || !result.directoryPrepared || !result.moveDispatched || !result.committed || result.effect.Validate() != nil || result.effect.Phase != EffectCommitted || calls < 3 {
				t.Fatal("exact journalled quarantine incomplete", err)
			}
			effect := result.effect
			access := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{source.Target: true}}
			current, err := access.Read(source.Target)
			if err != nil || current.Exists {
				t.Fatal("quarantined source still exposed", err)
			}
			retainedTarget := ClientTarget{Path: path.Join(quarantineDirectory(effect.Path, effect.ID), quarantineRetainedName)}
			retainedAccess := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{retainedTarget: true}}
			retained, err := retainedAccess.Read(retainedTarget)
			retainedProof, proofErr := nativeFileProof(retained)
			if err != nil || proofErr != nil || retainedProof != effect.Before || !reflect.DeepEqual(retained.Data, source.Data) {
				t.Fatal("quarantine changed native file or dropped metadata", err)
			}
			directory, err := os.Stat(path.Dir(retainedTarget.Path))
			if err != nil || directory.Mode().Perm() != 0o700 || strings.HasSuffix(retainedTarget.Path, ".xml") || strings.HasSuffix(retainedTarget.Path, ".plist") {
				t.Fatal("quarantine is not private/non-loadable", err)
			}
			decision, err := observeOwnedFileQuarantine(access, effect)
			if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe {
				t.Fatal("read-only committed classification failed", err)
			}
			loaded, err := store.Load()
			if err != nil || loaded.Journal.Sequence != prior.Journal.Sequence+3 || len(loaded.Journal.Quarantines) != 1 || !reflect.DeepEqual(loaded.Journal.Quarantines[0], effect) {
				t.Fatal("intent/prepared/commit receipts not retained", err)
			}
			actual, _ := state.Load()
			if !reflect.DeepEqual(actual, before) {
				t.Fatal("file phase prematurely forgot ownership or rewrote runtime")
			}
			for _, folder := range []string{"auth", "recovery"} {
				raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, folder, "quarantine-retained-key"))
				if err != nil || string(raw) != "opaque "+folder+" fixture key" {
					t.Fatal("file phase changed protected keys")
				}
			}
			if raw, err := os.ReadFile(foreign); err != nil || string(raw) != "unrelated fixture manifest" {
				t.Fatal("file phase changed unrelated manifest")
			}
			if _, err := quarantineOwnedFile(context.Background(), state, kind, quarantineFixtureID, clock, func() error { return nil }); err == nil {
				t.Fatal("completed file phase was replayed")
			}
		})
	}
}

type quarantineFaultJournal struct {
	ClientEffectJournalAccess
	fail, calls int
	lost        bool
}

func (store *quarantineFaultJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	store.calls++
	if store.calls == store.fail && !store.lost {
		return FileEffectJournalSnapshot{}, ErrStateDurability
	}
	result, err := store.ClientEffectJournalAccess.Publish(before, next)
	if store.calls == store.fail && store.lost {
		return FileEffectJournalSnapshot{}, ErrStateDurability
	}
	return result, err
}

func TestOwnedFileQuarantinePublicationFailuresRetainFilesAndNeverReplay(t *testing.T) {
	for _, lost := range []bool{false, true} {
		for _, phase := range []int{1, 2, 3} {
			t.Run(string(rune('0'+phase))+map[bool]string{false: "-refused", true: "-lost-reply"}[lost], func(t *testing.T) {
				state, _, source, clock := ownedQuarantineFixture(t, ResourceService)
				store, _ := NewPrivateFileEffectJournal(state)
				fault := &quarantineFaultJournal{ClientEffectJournalAccess: store, fail: phase, lost: lost}
				result, err := quarantineOwnedFileWithHooks(context.Background(), state, ResourceService, quarantineFixtureID, clock, func() error { return nil }, fault, nil)
				if err == nil || result.committed {
					t.Fatal("lost publication claimed completion")
				}
				raw, sourceErr := os.ReadFile(source.Target.Path)
				if phase < 3 && (sourceErr != nil || !reflect.DeepEqual(raw, source.Data)) {
					t.Fatal("file moved without prepared durable directory receipt")
				}
				if phase == 3 {
					retained, err := os.ReadFile(path.Join(quarantineDirectory(source.Target.Path, quarantineFixtureID), quarantineRetainedName))
					if !errors.Is(sourceErr, os.ErrNotExist) || err != nil || !reflect.DeepEqual(retained, source.Data) {
						t.Fatal("unknown native move was deleted or rolled back")
					}
				}
				loaded, err := store.Load()
				if err != nil {
					t.Fatal(err)
				}
				if phase != 1 || lost {
					if len(loaded.Journal.Quarantines) != 1 {
						t.Fatal("unknown receipt was discarded")
					}
					prior := loaded
					if _, err := quarantineOwnedFile(context.Background(), state, ResourceService, quarantineFixtureID, clock, func() error { return nil }); err == nil {
						t.Fatal("uncertain phase replayed")
					}
					after, _ := store.Load()
					if !reflect.DeepEqual(prior, after) {
						t.Fatal("refused retry rewrote receipts")
					}
				}
			})
		}
	}
}

func TestOwnedFileQuarantineRacesKeepUnknownFilesWithoutRollback(t *testing.T) {
	for _, mode := range []string{"replace-source", "occupied-destination", "replace-directory", "foreign-directory-entry", "edit-retained-before-commit", "new-source-before-commit", "cancel-after-prepared", "lost-native-reply"} {
		t.Run(mode, func(t *testing.T) {
			state, _, source, clock := ownedQuarantineFixture(t, ResourceManifest)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			directory := quarantineDirectory(source.Target.Path, quarantineFixtureID)
			retained := path.Join(directory, quarantineRetainedName)
			injected := false
			result, err := quarantineOwnedFileWithHooks(ctx, state, ResourceManifest, quarantineFixtureID, clock, func() error { return nil }, nil, func(stage string) error {
				if injected {
					return nil
				}
				if mode == "replace-directory" && stage == "directory-created" {
					injected = true
					if os.Rename(directory, directory+".kept") != nil || os.Mkdir(directory, 0o700) != nil {
						t.Fatal("fixture directory replacement")
					}
				} else if mode == "cancel-after-prepared" && stage == "directory-prepared" {
					injected = true
					cancel()
				} else if mode == "lost-native-reply" && stage == "native-move-returned" {
					injected = true
					return errors.New("DO-NOT-ECHO-fixture")
				} else if stage == "before-native-move" {
					switch mode {
					case "replace-source":
						injected = true
						if os.Rename(source.Target.Path, source.Target.Path+".kept") != nil {
							t.Fatal("fixture source replacement")
						}
						writeFixture(t, source.Target.Path, []byte("foreign source fixture"))
					case "occupied-destination":
						injected = true
						writeFixture(t, retained, []byte("foreign destination fixture"))
					case "foreign-directory-entry":
						injected = true
						writeFixture(t, path.Join(directory, "foreign"), []byte("foreign retained fixture"))
					}
				} else if stage == "before-quarantine-commit" {
					switch mode {
					case "edit-retained-before-commit":
						injected = true
						writeFixture(t, retained, []byte("edited retained fixture"))
					case "new-source-before-commit":
						injected = true
						writeFixture(t, source.Target.Path, []byte("new source fixture"))
					}
				}
				return nil
			})
			if !injected || err == nil || result.committed || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("raced native move claimed completion or leaked details", err)
			}
			store, _ := NewPrivateFileEffectJournal(state)
			loaded, err := store.Load()
			if err != nil || len(loaded.Journal.Quarantines) != 1 || loaded.Journal.Quarantines[0].Phase != EffectIntent {
				t.Fatal("uncertain receipt was adopted or discarded", err)
			}
			if mode == "replace-source" {
				for _, item := range []struct{ name, contents string }{{source.Target.Path + ".kept", string(source.Data)}, {retained, "foreign source fixture"}} {
					raw, err := os.ReadFile(item.name)
					if err != nil || string(raw) != item.contents {
						t.Fatal("raced foreign/original file was removed or restored")
					}
				}
			}
			if mode == "occupied-destination" {
				for _, item := range []struct{ name, contents string }{{source.Target.Path, string(source.Data)}, {retained, "foreign destination fixture"}} {
					raw, err := os.ReadFile(item.name)
					if err != nil || string(raw) != item.contents {
						t.Fatal("exclusive rename replaced destination or deleted source")
					}
				}
			}
			access := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{source.Target: true}}
			decision, err := observeOwnedFileQuarantine(access, loaded.Journal.Quarantines[0])
			if decision.Phase == EffectCommitted || decision.RetrySafe {
				t.Fatal("read-only observation fabricated commit/retry authority", err)
			}
		})
	}
}

func TestOwnedFileQuarantinePreflightRefusesChangedMissingAndUnsafeSourcesWithoutWriting(t *testing.T) {
	for _, mode := range []string{"changed-bytes", "same-bytes-new-inode", "missing", "symlink", "hardlink", "changed-mode", "occupied-directory", "directory-symlink", "invalid-kind", "invalid-id", "declined", "cancelled", "rewound-clock"} {
		t.Run(mode, func(t *testing.T) {
			state, snapshot, source, clock := ownedQuarantineFixture(t, ResourceManifest)
			store, _ := NewPrivateFileEffectJournal(state)
			before, _ := store.Load()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			kind, id := ResourceManifest, quarantineFixtureID
			guard := func() error { return nil }
			directory := quarantineDirectory(source.Target.Path, id)
			switch mode {
			case "changed-bytes":
				writeFixture(t, source.Target.Path, []byte("edited source"))
			case "same-bytes-new-inode", "missing", "symlink":
				if err := os.Rename(source.Target.Path, source.Target.Path+".kept"); err != nil {
					t.Fatal(err)
				}
				if mode == "same-bytes-new-inode" {
					writeFixture(t, source.Target.Path, source.Data)
				} else if mode == "symlink" && os.Symlink(source.Target.Path+".kept", source.Target.Path) != nil {
					t.Fatal("fixture symlink")
				}
			case "hardlink":
				if os.Link(source.Target.Path, source.Target.Path+".kept") != nil {
					t.Fatal("fixture hardlink")
				}
			case "changed-mode":
				if os.Chmod(source.Target.Path, 0o640) != nil {
					t.Fatal("fixture mode")
				}
			case "occupied-directory":
				if os.Mkdir(directory, 0o700) != nil {
					t.Fatal("fixture occupied directory")
				}
				writeFixture(t, path.Join(directory, "foreign"), []byte("foreign quarantine"))
			case "directory-symlink":
				if os.Symlink(path.Dir(source.Target.Path), directory) != nil {
					t.Fatal("fixture directory symlink")
				}
			case "invalid-kind":
				kind = ResourceClient
			case "invalid-id":
				id = "../../foreign"
			case "declined":
				guard = func() error { return errors.New("DO-NOT-ECHO") }
			case "cancelled":
				cancel()
			case "rewound-clock":
				clock = func() time.Time { return snapshot.Installation.UpdatedAt.Add(-time.Second) }
			}
			priorData, priorReadErr := os.ReadFile(source.Target.Path)
			priorInfo, priorStatErr := os.Lstat(source.Target.Path)
			result, err := quarantineOwnedFile(ctx, state, kind, id, clock, guard)
			if err == nil || result.intentRecorded || result.directoryPrepared || result.moveDispatched || result.committed || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("preflight permitted a native effect", err)
			}
			after, err := store.Load()
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("preflight rewrote durable history", err)
			}
			afterData, afterReadErr := os.ReadFile(source.Target.Path)
			afterInfo, afterStatErr := os.Lstat(source.Target.Path)
			if !reflect.DeepEqual(priorData, afterData) || (priorReadErr == nil) != (afterReadErr == nil) || (priorStatErr == nil) != (afterStatErr == nil) ||
				priorStatErr == nil && (!os.SameFile(priorInfo, afterInfo) || priorInfo.Mode() != afterInfo.Mode()) {
				t.Fatal("preflight touched a changed/foreign file")
			}
			if mode != "occupied-directory" && mode != "directory-symlink" {
				if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("preflight created quarantine")
				}
			} else if mode == "occupied-directory" {
				if raw, err := os.ReadFile(path.Join(directory, "foreign")); err != nil || string(raw) != "foreign quarantine" {
					t.Fatal("occupied quarantine was adopted or cleared")
				}
			}
		})
	}
}

func TestOwnedFileQuarantineKeepsOriginalConsentDeadlineAndPostCommitUncertainty(t *testing.T) {
	for _, mode := range []string{"expiry-after-prepared", "rewind-after-prepared", "edit-after-commit", "cancel-after-commit"} {
		t.Run(mode, func(t *testing.T) {
			state, snapshot, source, _ := ownedQuarantineFixture(t, ResourceManifest)
			now := snapshot.Installation.UpdatedAt.Add(time.Minute)
			deadline := now.Add(15 * time.Minute)
			clock := func() time.Time { return now }
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			guard := func() error {
				if !now.Before(deadline) {
					return ErrSetupApproval
				}
				return nil
			}
			injected := false
			result, err := quarantineOwnedFileWithHooks(ctx, state, ResourceManifest, quarantineFixtureID, clock, guard, nil, func(stage string) error {
				if stage == "directory-prepared" {
					if mode == "expiry-after-prepared" {
						injected, now = true, deadline
					} else if mode == "rewind-after-prepared" {
						injected, now = true, now.Add(-time.Second)
					}
				} else if stage == "quarantine-commit-recorded" {
					if mode == "edit-after-commit" {
						injected = true
						writeFixture(t, path.Join(quarantineDirectory(source.Target.Path, quarantineFixtureID), quarantineRetainedName), []byte("later retained edit"))
					} else if mode == "cancel-after-commit" {
						injected = true
						cancel()
					}
				}
				return nil
			})
			if !injected || err == nil || result.committed || !result.intentRecorded || !result.directoryPrepared {
				t.Fatal("late refusal/uncertainty claimed success", err)
			}
			store, _ := NewPrivateFileEffectJournal(state)
			loaded, loadErr := store.Load()
			if loadErr != nil || len(loaded.Journal.Quarantines) != 1 {
				t.Fatal("late failure dropped original receipt", loadErr)
			}
			if strings.HasSuffix(mode, "after-prepared") {
				if result.moveDispatched || loaded.Journal.Quarantines[0].Phase != EffectIntent {
					t.Fatal("expiry/clock rewind dispatched a move")
				}
				if raw, err := os.ReadFile(source.Target.Path); err != nil || !reflect.DeepEqual(raw, source.Data) {
					t.Fatal("original consent deadline was reset")
				}
			} else if !result.moveDispatched || loaded.Journal.Quarantines[0].Phase != EffectCommitted || result.effect.Phase != EffectCommitted {
				t.Fatal("post-commit uncertainty discarded historical completion")
			}
		})
	}
}

func TestOwnedFileQuarantineObservationCannotTreatRestoredCommittedFileAsUnapplied(t *testing.T) {
	state, _, source, effect, _ := completedQuarantineFixture(t, ResourceManifest)
	retained := path.Join(quarantineDirectory(source.Target.Path, effect.ID), quarantineRetainedName)
	// Simulate an external owner's later restoration, never an automatic repair.
	if os.Rename(retained, source.Target.Path) != nil {
		t.Fatal("fixture external restoration")
	}
	access := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{source.Target: true}}
	decision, err := observeOwnedFileQuarantine(access, effect)
	if err != nil || decision.Phase != EffectConflict || decision.RetrySafe {
		t.Fatal("historical native commit became a retryable/not-applied effect", err)
	}
}
