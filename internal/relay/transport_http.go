package relay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"excel-mcp/internal/protocol"
)

const (
	EventsPath           = "/v1/events"
	AcknowledgementsPath = "/v1/acknowledgements"
	ResultsPath          = "/v1/results"
	RegistrationsPath    = "/v1/registrations"

	defaultHeartbeatInterval = 15 * time.Second
	defaultMaxEnvelopeBytes  = 8 << 20
)

var (
	ErrInvalidTransportConfig = errors.New("invalid relay transport configuration")
	ErrTransportNotFound      = errors.New("relay transport target not found")
	ErrTransportDisconnected  = errors.New("relay transport target disconnected")
	ErrTransportConflict      = errors.New("relay transport correlation conflict")
	ErrTransportUnavailable   = errors.New("relay transport backend unavailable")

	// ErrTransportCredentialRejected marks an unproven resume attempt. It must
	// stay distinct from "not found" so the boundary cannot leak whether the
	// claimed session exists.
	ErrTransportCredentialRejected = errors.New("relay transport credential rejected")
)

// BearerValidator checks an already parsed bearer token. Implementations must
// not log or otherwise expose token. auth.Pairing is the production validator.
type BearerValidator interface {
	ValidateBearer(context.Context, string) bool
}

// BearerValidatorFunc adapts a function to BearerValidator.
type BearerValidatorFunc func(context.Context, string) bool

func (function BearerValidatorFunc) ValidateBearer(ctx context.Context, token string) bool {
	return function(ctx, token)
}

// TransportDelivery is a command that the session registry has already marked
// possibly dispatched before returning it to the network boundary.
type TransportDelivery struct {
	Snapshot Snapshot
	Payload  []byte
}

// TransportRecovery carries validated recovery metadata without importing the
// operation package back into relay.
type TransportRecovery struct {
	State        string
	SnapshotID   string
	RestoreToken string
	Reason       string
}

// TransportRegistration is the outcome of one Add-in registration attempt.
// ResumeCredential is set only for a newly issued session: a resumed session
// reuses the credential the Add-in already holds and is never reissued one.
type TransportRegistration struct {
	SessionID        SessionID
	ResumeCredential string
	Resumed          bool
}

// TransportBackend connects the HTTP boundary to the session state machine.
// Implementations must durably store mutation results before returning success.
type TransportBackend interface {
	RegisterSession(connectionID, name, activeSheet string) (TransportRegistration, error)
	ResumeSession(credential, connectionID, name, activeSheet string) (TransportRegistration, error)
	NextDelivery(context.Context, SessionID, string) (TransportDelivery, error)
	AcknowledgeDelivery(Correlation) error
	CompleteDelivery(Correlation, Completion, []byte, TransportRecovery) (CompletionDisposition, error)
	DisconnectStream(SessionID, string) error
}

type TransportHTTPConfig struct {
	Backend           TransportBackend
	BearerValidator   BearerValidator
	HeartbeatInterval time.Duration
	MaxEnvelopeBytes  int64
}

// TransportHTTPHandler serves authenticated SSE, acknowledgement, and result
// endpoints. TLS and loopback binding are owned by HTTPServer.
type TransportHTTPHandler struct {
	backend           TransportBackend
	bearerValidator   BearerValidator
	heartbeatInterval time.Duration
	maxEnvelopeBytes  int64
	mux               *http.ServeMux
}

func NewTransportHTTPHandler(config TransportHTTPConfig) (*TransportHTTPHandler, error) {
	if config.Backend == nil || config.BearerValidator == nil {
		return nil, fmt.Errorf("%w: backend and bearer validator are required", ErrInvalidTransportConfig)
	}
	if config.HeartbeatInterval < 0 || config.MaxEnvelopeBytes < 0 {
		return nil, fmt.Errorf("%w: heartbeat interval and envelope limit cannot be negative", ErrInvalidTransportConfig)
	}
	if config.HeartbeatInterval == 0 {
		config.HeartbeatInterval = defaultHeartbeatInterval
	}
	if config.MaxEnvelopeBytes == 0 {
		config.MaxEnvelopeBytes = defaultMaxEnvelopeBytes
	}
	handler := &TransportHTTPHandler{
		backend:           config.Backend,
		bearerValidator:   config.BearerValidator,
		heartbeatInterval: config.HeartbeatInterval,
		maxEnvelopeBytes:  config.MaxEnvelopeBytes,
		mux:               http.NewServeMux(),
	}
	handler.mux.HandleFunc(EventsPath, handler.serveEvents)
	handler.mux.HandleFunc(AcknowledgementsPath, handler.acceptAcknowledgement)
	handler.mux.HandleFunc(ResultsPath, handler.acceptResult)
	handler.mux.HandleFunc(RegistrationsPath, handler.acceptRegistration)
	return handler, nil
}

func (handler *TransportHTTPHandler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	handler.mux.ServeHTTP(response, request)
}

type nextDeliveryResult struct {
	delivery TransportDelivery
	err      error
}

func (handler *TransportHTTPHandler) serveEvents(response http.ResponseWriter, request *http.Request) {
	if !handler.authorize(response, request) {
		return
	}
	if request.Method != http.MethodGet {
		methodNotAllowed(response, http.MethodGet)
		return
	}
	sessionID, connectionID, ok := streamIdentity(request)
	if !ok {
		http.Error(response, "invalid stream identity", http.StatusBadRequest)
		return
	}
	flusher, ok := response.(http.Flusher)
	if !ok {
		http.Error(response, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	response.Header().Set("Cache-Control", "no-cache, no-store")
	response.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	response.Header().Set("X-Accel-Buffering", "no")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	if err := writeSSE(response, "ready", "", streamControl("ready")); err != nil {
		return
	}
	flusher.Flush()

	defer func() { _ = handler.backend.DisconnectStream(sessionID, connectionID) }()
	ticker := time.NewTicker(handler.heartbeatInterval)
	defer ticker.Stop()
	next := make(chan nextDeliveryResult, 1)
	requestNext := func() {
		go func() {
			delivery, err := handler.backend.NextDelivery(request.Context(), sessionID, connectionID)
			next <- nextDeliveryResult{delivery: delivery, err: err}
		}()
	}
	requestNext()

	for {
		select {
		case <-request.Context().Done():
			return
		case <-ticker.C:
			if err := writeSSE(response, "heartbeat", "", streamControl("heartbeat")); err != nil {
				return
			}
			flusher.Flush()
		case result := <-next:
			if result.err != nil {
				return
			}
			payload, err := canonicalDelivery(result.delivery)
			if err != nil {
				return
			}
			if err := writeSSE(response, "command", string(result.delivery.Snapshot.Correlation.DeliveryID), payload); err != nil {
				return
			}
			flusher.Flush()
			requestNext()
		}
	}
}

func (handler *TransportHTTPHandler) acceptAcknowledgement(response http.ResponseWriter, request *http.Request) {
	if !handler.authorize(response, request) {
		return
	}
	if request.Method != http.MethodPost {
		methodNotAllowed(response, http.MethodPost)
		return
	}
	payload, ok := handler.readJSON(response, request)
	if !ok {
		return
	}
	if err := protocol.ValidateAcknowledgement(payload); err != nil {
		http.Error(response, "invalid acknowledgement envelope", http.StatusBadRequest)
		return
	}
	var envelope correlationEnvelope
	if err := json.Unmarshal(payload, &envelope); err != nil {
		http.Error(response, "invalid acknowledgement envelope", http.StatusBadRequest)
		return
	}
	if err := handler.backend.AcknowledgeDelivery(envelope.correlation()); err != nil {
		writeBackendError(response, err)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}

func (handler *TransportHTTPHandler) acceptResult(response http.ResponseWriter, request *http.Request) {
	if !handler.authorize(response, request) {
		return
	}
	if request.Method != http.MethodPost {
		methodNotAllowed(response, http.MethodPost)
		return
	}
	payload, ok := handler.readJSON(response, request)
	if !ok {
		return
	}
	if err := protocol.ValidateResult(payload); err != nil {
		http.Error(response, "invalid result envelope", http.StatusBadRequest)
		return
	}
	canonical, err := canonicalJSON(payload)
	if err != nil {
		http.Error(response, "invalid result envelope", http.StatusBadRequest)
		return
	}
	var envelope resultEnvelope
	if err := json.Unmarshal(canonical, &envelope); err != nil {
		http.Error(response, "invalid result envelope", http.StatusBadRequest)
		return
	}
	completion := Completion{
		Execution:     envelope.Execution,
		Outcome:       envelope.Outcome,
		PayloadDigest: payloadDigest(canonical),
	}
	if envelope.OperationID == "" {
		if envelope.OK {
			completion.Execution = ExecutionSucceeded
		} else {
			completion.Execution = ExecutionFailed
		}
		completion.Outcome = MutationNotApplicable
	}
	_, err = handler.backend.CompleteDelivery(envelope.correlation(), completion, canonical, TransportRecovery{
		State:        envelope.Recovery.State,
		SnapshotID:   envelope.Recovery.SnapshotID,
		RestoreToken: envelope.Recovery.RestoreToken,
		Reason:       envelope.Recovery.Reason,
	})
	if err != nil {
		writeBackendError(response, err)
		return
	}
	// This success is the durable result ACK. Identical terminal repeats receive
	// the same status and let the Add-in release its retained result.
	response.WriteHeader(http.StatusNoContent)
}

// acceptRegistration issues or resumes exactly one workbook session identity.
// The Add-in never chooses its session id: a caller-supplied resume credential
// is the only way to ask for an existing one, and it is verified by the
// backend rather than trusted for its shape.
func (handler *TransportHTTPHandler) acceptRegistration(response http.ResponseWriter, request *http.Request) {
	if !handler.authorize(response, request) {
		return
	}
	if request.Method != http.MethodPost {
		methodNotAllowed(response, http.MethodPost)
		return
	}
	payload, ok := handler.readJSON(response, request)
	if !ok {
		return
	}
	if err := protocol.ValidateSessionRegistration(payload); err != nil {
		http.Error(response, "invalid registration envelope", http.StatusBadRequest)
		return
	}
	var envelope registrationEnvelope
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&envelope); err != nil {
		http.Error(response, "invalid registration envelope", http.StatusBadRequest)
		return
	}

	var registration TransportRegistration
	var err error
	if envelope.ResumeCredential == "" {
		registration, err = handler.backend.RegisterSession(envelope.ConnectionID, envelope.Name, envelope.ActiveSheet)
	} else {
		registration, err = handler.backend.ResumeSession(envelope.ResumeCredential, envelope.ConnectionID, envelope.Name, envelope.ActiveSheet)
	}
	if err != nil {
		writeRegistrationError(response, err)
		return
	}

	result := map[string]any{
		"version":       protocol.CurrentVersion,
		"session":       registration.SessionID,
		"connection_id": envelope.ConnectionID,
		"resumed":       registration.Resumed,
	}
	if !registration.Resumed {
		result["resume_credential"] = registration.ResumeCredential
	}
	encoded, err := json.Marshal(result)
	if err != nil || protocol.ValidateSessionRegistrationResult(encoded) != nil {
		http.Error(response, "transport backend unavailable", http.StatusServiceUnavailable)
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.WriteHeader(http.StatusOK)
	_, _ = response.Write(encoded)
}

// A rejected resume credential is reported as a plain forbidden registration.
// It never says whether the proven session exists, so a wrong credential
// cannot be used to probe for live sessions.
func writeRegistrationError(response http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrTransportCredentialRejected):
		http.Error(response, "registration rejected", http.StatusForbidden)
	case errors.Is(err, ErrTransportConflict):
		http.Error(response, "registration conflict", http.StatusConflict)
	default:
		http.Error(response, "transport backend unavailable", http.StatusServiceUnavailable)
	}
}

func (handler *TransportHTTPHandler) authorize(response http.ResponseWriter, request *http.Request) bool {
	return authorizeBearer(response, request, handler.bearerValidator)
}

func authorizeBearer(response http.ResponseWriter, request *http.Request, validator BearerValidator) bool {
	values := request.Header.Values("Authorization")
	if len(values) != 1 {
		unauthorized(response)
		return false
	}
	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" || !validator.ValidateBearer(request.Context(), parts[1]) {
		unauthorized(response)
		return false
	}
	return true
}

func (handler *TransportHTTPHandler) readJSON(response http.ResponseWriter, request *http.Request) ([]byte, bool) {
	return readJSONBody(response, request, handler.maxEnvelopeBytes)
}

func readJSONBody(response http.ResponseWriter, request *http.Request, maxBytes int64) ([]byte, bool) {
	mediaType, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(response, "content type must be application/json", http.StatusUnsupportedMediaType)
		return nil, false
	}
	limited := http.MaxBytesReader(response, request.Body, maxBytes)
	defer limited.Close()
	payload, err := io.ReadAll(limited)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(response, "envelope too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(response, "cannot read envelope", http.StatusBadRequest)
		}
		return nil, false
	}
	return payload, true
}

type registrationEnvelope struct {
	Version          string `json:"version"`
	ConnectionID     string `json:"connection_id"`
	Name             string `json:"name"`
	ActiveSheet      string `json:"active_sheet"`
	ResumeCredential string `json:"resume_credential,omitempty"`
}

type correlationEnvelope struct {
	Version     string      `json:"version"`
	ID          RequestID   `json:"id"`
	Session     SessionID   `json:"session"`
	Nonce       Nonce       `json:"nonce"`
	DeliveryID  DeliveryID  `json:"delivery_id"`
	OperationID OperationID `json:"operation_id,omitempty"`
}

func (envelope correlationEnvelope) correlation() Correlation {
	return Correlation{
		RequestID:   envelope.ID,
		SessionID:   envelope.Session,
		Nonce:       envelope.Nonce,
		DeliveryID:  envelope.DeliveryID,
		OperationID: envelope.OperationID,
	}
}

type resultEnvelope struct {
	correlationEnvelope
	OK        bool            `json:"ok"`
	Execution ExecutionState  `json:"execution_state,omitempty"`
	Outcome   MutationOutcome `json:"mutation_outcome,omitempty"`
	Recovery  struct {
		State        string `json:"state"`
		SnapshotID   string `json:"snapshot_id,omitempty"`
		RestoreToken string `json:"restore_token,omitempty"`
		Reason       string `json:"reason,omitempty"`
	} `json:"recovery,omitempty"`
}

func canonicalDelivery(delivery TransportDelivery) ([]byte, error) {
	if err := protocol.ValidateCommand(delivery.Payload); err != nil {
		return nil, err
	}
	canonical, err := canonicalJSON(delivery.Payload)
	if err != nil {
		return nil, err
	}
	var envelope correlationEnvelope
	if err := json.Unmarshal(canonical, &envelope); err != nil {
		return nil, err
	}
	payloadCorrelation := envelope.correlation()
	if payloadCorrelation == delivery.Snapshot.Correlation {
		return canonical, nil
	}
	if delivery.Snapshot.Kind != KindRead || !sameCorrelationExceptDelivery(payloadCorrelation, delivery.Snapshot.Correlation) {
		return nil, ErrTransportConflict
	}

	// Read replay rotates delivery_id in the lifecycle without changing the
	// logical request. The lifecycle correlation is authoritative for the next
	// delivery; every other correlation field remains an exact match.
	var command map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &command); err != nil {
		return nil, err
	}
	deliveryID, err := json.Marshal(delivery.Snapshot.Correlation.DeliveryID)
	if err != nil {
		return nil, err
	}
	command["delivery_id"] = deliveryID
	rebound, err := json.Marshal(command)
	if err != nil {
		return nil, err
	}
	if err := protocol.ValidateCommand(rebound); err != nil {
		return nil, err
	}
	return rebound, nil
}

func sameCorrelationExceptDelivery(left, right Correlation) bool {
	return left.RequestID == right.RequestID &&
		left.SessionID == right.SessionID &&
		left.Nonce == right.Nonce &&
		left.OperationID == right.OperationID
}

func canonicalJSON(payload []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, errors.New("multiple JSON values")
	}
	return json.Marshal(value)
}

func streamControl(kind string) []byte {
	payload, _ := json.Marshal(map[string]string{"type": kind, "version": protocol.CurrentVersion})
	return payload
}

func streamIdentity(request *http.Request) (SessionID, string, bool) {
	query := request.URL.Query()
	if len(query) != 2 || len(query["session"]) != 1 || len(query["connection_id"]) != 1 {
		return "", "", false
	}
	session, connection := query.Get("session"), query.Get("connection_id")
	if !wireIdentifier(session) || !wireIdentifier(connection) {
		return "", "", false
	}
	return SessionID(session), connection, true
}

func wireIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 256 {
		return false
	}
	for index, character := range []byte(value) {
		if (character >= 'A' && character <= 'Z') || (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') || (index > 0 && (character == '.' || character == '_' || character == ':' || character == '-')) {
			continue
		}
		return false
	}
	return true
}

func writeSSE(response http.ResponseWriter, event, id string, payload []byte) error {
	if id != "" {
		if _, err := fmt.Fprintf(response, "id: %s\n", id); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(response, "event: %s\ndata: %s\n\n", event, payload); err != nil {
		return err
	}
	return nil
}

func payloadDigest(payload []byte) string {
	return fmt.Sprintf("%x", sha256Sum(payload))
}

func sha256Sum(payload []byte) [32]byte {
	return sha256.Sum256(payload)
}

func unauthorized(response http.ResponseWriter) {
	response.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(response, "unauthorized", http.StatusUnauthorized)
}

func methodNotAllowed(response http.ResponseWriter, allowed string) {
	response.Header().Set("Allow", allowed)
	http.Error(response, "method not allowed", http.StatusMethodNotAllowed)
}

func writeBackendError(response http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrTransportNotFound):
		http.Error(response, "transport target not found", http.StatusNotFound)
	case errors.Is(err, ErrTransportConflict):
		http.Error(response, "transport correlation conflict", http.StatusConflict)
	default:
		http.Error(response, "transport backend unavailable", http.StatusServiceUnavailable)
	}
}
