package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"excel-mcp/internal/protocol"
)

type fakeTransportBackend struct {
	next       chan TransportDelivery
	ack        chan Correlation
	complete   chan fakeCompletion
	disconnect chan Correlation

	mu           sync.Mutex
	ackErr       error
	completeErr  error
	registration TransportRegistration
	registerErr  error
	resumeErr    error
	registered   []fakeRegistration
}

type fakeRegistration struct {
	credential   string
	connectionID string
	name         string
	activeSheet  string
}

type fakeCompletion struct {
	correlation Correlation
	completion  Completion
	payload     []byte
	recovery    TransportRecovery
}

func newFakeTransportBackend() *fakeTransportBackend {
	return &fakeTransportBackend{
		next:       make(chan TransportDelivery, 1),
		ack:        make(chan Correlation, 8),
		complete:   make(chan fakeCompletion, 8),
		disconnect: make(chan Correlation, 1),
	}
}

func (backend *fakeTransportBackend) RegisterSession(connectionID, name, activeSheet string) (TransportRegistration, error) {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	backend.registered = append(backend.registered, fakeRegistration{connectionID: connectionID, name: name, activeSheet: activeSheet})
	if backend.registerErr != nil {
		return TransportRegistration{}, backend.registerErr
	}
	return backend.registration, nil
}

func (backend *fakeTransportBackend) ResumeSession(credential, connectionID, name, activeSheet string) (TransportRegistration, error) {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	backend.registered = append(backend.registered, fakeRegistration{credential: credential, connectionID: connectionID, name: name, activeSheet: activeSheet})
	if backend.resumeErr != nil {
		return TransportRegistration{}, backend.resumeErr
	}
	resumed := backend.registration
	resumed.Resumed = true
	resumed.ResumeCredential = ""
	return resumed, nil
}

func (backend *fakeTransportBackend) registrations() []fakeRegistration {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	return append([]fakeRegistration(nil), backend.registered...)
}

func (backend *fakeTransportBackend) NextDelivery(ctx context.Context, _ SessionID, _ string) (TransportDelivery, error) {
	select {
	case delivery := <-backend.next:
		return delivery, nil
	case <-ctx.Done():
		return TransportDelivery{}, ctx.Err()
	}
}

func (backend *fakeTransportBackend) AcknowledgeDelivery(correlation Correlation) error {
	backend.mu.Lock()
	err := backend.ackErr
	backend.mu.Unlock()
	if err == nil {
		backend.ack <- correlation
	}
	return err
}

func (backend *fakeTransportBackend) CompleteDelivery(correlation Correlation, completion Completion, payload []byte, recovery TransportRecovery) (CompletionDisposition, error) {
	backend.mu.Lock()
	err := backend.completeErr
	backend.mu.Unlock()
	if err != nil {
		return "", err
	}
	backend.complete <- fakeCompletion{
		correlation: correlation,
		completion:  completion,
		payload:     append([]byte(nil), payload...),
		recovery:    recovery,
	}
	return CompletionApplied, nil
}

func (backend *fakeTransportBackend) DisconnectStream(sessionID SessionID, connectionID string) error {
	backend.disconnect <- Correlation{SessionID: sessionID, DeliveryID: DeliveryID(connectionID)}
	return nil
}

func TestTransportHTTPHandlerRequiresConfiguration(t *testing.T) {
	valid := BearerValidatorFunc(func(context.Context, string) bool { return true })
	backend := newFakeTransportBackend()
	for name, config := range map[string]TransportHTTPConfig{
		"missing backend":    {BearerValidator: valid},
		"missing validator":  {Backend: backend},
		"negative heartbeat": {Backend: backend, BearerValidator: valid, HeartbeatInterval: -time.Second},
		"negative limit":     {Backend: backend, BearerValidator: valid, MaxEnvelopeBytes: -1},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewTransportHTTPHandler(config); !errors.Is(err, ErrInvalidTransportConfig) {
				t.Fatalf("NewTransportHTTPHandler error = %v, want invalid config", err)
			}
		})
	}
}

func TestAcknowledgementEndpointAuthenticatesAndValidates(t *testing.T) {
	backend := newFakeTransportBackend()
	handler := testTransportHandler(t, backend, 8<<20)
	validBody := `{"version":"1.0.0","id":"request-a","session":"session-a","nonce":"nonce-a","delivery_id":"delivery-a"}`

	for name, authorization := range map[string]string{
		"missing": "",
		"wrong":   "Bearer wrong",
		"basic":   "Basic secret",
	} {
		t.Run(name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, AcknowledgementsPath+"?token=secret", strings.NewReader(validBody))
			request.Header.Set("Content-Type", "application/json")
			if authorization != "" {
				request.Header.Set("Authorization", authorization)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized || response.Header().Get("WWW-Authenticate") != "Bearer" {
				t.Fatalf("response = %d headers %v, want bearer 401", response.Code, response.Header())
			}
		})
	}

	request := authenticatedJSONRequest(http.MethodPost, AcknowledgementsPath, validBody)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("valid acknowledgement status = %d body %q", response.Code, response.Body.String())
	}
	want := Correlation{RequestID: "request-a", SessionID: "session-a", Nonce: "nonce-a", DeliveryID: "delivery-a"}
	if got := <-backend.ack; got != want {
		t.Fatalf("acknowledgement correlation = %+v, want %+v", got, want)
	}

	invalid := authenticatedJSONRequest(http.MethodPost, AcknowledgementsPath, strings.Replace(validBody, "1.0.0", "2.0.0", 1))
	invalidResponse := httptest.NewRecorder()
	handler.ServeHTTP(invalidResponse, invalid)
	if invalidResponse.Code != http.StatusBadRequest {
		t.Fatalf("unknown major status = %d, want 400", invalidResponse.Code)
	}
	select {
	case correlation := <-backend.ack:
		t.Fatalf("invalid acknowledgement reached backend: %+v", correlation)
	default:
	}

	backend.mu.Lock()
	backend.ackErr = ErrTransportConflict
	backend.mu.Unlock()
	conflictResponse := httptest.NewRecorder()
	handler.ServeHTTP(conflictResponse, authenticatedJSONRequest(http.MethodPost, AcknowledgementsPath, validBody))
	if conflictResponse.Code != http.StatusConflict {
		t.Fatalf("conflict status = %d, want 409", conflictResponse.Code)
	}
}

func TestResultEndpointCanonicalizesAndReturnsDurableACK(t *testing.T) {
	backend := newFakeTransportBackend()
	handler := testTransportHandler(t, backend, 8<<20)
	body := `{
		"ok":true,
		"version":"1.0.0",
		"result":{"values":[[1]]},
		"id":"request-a",
		"session":"session-a",
		"nonce":"nonce-a",
		"delivery_id":"delivery-a",
		"operation_id":"operation-a",
		"execution_state":"succeeded",
		"mutation_outcome":"applied",
		"recovery":{"restore_token":"signed-token","state":"ready","snapshot_id":"snapshot-a"},
		"retry_safe":false
	}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedJSONRequest(http.MethodPost, ResultsPath, body))
	if response.Code != http.StatusNoContent {
		t.Fatalf("result status = %d body %q", response.Code, response.Body.String())
	}
	accepted := <-backend.complete
	wantCorrelation := Correlation{RequestID: "request-a", SessionID: "session-a", Nonce: "nonce-a", DeliveryID: "delivery-a", OperationID: "operation-a"}
	if accepted.correlation != wantCorrelation {
		t.Fatalf("result correlation = %+v, want %+v", accepted.correlation, wantCorrelation)
	}
	if accepted.completion.Execution != ExecutionSucceeded || accepted.completion.Outcome != MutationApplied {
		t.Fatalf("completion = %+v", accepted.completion)
	}
	if accepted.completion.PayloadDigest != payloadDigest(accepted.payload) {
		t.Fatal("completion digest does not match canonical payload")
	}
	if accepted.recovery != (TransportRecovery{State: "ready", SnapshotID: "snapshot-a", RestoreToken: "signed-token"}) {
		t.Fatalf("recovery = %+v", accepted.recovery)
	}
	if strings.Contains(string(accepted.payload), "\n") {
		t.Fatalf("payload was not canonicalized: %q", accepted.payload)
	}
	if err := protocol.ValidateResult(accepted.payload); err != nil {
		t.Fatalf("canonical result no longer validates: %v", err)
	}

	readBody := `{"version":"1.0.0","id":"read-a","session":"session-a","nonce":"nonce-read","delivery_id":"delivery-read","ok":false,"error":{"code":"RANGE_INVALID","message":"bad range"}}`
	readResponse := httptest.NewRecorder()
	handler.ServeHTTP(readResponse, authenticatedJSONRequest(http.MethodPost, ResultsPath, readBody))
	if readResponse.Code != http.StatusNoContent {
		t.Fatalf("read error result status = %d", readResponse.Code)
	}
	read := <-backend.complete
	if read.completion.Execution != ExecutionFailed || read.completion.Outcome != MutationNotApplicable {
		t.Fatalf("read completion = %+v", read.completion)
	}

	backend.mu.Lock()
	backend.completeErr = ErrTransportUnavailable
	backend.mu.Unlock()
	unavailable := httptest.NewRecorder()
	handler.ServeHTTP(unavailable, authenticatedJSONRequest(http.MethodPost, ResultsPath, body))
	if unavailable.Code != http.StatusServiceUnavailable {
		t.Fatalf("backend unavailable status = %d, want 503", unavailable.Code)
	}
}

func TestTransportPOSTBoundaries(t *testing.T) {
	backend := newFakeTransportBackend()
	handler := testTransportHandler(t, backend, 32)
	valid := `{"version":"1.0.0","id":"request-a","session":"session-a","nonce":"nonce-a","delivery_id":"delivery-a"}`

	wrongType := httptest.NewRequest(http.MethodPost, AcknowledgementsPath, strings.NewReader(valid))
	wrongType.Header.Set("Authorization", "Bearer secret")
	wrongType.Header.Set("Content-Type", "text/plain")
	wrongTypeResponse := httptest.NewRecorder()
	handler.ServeHTTP(wrongTypeResponse, wrongType)
	if wrongTypeResponse.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("wrong content type status = %d, want 415", wrongTypeResponse.Code)
	}

	tooLarge := httptest.NewRecorder()
	handler.ServeHTTP(tooLarge, authenticatedJSONRequest(http.MethodPost, AcknowledgementsPath, valid))
	if tooLarge.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized envelope status = %d, want 413", tooLarge.Code)
	}

	wrongMethod := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, ResultsPath, nil)
	request.Header.Set("Authorization", "Bearer secret")
	handler.ServeHTTP(wrongMethod, request)
	if wrongMethod.Code != http.StatusMethodNotAllowed || wrongMethod.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("wrong method = %d Allow %q", wrongMethod.Code, wrongMethod.Header().Get("Allow"))
	}
}

func TestEventsEndpointStreamsVersionedCommandAndHeartbeat(t *testing.T) {
	backend := newFakeTransportBackend()
	handler := testTransportHandlerWithHeartbeat(t, backend, 10*time.Millisecond)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+EventsPath+"?session=session-a&connection_id=connection-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer secret")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream response = %d %q", response.StatusCode, response.Header.Get("Content-Type"))
	}
	reader := bufio.NewReader(response.Body)
	ready := readSSEEvent(t, reader)
	if ready.event != "ready" || ready.id != "" || protocol.ValidateStreamControl(ready.data) != nil {
		t.Fatalf("ready event = %+v", ready)
	}

	correlation := Correlation{RequestID: "request-a", SessionID: "session-a", Nonce: "nonce-a", DeliveryID: "delivery-a"}
	backend.next <- TransportDelivery{
		Snapshot: Snapshot{Correlation: correlation, Kind: KindRead, Transport: TransportPossiblyDispatched, Execution: ExecutionNotStarted, Outcome: MutationNotApplicable},
		Payload:  []byte(`{"tool":"get_selection","arguments":{},"delivery_id":"delivery-a","nonce":"nonce-a","session":"session-a","id":"request-a","version":"1.0.0"}`),
	}
	seenCommand, seenHeartbeat := false, false
	for !seenCommand || !seenHeartbeat {
		event := readSSEEvent(t, reader)
		switch event.event {
		case "command":
			seenCommand = true
			if event.id != "delivery-a" {
				t.Fatalf("command SSE id = %q", event.id)
			}
			if err := protocol.ValidateCommand(event.data); err != nil {
				t.Fatalf("command data: %v", err)
			}
		case "heartbeat":
			seenHeartbeat = true
			if err := protocol.ValidateStreamControl(event.data); err != nil {
				t.Fatalf("heartbeat data: %v", err)
			}
		default:
			t.Fatalf("unexpected SSE event %+v", event)
		}
	}
	_ = response.Body.Close()
	cancel()
	select {
	case disconnected := <-backend.disconnect:
		if disconnected.SessionID != "session-a" || disconnected.DeliveryID != "connection-a" {
			t.Fatalf("disconnect identity = %+v", disconnected)
		}
	case <-time.After(time.Second):
		t.Fatal("stream disconnect was not propagated")
	}
}

func TestCanonicalDeliveryRebindsOnlyReadReplayDeliveryID(t *testing.T) {
	payload := []byte(`{"version":"1.0.0","id":"request-a","session":"session-a","tool":"get_selection","arguments":{},"nonce":"nonce-a","delivery_id":"delivery-old"}`)
	snapshot := Snapshot{
		Correlation: Correlation{RequestID: "request-a", SessionID: "session-a", Nonce: "nonce-a", DeliveryID: "delivery-new"},
		Kind:        KindRead,
		Transport:   TransportPossiblyDispatched,
	}
	rebound, err := canonicalDelivery(TransportDelivery{Snapshot: snapshot, Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	if err := protocol.ValidateCommand(rebound); err != nil {
		t.Fatalf("rebound command: %v", err)
	}
	var envelope correlationEnvelope
	if err := json.Unmarshal(rebound, &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.correlation() != snapshot.Correlation {
		t.Fatalf("rebound correlation = %+v, want %+v", envelope.correlation(), snapshot.Correlation)
	}

	for name, changed := range map[string]Snapshot{
		"request": {
			Correlation: Correlation{RequestID: "request-other", SessionID: "session-a", Nonce: "nonce-a", DeliveryID: "delivery-new"},
			Kind:        KindRead,
		},
		"session": {
			Correlation: Correlation{RequestID: "request-a", SessionID: "session-other", Nonce: "nonce-a", DeliveryID: "delivery-new"},
			Kind:        KindRead,
		},
		"nonce": {
			Correlation: Correlation{RequestID: "request-a", SessionID: "session-a", Nonce: "nonce-other", DeliveryID: "delivery-new"},
			Kind:        KindRead,
		},
		"mutation": {
			Correlation: Correlation{RequestID: "request-a", SessionID: "session-a", Nonce: "nonce-a", DeliveryID: "delivery-new", OperationID: "operation-a"},
			Kind:        KindMutation,
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := canonicalDelivery(TransportDelivery{Snapshot: changed, Payload: payload}); !errors.Is(err, ErrTransportConflict) {
				t.Fatalf("canonicalDelivery error = %v, want conflict", err)
			}
		})
	}
}

type sseEvent struct {
	id    string
	event string
	data  []byte
}

func readSSEEvent(t *testing.T, reader *bufio.Reader) sseEvent {
	t.Helper()
	var event sseEvent
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE event: %v", err)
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

func TestRegistrationEndpointIssuesAndResumesWorkbookSessions(t *testing.T) {
	backend := newFakeTransportBackend()
	backend.registration = TransportRegistration{SessionID: "session-a", ResumeCredential: "resume-v1.session-a.proof"}
	handler := testTransportHandler(t, backend, 8<<20)
	newBody := `{"version":"1.0.0","connection_id":"addin-1","name":"model.xlsx","active_sheet":"Revenue"}`

	for name, authorization := range map[string]string{"missing": "", "wrong": "Bearer wrong", "basic": "Basic secret"} {
		t.Run("unauthenticated "+name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, RegistrationsPath, strings.NewReader(newBody))
			request.Header.Set("Content-Type", "application/json")
			if authorization != "" {
				request.Header.Set("Authorization", authorization)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", response.Code)
			}
			if len(backend.registrations()) != 0 {
				t.Fatal("unauthenticated registration reached the backend")
			}
		})
	}

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedJSONRequest(http.MethodPost, RegistrationsPath, newBody))
	if response.Code != http.StatusOK {
		t.Fatalf("new registration status = %d body %q", response.Code, response.Body.String())
	}
	if err := protocol.ValidateSessionRegistrationResult(response.Body.Bytes()); err != nil {
		t.Fatalf("new registration result is not a valid envelope: %v", err)
	}
	var issued struct {
		Version          string `json:"version"`
		Session          string `json:"session"`
		ConnectionID     string `json:"connection_id"`
		Resumed          bool   `json:"resumed"`
		ResumeCredential string `json:"resume_credential"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	if issued.Session != "session-a" || issued.ConnectionID != "addin-1" || issued.Resumed ||
		issued.ResumeCredential != "resume-v1.session-a.proof" {
		t.Fatalf("issued registration = %+v", issued)
	}
	if got := backend.registrations(); len(got) != 1 || got[0].credential != "" ||
		got[0].name != "model.xlsx" || got[0].activeSheet != "Revenue" {
		t.Fatalf("backend saw %+v", got)
	}

	// A resume passes the credential through and must not mint a second one.
	resumeBody := `{"version":"1.0.0","connection_id":"addin-2","name":"renamed.xlsx","active_sheet":"Costs","resume_credential":"resume-v1.session-a.proof"}`
	resumeResponse := httptest.NewRecorder()
	handler.ServeHTTP(resumeResponse, authenticatedJSONRequest(http.MethodPost, RegistrationsPath, resumeBody))
	if resumeResponse.Code != http.StatusOK {
		t.Fatalf("resume status = %d body %q", resumeResponse.Code, resumeResponse.Body.String())
	}
	if err := protocol.ValidateSessionRegistrationResult(resumeResponse.Body.Bytes()); err != nil {
		t.Fatalf("resume result is not a valid envelope: %v", err)
	}
	var resumed map[string]any
	if err := json.Unmarshal(resumeResponse.Body.Bytes(), &resumed); err != nil {
		t.Fatal(err)
	}
	if resumed["session"] != "session-a" || resumed["resumed"] != true {
		t.Fatalf("resumed registration = %+v", resumed)
	}
	if _, reissued := resumed["resume_credential"]; reissued {
		t.Fatal("resume reissued a credential the add-in already holds")
	}
	if got := backend.registrations(); len(got) != 2 || got[1].credential != "resume-v1.session-a.proof" ||
		got[1].name != "renamed.xlsx" || got[1].activeSheet != "Costs" {
		t.Fatalf("resume did not forward its credential and fresh metadata: %+v", got)
	}
}

func TestRegistrationEndpointRejectsMalformedAndUnprovenRequests(t *testing.T) {
	backend := newFakeTransportBackend()
	backend.registration = TransportRegistration{SessionID: "session-a", ResumeCredential: "resume-v1.session-a.proof"}
	handler := testTransportHandler(t, backend, 8<<20)

	for name, body := range map[string]string{
		"unknown major":     `{"version":"2.0.0","connection_id":"addin-1","name":"model.xlsx","active_sheet":"Revenue"}`,
		"missing sheet":     `{"version":"1.0.0","connection_id":"addin-1","name":"model.xlsx"}`,
		"empty name":        `{"version":"1.0.0","connection_id":"addin-1","name":"","active_sheet":"Revenue"}`,
		"caller session id": `{"version":"1.0.0","connection_id":"addin-1","name":"model.xlsx","active_sheet":"Revenue","session":"session-b"}`,
		"empty credential":  `{"version":"1.0.0","connection_id":"addin-1","name":"model.xlsx","active_sheet":"Revenue","resume_credential":""}`,
		"not an object":     `["registration"]`,
	} {
		t.Run(name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, authenticatedJSONRequest(http.MethodPost, RegistrationsPath, body))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body %q, want 400", response.Code, response.Body.String())
			}
			if len(backend.registrations()) != 0 {
				t.Fatalf("invalid registration reached the backend: %+v", backend.registrations())
			}
		})
	}

	methodResponse := httptest.NewRecorder()
	handler.ServeHTTP(methodResponse, authenticatedJSONRequest(http.MethodGet, RegistrationsPath, ""))
	if methodResponse.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", methodResponse.Code)
	}

	// An unproven resume must not reveal whether the claimed session exists.
	backend.mu.Lock()
	backend.resumeErr = ErrTransportCredentialRejected
	backend.mu.Unlock()
	rejected := httptest.NewRecorder()
	handler.ServeHTTP(rejected, authenticatedJSONRequest(http.MethodPost, RegistrationsPath,
		`{"version":"1.0.0","connection_id":"addin-9","name":"model.xlsx","active_sheet":"Revenue","resume_credential":"resume-v1.session-a.forged"}`))
	if rejected.Code != http.StatusForbidden {
		t.Fatalf("rejected resume status = %d, want 403", rejected.Code)
	}
	if body := rejected.Body.String(); strings.Contains(body, "session-a") || strings.Contains(body, "not found") {
		t.Fatalf("rejection leaked session existence: %q", body)
	}

	backend.mu.Lock()
	backend.registerErr = ErrTransportUnavailable
	backend.mu.Unlock()
	unavailable := httptest.NewRecorder()
	handler.ServeHTTP(unavailable, authenticatedJSONRequest(http.MethodPost, RegistrationsPath,
		`{"version":"1.0.0","connection_id":"addin-1","name":"model.xlsx","active_sheet":"Revenue"}`))
	if unavailable.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable backend status = %d, want 503", unavailable.Code)
	}
}

func testTransportHandler(t *testing.T, backend *fakeTransportBackend, limit int64) *TransportHTTPHandler {
	t.Helper()
	handler, err := NewTransportHTTPHandler(TransportHTTPConfig{
		Backend:          backend,
		BearerValidator:  BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" }),
		MaxEnvelopeBytes: limit,
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func testTransportHandlerWithHeartbeat(t *testing.T, backend *fakeTransportBackend, heartbeat time.Duration) *TransportHTTPHandler {
	t.Helper()
	handler, err := NewTransportHTTPHandler(TransportHTTPConfig{
		Backend:           backend,
		BearerValidator:   BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" }),
		HeartbeatInterval: heartbeat,
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func authenticatedJSONRequest(method, target, body string) *http.Request {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("Content-Type", "application/json; charset=utf-8")
	return request
}
