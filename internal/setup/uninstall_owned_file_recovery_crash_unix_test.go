//go:build darwin || linux

package setup

import (
	"bytes"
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

func TestUninstallOwnedFileRecoveryCrashHelper(t *testing.T) {
	stage := os.Getenv("EXCEL_SETUP_METADATA_RECOVERY_CRASH")
	if stage == "" {
		return
	}
	allowed := map[string]bool{"pair:intent": true, "pair:runtime.json:prepared": true, "pair:runtime.json:after": true,
		"pair:installation.json:prepared": true, "pair:installation.json:after": true, "pair:commit:before": true, "pair:commit:after": true,
		"native-move-returned": true}
	if !allowed[stage] {
		t.Fatal("unknown fixture checkpoint")
	}
	fixtureHome := os.Getenv("EXCEL_SETUP_METADATA_RECOVERY_HOME")
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: fixtureHome, ConfigDir: fixtureHome, UserID: os.Getuid()}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	closed, err := readClosedBootstrapProof(platform, before.Runtime)
	if err != nil {
		t.Fatal(err)
	}
	// Closure occurs after installation in this fixture; do not make the
	// child's approved preview predate the prerequisite it must prove.
	now := closed.ledger.Document.UpdatedAt
	if now.Before(before.Installation.UpdatedAt) {
		now = before.Installation.UpdatedAt
	}
	now = now.Add(time.Minute)
	agent, _ := ManagedLaunchAgent(before.Runtime, platform)
	observer := &uninstallFilesServiceFixture{agent: agent}
	session, preview, digest, err := BeginUninstallOwnedFiles(context.Background(), state, observer, func() time.Time { return now }, distinctAdditionRandom())
	if err != nil {
		t.Fatal(err)
	}
	session.native.checkpoint = func(point string) error {
		if point == string(ResourceManifest)+":"+stage {
			os.Exit(94)
		}
		return nil
	}
	_, err = ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return now }, distinctAdditionRandom())
	t.Fatal("fixture did not exit at requested checkpoint", err)
}

func TestUninstallOwnedFileRecoveryFreshProcessHasOnlyMetadataAuthority(t *testing.T) {
	for _, stage := range []string{"pair:intent", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:prepared", "pair:installation.json:after", "pair:commit:before", "pair:commit:after", "native-move-returned"} {
		t.Run(stage, func(t *testing.T) {
			state, before, source, _, now := uninstallOwnedFilesFixture(t, ResourceManifest)
			platform := state.platform
			if state.Close() != nil {
				t.Fatal("fixture writer lock release")
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, binary, "-test.run=^TestUninstallOwnedFileRecoveryCrashHelper$")
			child.WaitDelay = 250 * time.Millisecond
			child.Env = []string{"EXCEL_SETUP_METADATA_RECOVERY_CRASH=" + stage, "EXCEL_SETUP_METADATA_RECOVERY_HOME=" + platform.HomeDir, "GORACE=atexit_sleep_ms=0"}
			output, err := child.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 94 {
				t.Fatalf("wrong fixture interruption: %v %s", err, output)
			}
			state, err = OpenPrivatePublicationRecovery(platform, nil)
			if err != nil {
				t.Fatal("fresh recovery lock", err)
			}
			defer state.Close()
			agent, _ := ManagedLaunchAgent(before.Runtime, platform)
			observer := &uninstallFilesServiceFixture{agent: agent}
			*now = now.Add(time.Hour)
			session, preview, digest, err := BeginUninstallOwnedFileRecovery(context.Background(), state, observer, func() time.Time { return *now }, distinctAdditionRandom())
			if stage == "native-move-returned" {
				if err == nil || session != nil {
					t.Fatal("fresh process fabricated unknown native commit")
				}
				return
			}
			if err != nil {
				t.Fatal("fresh recorded metadata preview", err)
			}
			review := session.native.review
			result, err := RecoverApprovedUninstallOwnedFile(context.Background(), state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
			if err != nil || !result.Confirmed || result.OwnershipPending || result.PublicationDispatched != (stage != "pair:commit:after") {
				t.Fatal("fresh metadata recovery", result, err)
			}
			after, err := state.Load()
			if err != nil || after.Runtime != review.pair.Runtime || !reflect.DeepEqual(after.Installation, review.pair.Installation) {
				t.Fatal("fresh recovery did not preserve recorded generation", err)
			}
			store, _ := NewPrivateFileEffectJournal(state)
			journal, err := store.Load()
			if err != nil || !reflect.DeepEqual(journal, review.journal) {
				t.Fatal("fresh recovery changed native journal", err)
			}
			retained := path.Join(quarantineDirectory(source.Target.Path, review.effect.ID), quarantineRetainedName)
			if raw, err := os.ReadFile(retained); err != nil || !bytes.Equal(raw, source.Data) {
				t.Fatal("fresh recovery changed retained file")
			}
			if _, err := os.Stat(source.Target.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("fresh recovery restored/replayed source")
			}
			for _, folder := range []string{"auth", "recovery"} {
				if raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, folder, "quarantine-retained-key")); err != nil || string(raw) != "opaque "+folder+" fixture key" {
					t.Fatal("fresh recovery rotated keys")
				}
			}
		})
	}
}
