//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

func TestHistoricalRemovalActualExitHelper(t *testing.T) {
	mode := os.Getenv("EXCEL_HISTORICAL_REMOVAL_EXIT_MODE")
	if mode == "" {
		return
	}
	var platform Platform
	if json.Unmarshal([]byte(os.Getenv("EXCEL_HISTORICAL_REMOVAL_PLATFORM")), &platform) != nil {
		t.Fatal("fixture platform")
	}
	pid, err := strconv.Atoi(os.Getenv("EXCEL_HISTORICAL_REMOVAL_PARENT_PID"))
	if err != nil {
		t.Fatal(err)
	}
	facts, err := captureHistoricalAnchorTrust(context.Background(), platform, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	helper := &historicalRemovalFixtureHelper{review: historicalAnchorReviewHelperFor(t, facts)}
	marker := os.Getenv("EXCEL_HISTORICAL_REMOVAL_NATIVE_MARKER")
	if mode == "classify" {
		if _, err := os.Stat(marker); err == nil {
			helper.review.old.Proof.RecordPresent = false
			helper.review.old.Proof.RecordIdentity = ""
			helper.review.old.Proof.RecordSHA256 = ""
			helper.review.old.Rules = nil
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
	} else {
		helper.beforeRemove = func() {
			if err := os.WriteFile(marker, []byte("single fixture native removal"), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	launchd := &firstStartLaunchdFixture{status: ServiceObservation{Loaded: true, ProcessID: pid}}
	boundary := historicalAnchorTrustBoundary{service: launchd, run: helper.run}
	session, p, sha, err := beginHistoricalAnchorTrustRemoval(context.Background(), platform, func() time.Time { return time.Now().UTC() }, nil, boundary, mode == "classify")
	if err != nil {
		t.Fatal("child fresh preview", err)
	}
	defer session.Close()
	if mode == "classify" {
		result, err := ReconcileApprovedHistoricalAnchorTrustRemoval(context.Background(), session, maintenanceChildChoice(p.PlanID, sha))
		if err != nil || string(result.Phase) != os.Getenv("EXCEL_HISTORICAL_REMOVAL_WANT_PHASE") || helper.calls != 0 {
			t.Fatal("fresh child replayed or misclassified", result.Phase, err)
		}
		return
	}
	session.native.checkpoint = func(point string) error {
		if point == mode {
			os.Exit(155)
		}
		return nil
	}
	if _, err := RemoveApprovedHistoricalAnchorTrust(context.Background(), session, historicalRemovalChoice(p, sha)); err != nil {
		t.Fatal(err)
	}
	t.Fatal("fixture did not exit at checkpoint")
}

func TestHistoricalRemovalActualExitAndFreshProcessNeverReplay(t *testing.T) {
	for _, point := range []string{"before-native-removal", "native-removal-returned", "removal-acknowledged"} {
		t.Run(point, func(t *testing.T) {
			platform, _, _ := historicalRemovalFixture(t)
			raw, _ := json.Marshal(platform)
			marker := t.TempDir() + "/native-removal-marker"
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			want := EffectUnknown
			if point == "before-native-removal" {
				want = EffectNotApplied
			}
			if point == "removal-acknowledged" {
				want = EffectCommitted
			}
			for _, mode := range []string{point, "classify"} {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHistoricalRemovalActualExitHelper$")
				cmd.Env = append(os.Environ(), "EXCEL_HISTORICAL_REMOVAL_EXIT_MODE="+mode, "EXCEL_HISTORICAL_REMOVAL_PLATFORM="+string(raw), "EXCEL_HISTORICAL_REMOVAL_PARENT_PID="+strconv.Itoa(os.Getpid()), "EXCEL_HISTORICAL_REMOVAL_NATIVE_MARKER="+marker, "EXCEL_HISTORICAL_REMOVAL_WANT_PHASE="+string(want), "GORACE=atexit_sleep_ms=0")
				output, err := cmd.CombinedOutput()
				cancel()
				if mode == point {
					var exit *exec.ExitError
					if !errors.As(err, &exit) || exit.ExitCode() != 155 {
						t.Fatalf("actual fixture exit: %v %s", err, output)
					}
				} else if err != nil {
					t.Fatalf("fresh child classification: %v %s", err, output)
				}
			}
			record, _ := readHistoricalRemovalFixture(t, platform)
			if record.Phase != want || want == EffectUnknown && record.After != nil || want == EffectCommitted && (record.After == nil || record.AcknowledgedAt == nil) {
				t.Fatal("receipt outcome did not survive exit")
			}
			after := maintenanceFixtureTree(t, platform.HomeDir)
			for name, node := range prior {
				got := after[name]
				if got.info == nil || !os.SameFile(node.info, got.info) || string(node.data) != string(got.data) || node.info.Mode() != got.info.Mode() {
					t.Fatal("fresh child changed a non-removal resource", name)
				}
			}
		})
	}
}
