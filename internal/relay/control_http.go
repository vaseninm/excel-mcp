package relay

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"excel-mcp/internal/protocol"
)

const (
	SessionsPath   = "/v1/sessions"
	CommandsPath   = "/v1/commands"
	ClientsPath    = "/v1/clients"
	OperationsPath = "/v1/operations"

	clientConnectionIdentifierBytes = 16
)

// ControlSession is the public, payload-free view of one connected workbook.
type ControlSession struct {
	Session     SessionID `json:"session"`
	Name        string    `json:"name"`
	ActiveSheet string    `json:"active_sheet"`
}

// CommandSubmission is a validated MCP-process command. Payload is the
// Add-in command envelope with client_connection_id removed.
type CommandSubmission struct {
	Correlation        Correlation
	ClientConnectionID string
	Tool               string
	Arguments          json.RawMessage
	Payload            json.RawMessage
}

// ControlBackend exposes only explicit-session operations. It deliberately
// has no current-session getter or setter shared between MCP clients.
type ControlBackend interface {
	ListSessions(context.Context) ([]ControlSession, error)
	ValidateSession(context.Context, SessionID) (ControlSession, error)
	OperationStatus(context.Context, OperationID) ([]byte, error)
	SubmitCommand(context.Context, CommandSubmission) ([]byte, error)
}

type ControlHTTPConfig struct {
	Installation     InstallationStatusSource
	Backend          ControlBackend
	BearerValidator  BearerValidator
	MaxEnvelopeBytes int64
	Random           io.Reader
	Clock            func() time.Time
}

// ControlHTTPHandler serves authenticated host-facing session discovery and
// explicit-target command submission endpoints.
type ControlHTTPHandler struct {
	installation     InstallationStatusSource
	backend          ControlBackend
	bearerValidator  BearerValidator
	maxEnvelopeBytes int64
	randomMu         sync.Mutex
	random           io.Reader
	mux              *http.ServeMux
	clock            func() time.Time
	observationsMu   sync.Mutex
	observations     map[string]ClientObservation
}

func NewControlHTTPHandler(config ControlHTTPConfig) (*ControlHTTPHandler, error) {
	if config.Backend == nil || config.BearerValidator == nil {
		return nil, fmt.Errorf("%w: control backend and bearer validator are required", ErrInvalidTransportConfig)
	}
	if config.MaxEnvelopeBytes < 0 {
		return nil, fmt.Errorf("%w: envelope limit cannot be negative", ErrInvalidTransportConfig)
	}
	if config.MaxEnvelopeBytes == 0 {
		config.MaxEnvelopeBytes = defaultMaxEnvelopeBytes
	}
	if config.Random == nil {
		config.Random = rand.Reader
	}
	if config.Clock == nil {
		config.Clock = time.Now
	}
	handler := &ControlHTTPHandler{
		installation:     config.Installation,
		backend:          config.Backend,
		bearerValidator:  config.BearerValidator,
		maxEnvelopeBytes: config.MaxEnvelopeBytes,
		random:           config.Random,
		mux:              http.NewServeMux(),
		clock:            config.Clock,
		observations:     make(map[string]ClientObservation),
	}
	handler.mux.HandleFunc(ClientsPath, handler.registerClient)
	handler.mux.HandleFunc(ClientHeartbeatPath, handler.renewClientLease)
	handler.mux.HandleFunc(ClientStatusPath, handler.serveClientStatus)
	handler.mux.HandleFunc(InstallationStatusPath, handler.serveInstallationStatus)
	handler.mux.HandleFunc(WorkbooksPath, handler.serveWorkbooks)
	handler.mux.HandleFunc(SessionsPath, handler.serveSessions)
	handler.mux.HandleFunc(SessionsPath+"/", handler.serveSession)
	handler.mux.HandleFunc(OperationsPath+"/", handler.serveOperation)
	handler.mux.HandleFunc(CommandsPath, handler.acceptCommand)
	return handler, nil
}

func (handler *ControlHTTPHandler) registerClient(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	if !authorizeBearer(response, request, handler.bearerValidator) {
		return
	}
	if request.Method != http.MethodPost {
		methodNotAllowed(response, http.MethodPost)
		return
	}
	if request.URL.RawQuery != "" {
		http.Error(response, "client registration does not accept query parameters", http.StatusBadRequest)
		return
	}
	labels := request.Header.Values(ClientLabelHeader)
	label := request.Header.Get(ClientLabelHeader)
	if len(labels) > 1 || !ValidClientLabel(label) {
		http.Error(response, "invalid client label", http.StatusBadRequest)
		return
	}
	if !emptyControlBody(request) {
		http.Error(response, "client registration body must be empty", http.StatusBadRequest)
		return
	}
	handler.randomMu.Lock()
	var value [clientConnectionIdentifierBytes]byte
	_, err := io.ReadFull(handler.random, value[:])
	handler.randomMu.Unlock()
	if err != nil {
		writeControlError(response, ErrTransportUnavailable)
		return
	}
	id := "client-" + base64.RawURLEncoding.EncodeToString(value[:])
	if !handler.observeClient(id, label) {
		writeControlError(response, ErrTransportUnavailable)
		return
	}
	handler.writeJSON(response, map[string]any{
		"version":              protocol.CurrentVersion,
		"client_connection_id": id,
	})
}

func emptyControlBody(request *http.Request) bool {
	if request.Body == nil {
		return true
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, 1))
	return err == nil && len(body) == 0
}

func (handler *ControlHTTPHandler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	handler.mux.ServeHTTP(response, request)
}

func (handler *ControlHTTPHandler) renewClientLease(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	if !authorizeBearer(response, request, handler.bearerValidator) {
		return
	}
	if request.Method != http.MethodPost {
		methodNotAllowed(response, http.MethodPost)
		return
	}
	if request.URL.RawQuery != "" || !emptyControlBody(request) {
		http.Error(response, "invalid client lease request", http.StatusBadRequest)
		return
	}
	id, label, ok := clientMetadata(request, true)
	if !ok || !handler.renewClient(id, label, false) {
		http.Error(response, "invalid client metadata", http.StatusBadRequest)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}

func clientMetadata(request *http.Request, required bool) (string, string, bool) {
	ids := request.Header.Values(ClientIDHeader)
	labels := request.Header.Values(ClientLabelHeader)
	if len(ids) == 0 && !required {
		return "", "", true
	}
	id := request.Header.Get(ClientIDHeader)
	label := request.Header.Get(ClientLabelHeader)
	if len(ids) != 1 || len(labels) > 1 || !wireIdentifier(id) || !ValidClientLabel(label) {
		return "", "", false
	}
	return id, label, true
}

func (handler *ControlHTTPHandler) observeApplicationRequest(response http.ResponseWriter, request *http.Request) bool {
	id, label, ok := clientMetadata(request, false)
	if !ok {
		http.Error(response, "invalid client metadata", http.StatusBadRequest)
		return false
	}
	if id != "" && !handler.renewClient(id, label, true) {
		http.Error(response, "invalid client metadata", http.StatusBadRequest)
		return false
	}
	return true
}

func (handler *ControlHTTPHandler) serveSessions(response http.ResponseWriter, request *http.Request) {
	if !authorizeBearer(response, request, handler.bearerValidator) {
		return
	}
	if request.Method != http.MethodGet {
		methodNotAllowed(response, http.MethodGet)
		return
	}
	if request.URL.RawQuery != "" {
		http.Error(response, "session listing does not accept query parameters", http.StatusBadRequest)
		return
	}
	if !handler.observeApplicationRequest(response, request) {
		return
	}
	sessions, err := handler.backend.ListSessions(request.Context())
	if err != nil {
		writeControlError(response, err)
		return
	}
	if err := validateControlSessions(sessions); err != nil {
		writeControlError(response, err)
		return
	}
	sort.Slice(sessions, func(left, right int) bool { return sessions[left].Session < sessions[right].Session })
	handler.writeJSON(response, map[string]any{"version": protocol.CurrentVersion, "sessions": sessions})
}

func (handler *ControlHTTPHandler) serveSession(response http.ResponseWriter, request *http.Request) {
	if !authorizeBearer(response, request, handler.bearerValidator) {
		return
	}
	if request.Method != http.MethodGet {
		methodNotAllowed(response, http.MethodGet)
		return
	}
	if request.URL.RawQuery != "" {
		http.Error(response, "session validation does not accept query parameters", http.StatusBadRequest)
		return
	}
	identifier := strings.TrimPrefix(request.URL.Path, SessionsPath+"/")
	if !wireIdentifier(identifier) || strings.Contains(identifier, "/") {
		http.Error(response, "invalid session id", http.StatusBadRequest)
		return
	}
	if !handler.observeApplicationRequest(response, request) {
		return
	}
	session, err := handler.backend.ValidateSession(request.Context(), SessionID(identifier))
	if err != nil {
		writeControlError(response, err)
		return
	}
	if err := validateControlSession(session); err != nil || session.Session != SessionID(identifier) {
		writeControlError(response, ErrTransportUnavailable)
		return
	}
	handler.writeJSON(response, map[string]any{"version": protocol.CurrentVersion, "workbook": session})
}

func (handler *ControlHTTPHandler) serveOperation(response http.ResponseWriter, request *http.Request) {
	if !authorizeBearer(response, request, handler.bearerValidator) {
		return
	}
	if request.Method != http.MethodGet {
		methodNotAllowed(response, http.MethodGet)
		return
	}
	if request.URL.RawQuery != "" {
		http.Error(response, "operation status does not accept query parameters", http.StatusBadRequest)
		return
	}
	identifier := strings.TrimPrefix(request.URL.Path, OperationsPath+"/")
	if !wireIdentifier(identifier) || strings.Contains(identifier, "/") {
		http.Error(response, "invalid operation id", http.StatusBadRequest)
		return
	}
	if !handler.observeApplicationRequest(response, request) {
		return
	}
	status, err := handler.backend.OperationStatus(request.Context(), OperationID(identifier))
	if err != nil {
		writeControlError(response, err)
		return
	}
	canonical, err := canonicalJSON(status)
	if err != nil || protocol.ValidateOperationStatus(canonical) != nil {
		writeControlError(response, ErrTransportUnavailable)
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.WriteHeader(http.StatusOK)
	_, _ = response.Write(canonical)
}

func (handler *ControlHTTPHandler) acceptCommand(response http.ResponseWriter, request *http.Request) {
	if !authorizeBearer(response, request, handler.bearerValidator) {
		return
	}
	if request.Method != http.MethodPost {
		methodNotAllowed(response, http.MethodPost)
		return
	}
	if request.URL.RawQuery != "" {
		http.Error(response, "command submission does not accept query parameters", http.StatusBadRequest)
		return
	}
	payload, ok := readJSONBody(response, request, handler.maxEnvelopeBytes)
	if !ok {
		return
	}
	if err := protocol.ValidateRelayCommand(payload); err != nil {
		http.Error(response, "invalid relay command envelope", http.StatusBadRequest)
		return
	}
	canonical, err := canonicalJSON(payload)
	if err != nil {
		http.Error(response, "invalid relay command envelope", http.StatusBadRequest)
		return
	}
	submission, err := parseCommandSubmission(canonical)
	if err != nil {
		http.Error(response, "invalid relay command envelope", http.StatusBadRequest)
		return
	}
	if !handler.observeApplicationRequest(response, request) {
		return
	}
	result, err := handler.backend.SubmitCommand(request.Context(), submission)
	if err != nil {
		writeControlError(response, err)
		return
	}
	canonicalResult, err := canonicalJSON(result)
	if err != nil || protocol.ValidateResult(canonicalResult) != nil || !resultMatchesSubmission(canonicalResult, submission) {
		writeControlError(response, ErrTransportConflict)
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.WriteHeader(http.StatusOK)
	_, _ = response.Write(canonicalResult)
}

func parseCommandSubmission(payload []byte) (CommandSubmission, error) {
	var envelope struct {
		Version            string          `json:"version"`
		ID                 RequestID       `json:"id"`
		Session            SessionID       `json:"session"`
		Tool               string          `json:"tool"`
		Arguments          json.RawMessage `json:"arguments"`
		Nonce              Nonce           `json:"nonce"`
		DeliveryID         DeliveryID      `json:"delivery_id"`
		OperationID        OperationID     `json:"operation_id,omitempty"`
		ClientConnectionID string          `json:"client_connection_id"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return CommandSubmission{}, err
	}
	var command map[string]json.RawMessage
	if err := json.Unmarshal(payload, &command); err != nil {
		return CommandSubmission{}, err
	}
	delete(command, "client_connection_id")
	addinPayload, err := json.Marshal(command)
	if err != nil {
		return CommandSubmission{}, err
	}
	if err := protocol.ValidateCommand(addinPayload); err != nil {
		return CommandSubmission{}, err
	}
	return CommandSubmission{
		Correlation: Correlation{
			RequestID:   envelope.ID,
			SessionID:   envelope.Session,
			Nonce:       envelope.Nonce,
			DeliveryID:  envelope.DeliveryID,
			OperationID: envelope.OperationID,
		},
		ClientConnectionID: envelope.ClientConnectionID,
		Tool:               envelope.Tool,
		Arguments:          append(json.RawMessage(nil), envelope.Arguments...),
		Payload:            addinPayload,
	}, nil
}

func resultMatchesSubmission(payload []byte, submission CommandSubmission) bool {
	var envelope correlationEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return false
	}
	return envelope.correlation() == submission.Correlation
}

func validateControlSessions(sessions []ControlSession) error {
	seen := make(map[SessionID]struct{}, len(sessions))
	for _, session := range sessions {
		if err := validateControlSession(session); err != nil {
			return err
		}
		if _, duplicate := seen[session.Session]; duplicate {
			return ErrTransportConflict
		}
		seen[session.Session] = struct{}{}
	}
	return nil
}

func validateControlSession(session ControlSession) error {
	if !wireIdentifier(string(session.Session)) || strings.TrimSpace(session.Name) == "" || strings.TrimSpace(session.ActiveSheet) == "" {
		return ErrTransportUnavailable
	}
	return nil
}

func (handler *ControlHTTPHandler) writeJSON(response http.ResponseWriter, value any) {
	encoded, err := json.Marshal(value)
	if err != nil {
		writeControlError(response, err)
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.WriteHeader(http.StatusOK)
	_, _ = response.Write(encoded)
}

func writeControlError(response http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrTransportNotFound):
		http.Error(response, "resource not found", http.StatusNotFound)
	case errors.Is(err, ErrTransportDisconnected):
		http.Error(response, "workbook session disconnected", http.StatusGone)
	case errors.Is(err, ErrTransportConflict):
		http.Error(response, "relay command conflict", http.StatusConflict)
	case errors.Is(err, context.Canceled):
		http.Error(response, "request cancelled", 499)
	case errors.Is(err, context.DeadlineExceeded):
		http.Error(response, "relay command timed out", http.StatusGatewayTimeout)
	default:
		http.Error(response, "relay control backend unavailable", http.StatusServiceUnavailable)
	}
}
