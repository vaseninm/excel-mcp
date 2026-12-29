//go:build darwin || linux

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/setup"
)

func TestSetupFirstCLIActualExitRequiresFreshResumeAndSeparateTrust(t *testing.T) {
	// Force a private high endpoint before publication, rather than letting an
	// unrelated concurrent test take shared 3000 between these actual children.
	foreign, listenErr := net.Listen("tcp4", "127.0.0.1:3000")
	if listenErr != nil && !strings.Contains(listenErr.Error(), "address already in use") {
		t.Fatal(listenErr)
	}
	if foreign != nil {
		defer foreign.Close()
	}
	_, request, base := setupCLIFixture(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	start := func() (*exec.Cmd, *json.Encoder, *bufio.Reader, func(), *bytes.Buffer) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		child := exec.CommandContext(ctx, executable, "-test.run=^TestSetupApplySubprocessHelper$")
		child.Env = append(os.Environ(), "EXCEL_MCP_SETUP_APPLY_FIXTURE=child", "EXCEL_MCP_SETUP_APPLY_FIXTURE_ROOT="+base)
		input, err := child.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		output, err := child.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		stderr := &bytes.Buffer{}
		child.Stderr = stderr
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = child.Process.Kill(); cancel() })
		encoder := json.NewEncoder(input)
		if encoder.Encode(setup.SetupReadRequest{Version: setup.ModelVersion, Discovery: request}) != nil {
			t.Fatal("child discovery input")
		}
		return child, encoder, bufio.NewReader(output), func() { _ = input.Close() }, stderr
	}
	child, input, output, closeInput, stderr := start()
	first := readFirstCLITestFrame(t, output)
	oldChoice := setup.SetupApplyChoice{Version: 1, Action: "approve-effects", PlanID: first.PlanID, PreviewSHA256: first.PreviewSHA256, ApproveEffects: true}
	if input.Encode(oldChoice) != nil {
		t.Fatal("first effects input")
	}
	ssl := readFirstCLITestFrame(t, output)
	if ssl.Stage != "ssl-trust-preview" || ssl.ResumePrepared {
		t.Fatal("first private preparation was not separate")
	}
	root := first.Preview.Plan.Runtime.StateDir
	protected := map[string][]byte{}
	for _, name := range []string{"tls/ca.pem", "tls/ca-key.pem", "tls/server-chain.pem", "tls/server-key.pem", "auth/pairing.json", "recovery/signing-keyring.json"} {
		file := filepath.Join(root, name)
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		protected[file] = data
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if child.Wait() == nil || stderr.Len() != 0 {
		t.Fatal("test-owned child interruption was not observed cleanly")
	}
	closeInput()
	for _, mode := range []string{"old-choice", "decline-ssl", "cancel-effects"} {
		child, input, output, closeInput, stderr := start()
		preview := readFirstCLITestFrame(t, output)
		if !preview.ResumePrepared || !preview.FirstInstall || preview.PlanID == first.PlanID ||
			preview.Preview.Plan.Runtime.InstallationID != first.Preview.Plan.Runtime.InstallationID || preview.Preview.Plan.Runtime.Listen != first.Preview.Plan.Runtime.Listen {
			t.Fatal("fresh child did not preserve original preparation")
		}
		choice := setup.SetupApplyChoice{Version: 1, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256, ApproveEffects: true}
		if mode == "old-choice" {
			choice = oldChoice
		}
		if mode == "cancel-effects" {
			choice.Action, choice.ApproveEffects = "cancel", false
		}
		if input.Encode(choice) != nil {
			t.Fatal("resumed choice input")
		}
		if mode == "decline-ssl" {
			trust := readFirstCLITestFrame(t, output)
			if !trust.ResumePrepared || trust.SSLTrustPreview.Fingerprint != ssl.SSLTrustPreview.Fingerprint || trust.PlanID != preview.PlanID {
				t.Fatal("resumed SSL preview lost scope")
			}
			if input.Encode(setup.SetupSSLTrustChoice{Version: 1, Action: "cancel", PlanID: trust.PlanID, PreviewSHA256: trust.PreviewSHA256, Fingerprint: trust.SSLTrustPreview.Fingerprint}) != nil {
				t.Fatal("resumed SSL refusal input")
			}
		}
		closeInput()
		final := readFirstCLITestFrame(t, output)
		waitErr := child.Wait()
		if mode == "cancel-effects" {
			if waitErr != nil || final.Stage != "cancelled" || stderr.Len() != 0 {
				t.Fatal("fresh effect cancel was not clean", waitErr)
			}
		} else if waitErr == nil || final.Stage != "failed" {
			t.Fatal("stale/declined input was accepted")
		}
		if !final.ResumePrepared {
			t.Fatal("terminal frame dropped resumed scope")
		}
		for file, before := range protected {
			after, err := os.ReadFile(file)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("interrupted/resumed CLI changed protected keys")
			}
		}
	}
}
