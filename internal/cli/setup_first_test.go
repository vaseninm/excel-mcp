//go:build darwin || linux

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/setup"
)

// An actual Go child and native temporary private files/socket. No real trust
// helper/launchd/Excel/client write is dispatched: the separate SSL choice is
// declined or invalid. Successful external phases use setup's injected fixtures.
func TestSetupFirstCLIRealSubprocessSeparateTrustDeclineAndStrictInput(t *testing.T) {
	for _, mode := range []string{"cancel-effects", "bad-effects", "effect-eof", "decline-ssl", "bad-ssl-digest", "generic-ssl", "extra-ssl", "ssl-eof", "progress-decline-ssl"} {
		t.Run(mode, func(t *testing.T) {
			deps, request, base := setupCLIFixture(t)
			environment, _ := deps.setupEnvironment()
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, executable, "-test.run=^TestSetupApplySubprocessHelper$")
			child.Env = append(os.Environ(), "EXCEL_MCP_SETUP_APPLY_FIXTURE=child", "EXCEL_MCP_SETUP_APPLY_FIXTURE_ROOT="+base)
			var stderr bytes.Buffer
			child.Stderr = &stderr
			input, err := child.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := child.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := child.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = child.Process.Kill() })
			if json.NewEncoder(input).Encode(setup.SetupReadRequest{Version: 1, Discovery: request, StreamProgress: mode == "progress-decline-ssl"}) != nil {
				t.Fatal("discovery write failed")
			}
			reader := bufio.NewReader(output)
			preview := readFirstCLITestFrame(t, reader)
			if preview.Stage != "preview" || !preview.FirstInstall || preview.Preview == nil || preview.Preview.Plan.BasedOnGeneration != 0 {
				t.Fatal("first subprocess preview unavailable")
			}
			root := preview.Preview.Plan.Runtime.StateDir
			if _, err := os.Lstat(root); !os.IsNotExist(err) {
				t.Fatal("preview wrote state")
			}
			effects := setup.SetupApplyChoice{Version: 1, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256, ApproveEffects: true}
			if mode == "cancel-effects" {
				effects.Action, effects.ApproveEffects = "cancel", false
			}
			if mode == "bad-effects" {
				effects.PreviewSHA256 = strings.Repeat("f", 64)
			}
			if mode == "effect-eof" {
				raw, _ := json.Marshal(effects)
				if _, err := input.Write(raw); err != nil {
					t.Fatal(err)
				}
			} else if json.NewEncoder(input).Encode(effects) != nil {
				t.Fatal("effects choice write failed")
			}
			if mode == "cancel-effects" || mode == "bad-effects" || mode == "effect-eof" {
				_ = input.Close()
			}
			var protected map[string][]byte
			if strings.Contains(mode, "ssl") {
				if mode == "progress-decline-ssl" {
					for _, step := range []string{"private-preparation", "trust-consent"} {
						progress := readFirstCLITestFrame(t, reader)
						if progress.Stage != "progress" || progress.PlanID != preview.PlanID || progress.FirstProgress == nil || progress.FirstProgress.Step != step || progress.FirstProgress.SSLVerified {
							t.Fatal("public CLI progress fabricated or uncorrelated")
						}
					}
				}
				trust := readFirstCLITestFrame(t, reader)
				if trust.Stage != "ssl-trust-preview" || trust.SSLTrustPreview == nil || trust.SSLTrustPreview.Validate() != nil || trust.PlanID != preview.PlanID ||
					trust.SSLTrustPreview.OriginalExpiry != preview.Preview.Plan.ExpiresAt || trust.PreviewSHA256 == preview.PreviewSHA256 {
					t.Fatal("subprocess SSL preview was not separate/exact")
				}
				protected = map[string][]byte{}
				for _, name := range []string{"tls/ca.pem", "tls/ca-key.pem", "tls/server-chain.pem", "tls/server-key.pem", "auth/pairing.json", "recovery/signing-keyring.json"} {
					file := filepath.Join(root, name)
					data, err := os.ReadFile(file)
					if err != nil {
						t.Fatal("expected prepared protected file unavailable", name, err)
					}
					protected[file] = data
				}
				ssl := setup.SetupSSLTrustChoice{Version: 1, Action: "cancel", PlanID: trust.PlanID, PreviewSHA256: trust.PreviewSHA256, Fingerprint: trust.SSLTrustPreview.Fingerprint}
				if mode == "bad-ssl-digest" {
					ssl.Action, ssl.ApproveSSL, ssl.NoConcurrentTrustEdits, ssl.PreviewSHA256 = "approve-ssl", true, true, preview.PreviewSHA256
				}
				if mode != "ssl-eof" {
					var raw []byte
					if mode == "generic-ssl" {
						raw, _ = json.Marshal(effects)
					} else {
						raw, _ = json.Marshal(ssl)
					}
					if mode == "extra-ssl" {
						raw = append(append(raw, '\n'), []byte(`{"secret":"DO-NOT-ECHO"}`)...)
					}
					if _, err := input.Write(append(raw, '\n')); err != nil {
						t.Fatal(err)
					}
				}
				_ = input.Close()
			}
			final := readFirstCLITestFrame(t, reader)
			if tail, err := io.ReadAll(reader); err != nil || len(tail) != 0 {
				t.Fatal("unexpected extra terminal frames")
			}
			waitErr := child.Wait()
			if mode == "cancel-effects" {
				if waitErr != nil || final.Stage != "cancelled" || stderr.Len() != 0 {
					t.Fatal("first effects cancellation was not clean", waitErr)
				}
			} else if waitErr == nil || final.Stage != "failed" || !final.FirstInstall {
				t.Fatal("invalid/declined input accepted", waitErr)
			}
			if bytes.Contains(stderr.Bytes(), []byte("DO-NOT-ECHO")) {
				t.Fatal("untrusted error echoed")
			}
			if protected == nil {
				if _, err := os.Lstat(root); !os.IsNotExist(err) {
					t.Fatal("effects refusal wrote private state")
				}
			} else {
				if final.FirstProgress == nil || final.FirstProgress.Step != "trust-consent" || !final.FirstProgress.RecoveryPrepared || final.FirstProgress.SSLVerified {
					t.Fatal("SSL refusal hid retained private phase")
				}
				for file, data := range protected {
					current, err := os.ReadFile(file)
					if err != nil || !bytes.Equal(current, data) {
						t.Fatal("SSL refusal changed prepared protected files")
					}
				}
				for _, name := range []string{filepath.Join(environment.Platform.HomeDir, "Library/LaunchAgents"), filepath.Join(root, "auth/bootstrap")} {
					if _, err := os.Lstat(name); !os.IsNotExist(err) {
						t.Fatal("declined SSL dispatched dependencies")
					}
				}
				state, err := setup.OpenPrivateState(environment.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				snapshot, err := state.Load()
				_ = state.Close()
				if err != nil || snapshot.Runtime.Generation != 1 || len(snapshot.Installation.Resources) != 0 {
					t.Fatal("trust refusal published external ownership")
				}
			}
		})
	}
}

func readFirstCLITestFrame(t *testing.T, reader *bufio.Reader) setup.SetupApplyResponse {
	t.Helper()
	line, err := reader.ReadBytes('\n')
	var frame setup.SetupApplyResponse
	if err != nil || len(line) > setup.MaxDocumentBytes || bytes.Contains(line, []byte("DO-NOT-ECHO")) || json.Unmarshal(line, &frame) != nil ||
		setup.WriteSetupApplyResponse(&bytes.Buffer{}, frame) != nil {
		t.Fatal("invalid bounded first-install subprocess frame", err)
	}
	return frame
}
