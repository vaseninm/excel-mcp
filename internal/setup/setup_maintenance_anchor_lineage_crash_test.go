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

// Only the test binary reads these fixture coordinates. They are not a setup
// CLI option, and every native adapter below is private to this isolated test.
func TestMaintenanceBUG2FreshProcessHelper(t *testing.T) {
	mode := os.Getenv("EXCEL_MAINTENANCE_LINEAGE_FIXTURE_MODE")
	if mode == "" {
		return
	}
	if mode != "exit-before-ssl" && mode != "continue" {
		t.Fatal("unknown fixture mode")
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_MAINTENANCE_LINEAGE_FIXTURE_UID"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, UserID: uid,
		HomeDir: os.Getenv("EXCEL_MAINTENANCE_LINEAGE_FIXTURE_HOME"), ConfigDir: os.Getenv("EXCEL_MAINTENANCE_LINEAGE_FIXTURE_CONFIG")}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := state.Load()
	pair, _, pairErr := readInitialPublication(state.directory, platform)
	installed, trustErr := selectedAnchorTrustInstallLocked(state, pair)
	if err != nil || pairErr != nil || trustErr != nil || before.Runtime.TLS.AnchorGeneration == 0 || before.Runtime.TLS.LeafGeneration == 0 {
		t.Fatal("fixture selected/renewed root", err, pairErr, trustErr)
	}
	if state.Close() != nil {
		t.Fatal("fixture unlock")
	}
	observation := macTrustedObservation(installed.Target)
	observation.Proof = *installed.After
	observation.Proof.NarrowSSL = false
	writer := &sslRemovalWriterFixture{macTrustFixture: &macTrustFixture{current: observation}, t: t}
	agent, _ := ManagedLaunchAgent(before.Runtime, platform)
	service := &uninstallFilesServiceFixture{agent: agent}
	boundary := maintenanceBoundary{
		service: func(Platform, Snapshot) (LaunchdStopAdapter, error) { return maintenanceStoppedService{service}, nil },
		ssl: func(_ *PrivateState, _ Snapshot, target TrustTarget) (UninstallSSLTrustObserver, error) {
			if target != installed.Target {
				t.Fatal("fresh process selected an archived CA")
			}
			return writer, nil
		},
		checkpoint: func(point string) error {
			if mode == "exit-before-ssl" && point == "ssl-removal" {
				if writer.writes != 0 {
					t.Fatal("SSL write preceded checkpoint")
				}
				os.Exit(151)
			}
			return nil
		},
	}
	env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return time.Now().UTC() }}}
	session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "uninstall", boundary)
	if err != nil {
		t.Fatal("fresh maintenance preview", err)
	}
	defer session.Close()
	sslCalls := 0
	result, err := session.ApplyWithRecovery(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256),
		func(_ context.Context, p SSLTrustRemovalPreview, sha string) (SSLTrustRemovalChoice, error) {
			sslCalls++
			if p.Fingerprint != installed.Target.Fingerprint {
				t.Fatal("incorrect fresh exact consent")
			}
			return trustRemovalChoice(p, sha), nil
		}, nil)
	if mode != "continue" || !errors.Is(err, ErrResourceReceipt) || result.Complete || result.ErrorCode != "HISTORICAL_TRUST_REMOVAL_UNCONFIRMED" || len(result.Retained) != 2 || !result.RecoveryRetained || sslCalls != 1 || writer.writes != 1 {
		t.Fatal("fresh process did not finish exact retained uninstall", result.Stage, result.ErrorCode, err)
	}
}

func TestMaintenanceBUG2FreshProcessContinuesAfterExitBeforeSelectedSSLRemoval(t *testing.T) {
	platform, before, _ := ownedLaterServiceFixture(t, true, true)
	keyringPath := path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json")
	original, err := os.ReadFile(keyringPath)
	if err != nil {
		t.Fatal(err)
	}
	foreign := path.Join(platform.HomeDir, "Library/Containers/com.microsoft.Excel/Data/Library/Caches/foreign-lineage-test-cache")
	if os.MkdirAll(path.Dir(foreign), 0700) != nil {
		t.Fatal("fixture cache parents")
	}
	writeFixture(t, foreign, []byte("unrelated cache retained across both children"))
	foreignProof, err := os.Stat(foreign)
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"exit-before-ssl", "continue"} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		command := exec.CommandContext(ctx, binary, "-test.run=^TestMaintenanceBUG2FreshProcessHelper$")
		command.Env = []string{"EXCEL_MAINTENANCE_LINEAGE_FIXTURE_MODE=" + mode,
			"EXCEL_MAINTENANCE_LINEAGE_FIXTURE_UID=" + strconv.Itoa(platform.UserID),
			"EXCEL_MAINTENANCE_LINEAGE_FIXTURE_HOME=" + platform.HomeDir,
			"EXCEL_MAINTENANCE_LINEAGE_FIXTURE_CONFIG=" + platform.ConfigDir, "GORACE=atexit_sleep_ms=0"}
		output, err := command.CombinedOutput()
		cancel()
		if mode == "exit-before-ssl" {
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 151 {
				t.Fatalf("fixture exit: %v %s", err, output)
			}
		} else if err != nil {
			t.Fatalf("fresh fixture continuation: %v %s", err, output)
		}
		state, err := OpenPrivateState(platform, nil, false)
		if err != nil {
			t.Fatal("child retained installation lock", err)
		}
		current, err := state.Load()
		if err != nil || current.Runtime.TLS != before.Runtime.TLS || current.Runtime.Listen != before.Runtime.Listen || current.Runtime.InstallationID != before.Runtime.InstallationID {
			t.Fatal("child changed TLS or installation scope", err)
		}
		for _, owned := range current.Installation.Resources {
			if owned.Kind == ResourceService || owned.Kind == ResourceTrust && mode == "continue" {
				t.Fatal("owned resource not reconciled", mode, owned.Kind)
			}
		}
		if mode == "exit-before-ssl" {
			if record, _, err := readSSLTrustRemoval(state); record.Phase != "" || !errors.Is(err, ErrStateMissing) {
				t.Fatal("crash fabricated SSL intent", err)
			}
		}
		if state.Close() != nil {
			t.Fatal("parent unlock")
		}
		retained, err := os.ReadFile(keyringPath)
		if err != nil || !bytes.Equal(original, retained) {
			t.Fatal("child regenerated/erased recovery", err)
		}
		info, err := os.Stat(foreign)
		data, readErr := os.ReadFile(foreign)
		if err != nil || readErr != nil || !os.SameFile(foreignProof, info) || string(data) != "unrelated cache retained across both children" {
			t.Fatal("child changed foreign Office cache", err, readErr)
		}
	}
}
