//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestExpiredAnchorSelectionCrashHelper(t *testing.T) {
	point := os.Getenv("EXCEL_SETUP_SELECTION_FIXTURE_POINT")
	if point == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_SELECTION_FIXTURE_UID"))
	if err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339Nano, os.Getenv("EXCEL_SETUP_SELECTION_FIXTURE_TIME"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, UserID: uid, HomeDir: os.Getenv("EXCEL_SETUP_SELECTION_FIXTURE_HOME"), ConfigDir: os.Getenv("EXCEL_SETUP_SELECTION_FIXTURE_CONFIG")}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	before, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	agent, _ := ManagedLaunchAgent(before.Runtime, platform)
	service := &uninstallFilesServiceFixture{agent: agent}
	session, preview, digest, err := BeginExpiredAnchorSelection(context.Background(), state, service, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	helper := installSelectionHelperFixture(t, session)
	helper.current = macTrustedObservation(session.native.observer.target)
	session.native.checkpoint = func(actual string) error {
		if actual == point {
			os.Exit(118)
		}
		return nil
	}
	_, err = ApplyApprovedExpiredAnchorSelection(context.Background(), state, session, anchorSelectionChoice(preview, digest))
	t.Fatal("fixture failed to exit at recorded boundary", point, err)
}

func TestExpiredAnchorSelectionProcessExitRetainsOnlyRecordedNativeAuthority(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac observation gate")
	}
	for _, point := range []string{"selection:receipt-prepared", "selection:receipt-published", "selection:pair-intent-prepared", "selection:pair-intent", "pair:publication:prepared", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:prepared", "pair:installation.json:after", "pair:commit:before", "pair:commit:after"} {
		t.Run(point, func(t *testing.T) {
			state, before, session, _, _, _, service, now := anchorSelectionFixture(t)
			_ = session.Close()
			platform := state.platform
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			if state.Close() != nil {
				t.Fatal("release parent lock")
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command(binary, "-test.run=^TestExpiredAnchorSelectionCrashHelper$")
			command.Env = []string{"EXCEL_SETUP_SELECTION_FIXTURE_POINT=" + point, "EXCEL_SETUP_SELECTION_FIXTURE_UID=" + strconv.Itoa(platform.UserID),
				"EXCEL_SETUP_SELECTION_FIXTURE_HOME=" + platform.HomeDir, "EXCEL_SETUP_SELECTION_FIXTURE_CONFIG=" + platform.ConfigDir,
				"EXCEL_SETUP_SELECTION_FIXTURE_TIME=" + now.Format(time.RFC3339Nano), "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 118 {
				t.Fatalf("unexpected child termination: %v %s", err, output)
			}
			crashed := maintenanceFixtureTree(t, platform.HomeDir)
			for name, old := range prior {
				if name == path.Join(before.Runtime.StateDir, runtimeFile) || name == path.Join(before.Runtime.StateDir, installationFile) || name == path.Join(before.Runtime.StateDir, initialPublicationFile) {
					continue
				}
				actual := crashed[name]
				if actual.info == nil || !os.SameFile(old.info, actual.info) || !bytes.Equal(old.data, actual.data) || old.info.Mode() != actual.info.Mode() {
					t.Fatal("crash changed retained authority", name)
				}
			}
			state, err = OpenPrivateState(platform, nil, false)
			if err != nil {
				state, err = OpenPrivatePublicationRecovery(platform, nil)
			}
			if err != nil {
				t.Fatal("child retained lock / recovery could not open", err)
			}
			defer state.Close()
			fresh := now.Add(16 * time.Minute)
			continuation, preview, digest, err := BeginExpiredAnchorSelectionContinuation(context.Background(), state, service, func() time.Time { return fresh }, nil)
			if point == "selection:receipt-prepared" || point == "selection:pair-intent-prepared" || point == "pair:publication:prepared" {
				if err == nil || continuation != nil {
					t.Fatal("unknown native prepared file adopted")
				}
				assertMaintenanceFixtureTree(t, platform.HomeDir, crashed)
				return
			}
			if err != nil {
				t.Fatal("fresh process continuation", point, err)
			}
			defer continuation.Close()
			helper := installSelectionHelperFixture(t, continuation)
			helper.current = macTrustedObservation(continuation.native.observer.target)
			result, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, continuation, anchorSelectionChoice(preview, digest))
			if err != nil || !result.SelectionCommitted || !result.WaitingRestart || result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 || helper.writes != 0 {
				t.Fatal("exact process continuation", point, err)
			}
			pair, _, err := readInitialPublication(state.directory, state.platform)
			if err != nil {
				t.Fatal(err)
			}
			for name, prepared := range map[string]*StatePreparedFile{runtimeFile: pair.PreparedRuntime, installationFile: pair.PreparedInstallation} {
				old, err := os.Stat(path.Join(before.Runtime.StateDir, name))
				if err != nil {
					t.Fatal(err)
				}
				// Already published/checkpointed native files keep their inodes;
				// root continuation must not replace them with equal JSON bytes.
				if node, ok := crashed[path.Join(before.Runtime.StateDir, prepared.Name)]; ok {
					if !os.SameFile(node.info, old) {
						t.Fatal("recorded prepared inode recreated", name)
					}
				} else if point == "pair:commit:before" || point == "pair:commit:after" || point == "pair:installation.json:after" || point == "pair:runtime.json:after" && name == runtimeFile {
					if !os.SameFile(crashed[path.Join(before.Runtime.StateDir, name)].info, old) {
						t.Fatal("already selected inode rewritten", name)
					}
				}
			}
		})
	}
}
