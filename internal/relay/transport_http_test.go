package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

	mu             sync.Mutex
	ackErr         error
	completeErr    error
	registration   TransportRegistration
	registerErr    error
	resumeErr      error
	registered     []fakeRegistration
	snapshots      []fakeSnapshotRegistration
	snapshotErr    error
	baselines      []fakeBaselineRegistration
	baselineErr    error
	authorizations []fakeRestoreRegistration
	restored       []fakeRestoreRegistration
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

type fakeSnapshotRegistration struct {
	correlation  Correlation
	connectionID string
	binding      RecoverySnapshotBinding
}

type fakeBaselineRegistration struct {
	correlation  Correlation
	connectionID string
	binding      RecoveryBaselineBinding
}

type fakeRestoreRegistration struct {
	correlation  Correlation
	connectionID string
	claims       RestoreTokenClaims
	attestation  BaselineAttestationClaims
	token        string
}

type fakeRestoreTokenIssuer struct {
	binding            SnapshotTokenBinding
	attestationBinding BaselineAttestationBinding
	token              string
	attestation        string
	err                error
}

type fakeRestoreTokenVerifier struct {
	claims            RestoreTokenClaims
	attestationClaims BaselineAttestationClaims
	err               error
}

func (verifier *fakeRestoreTokenVerifier) VerifyRestoreToken(string) (RestoreTokenClaims, error) {
	return verifier.claims, verifier.err
}

func (verifier *fakeRestoreTokenVerifier) VerifyBaselineAttestation(string) (BaselineAttestationClaims, error) {
	return verifier.attestationClaims, verifier.err
}

func (issuer *fakeRestoreTokenIssuer) IssueSnapshot(binding SnapshotTokenBinding) (string, error) {
	issuer.binding = binding
	return issuer.token, issuer.err
}

func (issuer *fakeRestoreTokenIssuer) IssueBaselineAttestation(binding BaselineAttestationBinding) (string, error) {
	issuer.attestationBinding = binding
	return issuer.attestation, issuer.err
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

func (backend *fakeTransportBackend) RegisterRecoverySnapshot(correlation Correlation, connectionID string, binding RecoverySnapshotBinding) error {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if backend.snapshotErr != nil {
		return backend.snapshotErr
	}
	backend.snapshots = append(backend.snapshots, fakeSnapshotRegistration{
		correlation: correlation, connectionID: connectionID, binding: binding,
	})
	return nil
}

func (backend *fakeTransportBackend) RegisterRecoveryBaseline(correlation Correlation, connectionID string, binding RecoveryBaselineBinding) error {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	if backend.baselineErr != nil {
		return backend.baselineErr
	}
	backend.baselines = append(backend.baselines, fakeBaselineRegistration{
		correlation: correlation, connectionID: connectionID, binding: binding,
	})
	return nil
}

func (backend *fakeTransportBackend) RecoveryBaselineAttestation(Correlation, string, RestoreTokenClaims, string) (string, error) {
	return "baseline-v1.payload.signature", nil
}

func (backend *fakeTransportBackend) AuthorizeRecoveryRestore(correlation Correlation, connectionID string, claims RestoreTokenClaims, attestation BaselineAttestationClaims, token string) error {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	backend.authorizations = append(backend.authorizations, fakeRestoreRegistration{correlation: correlation, connectionID: connectionID, claims: claims, attestation: attestation, token: token})
	return nil
}

func (backend *fakeTransportBackend) MarkRecoveryRestored(correlation Correlation, connectionID string, claims RestoreTokenClaims, token string) error {
	backend.mu.Lock()
	defer backend.mu.Unlock()
	backend.restored = append(backend.restored, fakeRestoreRegistration{correlation: correlation, connectionID: connectionID, claims: claims, token: token})
	return nil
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

func TestRecoverySnapshotEndpointHashesTransientPayloadAndDurablyRegistersToken(t *testing.T) {
	backend := newFakeTransportBackend()
	issuer := &fakeRestoreTokenIssuer{token: "restore-v1.opaque.signature"}
	handler, err := NewTransportHTTPHandler(TransportHTTPConfig{
		Backend: backend,
		BearerValidator: BearerValidatorFunc(func(_ context.Context, token string) bool {
			return token == "pairing-secret"
		}),
		RestoreTokenIssuer: issuer,
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := `{
      "version":"1.0.0","id":"request-a","session":"session-a","nonce":"nonce-a",
      "delivery_id":"delivery-a","operation_id":"operation-a","connection_id":"connection-a",
      "operation_kind":"set_range","snapshot_id":"snapshot-a","snapshot":{
        "version":1,"sheet_id":"sheet-a","address":"B10","row_count":1,"column_count":1,
        "cells":[[{"kind":"formula","formula":"=A1"}]],"number_formats":[["0.00"]],
        "footprint":{"contents":true,"number_format":true}
      }
    }`
	request := httptest.NewRequest(http.MethodPost, RecoverySnapshotsPath, strings.NewReader(payload))
	request.Header.Set("Authorization", "Bearer pairing-secret")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d body=%q", response.Code, response.Body.String())
	}
	backend.mu.Lock()
	registrations := append([]fakeSnapshotRegistration(nil), backend.snapshots...)
	backend.mu.Unlock()
	if len(registrations) != 1 || registrations[0].correlation.OperationID != "operation-a" || registrations[0].connectionID != "connection-a" || registrations[0].binding.SnapshotID != "snapshot-a" || registrations[0].binding.RestoreToken != issuer.token {
		t.Fatalf("snapshot registrations = %+v", registrations)
	}
	if issuer.binding.SessionID != "session-a" || issuer.binding.SourceOperationID != "operation-a" || issuer.binding.OperationKind != "set_range" || issuer.binding.SnapshotID != "snapshot-a" || len(issuer.binding.SnapshotDigest) != 64 || len(registrations[0].binding.FootprintDigest) != 64 {
		t.Fatalf("token binding = %+v", issuer.binding)
	}
	var result map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["snapshot_digest"] != issuer.binding.SnapshotDigest || result["footprint_digest"] != registrations[0].binding.FootprintDigest || result["restore_token"] != issuer.token {
		t.Fatalf("registration result = %+v", result)
	}
}

func TestRecoverySnapshotEndpointRejectsWrongDimensionsBeforeSigning(t *testing.T) {
	backend := newFakeTransportBackend()
	issuer := &fakeRestoreTokenIssuer{token: "unused"}
	handler, err := NewTransportHTTPHandler(TransportHTTPConfig{
		Backend: backend, BearerValidator: BearerValidatorFunc(func(context.Context, string) bool { return true }), RestoreTokenIssuer: issuer,
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"version":"1.0.0","id":"request-a","session":"session-a","nonce":"nonce-a","delivery_id":"delivery-a","operation_id":"operation-a","connection_id":"connection-a","operation_kind":"set_range","snapshot_id":"snapshot-a","snapshot":{"version":1,"sheet_id":"sheet-a","address":"A1:B1","row_count":1,"column_count":2,"cells":[[{"kind":"blank"}]],"number_formats":[["General","General"]],"footprint":{"contents":true,"number_format":false}}}`
	request := httptest.NewRequest(http.MethodPost, RecoverySnapshotsPath, strings.NewReader(payload))
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest || issuer.binding.SessionID != "" || len(backend.snapshots) != 0 {
		t.Fatalf("invalid dimensions = status %d binding %+v registrations %+v", response.Code, issuer.binding, backend.snapshots)
	}
}

func TestRecoveryBaselineEndpointHashesTransientPayloadAndRegistersReady(t *testing.T) {
	backend := newFakeTransportBackend()
	handler := testTransportHandler(t, backend, 8<<20)
	footprintDigest := payloadDigest([]byte(`{"contents":true,"number_format":true}`))
	payload := fmt.Sprintf(`{
      "version":"1.0.0","id":"request-a","session":"session-a","nonce":"nonce-a",
      "delivery_id":"delivery-a","operation_id":"operation-a","connection_id":"connection-a",
      "operation_kind":"set_range","snapshot_id":"snapshot-a",
      "snapshot_digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "footprint_digest":"%s","baseline":{
        "version":1,"sheet_id":"sheet-a","address":"B10","row_count":1,"column_count":1,
        "cells":[[{"kind":"number","value":42}]],"number_formats":[["0.00"]],
        "footprint":{"contents":true,"number_format":true}
      }
    }`, footprintDigest)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedJSONRequest(http.MethodPost, RecoveryBaselinesPath, payload))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d body=%q", response.Code, response.Body.String())
	}
	backend.mu.Lock()
	registrations := append([]fakeBaselineRegistration(nil), backend.baselines...)
	backend.mu.Unlock()
	if len(registrations) != 1 || registrations[0].correlation.OperationID != "operation-a" || registrations[0].connectionID != "connection-a" || registrations[0].binding.SnapshotID != "snapshot-a" || len(registrations[0].binding.BaselineDigest) != 64 || registrations[0].binding.BaselineAttestation == "" {
		t.Fatalf("baseline registrations = %+v", registrations)
	}
	var result map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["baseline_digest"] != registrations[0].binding.BaselineDigest || result["baseline_attestation"] != registrations[0].binding.BaselineAttestation || result["state"] != "ready" || result["snapshot_id"] != "snapshot-a" {
		t.Fatalf("baseline result = %+v", result)
	}
}

func TestRecoveryBaselineEndpointRejectsWrongDimensions(t *testing.T) {
	backend := newFakeTransportBackend()
	handler := testTransportHandler(t, backend, 8<<20)
	payload := `{"version":"1.0.0","id":"request-a","session":"session-a","nonce":"nonce-a","delivery_id":"delivery-a","operation_id":"operation-a","connection_id":"connection-a","operation_kind":"set_range","snapshot_id":"snapshot-a","snapshot_digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","footprint_digest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","baseline":{"version":1,"sheet_id":"sheet-a","address":"A1:B1","row_count":1,"column_count":2,"cells":[[{"kind":"blank"}]],"number_formats":[["General","General"]],"footprint":{"contents":true,"number_format":false}}}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedJSONRequest(http.MethodPost, RecoveryBaselinesPath, payload))
	if response.Code != http.StatusBadRequest || len(backend.baselines) != 0 {
		t.Fatalf("invalid dimensions = status %d registrations %+v", response.Code, backend.baselines)
	}
}

func TestRecoveryBaselineEndpointRejectsFootprintDigestMismatchBeforeSigning(t *testing.T) {
	backend := newFakeTransportBackend()
	issuer := &fakeRestoreTokenIssuer{attestation: "unused"}
	handler, err := NewTransportHTTPHandler(TransportHTTPConfig{
		Backend: backend, BearerValidator: BearerValidatorFunc(func(context.Context, string) bool { return true }), RestoreTokenIssuer: issuer,
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"version":"1.0.0","id":"request-a","session":"session-a","nonce":"nonce-a","delivery_id":"delivery-a","operation_id":"operation-a","connection_id":"connection-a","operation_kind":"set_range","snapshot_id":"snapshot-a","snapshot_digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","footprint_digest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","baseline":{"version":1,"sheet_id":"sheet-a","address":"A1","row_count":1,"column_count":1,"cells":[[{"kind":"blank"}]],"number_formats":[["General"]],"footprint":{"contents":true,"number_format":false}}}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedJSONRequest(http.MethodPost, RecoveryBaselinesPath, payload))
	if response.Code != http.StatusConflict || issuer.attestationBinding.SessionID != "" || len(backend.baselines) != 0 {
		t.Fatalf("footprint mismatch = status %d binding %+v registrations %+v", response.Code, issuer.attestationBinding, backend.baselines)
	}
}

func TestRecoveryRestoreEndpointsVerifyAndPreserveExactBinding(t *testing.T) {
	backend := newFakeTransportBackend()
	claims := RestoreTokenClaims{
		SessionID: "session-a", SourceOperationID: "operation-source", OperationKind: "set_range",
		SnapshotID: "snapshot-a", SnapshotDigest: strings.Repeat("a", 64),
	}
	attestationClaims := BaselineAttestationClaims{
		SessionID: claims.SessionID, SourceOperationID: claims.SourceOperationID, OperationKind: claims.OperationKind,
		SnapshotID: claims.SnapshotID, SnapshotDigest: claims.SnapshotDigest,
		FootprintDigest: strings.Repeat("b", 64), BaselineDigest: strings.Repeat("c", 64),
	}
	verifier := &fakeRestoreTokenVerifier{claims: claims, attestationClaims: attestationClaims}
	handler, err := NewTransportHTTPHandler(TransportHTTPConfig{
		Backend: backend, BearerValidator: BearerValidatorFunc(func(context.Context, string) bool { return true }), RestoreTokenVerifier: verifier,
	})
	if err != nil {
		t.Fatal(err)
	}
	authorization := `{"version":"1.0.0","id":"request-restore","session":"session-a","nonce":"nonce-restore","delivery_id":"delivery-restore","operation_id":"operation-restore","connection_id":"connection-a","restore_token":"restore-v1.payload.signature"}`
	authorizationResponse := httptest.NewRecorder()
	handler.ServeHTTP(authorizationResponse, authenticatedJSONRequest(http.MethodPost, RecoveryRestoreAuthorizationsPath, authorization))
	if authorizationResponse.Code != http.StatusOK {
		t.Fatalf("authorization status = %d body=%q", authorizationResponse.Code, authorizationResponse.Body.String())
	}
	if len(backend.authorizations) != 1 || backend.authorizations[0].claims != claims || backend.authorizations[0].attestation != attestationClaims || backend.authorizations[0].correlation.OperationID != "operation-restore" || backend.authorizations[0].token != "restore-v1.payload.signature" {
		t.Fatalf("authorizations = %+v", backend.authorizations)
	}
	var authorizationResult map[string]any
	if err := json.Unmarshal(authorizationResponse.Body.Bytes(), &authorizationResult); err != nil {
		t.Fatal(err)
	}
	if authorizationResult["source_operation_id"] != claims.SourceOperationID || authorizationResult["operation_kind"] != claims.OperationKind || authorizationResult["snapshot_id"] != claims.SnapshotID || authorizationResult["snapshot_digest"] != claims.SnapshotDigest || authorizationResult["footprint_digest"] != attestationClaims.FootprintDigest || authorizationResult["baseline_digest"] != attestationClaims.BaselineDigest {
		t.Fatalf("authorization result = %+v", authorizationResult)
	}

	restored := `{"version":"1.0.0","id":"request-restore","session":"session-a","nonce":"nonce-restore","delivery_id":"delivery-restore","operation_id":"operation-restore","connection_id":"connection-a","source_operation_id":"operation-source","snapshot_id":"snapshot-a","restore_token":"restore-v1.payload.signature"}`
	restoredResponse := httptest.NewRecorder()
	handler.ServeHTTP(restoredResponse, authenticatedJSONRequest(http.MethodPost, RecoveryRestoredPath, restored))
	if restoredResponse.Code != http.StatusOK || len(backend.restored) != 1 || backend.restored[0].claims != claims {
		t.Fatalf("restored response = %d %q registrations=%+v", restoredResponse.Code, restoredResponse.Body.String(), backend.restored)
	}

	mismatch := strings.Replace(restored, `"snapshot_id":"snapshot-a"`, `"snapshot_id":"snapshot-other"`, 1)
	mismatchResponse := httptest.NewRecorder()
	handler.ServeHTTP(mismatchResponse, authenticatedJSONRequest(http.MethodPost, RecoveryRestoredPath, mismatch))
	if mismatchResponse.Code != http.StatusConflict || len(backend.restored) != 1 {
		t.Fatalf("mismatch response = %d registrations=%+v", mismatchResponse.Code, backend.restored)
	}
}

func TestRecoveryRestoreAuthorizationDistinguishesUnavailableKey(t *testing.T) {
	backend := newFakeTransportBackend()
	verifier := &fakeRestoreTokenVerifier{err: ErrRestoreKeyUnavailable}
	handler, err := NewTransportHTTPHandler(TransportHTTPConfig{
		Backend: backend, BearerValidator: BearerValidatorFunc(func(context.Context, string) bool { return true }), RestoreTokenVerifier: verifier,
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"version":"1.0.0","id":"request-restore","session":"session-a","nonce":"nonce-restore","delivery_id":"delivery-restore","operation_id":"operation-restore","connection_id":"connection-a","restore_token":"restore-v1.payload.signature"}`
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedJSONRequest(http.MethodPost, RecoveryRestoreAuthorizationsPath, payload))
	if response.Code != http.StatusServiceUnavailable || len(backend.authorizations) != 0 {
		t.Fatalf("key unavailable response = %d authorizations=%+v", response.Code, backend.authorizations)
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
		"result":{"success":true,"scope":"range","sheet":"Revenue","affected_range":"B10","summary":"Updated Revenue!B10","restore_supported":true,"restore_token":"signed-token","undo_tool":"restore_operation"},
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
		Backend:            backend,
		BearerValidator:    BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" }),
		MaxEnvelopeBytes:   limit,
		RestoreTokenIssuer: &fakeRestoreTokenIssuer{attestation: "baseline-v1.payload.signature"},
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
