package setup

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/mcpserver"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const probeHelperEnvironment = "GO_WANT_EXCEL_SETUP_STDIO_HELPER"

func TestSetupStdioHelper(t *testing.T) {
	mode := os.Getenv(probeHelperEnvironment)
	if mode == "" {
		return
	}
	switch mode {
	case "hang":
		time.Sleep(time.Minute)
		os.Exit(7)
	case "stdout flood":
		_, _ = os.Stdout.Write(bytes.Repeat([]byte{'x'}, stdioProbeStdoutLimit+1))
		time.Sleep(time.Minute)
		os.Exit(7)
	case "stderr flood":
		_, _ = os.Stderr.Write(bytes.Repeat([]byte{'x'}, stdioProbeStderrLimit+1))
		time.Sleep(time.Minute)
		os.Exit(7)
	case "invalid json":
		_, _ = io.WriteString(os.Stdout, "not MCP: pair-v1.private\n")
		os.Exit(3)
	}
	definitions, err := mcpserver.ProductionToolDefinitions()
	if err != nil {
		os.Exit(4)
	}
	handlers := make(map[string]mcp.ToolHandler)
	for _, definition := range definitions {
		if mode == "missing tool" && definition.Name == "get_range" {
			continue
		}
		handlers[definition.Name] = func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			// Any tool call, including a read or list_workbooks, is forbidden.
			os.Exit(37)
			return nil, nil
		}
	}
	config := mcpserver.ServerConfig{Handlers: handlers}
	if mode == "hidden tool" {
		handlers["copy_range"] = handlers["get_range"]
	}
	if mode == "wrong server" {
		config.ImplementationName = "different-server"
	}
	server, err := mcpserver.NewServer(config)
	if err != nil || server.RunStdio(context.Background()) != nil {
		os.Exit(5)
	}
	os.Exit(0)
}

func testProbeCommand(t *testing.T, mode string) *exec.Cmd {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(binary, "-test.run=^TestSetupStdioHelper$")
	// The race runtime otherwise sleeps for one second on every child exit;
	// that artificial delay is not managed MCP shutdown behavior.
	command.Env = []string{probeHelperEnvironment + "=" + mode, "GORACE=atexit_sleep_ms=0"}
	return command
}

func TestBoundedWizardStdioProbeCallsNoToolsAndDoesNotClaimClientConnected(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		command := testProbeCommand(t, "healthy")
		check, err := probeStdioCommand(context.Background(), command, client, 3*time.Second)
		if err != nil || check.Validate() != nil || check.Component != "client-command" || check.Evidence != EvidenceStdioProbe || check.Client != client || check.State != StateVerified {
			t.Fatal("wizard command evidence invalid", check, err)
		}
		if command.ProcessState == nil || !command.ProcessState.Success() {
			t.Fatal("child not reaped cleanly")
		}
	}
}

func TestWizardProbeTimeoutCancellationAndRedactedFailures(t *testing.T) {
	for _, mode := range []string{"hang", "stdout flood", "stderr flood", "invalid json", "wrong server", "missing tool", "hidden tool"} {
		t.Run(mode, func(t *testing.T) {
			command := testProbeCommand(t, mode)
			start := time.Now()
			check, err := probeStdioCommand(context.Background(), command, ClientCodex, 500*time.Millisecond)
			if err != ErrStdioProbe || check != (Check{}) || strings.Contains(err.Error(), "pair-v1.") || time.Since(start) > 3*time.Second {
				t.Fatal("unbounded or unredacted failure", err)
			}
			if command.ProcessState == nil {
				t.Fatal("child not reaped")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	command := testProbeCommand(t, "hang")
	if _, err := probeStdioCommand(ctx, command, ClientCodex, time.Second); err != ErrStdioProbe {
		t.Fatal(err)
	}
	if _, err := ProbeManagedStdio(context.Background(), "/arbitrary/runtime.json", Platform{OS: "linux"}, ClientCodex); err == nil {
		t.Fatal("unsupported platform executed")
	}
	if _, err := ProbeManagedStdio(context.Background(), "/arbitrary/runtime.json", Platform{}, "setup-probe"); err == nil {
		t.Fatal("probe accepted as selected client")
	}
}

func TestObservedClientEvidenceExcludesProbeLegacyAndOtherClients(t *testing.T) {
	now := time.Now().UTC()
	status := relay.ClientStatus{Version: protocol.CurrentVersion, Connections: []relay.ClientObservation{
		{ClientConnectionID: "client-legacy", Label: "", LeaseUpdatedAt: now},
		{ClientConnectionID: "client-probe", Label: "setup-probe", LeaseUpdatedAt: now},
		{ClientConnectionID: "client-claude", Label: "claude-code", LeaseUpdatedAt: now},
	}}
	check, err := ObservedClientCheck(status, ClientCodex, now)
	if err != nil || check.State != StateWaitingConnection || check.Evidence != EvidenceNone || check.ObservedAt != nil {
		t.Fatal("unrelated/probe evidence promoted")
	}
	status.Connections = append(status.Connections, relay.ClientObservation{ClientConnectionID: "client-codex", Label: "codex", LeaseUpdatedAt: now})
	check, err = ObservedClientCheck(status, ClientCodex, now)
	if err != nil || check.State != StateVerified || check.Evidence != EvidenceClient || check.ObservedAt == nil {
		t.Fatal("real observation not reflected")
	}
	status.Connections[0].LeaseUpdatedAt = now.Add(-relay.ClientLeaseTTL)
	if _, err := ObservedClientCheck(status, ClientCodex, now); err == nil {
		t.Fatal("stale evidence accepted")
	}
	if _, err := ObservedClientCheck(status, "setup-probe", now); err == nil {
		t.Fatal("wizard selected as real client")
	}
}
