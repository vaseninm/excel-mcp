package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/relay"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestClientConnectionRegistersLazilyAndRetries(t *testing.T) {
	var registrations atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case relay.ClientsPath:
			if registrations.Add(1) == 1 {
				response.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = io.WriteString(response, `{"version":"1.0.0","client_connection_id":"client-issued"}`)
		case relay.SessionsPath:
			_, _ = io.WriteString(response, `{"version":"1.0.0","sessions":[]}`)
		default:
			http.NotFound(response, request)
		}
	}))
	defer server.Close()
	connection, err := NewClientConnection(RelayClientConfig{Endpoint: server.URL, BearerSecret: "secret", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if registrations.Load() != 0 {
		t.Fatal("connection registered before its first tool call")
	}
	runtime, err := NewServer(ServerConfig{Handlers: map[string]mcp.ToolHandler{"list_workbooks": connection.ListWorkbooksHandler()}})
	if err != nil {
		t.Fatal(err)
	}
	client := connectTestClient(t, runtime.sdk)
	if instructions := client.InitializeResult().Instructions; !strings.Contains(instructions, "list_workbooks") || !strings.Contains(instructions, "switch_workbook") {
		t.Fatalf("server instructions = %q", instructions)
	}
	first, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_workbooks"})
	if err != nil || !first.IsError || mcpErrorCode(first.StructuredContent) != "WORKBOOK_NOT_CONNECTED" || mcpErrorReason(first.StructuredContent) != "relay_unavailable" {
		t.Fatalf("first registration failure = %+v, error %v", first, err)
	}
	for range 2 {
		result, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_workbooks"})
		if err != nil || result.IsError {
			t.Fatalf("retried registration result = %+v, error %v", result, err)
		}
	}
	if registrations.Load() != 2 {
		t.Fatalf("registration calls = %d, want one failure and one cached success", registrations.Load())
	}
}

func TestClientConnectionOperationStatusDoesNotRequireWorkbookSelection(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case relay.ClientsPath:
			_, _ = io.WriteString(response, `{"version":"1.0.0","client_connection_id":"client-issued"}`)
		case relay.OperationsPath + "/operation-a":
			_, _ = io.WriteString(response, `{"operation_id":"operation-a","session":"session-gone","tool":"set_range","execution_state":"unknown","mutation_outcome":"unknown","recovery":{"state":"unavailable","reason":"snapshot_not_registered"},"retry_safe":false,"result_available":false,"result_expired":false}`)
		default:
			http.NotFound(response, request)
		}
	}))
	defer server.Close()
	connection := newTestClientConnection(t, server)
	mcpClient := connectConnectionTestClient(t, map[string]mcp.ToolHandler{
		"get_operation_status": connection.OperationStatusHandler(),
	})
	result := callConnectionTool(t, mcpClient, "get_operation_status", map[string]any{"operation_id": "operation-a"})
	assertConnectionToolSuccess(t, result)
	structured, ok := result.StructuredContent.(map[string]any)
	if !ok || structured["session"] != "session-gone" || structured["execution_state"] != "unknown" {
		t.Fatalf("operation status = %#v", result.StructuredContent)
	}
}

func TestClientConnectionKeepsSelectionsIndependentAndFixesAcceptedTarget(t *testing.T) {
	harness := newConnectionRelayHarness()
	server := httptest.NewTLSServer(harness)
	defer server.Close()
	first, err := NewClientConnection(RelayClientConfig{Endpoint: server.URL, BearerSecret: "secret", ClientLabel: "codex", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewClientConnection(RelayClientConfig{Endpoint: server.URL, BearerSecret: "secret", ClientLabel: "claude-code", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}

	firstProxy, err := first.Handler("get_selection")
	if err != nil {
		t.Fatal(err)
	}
	secondProxy, err := second.Handler("get_selection")
	if err != nil {
		t.Fatal(err)
	}
	firstMCP := connectConnectionTestClient(t, map[string]mcp.ToolHandler{
		"switch_workbook": first.SwitchWorkbookHandler(), "get_selection": firstProxy,
	})
	secondMCP := connectConnectionTestClient(t, map[string]mcp.ToolHandler{
		"switch_workbook": second.SwitchWorkbookHandler(), "get_selection": secondProxy,
	})

	unselected := callConnectionTool(t, firstMCP, "get_selection", map[string]any{})
	assertConnectionToolError(t, unselected, "WORKBOOK_NOT_CONNECTED")
	if reason := mcpErrorReason(unselected.StructuredContent); reason != "workbook_not_selected" {
		t.Fatalf("unselected reason = %q", reason)
	}
	if harness.registrationCount() != 0 {
		t.Fatal("ambiguous call registered before resolving a target")
	}
	assertConnectionToolSuccess(t, callConnectionTool(t, firstMCP, "switch_workbook", map[string]any{"session": "session-a"}))
	assertConnectionToolSuccess(t, callConnectionTool(t, firstMCP, "get_selection", map[string]any{"session": "session-b"}))
	assertConnectionToolSuccess(t, callConnectionTool(t, firstMCP, "get_selection", map[string]any{}))
	firstCommands := harness.commandsSnapshot()
	if len(firstCommands) != 2 || firstCommands[0].session != "session-b" || firstCommands[1].session != "session-a" || firstCommands[0].clientID != firstCommands[1].clientID {
		t.Fatalf("explicit override changed selection or identity: %+v", firstCommands)
	}

	assertConnectionToolError(t, callConnectionTool(t, secondMCP, "get_selection", map[string]any{}), "WORKBOOK_NOT_CONNECTED")
	assertConnectionToolSuccess(t, callConnectionTool(t, secondMCP, "switch_workbook", map[string]any{"session": "session-b"}))
	assertConnectionToolSuccess(t, callConnectionTool(t, firstMCP, "get_selection", map[string]any{}))
	assertConnectionToolSuccess(t, callConnectionTool(t, secondMCP, "get_selection", map[string]any{}))
	commands := harness.commandsSnapshot()
	firstCurrent, secondCurrent := commands[len(commands)-2], commands[len(commands)-1]
	if firstCurrent.session != "session-a" || secondCurrent.session != "session-b" || firstCurrent.clientID == secondCurrent.clientID || harness.registrationCount() != 2 {
		t.Fatalf("connection-local selections = first %+v second %+v registrations=%d", firstCurrent, secondCurrent, harness.registrationCount())
	}

	unknown := callConnectionTool(t, firstMCP, "switch_workbook", map[string]any{"session": "missing"})
	assertConnectionToolError(t, unknown, "WORKBOOK_NOT_CONNECTED")
	if reason := mcpErrorReason(unknown.StructuredContent); reason != "workbook_unknown" {
		t.Fatalf("unknown reason = %q", reason)
	}
	assertConnectionToolSuccess(t, callConnectionTool(t, firstMCP, "get_selection", map[string]any{}))
	if current := harness.lastCommand(); current.session != "session-a" {
		t.Fatalf("failed switch changed selection: %+v", current)
	}

	entered, release := harness.blockNextCommand()
	type acceptedOutcome struct {
		result *mcp.CallToolResult
		err    error
	}
	accepted := make(chan acceptedOutcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		result, err := firstMCP.CallTool(ctx, &mcp.CallToolParams{Name: "get_selection", Arguments: map[string]any{}})
		accepted <- acceptedOutcome{result: result, err: err}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("accepted command did not reach relay")
	}
	assertConnectionToolSuccess(t, callConnectionTool(t, firstMCP, "switch_workbook", map[string]any{"session": "session-b"}))
	close(release)
	outcome := <-accepted
	if outcome.err != nil {
		t.Fatal(outcome.err)
	}
	assertConnectionToolSuccess(t, outcome.result)
	if fixed := harness.lastCommand(); fixed.session != "session-a" {
		t.Fatalf("switch retargeted accepted command: %+v", fixed)
	}
	assertConnectionToolSuccess(t, callConnectionTool(t, firstMCP, "get_selection", map[string]any{}))
	if current := harness.lastCommand(); current.session != "session-b" {
		t.Fatalf("subsequent command did not use new selection: %+v", current)
	}
}

// A disconnected target must fail as disconnected. It must never fall back to
// another connected workbook, not even when exactly one workbook remains.
func TestClientConnectionKeepsDisconnectedTargetFromRedirecting(t *testing.T) {
	harness := newConnectionRelayHarness()
	server := httptest.NewTLSServer(harness)
	defer server.Close()
	first := newTestClientConnection(t, server)
	second := newTestClientConnection(t, server)
	firstWrite, err := first.Handler("set_range")
	if err != nil {
		t.Fatal(err)
	}
	secondWrite, err := second.Handler("set_range")
	if err != nil {
		t.Fatal(err)
	}
	firstMCP := connectConnectionTestClient(t, map[string]mcp.ToolHandler{
		"switch_workbook": first.SwitchWorkbookHandler(), "set_range": firstWrite,
	})
	secondMCP := connectConnectionTestClient(t, map[string]mcp.ToolHandler{
		"switch_workbook": second.SwitchWorkbookHandler(), "set_range": secondWrite,
	})

	assertConnectionToolSuccess(t, callConnectionTool(t, firstMCP, "switch_workbook", map[string]any{"session": "session-a"}))
	assertConnectionToolSuccess(t, callConnectionTool(t, secondMCP, "switch_workbook", map[string]any{"session": "session-b"}))
	assertConnectionToolSuccess(t, callConnectionTool(t, firstMCP, "set_range", writeArguments("op-a-1", "")))
	assertConnectionToolSuccess(t, callConnectionTool(t, secondMCP, "set_range", writeArguments("op-b-1", "")))
	if commands := harness.commandsSnapshot(); len(commands) != 2 ||
		commands[0].session != "session-a" || commands[0].operationID != "op-a-1" ||
		commands[1].session != "session-b" || commands[1].operationID != "op-b-1" {
		t.Fatalf("independent writes addressed the wrong workbooks: %+v", harness.commandsSnapshot())
	}

	harness.disconnect("session-a")
	assertConnectionToolError(t, callConnectionTool(t, firstMCP, "set_range", writeArguments("op-a-2", "")), "SESSION_DISCONNECTED")
	if last := harness.lastCommand(); last.session != "session-a" || last.operationID != "op-a-2" {
		t.Fatalf("disconnected target was redirected: %+v", last)
	}
	assertConnectionToolSuccess(t, callConnectionTool(t, secondMCP, "set_range", writeArguments("op-b-2", "")))
	if last := harness.lastCommand(); last.session != "session-b" {
		t.Fatalf("the other client lost its workbook: %+v", last)
	}

	// session-b is now the only connected workbook; the first client must still
	// refuse rather than inherit it.
	assertConnectionToolError(t, callConnectionTool(t, firstMCP, "set_range", writeArguments("op-a-3", "")), "SESSION_DISCONNECTED")
	if last := harness.lastCommand(); last.session != "session-a" {
		t.Fatalf("sole remaining workbook was inherited implicitly: %+v", last)
	}

	// Reaching the connected workbook stays possible only explicitly, and that
	// override must not repair or replace the stored selection.
	assertConnectionToolSuccess(t, callConnectionTool(t, firstMCP, "set_range", writeArguments("op-a-4", "session-b")))
	assertConnectionToolError(t, callConnectionTool(t, firstMCP, "set_range", writeArguments("op-a-5", "")), "SESSION_DISCONNECTED")
	if last := harness.lastCommand(); last.session != "session-a" {
		t.Fatalf("explicit override changed the stored selection: %+v", last)
	}

	// Re-selecting a disconnected workbook must fail and leave the selection as it was.
	assertConnectionToolError(t, callConnectionTool(t, firstMCP, "switch_workbook", map[string]any{"session": "session-a"}), "SESSION_DISCONNECTED")
	assertConnectionToolError(t, callConnectionTool(t, firstMCP, "set_range", writeArguments("op-a-6", "")), "SESSION_DISCONNECTED")
	if last := harness.lastCommand(); last.session != "session-a" {
		t.Fatalf("failed re-selection moved the target: %+v", last)
	}
}

func writeArguments(operationID, session string) map[string]any {
	arguments := map[string]any{
		"sheet":        "Revenue",
		"range":        "B10",
		"operation_id": operationID,
		"formulas":     []any{[]any{"=SUM(B2:B9)"}},
	}
	if session != "" {
		arguments["session"] = session
	}
	return arguments
}

func TestClientConnectionConfigurationRejectsCallerChosenIdentity(t *testing.T) {
	if _, err := NewClientConnection(RelayClientConfig{Endpoint: "https://localhost:3000", BearerSecret: "secret", ClientConnectionID: "caller-chosen"}); !errors.Is(err, ErrInvalidRelayClientConfig) {
		t.Fatalf("caller-chosen identity error = %v", err)
	}
}

type connectionRelayCommand struct {
	session     string
	clientID    string
	operationID string
}

type connectionRelayHarness struct {
	mu            sync.Mutex
	registrations int
	commands      []connectionRelayCommand
	disconnected  map[string]bool
	block         bool
	entered       chan struct{}
	release       chan struct{}
}

func newConnectionRelayHarness() *connectionRelayHarness {
	return &connectionRelayHarness{disconnected: map[string]bool{}}
}

func (harness *connectionRelayHarness) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	if request.Header.Get("Authorization") != "Bearer secret" {
		response.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case request.Method == http.MethodPost && request.URL.Path == relay.ClientsPath:
		harness.mu.Lock()
		harness.registrations++
		identifier := fmt.Sprintf("client-%d", harness.registrations)
		harness.mu.Unlock()
		_, _ = fmt.Fprintf(response, `{"version":"1.0.0","client_connection_id":%q}`, identifier)
	case request.Method == http.MethodGet && strings.HasPrefix(request.URL.Path, relay.SessionsPath+"/"):
		session := strings.TrimPrefix(request.URL.Path, relay.SessionsPath+"/")
		if session != "session-a" && session != "session-b" {
			response.WriteHeader(http.StatusNotFound)
			return
		}
		if harness.isDisconnected(session) {
			response.WriteHeader(http.StatusGone)
			return
		}
		_, _ = fmt.Fprintf(response, `{"version":"1.0.0","workbook":{"session":%q,"name":%q,"active_sheet":"Sheet1"}}`, session, strings.ToUpper(session)+".xlsx")
	case request.Method == http.MethodPost && request.URL.Path == relay.CommandsPath:
		var command map[string]json.RawMessage
		if err := json.NewDecoder(request.Body).Decode(&command); err != nil {
			response.WriteHeader(http.StatusBadRequest)
			return
		}
		entry := connectionRelayCommand{
			session:     rawString(command["session"]),
			clientID:    rawString(command["client_connection_id"]),
			operationID: rawString(command["operation_id"]),
		}
		harness.mu.Lock()
		harness.commands = append(harness.commands, entry)
		block, entered, release := harness.block, harness.entered, harness.release
		harness.block = false
		harness.mu.Unlock()
		if block {
			close(entered)
			<-release
		}
		if harness.isDisconnected(entry.session) {
			response.WriteHeader(http.StatusGone)
			return
		}
		result := map[string]any{
			"version": "1.0.0", "id": rawString(command["id"]), "session": entry.session,
			"nonce": rawString(command["nonce"]), "delivery_id": rawString(command["delivery_id"]),
			"ok": true, "result": map[string]any{"session": entry.session},
		}
		if entry.operationID != "" {
			result["result"] = map[string]any{
				"success": true, "scope": "range", "sheet": "Revenue", "affected_range": "B10",
				"summary": "Updated Revenue!B10", "restore_supported": false,
			}
			result["operation_id"] = entry.operationID
			result["execution_state"] = "succeeded"
			result["mutation_outcome"] = "applied"
			result["recovery"] = map[string]any{"state": "unavailable", "reason": "snapshots are not implemented yet"}
			result["retry_safe"] = false
		}
		_ = json.NewEncoder(response).Encode(result)
	default:
		http.NotFound(response, request)
	}
}

// disconnect makes one workbook session behave like a closed workbook without
// affecting any other session the relay still serves.
func (harness *connectionRelayHarness) disconnect(session string) {
	harness.mu.Lock()
	defer harness.mu.Unlock()
	harness.disconnected[session] = true
}

func (harness *connectionRelayHarness) isDisconnected(session string) bool {
	harness.mu.Lock()
	defer harness.mu.Unlock()
	return harness.disconnected[session]
}

func (harness *connectionRelayHarness) registrationCount() int {
	harness.mu.Lock()
	defer harness.mu.Unlock()
	return harness.registrations
}

func (harness *connectionRelayHarness) commandsSnapshot() []connectionRelayCommand {
	harness.mu.Lock()
	defer harness.mu.Unlock()
	return append([]connectionRelayCommand(nil), harness.commands...)
}

func (harness *connectionRelayHarness) lastCommand() connectionRelayCommand {
	commands := harness.commandsSnapshot()
	return commands[len(commands)-1]
}

func (harness *connectionRelayHarness) blockNextCommand() (<-chan struct{}, chan struct{}) {
	harness.mu.Lock()
	defer harness.mu.Unlock()
	harness.block = true
	harness.entered = make(chan struct{})
	harness.release = make(chan struct{})
	return harness.entered, harness.release
}

func newTestClientConnection(t *testing.T, server *httptest.Server) *ClientConnection {
	t.Helper()
	connection, err := NewClientConnection(RelayClientConfig{
		Endpoint: server.URL, BearerSecret: "secret", HTTPClient: server.Client(),
		Random: bytes.NewReader(bytes.Repeat([]byte{0x41}, 30*relayIdentifierBytes)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return connection
}

func connectConnectionTestClient(t *testing.T, handlers map[string]mcp.ToolHandler) *mcp.ClientSession {
	t.Helper()
	runtime, err := NewServer(ServerConfig{Handlers: handlers})
	if err != nil {
		t.Fatal(err)
	}
	return connectTestClient(t, runtime.sdk)
}

func callConnectionTool(t *testing.T, client *mcp.ClientSession, name string, arguments map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return result
}

func assertConnectionToolSuccess(t *testing.T, result *mcp.CallToolResult) {
	t.Helper()
	if result == nil || result.IsError {
		t.Fatalf("tool result = %+v, want success", result)
	}
}

func assertConnectionToolError(t *testing.T, result *mcp.CallToolResult, code string) {
	t.Helper()
	if result == nil || !result.IsError || mcpErrorCode(result.StructuredContent) != code {
		t.Fatalf("tool result = %+v, want %s", result, code)
	}
}
