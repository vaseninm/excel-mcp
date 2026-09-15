package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"excel-mcp/internal/protocol"
)

type fakeControlBackend struct {
	mu          sync.Mutex
	sessions    []ControlSession
	submit      []CommandSubmission
	validateErr error
	result      []byte
	status      []byte
	statusErr   error
}

func (backend *fakeControlBackend) OperationStatus(context.Context, OperationID) ([]byte, error) {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	return append([]byte(nil), backend.status...), backend.statusErr
}

func (backend *fakeControlBackend) ListSessions(context.Context) ([]ControlSession, error) {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	return append([]ControlSession(nil), backend.sessions...), nil
}

func (backend *fakeControlBackend) ValidateSession(_ context.Context, sessionID SessionID) (ControlSession, error) {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if backend.validateErr != nil {
		return ControlSession{}, backend.validateErr
	}
	for _, session := range backend.sessions {
		if session.Session == sessionID {
			return session, nil
		}
	}
	return ControlSession{}, ErrTransportNotFound
}

func (backend *fakeControlBackend) SubmitCommand(_ context.Context, submission CommandSubmission) ([]byte, error) {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	backend.submit = append(backend.submit, submission)
	return append([]byte(nil), backend.result...), nil
}

func TestControlHTTPHandlerRequiresConfiguration(t *testing.T) {
	validator := BearerValidatorFunc(func(context.Context, string) bool { return true })
	backend := &fakeControlBackend{}
	for name, config := range map[string]ControlHTTPConfig{
		"missing backend":   {BearerValidator: validator},
		"missing validator": {Backend: backend},
		"negative limit":    {Backend: backend, BearerValidator: validator, MaxEnvelopeBytes: -1},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewControlHTTPHandler(config); !errors.Is(err, ErrInvalidTransportConfig) {
				t.Fatalf("NewControlHTTPHandler error = %v", err)
			}
		})
	}
}

func TestControlHTTPRegistersDistinctAuthenticatedClientConnections(t *testing.T) {
	random := append(bytes.Repeat([]byte{0x31}, clientConnectionIdentifierBytes), bytes.Repeat([]byte{0x32}, clientConnectionIdentifierBytes)...)
	handler, err := NewControlHTTPHandler(ControlHTTPConfig{
		Backend: &fakeControlBackend{}, Random: bytes.NewReader(random),
		BearerValidator: BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" }),
	})
	if err != nil {
		t.Fatal(err)
	}
	identifiers := make(map[string]struct{}, 2)
	for range 2 {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, controlRequest(http.MethodPost, ClientsPath, ""))
		if response.Code != http.StatusOK || protocol.ValidateClientRegistration(response.Body.Bytes()) != nil {
			t.Fatalf("registration = status %d body %q", response.Code, response.Body.String())
		}
		var registration struct {
			ClientConnectionID string `json:"client_connection_id"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &registration); err != nil {
			t.Fatal(err)
		}
		identifiers[registration.ClientConnectionID] = struct{}{}
	}
	if len(identifiers) != 2 {
		t.Fatalf("registration identifiers are not distinct: %+v", identifiers)
	}

	for name, request := range map[string]*http.Request{
		"unauthenticated": httptest.NewRequest(http.MethodPost, ClientsPath, nil),
		"wrong method":    controlRequest(http.MethodGet, ClientsPath, ""),
		"query":           controlRequest(http.MethodPost, ClientsPath+"?chosen=client-a", ""),
		"body":            controlRequest(http.MethodPost, ClientsPath, `{}`),
	} {
		t.Run(name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code < 400 {
				t.Fatalf("invalid registration status = %d body %q", response.Code, response.Body.String())
			}
		})
	}
}

func TestControlHTTPClientRegistrationFailsClosedOnRandomError(t *testing.T) {
	handler, err := NewControlHTTPHandler(ControlHTTPConfig{
		Backend: &fakeControlBackend{}, Random: failingControlRandom{},
		BearerValidator: BearerValidatorFunc(func(context.Context, string) bool { return true }),
	})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodPost, ClientsPath, ""))
	if response.Code != http.StatusServiceUnavailable || strings.Contains(response.Body.String(), "random") {
		t.Fatalf("random failure = status %d body %q", response.Code, response.Body.String())
	}
}

type failingControlRandom struct{}

func (failingControlRandom) Read([]byte) (int, error) { return 0, errors.New("random unavailable") }

func TestControlHTTPListsAndValidatesExplicitSessions(t *testing.T) {
	backend := &fakeControlBackend{sessions: []ControlSession{
		{Session: "session-b", Name: "B.xlsx", ActiveSheet: "Data"},
		{Session: "session-a", Name: "A.xlsx", ActiveSheet: "Sheet1"},
	}}
	handler := testControlHandler(t, backend)

	unauthenticated := httptest.NewRequest(http.MethodGet, SessionsPath, nil)
	unauthorizedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthorizedResponse, unauthenticated)
	if unauthorizedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", unauthorizedResponse.Code)
	}

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodGet, SessionsPath, ""))
	if response.Code != http.StatusOK {
		t.Fatalf("list status = %d body %q", response.Code, response.Body.String())
	}
	var listing struct {
		Version  string           `json:"version"`
		Sessions []ControlSession `json:"sessions"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if listing.Version != "1.0.0" || len(listing.Sessions) != 2 || listing.Sessions[0].Session != "session-a" || listing.Sessions[1].Session != "session-b" {
		t.Fatalf("listing = %+v", listing)
	}

	response = httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodGet, SessionsPath+"/session-b", ""))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"session":"session-b"`) {
		t.Fatalf("validation = %d %q", response.Code, response.Body.String())
	}

	response = httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodGet, SessionsPath+"/missing", ""))
	if response.Code != http.StatusNotFound {
		t.Fatalf("missing validation status = %d, want 404", response.Code)
	}

	backend.validateErr = ErrTransportDisconnected
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodGet, SessionsPath+"/session-b", ""))
	if response.Code != http.StatusGone {
		t.Fatalf("disconnected validation status = %d, want 410", response.Code)
	}
}

func TestControlHTTPMapsExpiredCommandToGatewayTimeout(t *testing.T) {
	expiredBackend := controlBackendFunc{
		submit: func(context.Context, CommandSubmission) ([]byte, error) {
			return nil, context.DeadlineExceeded
		},
	}
	handler := testControlHandler(t, expiredBackend)
	command := `{"version":"1.0.0","id":"request-a","session":"session-a","tool":"get_selection","arguments":{},"nonce":"nonce-a","delivery_id":"delivery-a","client_connection_id":"client-a"}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodPost, CommandsPath, command))
	if response.Code != http.StatusGatewayTimeout {
		t.Fatalf("expired command status = %d body %q, want 504", response.Code, response.Body.String())
	}
}

func TestControlHTTPReadsAuthenticatedDurableOperationStatus(t *testing.T) {
	backend := &fakeControlBackend{status: []byte(`{"operation_id":"operation-a","session":"session-a","tool":"set_range","execution_state":"succeeded","mutation_outcome":"applied","recovery":{"state":"ready","snapshot_id":"snapshot-a","restore_token":"signed-restore"},"retry_safe":false,"result_available":true,"result_expired":false,"result":{"success":true}}`)}
	handler := testControlHandler(t, backend)

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodGet, OperationsPath+"/operation-a", ""))
	if response.Code != http.StatusOK || protocol.ValidateOperationStatus(response.Body.Bytes()) != nil || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("operation status = %d headers=%v body=%q", response.Code, response.Header(), response.Body.String())
	}

	backend.statusErr = ErrTransportNotFound
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodGet, OperationsPath+"/missing", ""))
	if response.Code != http.StatusNotFound {
		t.Fatalf("missing operation = %d body=%q", response.Code, response.Body.String())
	}

	for name, request := range map[string]*http.Request{
		"unauthenticated": httptest.NewRequest(http.MethodGet, OperationsPath+"/operation-a", nil),
		"nested id":       controlRequest(http.MethodGet, OperationsPath+"/operation-a/extra", ""),
		"query":           controlRequest(http.MethodGet, OperationsPath+"/operation-a?fresh=true", ""),
		"wrong method":    controlRequest(http.MethodPost, OperationsPath+"/operation-a", ""),
	} {
		t.Run(name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code < 400 {
				t.Fatalf("invalid operation request = %d body=%q", response.Code, response.Body.String())
			}
		})
	}
}

func TestControlHTTPAcceptsOnlyExplicitCorrelatedCommandTargets(t *testing.T) {
	backend := &fakeControlBackend{sessions: []ControlSession{
		{Session: "session-a", Name: "A.xlsx", ActiveSheet: "Sheet1"},
		{Session: "session-b", Name: "B.xlsx", ActiveSheet: "Sheet1"},
	}}
	backend.result = []byte(`{"version":"1.0.0","id":"request-a","session":"session-b","nonce":"nonce-a","delivery_id":"delivery-a","ok":true,"result":{"value":1}}`)
	handler := testControlHandler(t, backend)
	command := `{"version":"1.0.0","id":"request-a","session":"session-b","tool":"get_selection","arguments":{"session":"session-b"},"nonce":"nonce-a","delivery_id":"delivery-a","client_connection_id":"client-a"}`

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodPost, CommandsPath, command))
	if response.Code != http.StatusOK {
		t.Fatalf("command status = %d body %q", response.Code, response.Body.String())
	}
	backend.mu.Lock()
	if len(backend.submit) != 1 {
		backend.mu.Unlock()
		t.Fatalf("submissions = %d, want 1", len(backend.submit))
	}
	submission := backend.submit[0]
	backend.mu.Unlock()
	if submission.Correlation.SessionID != "session-b" || submission.ClientConnectionID != "client-a" {
		t.Fatalf("submission = %+v", submission)
	}
	if strings.Contains(string(submission.Payload), "client_connection_id") {
		t.Fatalf("Add-in payload retained relay-only client id: %s", submission.Payload)
	}

	invalidCommands := map[string]string{
		"missing session":             strings.Replace(command, `"session":"session-b",`, "", 1),
		"mismatched argument session": strings.Replace(command, `"arguments":{"session":"session-b"}`, `"arguments":{"session":"session-a"}`, 1),
		"missing client id":           strings.Replace(command, `,"client_connection_id":"client-a"`, "", 1),
	}
	for name, invalid := range invalidCommands {
		t.Run(name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, controlRequest(http.MethodPost, CommandsPath, invalid))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body %q, want 400", response.Code, response.Body.String())
			}
		})
	}
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if len(backend.submit) != 1 {
		t.Fatalf("invalid commands reached backend; submissions = %d", len(backend.submit))
	}
}

func TestControlHTTPRejectsBackendResultForAnotherTarget(t *testing.T) {
	backend := &fakeControlBackend{
		result: []byte(`{"version":"1.0.0","id":"other","session":"session-a","nonce":"nonce-a","delivery_id":"delivery-a","ok":true,"result":{}}`),
	}
	handler := testControlHandler(t, backend)
	command := `{"version":"1.0.0","id":"request-a","session":"session-a","tool":"get_selection","arguments":{},"nonce":"nonce-a","delivery_id":"delivery-a","client_connection_id":"client-a"}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodPost, CommandsPath, command))
	if response.Code != http.StatusConflict {
		t.Fatalf("status = %d body %q, want 409", response.Code, response.Body.String())
	}
}

func testControlHandler(t *testing.T, backend ControlBackend) *ControlHTTPHandler {
	t.Helper()
	handler, err := NewControlHTTPHandler(ControlHTTPConfig{
		Backend: backend,
		BearerValidator: BearerValidatorFunc(func(_ context.Context, token string) bool {
			return token == "secret"
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func controlRequest(method, path, body string) *http.Request {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer secret")
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	return request
}

type controlBackendFunc struct {
	submit func(context.Context, CommandSubmission) ([]byte, error)
}

func (controlBackendFunc) ListSessions(context.Context) ([]ControlSession, error) {
	return nil, nil
}

func (controlBackendFunc) ValidateSession(context.Context, SessionID) (ControlSession, error) {
	return ControlSession{}, ErrTransportNotFound
}

func (controlBackendFunc) OperationStatus(context.Context, OperationID) ([]byte, error) {
	return nil, ErrTransportNotFound
}

func (backend controlBackendFunc) SubmitCommand(ctx context.Context, submission CommandSubmission) ([]byte, error) {
	return backend.submit(ctx, submission)
}
