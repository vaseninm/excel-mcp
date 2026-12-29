//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func TestOwnedFileQuarantineCrashHelper(t *testing.T) {
	stage := os.Getenv("EXCEL_SETUP_QUARANTINE_CRASH")
	if stage == "" {
		return
	}
	allowed := map[string]bool{"intent-committed": true, "directory-created": true, "directory-prepared": true,
		"native-move-returned": true, "before-quarantine-commit": true, "quarantine-commit-recorded": true}
	if !allowed[stage] {
		t.Fatal("unknown fixture checkpoint")
	}
	fixtureHome := os.Getenv("EXCEL_SETUP_QUARANTINE_HOME")
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: fixtureHome, ConfigDir: fixtureHome, UserID: os.Getuid()}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	now := before.Installation.UpdatedAt.Add(time.Minute)
	clock := func() time.Time { now = now.Add(time.Second); return now }
	_, err = quarantineOwnedFileWithHooks(context.Background(), state, ResourceManifest, quarantineFixtureID, clock, func() error { return nil }, nil, func(point string) error {
		if point == stage {
			os.Exit(97)
		}
		return nil
	})
	t.Fatal("fixture did not stop at recorded checkpoint", err)
}

func TestOwnedFileQuarantineProcessExitRetainsUnknownOutcomeWithoutReplay(t *testing.T) {
	for index, stage := range []string{"intent-committed", "directory-created", "directory-prepared", "native-move-returned", "before-quarantine-commit", "quarantine-commit-recorded"} {
		t.Run(stage, func(t *testing.T) {
			state, before, source, _ := ownedQuarantineFixture(t, ResourceManifest)
			platform := state.platform
			if state.Close() != nil {
				t.Fatal("fixture lock release")
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, binary, "-test.run=^TestOwnedFileQuarantineCrashHelper$")
			child.WaitDelay = 250 * time.Millisecond
			child.Env = []string{"EXCEL_SETUP_QUARANTINE_CRASH=" + stage, "EXCEL_SETUP_QUARANTINE_HOME=" + platform.HomeDir, "GORACE=atexit_sleep_ms=0"}
			output, err := child.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 97 {
				t.Fatalf("wrong process interruption: %v %s", err, output)
			}
			state, err = OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal("writer exit retained installation lock", err)
			}
			defer state.Close()
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(before, current) {
				t.Fatal("interruption rewrote protected ownership/runtime", err)
			}
			store, _ := NewPrivateFileEffectJournal(state)
			loaded, err := store.Load()
			if err != nil || len(loaded.Journal.Quarantines) != 1 {
				t.Fatal("interruption lost intent", err)
			}
			effect := loaded.Journal.Quarantines[0]
			if (effect.Prepared != nil) != (index >= 2) || (effect.Phase == EffectCommitted) != (index == 5) {
				t.Fatal("interruption fabricated later checkpoints")
			}
			if index < 3 {
				if raw, err := os.ReadFile(source.Target.Path); err != nil || !reflect.DeepEqual(raw, source.Data) {
					t.Fatal("source moved before native boundary")
				}
			} else {
				retained := path.Join(quarantineDirectory(source.Target.Path, quarantineFixtureID), quarantineRetainedName)
				if raw, err := os.ReadFile(retained); err != nil || !reflect.DeepEqual(raw, source.Data) {
					t.Fatal("interrupted move was deleted/restored")
				}
				if _, err := os.Lstat(source.Target.Path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("interrupted native move was rolled back")
				}
			}
			access := &LocalClientFiles{userID: platform.UserID, targets: map[ClientTarget]bool{source.Target: true}}
			decision, err := observeOwnedFileQuarantine(access, effect)
			if err != nil || decision.RetrySafe || (decision.Phase == EffectCommitted) != (index == 5) {
				t.Fatal("observation invented commit/replay authority", err)
			}
			now := effect.UpdatedAt.Add(time.Minute)
			if _, err := quarantineOwnedFile(context.Background(), state, ResourceManifest, quarantineFixtureID, func() time.Time { return now }, func() error { return nil }); err == nil {
				t.Fatal("fresh process replayed pending/completed native move")
			}
			after, _ := store.Load()
			if !reflect.DeepEqual(loaded, after) {
				t.Fatal("refused replay pruned receipt")
			}
			for _, folder := range []string{"auth", "recovery"} {
				if raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, folder, "quarantine-retained-key")); err != nil || string(raw) != "opaque "+folder+" fixture key" {
					t.Fatal("process interruption changed protected keys")
				}
			}
		})
	}
}
