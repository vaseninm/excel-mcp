package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

func TestControlBackendListsOnlyConnectedAndValidatesExactSession(t *testing.T) {
	registry, err := NewRegistry(Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	for _, workbook := range []Workbook{
		{ID: "session-a", ConnectionID: "connection-a", Name: "Same.xlsx", ActiveSheet: "A"},
		{ID: "session-b", ConnectionID: "connection-b", Name: "Same.xlsx", ActiveSheet: "B"},
	} {
		if err := registry.Register(workbook); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.Disconnect("session-b", "connection-b"); err != nil {
		t.Fatal(err)
	}
	backend := ControlBackend{Registry: registry}
	sessions, err := backend.ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Session != "session-a" || sessions[0].ActiveSheet != "A" {
		t.Fatalf("sessions = %+v", sessions)
	}
	if _, err := backend.ValidateSession(context.Background(), "session-a"); err != nil {
		t.Fatalf("validate connected: %v", err)
	}
	if _, err := backend.ValidateSession(context.Background(), "session-b"); !errors.Is(err, relay.ErrTransportDisconnected) {
		t.Fatalf("validate disconnected = %v", err)
	}
	if _, err := backend.ValidateSession(context.Background(), "missing"); !errors.Is(err, relay.ErrTransportNotFound) {
		t.Fatalf("validate missing = %v", err)
	}
}

func TestControlBackendCommandTimeoutCapsCallerDeadline(t *testing.T) {
	registry, err := NewRegistry(Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	if err := registry.Register(Workbook{
		ID: "session-a", ConnectionID: "connection-a", Name: "A.xlsx", ActiveSheet: "Sheet1",
	}); err != nil {
		t.Fatal(err)
	}
	backend := ControlBackend{Registry: registry, CommandTimeout: 20 * time.Millisecond}
	callerContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := time.Now()
	_, err = backend.SubmitCommand(callerContext, relay.CommandSubmission{
		Correlation: relay.Correlation{
			RequestID: "request-a", SessionID: "session-a", Nonce: "nonce-a", DeliveryID: "delivery-a",
		},
		Tool:      "get_selection",
		Arguments: json.RawMessage(`{}`),
		Payload:   json.RawMessage(`{"version":"1.0.0"}`),
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("SubmitCommand error = %v, want deadline exceeded", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("configured timeout was not applied: %s", elapsed)
	}
}

func TestControlBackendRoutesOnlySubmissionSession(t *testing.T) {
	registry, err := NewRegistry(Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	for _, workbook := range []Workbook{
		{ID: "session-a", ConnectionID: "connection-a", Name: "A.xlsx", ActiveSheet: "Sheet1"},
		{ID: "session-b", ConnectionID: "connection-b", Name: "B.xlsx", ActiveSheet: "Sheet1"},
	} {
		if err := registry.Register(workbook); err != nil {
			t.Fatal(err)
		}
	}
	backend := ControlBackend{Registry: registry, CommandTimeout: time.Second}
	payload := []byte(`{"version":"1.0.0","id":"request-b","session":"session-b","tool":"get_selection","arguments":{},"nonce":"nonce-b","delivery_id":"delivery-b"}`)
	submission := relay.CommandSubmission{
		Correlation: relay.Correlation{
			RequestID:  "request-b",
			SessionID:  "session-b",
			Nonce:      "nonce-b",
			DeliveryID: "delivery-b",
		},
		ClientConnectionID: "client-a",
		Tool:               "get_selection",
		Arguments:          json.RawMessage(`{}`),
		Payload:            payload,
	}
	type outcome struct {
		payload []byte
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := backend.SubmitCommand(context.Background(), submission)
		done <- outcome{payload: result, err: err}
	}()

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := registry.Next(cancelled, "session-a", "connection-a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("unselected session received work: %v", err)
	}
	delivery, err := registry.Next(context.Background(), "session-b", "connection-b")
	if err != nil {
		t.Fatal(err)
	}
	if delivery.Snapshot.Correlation != submission.Correlation {
		t.Fatalf("delivery correlation = %+v", delivery.Snapshot.Correlation)
	}
	result := []byte(`{"version":"1.0.0","id":"request-b","session":"session-b","nonce":"nonce-b","delivery_id":"delivery-b","ok":true,"result":{"selected":"b"}}`)
	completion := relay.Completion{
		Execution:     relay.ExecutionSucceeded,
		Outcome:       relay.MutationNotApplicable,
		PayloadDigest: PayloadDigest(result),
	}
	if _, err := registry.Complete(submission.Correlation, completion, result); err != nil {
		t.Fatal(err)
	}
	returned := <-done
	if returned.err != nil || string(returned.payload) != string(result) {
		t.Fatalf("SubmitCommand = (%s, %v)", returned.payload, returned.err)
	}
}

func TestControlBackendRejectsMissingOrDisconnectedExplicitTarget(t *testing.T) {
	registry, err := NewRegistry(Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	backend := ControlBackend{Registry: registry, CommandTimeout: time.Second}
	for _, sessionID := range []relay.SessionID{"", "missing"} {
		_, err := backend.SubmitCommand(context.Background(), relay.CommandSubmission{
			Correlation: relay.Correlation{RequestID: "request", SessionID: sessionID, Nonce: "nonce", DeliveryID: "delivery"},
		})
		if !errors.Is(err, relay.ErrTransportNotFound) {
			t.Fatalf("session %q error = %v", sessionID, err)
		}
	}
}

func TestControlTransportErrorMappingPreservesDisconnectedAndExpired(t *testing.T) {
	if err := mapTransportError(ErrSessionDisconnected); !errors.Is(err, relay.ErrTransportDisconnected) {
		t.Fatalf("disconnected mapping = %v", err)
	}
	if err := mapTransportError(ErrRequestExpired); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired mapping = %v", err)
	}
}

func TestControlBackendQueuedMutationTimeoutReturnsRetrySafeResult(t *testing.T) {
	registry := newControlMutationRegistry(t)
	backend := ControlBackend{Registry: registry, CommandTimeout: 20 * time.Millisecond}
	submission := controlMutationSubmission("queued")

	payload, err := backend.SubmitCommand(context.Background(), submission)
	if err != nil {
		t.Fatalf("SubmitCommand error = %v", err)
	}
	assertControlMutationFailure(t, payload, submission, "TIMEOUT", relay.ExecutionNotStarted, relay.MutationNotApplied, true)
}

func TestControlBackendDispatchedMutationTimeoutReturnsUnknownResult(t *testing.T) {
	registry := newControlMutationRegistry(t)
	backend := ControlBackend{Registry: registry, CommandTimeout: 100 * time.Millisecond}
	submission := controlMutationSubmission("dispatched")
	type outcome struct {
		payload []byte
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		payload, err := backend.SubmitCommand(context.Background(), submission)
		done <- outcome{payload: payload, err: err}
	}()
	if _, err := registry.Next(context.Background(), "session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	result := <-done
	if result.err != nil {
		t.Fatalf("SubmitCommand error = %v", result.err)
	}
	assertControlMutationFailure(t, result.payload, submission, "OPERATION_OUTCOME_UNKNOWN", relay.ExecutionUnknown, relay.MutationUnknown, false)
}

func TestControlBackendCallerCancellationBeforeMutationDispatchPropagates(t *testing.T) {
	registry := newControlMutationRegistry(t)
	backend := ControlBackend{Registry: registry, CommandTimeout: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := backend.SubmitCommand(ctx, controlMutationSubmission("cancelled")); !errors.Is(err, context.Canceled) {
		t.Fatalf("SubmitCommand error = %v, want context cancellation", err)
	}
}

func TestControlBackendCallerCancellationAfterMutationDispatchReturnsUnknown(t *testing.T) {
	registry := newControlMutationRegistry(t)
	backend := ControlBackend{Registry: registry, CommandTimeout: time.Second}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	submission := controlMutationSubmission("caller-cancelled-after-dispatch")
	type outcome struct {
		payload []byte
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		payload, err := backend.SubmitCommand(ctx, submission)
		done <- outcome{payload: payload, err: err}
	}()
	if _, err := registry.Next(context.Background(), "session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	cancel()
	result := <-done
	if result.err != nil {
		t.Fatalf("SubmitCommand error = %v", result.err)
	}
	assertControlMutationFailure(t, result.payload, submission, "OPERATION_OUTCOME_UNKNOWN", relay.ExecutionUnknown, relay.MutationUnknown, false)
}

func newControlMutationRegistry(t *testing.T) *Registry {
	t.Helper()
	store, err := operations.Open(operations.Config{Directory: filepath.Join(t.TempDir(), "operations")})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := NewRegistry(Config{OperationStore: store})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	if err := registry.Register(Workbook{ID: "session-a", ConnectionID: "connection-a", Name: "A.xlsx", ActiveSheet: "Sheet1"}); err != nil {
		t.Fatal(err)
	}
	return registry
}

func controlMutationSubmission(suffix string) relay.CommandSubmission {
	operationID := "operation-" + suffix
	correlation := relay.Correlation{
		RequestID: relay.RequestID("request-" + suffix), SessionID: "session-a", Nonce: relay.Nonce("nonce-" + suffix),
		DeliveryID: relay.DeliveryID("delivery-" + suffix), OperationID: relay.OperationID(operationID),
	}
	arguments := json.RawMessage(`{"session":"session-a","address":"A1","values":[[1]],"operation_id":"` + operationID + `"}`)
	return relay.CommandSubmission{
		Correlation: correlation, Tool: "set_range", Arguments: arguments,
		Payload: json.RawMessage(`{"version":"1.0.0","id":"` + string(correlation.RequestID) + `","session":"session-a","tool":"set_range","arguments":` + string(arguments) + `,"nonce":"` + string(correlation.Nonce) + `","delivery_id":"` + string(correlation.DeliveryID) + `","operation_id":"` + operationID + `"}`),
	}
}

func assertControlMutationFailure(t *testing.T, payload []byte, submission relay.CommandSubmission, code string, execution relay.ExecutionState, outcome relay.MutationOutcome, retrySafe bool) {
	t.Helper()
	if err := protocol.ValidateResult(payload); err != nil {
		t.Fatalf("result schema = %v\n%s", err, payload)
	}
	var result struct {
		ID              relay.RequestID       `json:"id"`
		Session         relay.SessionID       `json:"session"`
		Nonce           relay.Nonce           `json:"nonce"`
		DeliveryID      relay.DeliveryID      `json:"delivery_id"`
		OperationID     relay.OperationID     `json:"operation_id"`
		Execution       relay.ExecutionState  `json:"execution_state"`
		MutationOutcome relay.MutationOutcome `json:"mutation_outcome"`
		RetrySafe       bool                  `json:"retry_safe"`
		Recovery        operations.Recovery   `json:"recovery"`
		Error           struct{ Code string } `json:"error"`
	}
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatal(err)
	}
	if result.ID != submission.Correlation.RequestID || result.Session != submission.Correlation.SessionID || result.Nonce != submission.Correlation.Nonce || result.DeliveryID != submission.Correlation.DeliveryID || result.OperationID != submission.Correlation.OperationID {
		t.Fatalf("result correlation = %+v", result)
	}
	if result.Error.Code != code || result.Execution != execution || result.MutationOutcome != outcome || result.RetrySafe != retrySafe {
		t.Fatalf("result state = %+v", result)
	}
	if result.Recovery.State != "unavailable" || result.Recovery.Reason != operations.RecoveryReasonSnapshotNotRegistered {
		t.Fatalf("recovery = %+v", result.Recovery)
	}
}
