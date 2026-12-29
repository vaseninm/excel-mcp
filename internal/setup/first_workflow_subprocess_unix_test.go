//go:build darwin || linux

package setup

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
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const firstWorkflowChild = "EXCEL_MCP_FIRST_WORKFLOW_TEST_CHILD"

// Actual process lifetime, private files and TCP/FD handoff; all trust and
// launchd calls are injected fixtures. The fixture executable is never run.
func TestFirstWorkflowSubprocessHelper(t *testing.T) {
	mode := os.Getenv(firstWorkflowChild)
	if mode == "" {
		return
	}
	base := os.Getenv("EXCEL_MCP_FIRST_WORKFLOW_TEST_ROOT")
	canonical, err := filepath.EvalSymlinks(base)
	if err != nil || base != canonical || base == "" || base == "/" {
		t.Fatal("invalid isolated root")
	}
	platform := Platform{OS: "darwin", Arch: "arm64", UserID: os.Getuid(), HomeDir: base, ConfigDir: base}
	env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Files: LocalReadOnlyFS{}, Clock: func() time.Time { return time.Now().UTC() }}}
	request := DiscoveryRequest{AppBundle: filepath.Join(base, "Applications/Excel MCP.app"), ExcelBundle: filepath.Join(base, "Applications/Microsoft Excel.app"),
		CodexBundle: filepath.Join(base, "Applications/Codex.app"), ClaudeDesktopBundle: filepath.Join(base, "Applications/Claude.app"),
		ClaudeCodeExecutable: filepath.Join(base, ".local/bin/claude"), Clients: []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode}}
	var binder EndpointBinder
	if mode == "prepare-race" {
		binder = &endpointBinderFixture{steps: []endpointBindStep{{listener: &endpointListenerFixture{address: PreferredManagedListen}}}}
	}
	if mode == "prepare" || mode == "pause-trust" {
		probe, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := probe.Addr().String()
		_ = probe.Close()
		binder = &endpointBinderFixture{steps: []endpointBindStep{{err: syscall.EADDRINUSE}, {listener: &endpointListenerFixture{address: address}}}}
	}
	session, preview, err := beginSetupApply(context.Background(), env, SetupReadRequest{Version: ModelVersion, Discovery: request}, binder)
	if err != nil {
		t.Fatal("child preview", err)
	}
	if WriteSetupApplyResponse(os.Stdout, preview) != nil {
		t.Fatal("child preview output")
	}
	if mode == "finish" && !preview.ResumePrepared || mode == "rerun" && (preview.FirstInstall || !preview.Preview.Noop) {
		t.Fatal("wrong native continuation scope")
	}
	native := &macTrustFixture{}
	launchd := &firstStartLaunchdFixture{}
	var requests atomic.Int32
	service := firstServiceStartBoundary{trust: firstTrustFixtureBoundary(native).adapter,
		launchd: func(platform Platform, snapshot Snapshot) (LaunchdAdapter, error) {
			launchd.start = firstStartLocalRelayConfig(t, platform, func() RuntimeConfig { return snapshot.Runtime }, &requests)
			return launchd, nil
		}}
	boundary := firstWorkflowBoundary{trust: firstTrustFixtureBoundary(native), serviceStart: service}
	final, applyErr := session.apply(context.Background(), setupFirstEffects(preview), func(ctx context.Context, ssl SetupApplyResponse) (SetupSSLTrustChoice, error) {
		if WriteSetupApplyResponse(os.Stdout, ssl) != nil {
			t.Fatal("child trust output")
		}
		switch mode {
		case "prepare-race", "prepare":
			return SetupSSLTrustChoice{Version: ModelVersion, Action: "cancel", PlanID: ssl.PlanID, PreviewSHA256: ssl.PreviewSHA256, Fingerprint: ssl.SSLTrustPreview.Fingerprint}, nil
		case "pause-trust":
			// Parent exits this exact test-owned child after durable preparation.
			_, _ = os.Stdin.Read(make([]byte, 1))
			return SetupSSLTrustChoice{}, ErrTrustConsent
		case "finish":
			return setupFirstSSL(ssl), nil
		default:
			t.Fatal("unexpected trust request")
		}
		return SetupSSLTrustChoice{}, ErrTrustConsent
	}, boundary)
	if WriteSetupApplyResponse(os.Stdout, final) != nil {
		t.Fatal("child final output")
	}
	_ = session.Close()
	if mode == "prepare" || mode == "prepare-race" {
		if applyErr == nil || native.writes != 0 || launchd.bootstraps != 0 {
			t.Fatal("decline dispatched effects")
		}
		os.Exit(23)
	}
	if applyErr != nil {
		t.Fatal("child workflow", applyErr)
	}
	if mode == "finish" && (native.writes != 1 || launchd.bootstraps != 1) {
		t.Fatal("unexpected native effect count")
	}
	if mode == "rerun" && (native.writes != 0 || launchd.bootstraps != 0 || len(final.Changed) != 0) {
		t.Fatal("rerun dispatched effects")
	}
	os.Exit(0)
}

func firstWorkflowChildFixture(t *testing.T) Platform {
	t.Helper()
	p := statePlatform(t)
	for bundle, binary := range map[string]string{"Excel MCP.app": "excel-live-mcp", "Microsoft Excel.app": "Microsoft Excel", "Codex.app": "Codex", "Claude.app": "Claude"} {
		root := filepath.Join(p.HomeDir, "Applications", bundle, "Contents")
		if err := os.MkdirAll(filepath.Join(root, "MacOS"), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(root, "Info.plist"), []byte("isolated metadata fixture"))
		file := filepath.Join(root, "MacOS", binary)
		writeFixture(t, file, []byte("never execute this fixture"))
		if err := os.Chmod(file, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, directory := range []string{".local/bin", "Library/Containers/com.microsoft.Excel/Data/Documents", "Claude", ".codex"} {
		if err := os.MkdirAll(filepath.Join(p.HomeDir, directory), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, filepath.Join(p.HomeDir, ".local/bin/claude"), []byte("never execute this fixture"))
	if err := os.Chmod(filepath.Join(p.HomeDir, ".local/bin/claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func startFirstWorkflowChild(t *testing.T, platform Platform, mode string) (*exec.Cmd, *bufio.Reader, *bytes.Buffer, func()) {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	child := exec.CommandContext(ctx, executable, "-test.run=^TestFirstWorkflowSubprocessHelper$")
	child.Env = append(os.Environ(), firstWorkflowChild+"="+mode, "EXCEL_MCP_FIRST_WORKFLOW_TEST_ROOT="+platform.HomeDir)
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := &bytes.Buffer{}
	child.Stderr = stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	cleanup := func() { _ = stdin.Close(); _ = child.Process.Kill(); cancel() }
	t.Cleanup(cleanup)
	return child, bufio.NewReader(stdout), stderr, cleanup
}

func readFirstWorkflowChildFrame(t *testing.T, output *bufio.Reader) SetupApplyResponse {
	t.Helper()
	raw, err := output.ReadBytes('\n')
	var response SetupApplyResponse
	if err != nil || len(raw) > MaxDocumentBytes || json.Unmarshal(raw, &response) != nil || WriteSetupApplyResponse(&bytes.Buffer{}, response) != nil {
		t.Fatal("invalid child workflow frame", err, string(raw))
	}
	return response
}

func TestFirstWorkflowActualExitFreshRetryCleanRerunAndPortRacePreserveKeys(t *testing.T) {
	for _, mode := range []string{"prepare", "prepare-race", "pause-trust"} {
		t.Run(mode, func(t *testing.T) {
			platform := firstWorkflowChildFixture(t)
			var foreign net.Listener
			if mode == "prepare-race" {
				var err error
				foreign, err = net.Listen("tcp4", PreferredManagedListen)
				if err != nil && !strings.Contains(err.Error(), "address already in use") {
					t.Fatal(err)
				}
				if foreign != nil {
					defer foreign.Close()
				}
			}
			child, output, stderr, cleanup := startFirstWorkflowChild(t, platform, mode)
			preview := readFirstWorkflowChildFrame(t, output)
			ssl := readFirstWorkflowChildFrame(t, output)
			if !preview.FirstInstall || preview.ResumePrepared || ssl.Stage != "ssl-trust-preview" {
				t.Fatal("first child did not reach separate trust")
			}
			if mode == "pause-trust" {
				if err := child.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				if child.Wait() == nil {
					t.Fatal("actual test-owned process exit was not observed")
				}
			} else {
				final := readFirstWorkflowChildFrame(t, output)
				waitErr, ok := child.Wait().(*exec.ExitError)
				if !ok || waitErr.ExitCode() != 23 || final.Stage != "failed" || !final.FirstProgress.RecoveryPrepared {
					t.Fatal("partial setup did not retain progress")
				}
			}
			cleanup()
			if stderr.Len() != 0 {
				t.Fatal("child emitted unbounded diagnostics")
			}
			state, err := OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			before, err := state.Load()
			_ = state.Close()
			if err != nil || before.Runtime.Generation != 1 || before.Runtime != preview.Preview.Plan.Runtime {
				t.Fatal("partial child mixed private generation", err)
			}
			protected := firstPreparationProtectedFiles(t, before)
			if mode == "prepare-race" && before.Runtime.Listen == PreferredManagedListen {
				t.Fatal("actual bind race did not rebuild unpublished plan")
			}
			if foreign != nil {
				conn, err := net.Dial("tcp4", foreign.Addr().String())
				if err != nil {
					t.Fatal("foreign listener stopped")
				}
				_ = conn.Close()
			}
			for _, next := range []string{"finish", "rerun"} {
				child, output, stderr, cleanup := startFirstWorkflowChild(t, platform, next)
				preview := readFirstWorkflowChildFrame(t, output)
				if preview.Preview.Plan.Runtime.Listen != before.Runtime.Listen || preview.Preview.Plan.Runtime.InstallationID != before.Runtime.InstallationID {
					t.Fatal("fresh child changed installation scope")
				}
				if next == "finish" {
					_ = readFirstWorkflowChildFrame(t, output)
				}
				final := readFirstWorkflowChildFrame(t, output)
				if err := child.Wait(); err != nil || stderr.Len() != 0 {
					t.Fatal("fresh child failed", err, stderr.String())
				}
				cleanup()
				if next == "finish" && (final.Stage != "configured-waiting-for-activation" || !final.ResumePrepared) || next == "rerun" && (final.Stage != "clients-configured" || len(final.Changed) != 0) {
					t.Fatal("incorrect fresh-child result")
				}
				checkPairProtected(t, protected)
			}
		})
	}
}
