package sessions

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

func TestRealSSEClientDisconnectReconnectAndReplayPolicy(t *testing.T) {
	registry, clock := newTestRegistry(t, 4)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	handler, err := relay.NewTransportHTTPHandler(relay.TransportHTTPConfig{
		Backend:           TransportBackend{Registry: registry},
		BearerValidator:   relay.BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" }),
		HeartbeatInterval: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	assertTransportRoutingBoundary(t, server)

	readCorrelation := relay.Correlation{
		RequestID: "read-a", SessionID: "session-a", Nonce: "nonce-read-a", DeliveryID: "delivery-read-a",
	}
	readPayload := []byte(`{"version":"1.0.0","id":"read-a","session":"session-a","tool":"get_selection","arguments":{},"nonce":"nonce-read-a","delivery_id":"delivery-read-a"}`)
	readHandle, err := registry.Enqueue(Request{
		Correlation: readCorrelation,
		Kind:        relay.KindRead,
		Payload:     readPayload,
		Tool:        "get_selection",
		Arguments:   json.RawMessage(`{}`),
		Deadline:    clock.Now().Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}

	first, cancelFirst := openLiveSSE(t, server, "session-a", "connection-a")
	assertLiveSSEControl(t, first.reader, "ready")
	firstCommand := readLiveSSE(t, first.reader)
	if firstCommand.event != "command" || firstCommand.id != "delivery-read-a" || protocol.ValidateCommand(firstCommand.data) != nil {
		t.Fatalf("first command = %+v", firstCommand)
	}
	first.close()
	cancelFirst()
	waitForConnectionState(t, registry, false, "connection-a")

	if err := registry.Reconnect(workbook("session-a", "connection-b")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(5 * time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}

	second, cancelSecond := openLiveSSE(t, server, "session-a", "connection-b")
	assertLiveSSEControl(t, second.reader, "ready")
	replayed := readLiveSSE(t, second.reader)
	if replayed.event != "command" || replayed.id == firstCommand.id {
		t.Fatalf("replayed command = %+v, first id %q", replayed, firstCommand.id)
	}
	if err := protocol.ValidateCommand(replayed.data); err != nil {
		t.Fatalf("replayed command validation: %v", err)
	}
	var replayEnvelope struct {
		ID         relay.RequestID  `json:"id"`
		Session    relay.SessionID  `json:"session"`
		Nonce      relay.Nonce      `json:"nonce"`
		DeliveryID relay.DeliveryID `json:"delivery_id"`
	}
	if err := json.Unmarshal(replayed.data, &replayEnvelope); err != nil {
		t.Fatal(err)
	}
	replayedCorrelation := relay.Correlation{
		RequestID: replayEnvelope.ID, SessionID: replayEnvelope.Session, Nonce: replayEnvelope.Nonce, DeliveryID: replayEnvelope.DeliveryID,
	}

	staleStatus := postLiveJSON(t, server, relay.AcknowledgementsPath, correlationJSON(readCorrelation))
	if staleStatus != http.StatusConflict {
		t.Fatalf("stale acknowledgement status = %d, want 409", staleStatus)
	}
	if status := postLiveJSON(t, server, relay.AcknowledgementsPath, correlationJSON(replayedCorrelation)); status != http.StatusNoContent {
		t.Fatalf("replayed acknowledgement status = %d, want 204", status)
	}
	readResult := `{"version":"1.0.0","id":"read-a","session":"session-a","nonce":"nonce-read-a","delivery_id":"` + string(replayedCorrelation.DeliveryID) + `","ok":true,"result":{"selection":"B10"}}`
	if status := postLiveJSON(t, server, relay.ResultsPath, readResult); status != http.StatusNoContent {
		t.Fatalf("read result status = %d, want 204", status)
	}
	result, err := readHandle.Wait(context.Background())
	if err != nil || protocol.ValidateResult(result.Payload) != nil {
		t.Fatalf("read result = (%s, %v)", result.Payload, err)
	}

	second.close()
	cancelSecond()
	waitForConnectionState(t, registry, false, "connection-b")
	if err := registry.Reconnect(workbook("session-a", "connection-c")); err != nil {
		t.Fatal(err)
	}

	mutationCorrelation := relay.Correlation{
		RequestID: "write-a", SessionID: "session-a", Nonce: "nonce-write-a", DeliveryID: "delivery-write-a", OperationID: "operation-write-a",
	}
	mutationPayload := []byte(`{"version":"1.0.0","id":"write-a","session":"session-a","tool":"set_range","arguments":{"operation_id":"operation-write-a","sheet":"Sheet1","range":"B10","values":[[10]]},"nonce":"nonce-write-a","delivery_id":"delivery-write-a","operation_id":"operation-write-a"}`)
	if _, err := registry.Enqueue(Request{
		Correlation: mutationCorrelation,
		Kind:        relay.KindMutation,
		Payload:     mutationPayload,
		Tool:        "set_range",
		Arguments:   json.RawMessage(`{"operation_id":"operation-write-a","sheet":"Sheet1","range":"B10","values":[[10]]}`),
		Recovery:    operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered),
		Deadline:    clock.Now().Add(time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	third, cancelThird := openLiveSSE(t, server, "session-a", "connection-c")
	assertLiveSSEControl(t, third.reader, "ready")
	mutation := readLiveSSE(t, third.reader)
	if mutation.event != "command" || mutation.id != "delivery-write-a" || protocol.ValidateCommand(mutation.data) != nil {
		t.Fatalf("mutation command = %+v", mutation)
	}
	third.close()
	cancelThird()
	waitForConnectionState(t, registry, false, "connection-c")
	if err := registry.Reconnect(workbook("session-a", "connection-d")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(5 * time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	snapshots := registry.Sessions()
	if len(snapshots) != 1 || snapshots[0].Queued != 0 {
		t.Fatalf("possibly dispatched mutation was replayed: %+v", snapshots)
	}
}

func TestPartialFailureResultIsDurablyAcceptedAsTerminalWithReadyRecovery(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	handler, err := relay.NewTransportHTTPHandler(relay.TransportHTTPConfig{
		Backend:         TransportBackend{Registry: registry},
		BearerValidator: relay.BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" }),
	})
	if err != nil {
		t.Fatal(err)
	}
	correlation := relay.Correlation{
		RequestID: "request-partial", SessionID: "session-a", Nonce: "nonce-partial",
		DeliveryID: "delivery-partial", OperationID: "operation-partial",
	}
	handle, err := registry.Enqueue(Request{
		Correlation: correlation, Kind: relay.KindMutation, Tool: "set_range",
		Arguments: json.RawMessage(`{"operation_id":"operation-partial","sheet":"Sheet1","range":"C10","values":[[123]],"number_formats":[["0.00"]]}`),
		Payload:   json.RawMessage(`{"version":"1.0.0","id":"request-partial","session":"session-a","tool":"set_range","arguments":{"operation_id":"operation-partial","sheet":"Sheet1","range":"C10","values":[[123]],"number_formats":[["0.00"]]},"nonce":"nonce-partial","delivery_id":"delivery-partial","operation_id":"operation-partial"}`),
		Recovery:  operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered),
		Deadline:  clock.Now().Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	const token = "restore-v1.payload.signature"
	if err := registry.RegisterRecoverySnapshot(correlation, "connection-a", testRecoverySnapshot("snapshot-partial", token)); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterRecoveryBaseline(correlation, "connection-a", testRecoveryBaseline("snapshot-partial", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")); err != nil {
		t.Fatal(err)
	}
	result := `{"version":"1.0.0","id":"request-partial","session":"session-a","nonce":"nonce-partial","delivery_id":"delivery-partial","operation_id":"operation-partial","ok":false,"error":{"code":"OFFICEJS_ERROR","message":"formatting failed after values sync"},"execution_state":"failed","mutation_outcome":"unknown","recovery":{"state":"ready","snapshot_id":"snapshot-partial","restore_token":"` + token + `"},"retry_safe":false}`
	request := httptest.NewRequest(http.MethodPost, relay.ResultsPath, strings.NewReader(result))
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("partial failure result status = %d body %q, want 204", response.Code, response.Body.String())
	}
	completed, err := handle.Wait(context.Background())
	if err != nil || protocol.ValidateResult(completed.Payload) != nil {
		t.Fatalf("partial failure wait = (%s, %v)", completed.Payload, err)
	}
	status, err := registry.OperationStatus(correlation.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Dispatch != operations.DispatchTerminal || status.Record.Execution != relay.ExecutionFailed || status.Record.Outcome != relay.MutationUnknown || status.Record.Recovery != (operations.Recovery{State: "ready", SnapshotID: "snapshot-partial", RestoreToken: token}) || !status.ResultAvailable {
		t.Fatalf("partial failure durable status = %+v", status)
	}
}

type liveSSEStream struct {
	reader *bufio.Reader
	body   io.ReadCloser
}

func (stream liveSSEStream) close() {
	_ = stream.body.Close()
}

func openLiveSSE(t *testing.T, server *httptest.Server, sessionID, connectionID string) (liveSSEStream, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+relay.EventsPath+"?session="+sessionID+"&connection_id="+connectionID, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer secret")
	response, err := server.Client().Do(request)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		cancel()
		t.Fatalf("open SSE status = %d, want 200", response.StatusCode)
	}
	return liveSSEStream{reader: bufio.NewReader(response.Body), body: response.Body}, cancel
}

type liveSSEEvent struct {
	id    string
	event string
	data  []byte
}

func readLiveSSE(t *testing.T, reader *bufio.Reader) liveSSEEvent {
	t.Helper()
	var event liveSSEEvent
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read live SSE event: %v", err)
		}
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if line == "" {
			return event
		}
		switch {
		case strings.HasPrefix(line, "id: "):
			event.id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			event.event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			event.data = []byte(strings.TrimPrefix(line, "data: "))
		}
	}
}

func assertLiveSSEControl(t *testing.T, reader *bufio.Reader, kind string) {
	t.Helper()
	event := readLiveSSE(t, reader)
	if event.event != kind || event.id != "" || protocol.ValidateStreamControl(event.data) != nil {
		t.Fatalf("%s event = %+v", kind, event)
	}
}

func postLiveJSON(t *testing.T, server *httptest.Server, path, body string) int {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	return response.StatusCode
}

func correlationJSON(correlation relay.Correlation) string {
	value := map[string]string{
		"version":     protocol.CurrentVersion,
		"id":          string(correlation.RequestID),
		"session":     string(correlation.SessionID),
		"nonce":       string(correlation.Nonce),
		"delivery_id": string(correlation.DeliveryID),
	}
	if correlation.OperationID != "" {
		value["operation_id"] = string(correlation.OperationID)
	}
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func waitForConnectionState(t *testing.T, registry *Registry, connected bool, connectionID ConnectionID) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		snapshots := registry.Sessions()
		if len(snapshots) == 1 && snapshots[0].Connected == connected && snapshots[0].Workbook.ConnectionID == connectionID {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("session did not reach connected=%t for %s: %+v", connected, connectionID, registry.Sessions())
}

func assertTransportRoutingBoundary(t *testing.T, server *httptest.Server) {
	t.Helper()
	testCases := map[string]struct {
		method string
		target string
		token  string
		status int
	}{
		"missing bearer": {
			method: http.MethodGet,
			target: server.URL + relay.EventsPath + "?session=session-a&connection_id=connection-a",
			status: http.StatusUnauthorized,
		},
		"wrong bearer": {
			method: http.MethodGet,
			target: server.URL + relay.EventsPath + "?session=session-a&connection_id=connection-a&token=secret",
			token:  "wrong",
			status: http.StatusUnauthorized,
		},
		"wrong route": {
			method: http.MethodGet,
			target: server.URL + relay.EventsPath + "/?session=session-a&connection_id=connection-a",
			token:  "secret",
			status: http.StatusNotFound,
		},
		"extra identity field": {
			method: http.MethodGet,
			target: server.URL + relay.EventsPath + "?session=session-a&connection_id=connection-a&extra=value",
			token:  "secret",
			status: http.StatusBadRequest,
		},
		"wrong method": {
			method: http.MethodPost,
			target: server.URL + relay.EventsPath + "?session=session-a&connection_id=connection-a",
			token:  "secret",
			status: http.StatusMethodNotAllowed,
		},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			request, err := http.NewRequest(testCase.method, testCase.target, nil)
			if err != nil {
				t.Fatal(err)
			}
			if testCase.token != "" {
				request.Header.Set("Authorization", "Bearer "+testCase.token)
			}
			response, err := server.Client().Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != testCase.status {
				t.Fatalf("status = %d, want %d", response.StatusCode, testCase.status)
			}
		})
	}
}
