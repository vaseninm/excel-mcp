package sessions

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"excel-mcp/internal/confirmation"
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

func TestControlHTTPTerminalMutationReplayRebindsCorrelationWithoutDelivery(t *testing.T) {
	registry := newControlMutationRegistry(t)
	backend := ControlBackend{Registry: registry, CommandTimeout: time.Second}
	first := controlMutationSubmissionForOperation("terminal-replay", "first")
	type outcome struct {
		payload []byte
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		payload, err := backend.SubmitCommand(context.Background(), first)
		done <- outcome{payload: payload, err: err}
	}()
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	recovery := operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered)
	firstResult, err := json.Marshal(map[string]any{
		"version": protocol.CurrentVersion, "id": first.Correlation.RequestID,
		"session": first.Correlation.SessionID, "nonce": first.Correlation.Nonce,
		"delivery_id": first.Correlation.DeliveryID, "operation_id": first.Correlation.OperationID,
		"ok": true, "result": map[string]any{
			"success": true, "scope": "range", "sheet": "Sheet1", "affected_range": "A1",
			"summary": "Updated Sheet1!A1", "restore_supported": false, "marker": "cached",
		},
		"execution_state": relay.ExecutionSucceeded, "mutation_outcome": relay.MutationApplied,
		"recovery": recovery, "retry_safe": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	completion := relay.Completion{
		Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied,
		PayloadDigest: PayloadDigest(firstResult),
	}
	if _, err := registry.Complete(delivery.Snapshot.Correlation, completion, firstResult); err != nil {
		t.Fatal(err)
	}
	if result := <-done; result.err != nil || !bytes.Equal(result.payload, firstResult) {
		t.Fatalf("first SubmitCommand = (%s, %v)", result.payload, result.err)
	}

	replay := controlMutationSubmissionForOperation("terminal-replay", "replay")
	var replayCommand map[string]any
	if err := json.Unmarshal(replay.Payload, &replayCommand); err != nil {
		t.Fatal(err)
	}
	replayCommand["client_connection_id"] = "client-a"
	replayPayload, err := json.Marshal(replayCommand)
	if err != nil {
		t.Fatal(err)
	}
	handler, err := relay.NewControlHTTPHandler(relay.ControlHTTPConfig{
		Backend: backend,
		BearerValidator: relay.BearerValidatorFunc(func(_ context.Context, token string) bool {
			return token == "secret"
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, relay.CommandsPath, bytes.NewReader(replayPayload))
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("replay status = %d body %q, want 200", response.Code, response.Body.String())
	}
	assertCachedReplayResult(t, response.Body.Bytes(), replay, "cached")

	status, err := registry.OperationStatus(first.Correlation.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	assertCachedReplayResult(t, status.Body, first, "cached")
	if snapshot := registry.Sessions()[0]; snapshot.Queued != 0 || snapshot.Active != 0 {
		t.Fatalf("terminal replay created delivery: queued=%d active=%d", snapshot.Queued, snapshot.Active)
	}
}

func TestConfirmedOfficeJsRepeatUsesJournalBeforeTokenExpiryAndSessionCheck(t *testing.T) {
	registry := newControlMutationRegistry(t)
	confirmationClock := &fakeClock{now: time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)}
	tokens, err := confirmation.NewRegistry(confirmation.Config{TTL: time.Minute, Now: confirmationClock.Now})
	if err != nil {
		t.Fatal(err)
	}
	code := `context.workbook.worksheets.getActiveWorksheet().delete();`
	digest := sha256.Sum256([]byte(code))
	token, err := tokens.Issue(confirmation.Claims{
		ClientConnectionID: "client-officejs",
		SessionID:          "session-a",
		CodeHash:           fmt.Sprintf("%x", digest[:]),
	})
	if err != nil {
		t.Fatal(err)
	}
	backend := ControlBackend{Registry: registry, ConfirmationTokens: tokens, CommandTimeout: time.Second}
	first := confirmedOfficeJsSubmission("first", "operation-officejs", "client-officejs", code, token)
	type outcome struct {
		payload []byte
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		payload, err := backend.SubmitCommand(context.Background(), first)
		done <- outcome{payload: payload, err: err}
	}()
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	firstResult := confirmedOfficeJsSuccessResult(first)
	completion := relay.Completion{
		Execution:     relay.ExecutionSucceeded,
		Outcome:       relay.MutationApplied,
		PayloadDigest: PayloadDigest(firstResult),
	}
	if _, err := registry.CompleteWithRecovery(
		delivery.Snapshot.Correlation,
		completion,
		firstResult,
		operations.UnavailableRecovery(operations.RecoveryReasonNotSupported),
	); err != nil {
		t.Fatal(err)
	}
	if result := <-done; result.err != nil || !bytes.Equal(result.payload, firstResult) {
		t.Fatalf("first confirmed execution = (%s, %v)", result.payload, result.err)
	}

	confirmationClock.Advance(2 * time.Minute)
	if err := registry.Disconnect("session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	repeat := confirmedOfficeJsSubmission("repeat", "operation-officejs", "client-officejs", code, token)
	payload, err := backend.SubmitCommand(context.Background(), repeat)
	if err != nil {
		t.Fatalf("known repeat after expiry/disconnect: %v", err)
	}
	assertConfirmedOfficeJsSuccess(t, payload, repeat)
	if snapshot := registry.Sessions()[0]; snapshot.Queued != 0 || snapshot.Active != 0 {
		t.Fatalf("known repeat created a delivery: queued=%d active=%d", snapshot.Queued, snapshot.Active)
	}
}

func TestConfirmedOfficeJsRejectsTokenReuseBeforeDelivery(t *testing.T) {
	registry := newControlMutationRegistry(t)
	tokens, err := confirmation.NewRegistry(confirmation.Config{})
	if err != nil {
		t.Fatal(err)
	}
	code := `return 1;`
	digest := sha256.Sum256([]byte(code))
	token, err := tokens.Issue(confirmation.Claims{
		ClientConnectionID: "client-officejs",
		SessionID:          "session-a",
		CodeHash:           fmt.Sprintf("%x", digest[:]),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tokens.Bind(token, confirmation.Claims{
		ClientConnectionID: "client-officejs",
		SessionID:          "session-a",
		CodeHash:           fmt.Sprintf("%x", digest[:]),
	}, "operation-original"); err != nil {
		t.Fatal(err)
	}
	backend := ControlBackend{Registry: registry, ConfirmationTokens: tokens, CommandTimeout: time.Second}
	submission := confirmedOfficeJsSubmission("reuse", "operation-other", "client-officejs", code, token)
	payload, err := backend.SubmitCommand(context.Background(), submission)
	if err != nil {
		t.Fatal(err)
	}
	assertConfirmationFailure(t, payload, submission)
	if snapshot := registry.Sessions()[0]; snapshot.Queued != 0 || snapshot.Active != 0 {
		t.Fatalf("rejected confirmation created a delivery: queued=%d active=%d", snapshot.Queued, snapshot.Active)
	}
}

func TestConfirmedOfficeJsRejectsMissingExpiredOrSubstitutedConfirmation(t *testing.T) {
	baseCode := `return 1;`
	for _, test := range []struct {
		name      string
		clientID  string
		sessionID string
		code      string
		token     bool
		expired   bool
	}{
		{name: "force without token", clientID: "client-officejs", sessionID: "session-a", code: baseCode},
		{name: "expired token", clientID: "client-officejs", sessionID: "session-a", code: baseCode, token: true, expired: true},
		{name: "substituted code", clientID: "client-officejs", sessionID: "session-a", code: `return 2;`, token: true},
		{name: "substituted workbook", clientID: "client-officejs", sessionID: "session-b", code: baseCode, token: true},
		{name: "substituted client", clientID: "client-other", sessionID: "session-a", code: baseCode, token: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry := newControlMutationRegistry(t)
			if err := registry.Register(Workbook{ID: "session-b", ConnectionID: "connection-b", Name: "B.xlsx", ActiveSheet: "Sheet1"}); err != nil {
				t.Fatal(err)
			}
			clock := &fakeClock{now: time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)}
			tokens, err := confirmation.NewRegistry(confirmation.Config{TTL: time.Minute, Now: clock.Now})
			if err != nil {
				t.Fatal(err)
			}
			token := ""
			if test.token {
				digest := sha256.Sum256([]byte(baseCode))
				token, err = tokens.Issue(confirmation.Claims{
					ClientConnectionID: "client-officejs",
					SessionID:          "session-a",
					CodeHash:           fmt.Sprintf("%x", digest[:]),
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if test.expired {
				clock.Advance(time.Minute)
			}
			backend := ControlBackend{Registry: registry, ConfirmationTokens: tokens, CommandTimeout: time.Second}
			submission := confirmedOfficeJsSubmissionForSession("rejected", "operation-rejected", test.clientID, test.sessionID, test.code, token)
			payload, err := backend.SubmitCommand(context.Background(), submission)
			if err != nil {
				t.Fatal(err)
			}
			assertConfirmationFailure(t, payload, submission)
			for _, snapshot := range registry.Sessions() {
				if snapshot.Queued != 0 || snapshot.Active != 0 {
					t.Fatalf("rejected confirmation created a delivery in %s", snapshot.Workbook.ID)
				}
			}
		})
	}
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
	return controlMutationSubmissionForOperation(suffix, suffix)
}

func controlMutationSubmissionForOperation(operationSuffix, transportSuffix string) relay.CommandSubmission {
	operationID := "operation-" + operationSuffix
	correlation := relay.Correlation{
		RequestID: relay.RequestID("request-" + transportSuffix), SessionID: "session-a", Nonce: relay.Nonce("nonce-" + transportSuffix),
		DeliveryID: relay.DeliveryID("delivery-" + transportSuffix), OperationID: relay.OperationID(operationID),
	}
	arguments := json.RawMessage(`{"session":"session-a","sheet":"Sheet1","range":"A1","values":[[1]],"operation_id":"` + operationID + `"}`)
	return relay.CommandSubmission{
		Correlation: correlation, Tool: "set_range", Arguments: arguments,
		Payload: json.RawMessage(`{"version":"1.0.0","id":"` + string(correlation.RequestID) + `","session":"session-a","tool":"set_range","arguments":` + string(arguments) + `,"nonce":"` + string(correlation.Nonce) + `","delivery_id":"` + string(correlation.DeliveryID) + `","operation_id":"` + operationID + `"}`),
	}
}

func confirmedOfficeJsSubmission(transportSuffix, operationID, clientID, code, token string) relay.CommandSubmission {
	return confirmedOfficeJsSubmissionForSession(transportSuffix, operationID, clientID, "session-a", code, token)
}

func confirmedOfficeJsSubmissionForSession(transportSuffix, operationID, clientID, sessionID, code, token string) relay.CommandSubmission {
	correlation := relay.Correlation{
		RequestID: relay.RequestID("request-" + transportSuffix), SessionID: relay.SessionID(sessionID), Nonce: relay.Nonce("nonce-" + transportSuffix),
		DeliveryID: relay.DeliveryID("delivery-" + transportSuffix), OperationID: relay.OperationID(operationID),
	}
	arguments, _ := json.Marshal(map[string]any{
		"code": code, "force": true, "operation_id": operationID, "confirmation_token": token,
	})
	payload, _ := json.Marshal(map[string]any{
		"version": protocol.CurrentVersion, "id": correlation.RequestID, "session": correlation.SessionID,
		"tool": "execute_officejs", "arguments": json.RawMessage(arguments), "nonce": correlation.Nonce,
		"delivery_id": correlation.DeliveryID, "operation_id": correlation.OperationID,
	})
	return relay.CommandSubmission{
		Correlation: correlation, ClientConnectionID: clientID, Tool: "execute_officejs",
		Arguments: arguments, Payload: payload,
	}
}

func confirmedOfficeJsSuccessResult(submission relay.CommandSubmission) []byte {
	payload, _ := json.Marshal(map[string]any{
		"version": protocol.CurrentVersion, "id": submission.Correlation.RequestID,
		"session": submission.Correlation.SessionID, "nonce": submission.Correlation.Nonce,
		"delivery_id": submission.Correlation.DeliveryID, "operation_id": submission.Correlation.OperationID,
		"ok": true, "result": map[string]any{
			"success": true, "scope": "workbook", "summary": "Executed script", "restore_supported": false,
			"script_result": 1, "result_bytes": 1,
		},
		"execution_state": relay.ExecutionSucceeded, "mutation_outcome": relay.MutationApplied,
		"recovery": operations.UnavailableRecovery(operations.RecoveryReasonNotSupported), "retry_safe": false,
	})
	return payload
}

func assertConfirmedOfficeJsSuccess(t *testing.T, payload []byte, submission relay.CommandSubmission) {
	t.Helper()
	if err := protocol.ValidateResult(payload); err != nil {
		t.Fatalf("confirmed result schema = %v\n%s", err, payload)
	}
	var result struct {
		ID          relay.RequestID   `json:"id"`
		DeliveryID  relay.DeliveryID  `json:"delivery_id"`
		OperationID relay.OperationID `json:"operation_id"`
		OK          bool              `json:"ok"`
	}
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatal(err)
	}
	if !result.OK || result.ID != submission.Correlation.RequestID || result.DeliveryID != submission.Correlation.DeliveryID || result.OperationID != submission.Correlation.OperationID {
		t.Fatalf("confirmed cached correlation = %+v", result)
	}
}

func assertConfirmationFailure(t *testing.T, payload []byte, submission relay.CommandSubmission) {
	t.Helper()
	if err := protocol.ValidateResult(payload); err != nil {
		t.Fatalf("confirmation failure schema = %v\n%s", err, payload)
	}
	var result struct {
		ID              relay.RequestID       `json:"id"`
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
	if result.ID != submission.Correlation.RequestID || result.OperationID != submission.Correlation.OperationID || result.Error.Code != "DESTRUCTIVE_CONFIRMATION_REQUIRED" || result.Execution != relay.ExecutionNotStarted || result.MutationOutcome != relay.MutationNotApplied || !result.RetrySafe {
		t.Fatalf("confirmation failure = %+v", result)
	}
	if result.Recovery != operations.UnavailableRecovery(operations.RecoveryReasonNotSupported) {
		t.Fatalf("confirmation recovery = %+v", result.Recovery)
	}
}

func assertCachedReplayResult(t *testing.T, payload []byte, submission relay.CommandSubmission, marker string) {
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
		Recovery        operations.Recovery   `json:"recovery"`
		RetrySafe       bool                  `json:"retry_safe"`
		Result          struct {
			Marker string `json:"marker"`
		} `json:"result"`
	}
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatal(err)
	}
	if result.ID != submission.Correlation.RequestID || result.Session != submission.Correlation.SessionID || result.Nonce != submission.Correlation.Nonce || result.DeliveryID != submission.Correlation.DeliveryID || result.OperationID != submission.Correlation.OperationID {
		t.Fatalf("result correlation = %+v", result)
	}
	if result.Execution != relay.ExecutionSucceeded || result.MutationOutcome != relay.MutationApplied || result.Recovery.State != "unavailable" || result.Recovery.Reason != operations.RecoveryReasonSnapshotNotRegistered || result.RetrySafe || result.Result.Marker != marker {
		t.Fatalf("cached semantic result changed: %+v", result)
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
