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
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/sessions"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRelayClientProxyReturnsValidatedStructuredResult(t *testing.T) {
	var calls atomic.Int32
	var received map[string]json.RawMessage
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		if request.Method != http.MethodPost || request.URL.Path != relay.CommandsPath || request.Header.Get("Authorization") != "Bearer pair-secret" || request.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request = %s %s headers %v", request.Method, request.URL.Path, request.Header)
		}
		body, err := io.ReadAll(request.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if err := json.Unmarshal(body, &received); err != nil {
			t.Error(err)
			return
		}
		result := map[string]any{
			"version":     "1.0.0",
			"id":          rawString(received["id"]),
			"session":     rawString(received["session"]),
			"nonce":       rawString(received["nonce"]),
			"delivery_id": rawString(received["delivery_id"]),
			"ok":          true,
			"result":      map[string]any{"value": 7},
		}
		response.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(response).Encode(result)
	}))
	t.Cleanup(server.Close)

	client := testRelayClient(t, server, bytes.Repeat([]byte{0x31}, 3*relayIdentifierBytes))
	handler, err := client.Handler("get_selection")
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewServer(ServerConfig{Handlers: map[string]mcp.ToolHandler{"get_selection": handler}})
	if err != nil {
		t.Fatal(err)
	}
	mcpClient := connectTestClient(t, runtime.sdk)

	result, err := mcpClient.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "get_selection",
		Arguments: map[string]any{"session": "session-a"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("result is error: %+v", result)
	}
	structured, ok := result.StructuredContent.(map[string]any)
	if !ok || structured["ok"] != true {
		t.Fatalf("structured result = %#v", result.StructuredContent)
	}
	if calls.Load() != 1 || rawString(received["client_connection_id"]) != "client-a" || rawString(received["session"]) != "session-a" {
		t.Fatalf("relay command = %+v calls=%d", received, calls.Load())
	}
	if _, present := received["operation_id"]; present {
		t.Fatalf("read command unexpectedly has operation id: %+v", received)
	}

	result, err = mcpClient.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_selection", Arguments: map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || mcpErrorCode(result.StructuredContent) != "WORKBOOK_NOT_CONNECTED" || mcpErrorReason(result.StructuredContent) != "workbook_not_selected" || calls.Load() != 1 {
		t.Fatalf("missing explicit session result = %+v calls=%d", result, calls.Load())
	}
}

func TestRelayClientListsWorkbooksThroughMCP(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != relay.SessionsPath || request.Header.Get("Authorization") != "Bearer pair-secret" {
			t.Errorf("request = %s %s headers %v", request.Method, request.URL.Path, request.Header)
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(response, `{"version":"1.0.0","sessions":[{"session":"session-a","name":"A.xlsx","active_sheet":"Sheet1"}]}`)
	}))
	defer server.Close()
	client := testRelayClient(t, server, bytes.Repeat([]byte{0x32}, 3*relayIdentifierBytes))
	runtime, err := NewServer(ServerConfig{Handlers: map[string]mcp.ToolHandler{"list_workbooks": client.ListWorkbooksHandler()}})
	if err != nil {
		t.Fatal(err)
	}
	mcpClient := connectTestClient(t, runtime.sdk)
	result, err := mcpClient.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_workbooks"})
	if err != nil {
		t.Fatal(err)
	}
	structured, ok := result.StructuredContent.(map[string]any)
	if !ok || result.IsError || structured["version"] != "1.0.0" {
		t.Fatalf("list result = %+v", result)
	}
	sessionsList, ok := structured["sessions"].([]any)
	if !ok || len(sessionsList) != 1 {
		t.Fatalf("sessions = %#v", structured["sessions"])
	}
}

func TestRelayClientReadsOperationStatusAndMapsMissingOperation(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.Header.Get("Authorization") != "Bearer pair-secret" {
			t.Errorf("request = %s %s headers %v", request.Method, request.URL.Path, request.Header)
		}
		switch request.URL.Path {
		case relay.OperationsPath + "/operation-a":
			_, _ = io.WriteString(response, `{"operation_id":"operation-a","session":"session-a","tool":"set_range","execution_state":"unknown","mutation_outcome":"unknown","recovery":{"state":"pending","snapshot_id":"snapshot-a","restore_token":"signed-restore","reason":"baseline_pending"},"retry_safe":false,"result_available":false,"result_expired":false}`)
		case relay.OperationsPath + "/missing":
			http.NotFound(response, request)
		default:
			http.NotFound(response, request)
		}
	}))
	defer server.Close()
	client := testRelayClient(t, server, bytes.Repeat([]byte{0x42}, 3*relayIdentifierBytes))

	result, err := client.OperationStatus(context.Background(), "operation-a")
	if err != nil || result.IsError {
		t.Fatalf("operation status = %+v error=%v", result, err)
	}
	structured, ok := result.StructuredContent.(map[string]any)
	if !ok || structured["operation_id"] != "operation-a" || structured["execution_state"] != "unknown" {
		t.Fatalf("structured status = %#v", result.StructuredContent)
	}

	result, err = client.OperationStatus(context.Background(), "missing")
	if err != nil || !result.IsError || mcpErrorCode(result.StructuredContent) != "OPERATION_NOT_FOUND" {
		t.Fatalf("missing status = %+v error=%v", result, err)
	}
}

func TestRelayClientRejectsInvalidSessionListing(t *testing.T) {
	for name, body := range map[string]string{
		"unknown field":    `{"version":"1.0.0","sessions":[],"secret":"leak"}`,
		"wrong version":    `{"version":"2.0.0","sessions":[]}`,
		"duplicate ids":    `{"version":"1.0.0","sessions":[{"session":"session-a","name":"A.xlsx","active_sheet":"Sheet1"},{"session":"session-a","name":"B.xlsx","active_sheet":"Sheet2"}]}`,
		"missing metadata": `{"version":"1.0.0","sessions":[{"session":"session-a","name":"","active_sheet":"Sheet1"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(response, body)
			}))
			defer server.Close()
			client := testRelayClient(t, server, bytes.Repeat([]byte{0x33}, 3*relayIdentifierBytes))
			result, err := client.ListWorkbooks(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !result.IsError || mcpErrorCode(result.StructuredContent) != "OFFICEJS_ERROR" {
				t.Fatalf("result = %+v", result)
			}
		})
	}
}

func TestRelayClientCopiesOperationIDAndPreservesToolErrorEnvelope(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		var command map[string]json.RawMessage
		if err := json.NewDecoder(request.Body).Decode(&command); err != nil {
			t.Error(err)
			return
		}
		operationID := rawString(command["operation_id"])
		var arguments map[string]json.RawMessage
		_ = json.Unmarshal(command["arguments"], &arguments)
		if operationID != "operation-a" || rawString(arguments["operation_id"]) != operationID {
			t.Errorf("operation correlation = %q args %s", operationID, command["arguments"])
		}
		result := map[string]any{
			"version":          "1.0.0",
			"id":               rawString(command["id"]),
			"session":          rawString(command["session"]),
			"nonce":            rawString(command["nonce"]),
			"delivery_id":      rawString(command["delivery_id"]),
			"operation_id":     operationID,
			"ok":               false,
			"error":            map[string]any{"code": "RANGE_INVALID", "message": "invalid range"},
			"execution_state":  "failed",
			"mutation_outcome": "not_applied",
			"recovery":         map[string]any{"state": "unavailable", "reason": "snapshot_not_registered"},
			"retry_safe":       false,
		}
		_ = json.NewEncoder(response).Encode(result)
	}))
	t.Cleanup(server.Close)
	client := testRelayClient(t, server, bytes.Repeat([]byte{0x42}, 3*relayIdentifierBytes))
	result, err := client.Submit(context.Background(), "set_range", "session-a", json.RawMessage(`{"session":"session-a","operation_id":"operation-a","sheet":"Sheet1","range":"B10","values":[[1]]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || mcpErrorCode(result.StructuredContent) != "RANGE_INVALID" {
		t.Fatalf("tool error result = %+v", result)
	}
	structured := result.StructuredContent.(map[string]any)
	if structured["operation_id"] != "operation-a" || structured["mutation_outcome"] != "not_applied" {
		t.Fatalf("mutation metadata lost: %#v", structured)
	}
}

func TestRelayClientRejectsMismatchedOrOversizedResult(t *testing.T) {
	for name, responder := range map[string]http.HandlerFunc{
		"mismatched correlation": func(response http.ResponseWriter, request *http.Request) {
			var command map[string]json.RawMessage
			_ = json.NewDecoder(request.Body).Decode(&command)
			fmt.Fprintf(response, `{"version":"1.0.0","id":"other","session":%s,"nonce":%s,"delivery_id":%s,"ok":true,"result":{}}`, command["session"], command["nonce"], command["delivery_id"])
		},
		"oversized": func(response http.ResponseWriter, _ *http.Request) {
			_, _ = response.Write(bytes.Repeat([]byte("x"), 65))
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewTLSServer(responder)
			defer server.Close()
			limit := int64(1024)
			if name == "oversized" {
				limit = 64
			}
			client, err := NewRelayClient(RelayClientConfig{
				Endpoint: server.URL, BearerSecret: "secret", ClientConnectionID: "client-a",
				HTTPClient: server.Client(), Random: bytes.NewReader(bytes.Repeat([]byte{0x51}, 3*relayIdentifierBytes)), MaxResponseBytes: limit,
			})
			if err != nil {
				t.Fatal(err)
			}
			result, err := client.Submit(context.Background(), "get_selection", "session-a", json.RawMessage(`{"session":"session-a"}`))
			if err != nil {
				t.Fatal(err)
			}
			if !result.IsError || mcpErrorCode(result.StructuredContent) != "OFFICEJS_ERROR" {
				t.Fatalf("result = %+v", result)
			}
		})
	}
}

func TestRelayClientMapsHTTPFailuresWithoutFollowingRedirects(t *testing.T) {
	var redirectTargetCalls atomic.Int32
	redirectTarget := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirectTargetCalls.Add(1)
	}))
	defer redirectTarget.Close()
	testCases := map[string]struct {
		status   int
		location string
		code     string
		reason   string
	}{
		"missing":      {status: http.StatusNotFound, code: "WORKBOOK_NOT_CONNECTED", reason: "workbook_unknown"},
		"disconnected": {status: http.StatusGone, code: "SESSION_DISCONNECTED", reason: "workbook_disconnected"},
		"conflict":     {status: http.StatusConflict, code: "OPERATION_ID_CONFLICT"},
		"timeout":      {status: http.StatusGatewayTimeout, code: "TIMEOUT"},
		"unavailable":  {status: http.StatusServiceUnavailable, code: "WORKBOOK_NOT_CONNECTED", reason: "relay_unavailable"},
		"redirect":     {status: http.StatusTemporaryRedirect, location: redirectTarget.URL, code: "WORKBOOK_NOT_CONNECTED", reason: "relay_unavailable"},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
				if testCase.location != "" {
					response.Header().Set("Location", testCase.location)
				}
				response.WriteHeader(testCase.status)
			}))
			defer server.Close()
			client := testRelayClient(t, server, bytes.Repeat([]byte{0x61}, 3*relayIdentifierBytes))
			result, err := client.Submit(context.Background(), "get_selection", "session-a", json.RawMessage(`{"session":"session-a"}`))
			if err != nil {
				t.Fatal(err)
			}
			if !result.IsError || mcpErrorCode(result.StructuredContent) != testCase.code {
				t.Fatalf("result = %+v, want code %s", result, testCase.code)
			}
			if reason := mcpErrorReason(result.StructuredContent); reason != testCase.reason {
				t.Fatalf("reason = %q, want %q", reason, testCase.reason)
			}
		})
	}
	if redirectTargetCalls.Load() != 0 {
		t.Fatalf("redirect leaked request to target %d times", redirectTargetCalls.Load())
	}
}

func TestRelayClientConfigurationAndFormatting(t *testing.T) {
	testCases := map[string]RelayClientConfig{
		"empty":           {},
		"http":            {Endpoint: "http://127.0.0.1:3000", BearerSecret: "secret", ClientConnectionID: "client-a"},
		"external":        {Endpoint: "https://example.com:3000", BearerSecret: "secret", ClientConnectionID: "client-a"},
		"missing port":    {Endpoint: "https://localhost", BearerSecret: "secret", ClientConnectionID: "client-a"},
		"path":            {Endpoint: "https://localhost:3000/base", BearerSecret: "secret", ClientConnectionID: "client-a"},
		"missing secret":  {Endpoint: "https://localhost:3000", ClientConnectionID: "client-a"},
		"spaced secret":   {Endpoint: "https://localhost:3000", BearerSecret: "two words", ClientConnectionID: "client-a"},
		"invalid client":  {Endpoint: "https://localhost:3000", BearerSecret: "secret", ClientConnectionID: "../client"},
		"negative limit":  {Endpoint: "https://localhost:3000", BearerSecret: "secret", ClientConnectionID: "client-a", MaxResponseBytes: -1},
		"two authorizers": {Endpoint: "https://localhost:3000", BearerSecret: "secret", Authorizer: testRequestAuthorizer{}, ClientConnectionID: "client-a"},
	}
	for name, config := range testCases {
		t.Run(name, func(t *testing.T) {
			if _, err := NewRelayClient(config); !errors.Is(err, ErrInvalidRelayClientConfig) {
				t.Fatalf("NewRelayClient error = %v", err)
			}
		})
	}
	valid, err := NewRelayClient(RelayClientConfig{Endpoint: "https://localhost:3000", BearerSecret: "top-secret", ClientConnectionID: "client-a"})
	if err != nil {
		t.Fatal(err)
	}
	for _, formatted := range []string{fmt.Sprintf("%v", valid), fmt.Sprintf("%+v", valid), fmt.Sprintf("%#v", valid)} {
		if strings.Contains(formatted, "top-secret") || !strings.Contains(formatted, "REDACTED") {
			t.Fatalf("unsafe client formatting: %s", formatted)
		}
	}
	if _, err := valid.Handler("list_workbooks"); !errors.Is(err, ErrInvalidRelayClientConfig) {
		t.Fatalf("host-local handler error = %v", err)
	}
	if _, err := NewRelayClient(RelayClientConfig{Endpoint: "https://localhost:3000", Authorizer: testRequestAuthorizer{}, ClientConnectionID: "client-a"}); err != nil {
		t.Fatalf("delegated authorizer rejected: %v", err)
	}
}

type testRequestAuthorizer struct{}

func (testRequestAuthorizer) Authorize(request *http.Request) {
	request.Header.Set("Authorization", "Bearer delegated")
}

func TestRelayClientPropagatesCancellation(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		<-request.Context().Done()
	}))
	defer server.Close()
	client := testRelayClient(t, server, bytes.Repeat([]byte{0x71}, 3*relayIdentifierBytes))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Submit(ctx, "get_selection", "session-a", json.RawMessage(`{"session":"session-a"}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("Submit error = %v, want canceled", err)
	}
}

func TestRelayClientPreservesMutationTimeoutStateEndToEnd(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		dispatch  bool
		code      string
		execution string
		outcome   string
		retrySafe bool
	}{
		{name: "queued", code: "TIMEOUT", execution: "not_started", outcome: "not_applied", retrySafe: true},
		{name: "possibly dispatched", dispatch: true, code: "OPERATION_OUTCOME_UNKNOWN", execution: "unknown", outcome: "unknown"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			store, err := operations.Open(operations.Config{Directory: filepath.Join(t.TempDir(), "operations")})
			if err != nil {
				t.Fatal(err)
			}
			registry, err := sessions.NewRegistry(sessions.Config{OperationStore: store})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = registry.Close() })
			if err := registry.Register(sessions.Workbook{ID: "session-a", ConnectionID: "connection-a", Name: "A.xlsx", ActiveSheet: "Sheet1"}); err != nil {
				t.Fatal(err)
			}
			control, err := relay.NewControlHTTPHandler(relay.ControlHTTPConfig{
				Backend: sessions.ControlBackend{Registry: registry, CommandTimeout: 80 * time.Millisecond},
				BearerValidator: relay.BearerValidatorFunc(func(_ context.Context, token string) bool {
					return token == "pair-secret"
				}),
			})
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewTLSServer(control)
			defer server.Close()
			client := testRelayClient(t, server, bytes.Repeat([]byte{0x79}, 3*relayIdentifierBytes))
			handler, err := client.Handler("set_range")
			if err != nil {
				t.Fatal(err)
			}
			runtime, err := NewServer(ServerConfig{Handlers: map[string]mcp.ToolHandler{"set_range": handler}})
			if err != nil {
				t.Fatal(err)
			}
			mcpClient := connectTestClient(t, runtime.sdk)

			type callOutcome struct {
				result *mcp.CallToolResult
				err    error
			}
			done := make(chan callOutcome, 1)
			go func() {
				result, err := mcpClient.CallTool(context.Background(), &mcp.CallToolParams{
					Name: "set_range",
					Arguments: map[string]any{
						"session": "session-a", "operation_id": "operation-" + strings.ReplaceAll(testCase.name, " ", "-"),
						"sheet": "Sheet1", "range": "B10", "values": [][]any{{1}},
					},
				})
				done <- callOutcome{result: result, err: err}
			}()
			if testCase.dispatch {
				nextContext, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				if _, err := registry.Next(nextContext, "session-a", "connection-a"); err != nil {
					t.Fatal(err)
				}
			}
			call := <-done
			if call.err != nil {
				t.Fatal(call.err)
			}
			structured, ok := call.result.StructuredContent.(map[string]any)
			if !ok || !call.result.IsError {
				t.Fatalf("result = %+v", call.result)
			}
			if mcpErrorCode(structured) != testCase.code || structured["execution_state"] != testCase.execution || structured["mutation_outcome"] != testCase.outcome || structured["retry_safe"] != testCase.retrySafe {
				t.Fatalf("structured result = %#v", structured)
			}
			if structured["operation_id"] == nil || structured["recovery"] == nil {
				t.Fatalf("mutation metadata missing: %#v", structured)
			}
		})
	}
}

func TestRelayClientCallerCancellationAfterDispatchPersistsUnknown(t *testing.T) {
	store, err := operations.Open(operations.Config{Directory: filepath.Join(t.TempDir(), "operations")})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := sessions.NewRegistry(sessions.Config{OperationStore: store})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	if err := registry.Register(sessions.Workbook{ID: "session-a", ConnectionID: "connection-a", Name: "A.xlsx", ActiveSheet: "Sheet1"}); err != nil {
		t.Fatal(err)
	}
	control, err := relay.NewControlHTTPHandler(relay.ControlHTTPConfig{
		Backend: sessions.ControlBackend{Registry: registry, CommandTimeout: time.Second},
		BearerValidator: relay.BearerValidatorFunc(func(_ context.Context, token string) bool {
			return token == "pair-secret"
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(control)
	defer server.Close()
	client := testRelayClient(t, server, bytes.Repeat([]byte{0x7a}, 3*relayIdentifierBytes))
	ctx, cancel := context.WithCancel(context.Background())
	type callOutcome struct {
		result *mcp.CallToolResult
		err    error
	}
	done := make(chan callOutcome, 1)
	go func() {
		result, err := client.Submit(ctx, "set_range", "session-a", json.RawMessage(`{"session":"session-a","operation_id":"operation-cancelled","sheet":"Sheet1","range":"B10","values":[[1]]}`))
		done <- callOutcome{result: result, err: err}
	}()
	nextContext, stopNext := context.WithTimeout(context.Background(), time.Second)
	defer stopNext()
	if _, err := registry.Next(nextContext, "session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	cancel()
	call := <-done
	if !errors.Is(call.err, context.Canceled) || call.result != nil {
		t.Fatalf("cancelled call = (%+v, %v)", call.result, call.err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		status, err := registry.OperationStatus("operation-cancelled")
		if err != nil {
			t.Fatal(err)
		}
		if status.Record.Execution == relay.ExecutionUnknown {
			if status.Record.Outcome != relay.MutationUnknown {
				t.Fatalf("status = %+v", status.Record)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("operation remained %s after caller cancellation", status.Record.Execution)
		}
		time.Sleep(time.Millisecond)
	}
}

func testRelayClient(t *testing.T, server *httptest.Server, random []byte) *RelayClient {
	t.Helper()
	client, err := NewRelayClient(RelayClientConfig{
		Endpoint: server.URL, BearerSecret: "pair-secret", ClientConnectionID: "client-a",
		HTTPClient: server.Client(), Random: bytes.NewReader(random),
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func rawString(raw json.RawMessage) string {
	var value string
	_ = json.Unmarshal(raw, &value)
	return value
}

func mcpErrorCode(value any) string {
	structured, _ := value.(map[string]any)
	errorObject, _ := structured["error"].(map[string]any)
	code, _ := errorObject["code"].(string)
	return code
}

func mcpErrorReason(value any) string {
	structured, _ := value.(map[string]any)
	errorObject, _ := structured["error"].(map[string]any)
	details, _ := errorObject["details"].(map[string]any)
	reason, _ := details["reason"].(string)
	return reason
}

func TestMCPServerRunUsesProvidedPersistentTransport(t *testing.T) {
	runtime, err := NewServer(ServerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runtime.Run(ctx, serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "runtime-test", Version: "0.0.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Ping(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run error = %v", err)
		}
	case <-ctx.Done():
		t.Fatal("MCP server did not stop after client disconnect")
	}
	if err := (*Server)(nil).Run(context.Background(), serverTransport); err == nil {
		t.Fatal("nil server Run succeeded")
	}
}
