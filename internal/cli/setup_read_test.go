//go:build darwin || linux

package cli

import (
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

func setupCLIFixture(t *testing.T) (dependencies, setup.DiscoveryRequest, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	platform := setup.Platform{OS: "darwin", Arch: "arm64", HomeDir: base, ConfigDir: base, UserID: os.Getuid()}
	app := filepath.Join(base, "Applications/Excel MCP.app")
	excel := filepath.Join(base, "Applications/Microsoft Excel.app")
	for bundle, binary := range map[string]string{app: "excel-live-mcp", excel: "Microsoft Excel"} {
		if err := os.MkdirAll(filepath.Join(bundle, "Contents/MacOS"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundle, "Contents/Info.plist"), []byte("metadata fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(bundle, "Contents/MacOS", binary), []byte("never execute this fixture"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	deps := defaultDependencies()
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) {
		return setup.DiscoveryEnvironment{Environment: setup.Environment{Platform: platform, Files: setup.LocalReadOnlyFS{}, Clock: func() time.Time { return time.Now().UTC() }, Random: bytes.NewReader(bytes.Repeat([]byte{0x38}, 64))}}, nil
	}
	deps.executable = func() (string, error) { return filepath.Join(app, "Contents/MacOS/excel-live-mcp"), nil }
	request := setup.DiscoveryRequest{ExcelBundle: excel, Clients: []setup.Client{}}
	return deps, request, base
}

func TestSetupReadCLIPlanAndStatusDoNotPublishOrFabricateVerification(t *testing.T) {
	deps, request, base := setupCLIFixture(t)
	for _, action := range []string{"plan", "status"} {
		body, err := json.Marshal(setup.SetupReadRequest{Version: setup.ModelVersion, Discovery: request})
		if err != nil {
			t.Fatal(err)
		}
		deps.setupInput = io.NopCloser(bytes.NewReader(body))
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), []string{"setup", action}, &stdout, &stderr, deps); code != 0 || stderr.Len() != 0 {
			t.Fatal(action, code, stderr.String())
		}
		var response setup.SetupReadResponse
		if err := json.Unmarshal(stdout.Bytes(), &response); err != nil || response.Action != action || response.Version != 1 || !response.Ready || stdout.Len() > setup.MaxDocumentBytes {
			t.Fatal("bounded response", action, err)
		}
		if response.Report != nil {
			for _, check := range response.Report.Checks {
				if check.State == setup.StateVerified || check.Evidence != setup.EvidenceNone {
					t.Fatal("readonly status fabricated live verification")
				}
			}
		}
		if _, err := os.Lstat(filepath.Join(base, "excel-live-mcp")); !os.IsNotExist(err) {
			t.Fatal("setup plan/status created state", err)
		}
	}
}

func TestSetupReadCLIErrorsAreRedactedAndMutationActionsCannotReachDiscovery(t *testing.T) {
	deps := defaultDependencies()
	calls := 0
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) { calls++; return setup.DiscoveryEnvironment{}, nil }
	for _, action := range []string{"apply", "repair", "pair", "connect", "uninstall", "DO-NOT-ECHO"} {
		deps.setupInput = io.NopCloser(strings.NewReader(`DO-NOT-ECHO`))
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), []string{"setup", action}, &stdout, &stderr, deps); code != 2 || calls != 0 || stdout.Len() != 0 || strings.Contains(stderr.String(), "DO-NOT-ECHO") {
			t.Fatal("unavailable action reached effects/input", code)
		}
	}
	for _, input := range []string{
		`{"version":1,"discovery":{"clients":[]},"secret":"DO-NOT-ECHO"}`,
		`{"version":2,"discovery":{"clients":[]}}`,
		`{"version":1,"version":1,"discovery":{"clients":[]}}`,
		strings.Repeat("x", setup.MaxDocumentBytes+1),
	} {
		deps.setupInput = io.NopCloser(strings.NewReader(input))
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), []string{"setup", "plan"}, &stdout, &stderr, deps); code != 2 || calls != 0 || stdout.Len() != 0 || strings.Contains(stderr.String(), "DO-NOT-ECHO") {
			t.Fatal("invalid JSON reached discovery or leaked", code)
		}
	}
}

func TestSetupReadCLIClosesPartialStdinOnCancellation(t *testing.T) {
	input, producer := io.Pipe()
	defer producer.Close()
	deps := defaultDependencies()
	deps.setupInput = input
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) {
		t.Error("cancelled input reached discovery")
		return setup.DiscoveryEnvironment{}, nil
	}
	written := make(chan error, 1)
	go func() { _, err := producer.Write([]byte(`{"version":`)); written <- err }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	var stdout, stderr bytes.Buffer
	started := time.Now()
	if code := run(ctx, []string{"setup", "status"}, &stdout, &stderr, deps); code != 1 || stdout.Len() != 0 || time.Since(started) > time.Second {
		t.Fatal("partial stdin did not cancel promptly", code)
	}
	select {
	case <-written:
	case <-time.After(time.Second):
		t.Fatal("stdin writer retained after cancellation")
	}
}

func TestSetupReadCLIUnstableRunningBinaryGivesMoveDiagnosticNotAnotherBundle(t *testing.T) {
	deps, request, base := setupCLIFixture(t)
	deps.executable = func() (string, error) { return filepath.Join(base, "Downloads/excel-live-mcp"), nil }
	body, _ := json.Marshal(setup.SetupReadRequest{Version: 1, Discovery: request})
	deps.setupInput = io.NopCloser(bytes.NewReader(body))
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"setup", "status"}, &stdout, &stderr, deps); code != 0 {
		t.Fatal(code, stderr.String())
	}
	var response setup.SetupReadResponse
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil || response.Ready || response.Discovery.App.Issue != "move-application" {
		t.Fatal("running raw binary silently substituted another app", err)
	}
}

func TestSetupReadCLIRealSubprocessRejectsTamperedInputBeforeNativeState(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "-test.run=^TestMCPSubprocessHelper$", "--", "setup", "plan")
	command.Env = []string{mcpSubprocessHelperEnvironment + "=1", "GORACE=atexit_sleep_ms=0"}
	command.Stdin = strings.NewReader(`{"version":1,"discovery":{"clients":[]},"plan":{"command":"DO-NOT-ECHO"}}`)
	output, err := command.CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 2 || bytes.Contains(output, []byte("DO-NOT-ECHO")) || bytes.Contains(output, []byte("supported Mac")) {
		t.Fatal("tampered subprocess input reached native discovery or leaked", err)
	}
}
