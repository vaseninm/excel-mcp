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
	"strconv"
	"testing"
	"time"
)

func TestExpiredAnchorPublicationCrashHelper(t *testing.T) {
	point := os.Getenv("EXCEL_SETUP_ANCHOR_FIXTURE_POINT")
	if point == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_ANCHOR_FIXTURE_UID"))
	if err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339Nano, os.Getenv("EXCEL_SETUP_ANCHOR_FIXTURE_TIME"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: os.Getenv("EXCEL_SETUP_ANCHOR_FIXTURE_HOME"),
		ConfigDir: os.Getenv("EXCEL_SETUP_ANCHOR_FIXTURE_CONFIG"), UserID: uid}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	candidate, _, _, err := BeginExpiredAnchorCandidate(context.Background(), state, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer candidate.Close()
	session, preview, digest, err := BeginExpiredAnchorPublication(context.Background(), state, candidate)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	session.native.checkpoint = func(at string) error {
		if at == point {
			os.Exit(117)
		}
		return nil
	}
	_, err = StageApprovedExpiredAnchor(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
	t.Fatal("fixture did not exit at exact boundary", err)
}

func TestExpiredAnchorPublicationProcessExitRetainsExactProofsAndNeverRegeneratesKeys(t *testing.T) {
	for _, point := range []string{"intent", "native-mkdir", "file:ca.pem", "native-file:server-key.pem", "file:server-key.pem", "prepared", "published", "committed"} {
		t.Run(point, func(t *testing.T) {
			state, before, now := expiredAnchorPublicationFixture(t)
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			platform := state.platform
			if state.Close() != nil {
				t.Fatal("release fixture")
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command(binary, "-test.run=^TestExpiredAnchorPublicationCrashHelper$")
			command.Env = []string{"EXCEL_SETUP_ANCHOR_FIXTURE_POINT=" + point, "EXCEL_SETUP_ANCHOR_FIXTURE_UID=" + strconv.Itoa(platform.UserID),
				"EXCEL_SETUP_ANCHOR_FIXTURE_HOME=" + platform.HomeDir, "EXCEL_SETUP_ANCHOR_FIXTURE_CONFIG=" + platform.ConfigDir,
				"EXCEL_SETUP_ANCHOR_FIXTURE_TIME=" + now.Format(time.RFC3339Nano), "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 117 {
				t.Fatalf("unexpected child termination: %v %s", err, output)
			}
			state, err = OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal("process retained lock", err)
			}
			defer state.Close()
			recordBefore, _, err := readTLSAnchorPublication(state)
			if err != nil {
				t.Fatal("retained receipt", err)
			}
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, before) {
				t.Fatal("crash selected runtime", err)
			}
			crashed := maintenanceFixtureTree(t, state.platform.HomeDir)
			for name, node := range prior {
				actual := crashed[name]
				if !os.SameFile(node.info, actual.info) || node.info.Mode() != actual.info.Mode() || !bytes.Equal(node.data, actual.data) {
					t.Fatal("child changed old resources")
				}
			}
			fresh := now.Add(16 * time.Minute)
			session, preview, digest, err := BeginExpiredAnchorBundleRecovery(context.Background(), state, func() time.Time { return fresh }, nil)
			if len(recordBefore.Files) != len(tlsMaterialNames) {
				if err == nil || session != nil {
					t.Fatal("unknown process effect adopted")
				}
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, crashed)
				return
			}
			if err != nil || session == nil {
				t.Fatal("exact process recovery", err)
			}
			defer session.Close()
			result, err := ResumeApprovedExpiredAnchorBundle(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
			if err != nil || result.BundlePending || !result.BundleCommitted {
				t.Fatal("process recovery result", result, err)
			}
			recordAfter, _, err := readTLSAnchorPublication(state)
			if err != nil || recordAfter.Info != recordBefore.Info || !reflect.DeepEqual(recordBefore.Files, recordAfter.Files) || *recordBefore.Directory != *recordAfter.Directory {
				t.Fatal("process recovery regenerated/replaced TLS", err)
			}
			for _, name := range tlsMaterialNames {
				oldName := path.Join(before.Runtime.StateDir, tlsAnchorStageDirectory, name)
				if point == "published" || point == "committed" {
					oldName = path.Join(before.Runtime.StateDir, tlsAnchorDirectoryName(recordBefore.Generation), name)
				}
				native, err := os.Stat(path.Join(before.Runtime.StateDir, tlsAnchorDirectoryName(recordAfter.Generation), name))
				if err != nil || !os.SameFile(crashed[oldName].info, native) {
					t.Fatal("known process TLS inode replaced")
				}
			}
		})
	}
}
