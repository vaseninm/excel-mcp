package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const mcpSubprocessHelperEnvironment = "GO_WANT_EXCEL_LIVE_MCP_SUBPROCESS_HELPER"

func TestMCPSubprocessHelper(t *testing.T) {
	if os.Getenv(mcpSubprocessHelperEnvironment) != "1" {
		return
	}
	separator := slices.Index(os.Args, "--")
	if separator < 0 || separator == len(os.Args)-1 {
		fmt.Fprintln(os.Stderr, "missing helper command")
		os.Exit(2)
	}
	os.Exit(Run(context.Background(), os.Args[separator+1:], os.Stdout, os.Stderr))
}

func TestMultipleMCPStdioSubprocessesRunConcurrentlyAndShutdownCleanly(t *testing.T) {
	secret := subprocessPairingSecret(0x31)
	var arrivals atomic.Int32
	var registrations atomic.Int32
	allArrived := make(chan struct{})
	release := make(chan struct{})
	var closeArrivals sync.Once
	relayServer := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer "+secret {
			t.Errorf("relay request = %s %s auth=%q", request.Method, request.URL.Path, request.Header.Get("Authorization"))
		}
		if request.Method == http.MethodPost && request.URL.Path == "/v1/clients" {
			identifier := registrations.Add(1)
			_, _ = fmt.Fprintf(response, `{"version":"1.0.0","client_connection_id":"client-%d"}`, identifier)
			return
		}
		if request.Method != http.MethodGet || request.URL.Path != "/v1/sessions" {
			http.NotFound(response, request)
			return
		}
		if arrivals.Add(1) == 2 {
			closeArrivals.Do(func() { close(allArrived) })
		}
		select {
		case <-release:
		case <-request.Context().Done():
			return
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"version":"1.0.0","sessions":[]}`))
	}))
	defer relayServer.Close()
	caFile := writeSubprocessCA(t, relayServer)

	first := connectMCPSubprocess(t, relayServer.URL, caFile, secret)
	second := connectMCPSubprocess(t, relayServer.URL, caFile, secret)
	if first.command.Process.Pid == second.command.Process.Pid {
		t.Fatalf("subprocess pids unexpectedly match: %d", first.command.Process.Pid)
	}

	type callOutcome struct {
		result *mcp.CallToolResult
		err    error
	}
	outcomes := make(chan callOutcome, 2)
	for _, subprocess := range []*mcpTestSubprocess{first, second} {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			result, err := subprocess.session.CallTool(ctx, &mcp.CallToolParams{Name: "list_workbooks"})
			outcomes <- callOutcome{result: result, err: err}
		}()
	}
	select {
	case <-allArrived:
		close(release)
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("two stdio subprocesses did not reach the relay concurrently")
	}
	for range 2 {
		outcome := <-outcomes
		if outcome.err != nil || outcome.result == nil || outcome.result.IsError {
			t.Fatalf("concurrent tool result = %+v, error %v", outcome.result, outcome.err)
		}
	}

	closed := make(chan error, 2)
	go func() { closed <- first.close() }()
	go func() { closed <- second.close() }()
	for range 2 {
		if err := <-closed; err != nil {
			t.Fatalf("graceful stdio shutdown: %v", err)
		}
	}
	for _, subprocess := range []*mcpTestSubprocess{first, second} {
		if subprocess.command.ProcessState == nil || !subprocess.command.ProcessState.Exited() || !subprocess.command.ProcessState.Success() {
			t.Fatalf("subprocess did not exit cleanly: state=%v stderr=%q", subprocess.command.ProcessState, subprocess.stderr.String())
		}
		if subprocess.stderr.Len() != 0 {
			t.Fatalf("subprocess wrote diagnostics during clean run: %q", subprocess.stderr.String())
		}
	}
}

func TestMCPSubprocessSurvivesUnavailableRelay(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "https://" + listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	subprocess := connectMCPSubprocess(t, endpoint, "", subprocessPairingSecret(0x32))
	defer subprocess.close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tools, err := subprocess.session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	names := make(map[string]bool, len(tools.Tools))
	for _, tool := range tools.Tools {
		names[tool.Name] = true
	}
	if !names["delete_rows"] || !names["set_data_validation"] || names["modify_structure"] || names["modify_object"] {
		t.Fatalf("unexpected workbook tools: %v", names)
	}
	result, err := subprocess.session.CallTool(ctx, &mcp.CallToolParams{Name: "list_workbooks"})
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || subprocessMCPErrorCode(result.StructuredContent) != "WORKBOOK_NOT_CONNECTED" {
		t.Fatalf("unavailable relay result = %+v", result)
	}
	if err := subprocess.session.Ping(ctx, nil); err != nil {
		t.Fatalf("stdio server stopped after relay failure: %v", err)
	}
}

func TestMCPSubprocessReportsUnavailableAddInWithoutStopping(t *testing.T) {
	secret := subprocessPairingSecret(0x33)
	relayServer := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer "+secret {
			response.WriteHeader(http.StatusUnauthorized)
			return
		}
		if request.Method == http.MethodPost && request.URL.Path == "/v1/clients" {
			_, _ = response.Write([]byte(`{"version":"1.0.0","client_connection_id":"client-addin-test"}`))
			return
		}
		if request.Method != http.MethodGet || request.URL.Path != "/v1/sessions" {
			http.NotFound(response, request)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"version":"1.0.0","sessions":[]}`))
	}))
	defer relayServer.Close()
	subprocess := connectMCPSubprocess(t, relayServer.URL, writeSubprocessCA(t, relayServer), secret)
	defer subprocess.close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := subprocess.session.CallTool(ctx, &mcp.CallToolParams{Name: "list_workbooks"})
	if err != nil || result.IsError {
		t.Fatalf("unavailable Add-in listing = %+v, error %v", result, err)
	}
	structured, ok := result.StructuredContent.(map[string]any)
	sessions, sessionsOK := structured["sessions"].([]any)
	if !ok || !sessionsOK || len(sessions) != 0 {
		t.Fatalf("unavailable Add-in listing = %#v", result.StructuredContent)
	}
	if err := subprocess.session.Ping(ctx, nil); err != nil {
		t.Fatalf("stdio server stopped when no Add-in was connected: %v", err)
	}
}

type mcpTestSubprocess struct {
	session *mcp.ClientSession
	command *exec.Cmd
	stderr  *bytes.Buffer
	once    sync.Once
	err     error
}

func (subprocess *mcpTestSubprocess) close() error {
	subprocess.once.Do(func() { subprocess.err = subprocess.session.Close() })
	return subprocess.err
}

func connectMCPSubprocess(t *testing.T, endpoint, caFile, secret string, extraArguments ...string) *mcpTestSubprocess {
	t.Helper()
	arguments := []string{"-test.run=^TestMCPSubprocessHelper$", "--", "mcp", "--relay", endpoint, "--state-dir", t.TempDir()}
	if caFile != "" {
		arguments = append(arguments, "--tls-ca", caFile)
	}
	arguments = append(arguments, extraArguments...)
	command := exec.Command(os.Args[0], arguments...)
	command.Env = subprocessEnvironment(os.Environ(), map[string]string{
		mcpSubprocessHelperEnvironment: "1",
		pairingSecretEnvironment:       secret,
	})
	stderr := new(bytes.Buffer)
	command.Stderr = stderr
	transport := &mcp.CommandTransport{Command: command, TerminateDuration: 5 * time.Second}
	client := mcp.NewClient(&mcp.Implementation{Name: "subprocess-test", Version: "0.0.0"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		t.Fatalf("connect stdio subprocess: %v; stderr=%q", err, stderr.String())
	}
	subprocess := &mcpTestSubprocess{session: session, command: command, stderr: stderr}
	t.Cleanup(func() { _ = subprocess.close() })
	return subprocess
}

func writeSubprocessCA(t *testing.T, server *httptest.Server) string {
	t.Helper()
	path := t.TempDir() + "/relay-ca.pem"
	encoded := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func subprocessEnvironment(current []string, replacements map[string]string) []string {
	result := make([]string, 0, len(current)+len(replacements))
	for _, entry := range current {
		name, _, _ := bytes.Cut([]byte(entry), []byte{'='})
		if _, replace := replacements[string(name)]; !replace {
			result = append(result, entry)
		}
	}
	for name, value := range replacements {
		result = append(result, name+"="+value)
	}
	return result
}

func subprocessMCPErrorCode(value any) string {
	structured, _ := value.(map[string]any)
	errorObject, _ := structured["error"].(map[string]any)
	code, _ := errorObject["code"].(string)
	return code
}

func subprocessPairingSecret(value byte) string {
	return "pair-v1." + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{value}, 32))
}
