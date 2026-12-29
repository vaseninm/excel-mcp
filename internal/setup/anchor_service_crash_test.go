//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestSelectedAnchorServiceCrashHelper(t *testing.T) {
	point := os.Getenv("EXCEL_ANCHOR_START_POINT")
	if point == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_ANCHOR_START_UID"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, UserID: uid, HomeDir: os.Getenv("EXCEL_ANCHOR_START_HOME"), ConfigDir: os.Getenv("EXCEL_ANCHOR_START_CONFIG")}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	bundle, _, err := readTLSAnchorPublication(state)
	if err != nil {
		t.Fatal(err)
	}
	ssl, _, err := readAnchorSSLTrustRecord(state, bundle)
	if err != nil {
		t.Fatal(err)
	}
	_ = state.Close()
	observation := macTrustedObservation(ssl.Effect.Target)
	observation.Proof = *ssl.Effect.After
	observation.Proof.NarrowSSL = false
	var requests atomic.Int32
	launchd := &firstStartLaunchdFixture{start: anchorStartLocalRelay(t, platform, selected.Runtime, &requests)}
	boundary := anchorServiceBoundary{launchd: launchd, run: func(ctx context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
		var request macTrustRequest
		if applying || json.Unmarshal(raw, &request) != nil || request.Action != "observe" || request.Consent != nil || request.Before != nil || request.RemovalConsent != nil || request.Target != ssl.Effect.Target || bytes.Contains(raw, []byte("PRIVATE KEY")) {
			t.Fatal("child observer expanded authority")
		}
		return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &observation})
	}, checkpoint: func(actual string) error {
		if actual == point {
			os.Exit(119)
		}
		return nil
	}}
	session, preview, sha := beginAnchorServiceFixture(t, platform, boundary, func() time.Time { return time.Now().UTC() })
	_, err = StartApprovedSelectedAnchorService(context.Background(), session, anchorStartChoice(preview, sha))
	t.Fatal("child failed to exit at checkpoint", point, err)
}

func TestSelectedAnchorServiceProcessExitPreservesExactAttemptWithoutReplay(t *testing.T) {
	for _, point := range []string{"anchor-start:handoff-prepared", "anchor-start:handoff-published", "anchor-start:before-bootstrap", "anchor-start:committed"} {
		t.Run(point, func(t *testing.T) {
			platform, selected, helper, boundary := anchorServiceFixture(t)
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, binary, "-test.run=^TestSelectedAnchorServiceCrashHelper$")
			command.Env = []string{"EXCEL_ANCHOR_START_POINT=" + point, "EXCEL_ANCHOR_START_UID=" + strconv.Itoa(platform.UserID), "EXCEL_ANCHOR_START_HOME=" + platform.HomeDir, "EXCEL_ANCHOR_START_CONFIG=" + platform.ConfigDir, "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 119 {
				t.Fatalf("child: %v %s", err, output)
			}
			crashed := maintenanceFixtureTree(t, platform.HomeDir)
			for name, file := range prior {
				if name == path.Join(selected.Runtime.StateDir, "setup", journalFile) {
					continue
				}
				actual := crashed[name]
				if actual.info == nil || !os.SameFile(file.info, actual.info) || !bytes.Equal(file.data, actual.data) {
					t.Fatal("crash changed preserved resource", name)
				}
			}
			state, err := OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal("child lock leaked", err)
			}
			record, _, readErr := readAnchorListener(state)
			if point == "anchor-start:handoff-prepared" {
				if !errors.Is(readErr, ErrStateMissing) {
					t.Fatal("prepared data adopted")
				}
				names, _ := state.directory.Names()
				for _, name := range names {
					if !statePreparedName(name) {
						continue
					}
					proof, err := state.directory.(CheckpointStateDirectory).ReadProof(name)
					// The production reader intentionally does not decode unknown
					// prepared files. Test-runner cleanup reads only this child's
					// isolated private file between equal native metadata proofs.
					raw, readErr := os.ReadFile(path.Join(selected.Runtime.StateDir, name))
					check, checkErr := state.directory.(CheckpointStateDirectory).ReadProof(name)
					if err != nil || readErr != nil || checkErr != nil || check != proof || contentDigest(raw) != proof.SHA256 || json.Unmarshal(raw, &record) != nil || record.Listener.Validate() != nil {
						t.Fatal("missing prepared fixture evidence", err)
					}
				}
			} else if readErr != nil {
				t.Fatal(readErr)
			}
			_ = state.Close()
			// Only test-runner cleanup of the just-spawned child's ephemeral IPC,
			// with its exact recorded native IDs. Production recovery never does
			// this and leaves unknown prepared state untouched for review.
			if validateInitialSocket(record.Listener) != nil || os.Remove(path.Join(record.Listener.Directory, "fd")) != nil || os.Remove(record.Listener.Directory) != nil {
				t.Fatal("exact child IPC cleanup refused")
			}
			if _, _, _, err := beginSelectedAnchorService(context.Background(), platform, func() time.Time { return time.Now().UTC() }, nil, boundary); err == nil {
				t.Fatal("crash authorized repeated bootstrap")
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, crashed)
			listener, err := ReceiveManagedListener(context.Background(), platform, nil, selected.Runtime)
			if point == "anchor-start:committed" {
				if err != nil || listener != nil || record.Listener.Phase != EffectCommitted {
					t.Fatal("committed consume replayed", err)
				}
			} else if err == nil || listener != nil {
				t.Fatal("dead/interrupted handoff fell back to bind", err)
			}
			if helper.writes != 0 || boundary.launchd.(*firstStartLaunchdFixture).bootstraps != 0 {
				t.Fatal("parent dispatched effect")
			}
			if listener, err := net.Listen("tcp4", selected.Runtime.Listen); err != nil {
				t.Fatal("dead child retained listener", err)
			} else {
				_ = listener.Close()
			}
		})
	}
}
