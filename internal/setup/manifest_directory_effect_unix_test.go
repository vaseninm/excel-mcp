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

func manifestDirectoryNativeFixture(t *testing.T, existing bool) (*PrivateState, *LocalManifestFiles) {
	t.Helper()
	platform, state, snapshot := newState(t)
	files, err := NewLocalManifestFiles(snapshot.Runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	// Fixture-only Office parents; implementation cannot create these.
	if err := os.MkdirAll(path.Dir(path.Dir(files.Target().Path)), 0o700); err != nil {
		t.Fatal(err)
	}
	if existing {
		if err := os.Mkdir(path.Dir(files.Target().Path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return state, files
}

func TestManifestDirectoryNativeTypedCommitAndSharedNoOp(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "new-directory", true: "shared-directory"}[existing], func(t *testing.T) {
			state, files := manifestDirectoryNativeFixture(t, existing)
			before, _ := state.Load()
			parent, directory, err := files.readDirectoryEvidence()
			if err != nil || !parent.Exists || directory.Exists != existing {
				t.Fatal("bad native preflight", err)
			}
			effect, err := prepareJournalledManifestDirectory(context.Background(), state, files, manifestDirectoryModelFixture().ID, testNow, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			after, _ := state.Load()
			if !reflect.DeepEqual(after, before) {
				t.Fatal("directory created resource ownership/runtime")
			}
			store, _ := NewPrivateFileEffectJournal(state)
			loaded, err := store.Load()
			if existing {
				if !errors.Is(err, ErrStateMissing) || effect != (ManifestDirectoryEffect{}) {
					t.Fatal("shared directory was journalled/adopted", err)
				}
				return
			}
			if err != nil || len(loaded.Journal.ManifestDirectories) != 1 || effect.Phase != EffectCommitted || effect.After == nil || effect.After.Mode != 0o700 || effect.Parent != parent {
				t.Fatal("typed native receipt missing", err)
			}
			classified, decision, err := ReconcileJournalledManifestDirectory(state, files, effect.ID, testNow())
			if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe || !reflect.DeepEqual(classified, loaded) {
				t.Fatal("healthy classification wrote/replayed", err)
			}
			// A later unrelated file writer retains the typed directory history.
			file := testFileEffect()
			file.Path, file.CreatedAt, file.UpdatedAt = path.Join(state.platform.HomeDir, ".codex/config.toml"), testNow(), testNow()
			next := loaded.Journal
			next.Sequence++
			next.Effects = []FileEffect{file}
			if _, err := store.Publish(&loaded, next); err != nil {
				t.Fatal("mixed journal dropped/invalidated directory history", err)
			}
		})
	}
}

func TestManifestDirectoryNativeInterruptedMkdirIsNeverAdoptedOrReplayed(t *testing.T) {
	for _, failAt := range []int{1, 2, 3} {
		t.Run(string(rune('0'+failAt)), func(t *testing.T) {
			state, files := manifestDirectoryNativeFixture(t, false)
			calls := 0
			effect, err := prepareJournalledManifestDirectory(context.Background(), state, files, manifestDirectoryModelFixture().ID, testNow, func() error {
				calls++
				if calls == failAt {
					return errors.New("DO-NOT-ECHO")
				}
				return nil
			})
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("injected effect reported success/raw error", err)
			}
			store, _ := NewPrivateFileEffectJournal(state)
			loaded, err := store.Load()
			if failAt == 1 {
				if !errors.Is(err, ErrStateMissing) {
					t.Fatal("unapproved directory created intent", err)
				}
				return
			}
			if err != nil || len(loaded.Journal.ManifestDirectories) != 1 || effect.Phase != EffectIntent {
				t.Fatal("partial directory intent lost", err)
			}
			classified, decision, err := ReconcileJournalledManifestDirectory(state, files, effect.ID, testNow())
			want := EffectNotApplied
			if failAt == 3 {
				want = EffectUnknown
			}
			if err != nil || decision.Phase != want || decision.RetrySafe != (failAt == 2) || classified.Journal.ManifestDirectories[0].After != nil {
				t.Fatal("unsafe directory crash classification", decision, err)
			}
			if failAt == 3 {
				proof, err := files.ReadDirectory()
				if err != nil || !proof.Exists || proof.Mode != 0o700 {
					t.Fatal("unknown directory was removed/recreated", err)
				}
			}
		})
	}
}

func TestManifestDirectoryNativeRejectsUnsafeParentsAndSameModeReplacement(t *testing.T) {
	for _, mode := range []string{"missing-parent", "symlink-parent", "symlink-directory", "same-mode-replacement", "changed-parent", "stale-classification"} {
		t.Run(mode, func(t *testing.T) {
			state, files := manifestDirectoryNativeFixture(t, false)
			directory := path.Dir(files.Target().Path)
			parent := path.Dir(directory)
			if mode == "missing-parent" {
				if err := os.Remove(parent); err != nil {
					t.Fatal(err)
				}
			} else if mode == "symlink-parent" {
				if err := os.Rename(parent, parent+"-retained"); err != nil || os.Symlink(parent+"-retained", parent) != nil {
					t.Fatal("fixture parent substitution", err)
				}
			} else if mode == "symlink-directory" {
				if err := os.Symlink(state.platform.HomeDir, directory); err != nil {
					t.Fatal(err)
				}
			}
			effect, err := prepareJournalledManifestDirectory(context.Background(), state, files, manifestDirectoryModelFixture().ID, testNow, func() error { return nil })
			if mode == "missing-parent" || mode == "symlink-parent" || mode == "symlink-directory" {
				if err == nil {
					t.Fatal("unsafe Office parent/directory modified")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "same-mode-replacement" {
				if err := os.Rename(directory, directory+"-retained"); err != nil || os.Mkdir(directory, 0o700) != nil {
					t.Fatal("fixture same-mode replacement", err)
				}
			} else if mode == "changed-parent" {
				if err := os.Chmod(parent, 0o750); err != nil {
					t.Fatal(err)
				}
			}
			now := testNow()
			if mode == "stale-classification" {
				now = now.Add(-time.Second)
			}
			_, decision, err := ReconcileJournalledManifestDirectory(state, files, effect.ID, now)
			if mode == "stale-classification" {
				if err == nil {
					t.Fatal("stale classifier advanced journal")
				}
			} else if err != nil || decision.Phase != EffectConflict || decision.RetrySafe {
				t.Fatal("substituted/edited directory was adopted", decision, err)
			}
		})
	}
}
