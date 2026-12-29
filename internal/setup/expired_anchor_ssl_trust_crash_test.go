//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestExpiredAnchorSSLTrustCrashHelper(t *testing.T) {
	point := os.Getenv("EXCEL_SETUP_ANCHOR_SSL_POINT")
	if point == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_ANCHOR_SSL_UID"))
	if err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339Nano, os.Getenv("EXCEL_SETUP_ANCHOR_SSL_TIME"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: os.Getenv("EXCEL_SETUP_ANCHOR_SSL_HOME"),
		ConfigDir: os.Getenv("EXCEL_SETUP_ANCHOR_SSL_CONFIG"), UserID: uid}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	session, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	helper := installAnchorSSLHelperFixture(t, session)
	prepared := 0
	session.native.checkpoint = func(at string) error {
		if at == "receipt-prepared" {
			prepared++
			if point == "commit-prepared" && prepared == 2 {
				os.Exit(118)
			}
		}
		if at == point {
			os.Exit(118)
		}
		return nil
	}
	helper.onCall = func(request macTrustRequest) {
		if point == "inside-native-apply" && request.Action == "apply_ssl" {
			os.Exit(118)
		}
	}
	_, err = ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, session, anchorSSLChoice(preview, sha))
	t.Fatal("fixture did not exit at requested boundary", err)
}

func TestExpiredAnchorSSLTrustProcessExitPreservesHistoryAndNeverReplays(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac trust dispatch gate")
	}
	for _, point := range []string{"trust-intent", "before-native-apply_ssl", "inside-native-apply", "native-trust-verified", "commit-prepared", "trust-committed"} {
		t.Run(point, func(t *testing.T) {
			state, before, now := anchorSSLHistoryFixture(t)
			platform := state.platform
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			if state.Close() != nil {
				t.Fatal("release fixture lock")
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, binary, "-test.run=^TestExpiredAnchorSSLTrustCrashHelper$")
			command.Env = []string{"EXCEL_SETUP_ANCHOR_SSL_POINT=" + point, "EXCEL_SETUP_ANCHOR_SSL_UID=" + strconv.Itoa(platform.UserID),
				"EXCEL_SETUP_ANCHOR_SSL_HOME=" + platform.HomeDir, "EXCEL_SETUP_ANCHOR_SSL_CONFIG=" + platform.ConfigDir,
				"EXCEL_SETUP_ANCHOR_SSL_TIME=" + now.Format(time.RFC3339Nano), "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 118 {
				t.Fatalf("unexpected child termination: %v %s", err, output)
			}
			state, err = OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal("process retained lock", err)
			}
			defer state.Close()
			publication, _, _ := readTLSAnchorPublication(state)
			record, _, err := readAnchorSSLTrustRecord(state, publication)
			if err != nil || record.PreviousLeaf == nil || record.PreviousJournal == nil {
				t.Fatal("lost protected history", err)
			}
			crashed := maintenanceFixtureTree(t, platform.HomeDir)
			for name, node := range prior {
				actual := crashed[name]
				if !os.SameFile(node.info, actual.info) || !bytes.Equal(node.data, actual.data) || node.info.Mode() != actual.info.Mode() {
					t.Fatal("process changed old/auth/recovery resource")
				}
			}
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, before) {
				t.Fatal("native trust crash selected runtime", err)
			}
			freshTime := now.Add(16 * time.Minute)
			if session, _, _, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return freshTime }, nil); err == nil || session != nil {
				t.Fatal("process exit granted fresh native replay")
			}
			session, preview, sha, err := BeginExpiredAnchorSSLTrustReconciliation(context.Background(), state, func() time.Time { return freshTime }, nil)
			if err != nil {
				t.Fatal("fresh process classification", err)
			}
			defer session.Close()
			helper := installAnchorSSLHelperFixture(t, session)
			if point != "trust-intent" && point != "before-native-apply_ssl" {
				helper.current = macTrustedObservation(session.native.observer.target)
			}
			result, err := ReconcileApprovedExpiredAnchorSSLTrust(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, sha))
			if err != nil || helper.writes != 0 || helper.calls != 1 || result.TrustCommitted != (point == "trust-committed") {
				t.Fatal("process proof adopted without receipt or native replayed", result, err)
			}
			if point != "trust-committed" && record.Effect.After != nil {
				t.Fatal("unacknowledged native After adopted")
			}
			retained, _, _ := readAnchorSSLTrustRecord(state, publication)
			if !reflect.DeepEqual(retained.PreviousLeaf, record.PreviousLeaf) || !reflect.DeepEqual(retained.PreviousLeafProof, record.PreviousLeafProof) ||
				!reflect.DeepEqual(retained.PreviousJournal, record.PreviousJournal) || retained.Publication != record.Publication {
				t.Fatal("classification modified immutable history")
			}
		})
	}
}
