package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"excel-mcp/internal/confirmation"
	"excel-mcp/internal/operations"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

const defaultControlCommandTimeout = 30 * time.Second

// ControlBackend adapts Registry to relay.ControlBackend. It contains no
// selected-workbook state: every submission is already bound to one session.
type ControlBackend struct {
	Registry           *Registry
	CommandTimeout     time.Duration
	ConfirmationTokens ConfirmationTokenIssuer
}

type ConfirmationTokenIssuer interface {
	Issue(confirmation.Claims) (string, error)
}

func (backend ControlBackend) ListSessions(ctx context.Context) ([]relay.ControlSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if backend.Registry == nil {
		return nil, relay.ErrTransportUnavailable
	}
	snapshots := backend.Registry.Sessions()
	result := make([]relay.ControlSession, 0, len(snapshots))
	for _, snapshot := range snapshots {
		if !snapshot.Connected {
			continue
		}
		result = append(result, relay.ControlSession{
			Session:     snapshot.Workbook.ID,
			Name:        snapshot.Workbook.Name,
			ActiveSheet: snapshot.Workbook.ActiveSheet,
		})
	}
	return result, nil
}

func (backend ControlBackend) ValidateSession(ctx context.Context, sessionID relay.SessionID) (relay.ControlSession, error) {
	if err := ctx.Err(); err != nil {
		return relay.ControlSession{}, err
	}
	if backend.Registry == nil {
		return relay.ControlSession{}, relay.ErrTransportUnavailable
	}
	for _, snapshot := range backend.Registry.Sessions() {
		if snapshot.Workbook.ID != sessionID {
			continue
		}
		if !snapshot.Connected {
			return relay.ControlSession{}, relay.ErrTransportDisconnected
		}
		return relay.ControlSession{
			Session:     snapshot.Workbook.ID,
			Name:        snapshot.Workbook.Name,
			ActiveSheet: snapshot.Workbook.ActiveSheet,
		}, nil
	}
	return relay.ControlSession{}, relay.ErrTransportNotFound
}

func (backend ControlBackend) OperationStatus(ctx context.Context, operationID relay.OperationID) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if backend.Registry == nil {
		return nil, relay.ErrTransportUnavailable
	}
	status, err := backend.Registry.OperationStatus(operationID)
	if err != nil {
		return nil, mapTransportError(err)
	}
	payload, err := json.Marshal(status)
	if err != nil || protocol.ValidateOperationStatus(payload) != nil {
		return nil, relay.ErrTransportUnavailable
	}
	return payload, nil
}

func (backend ControlBackend) SubmitCommand(ctx context.Context, submission relay.CommandSubmission) ([]byte, error) {
	if backend.Registry == nil {
		return nil, relay.ErrTransportUnavailable
	}
	if _, err := backend.ValidateSession(ctx, submission.Correlation.SessionID); err != nil {
		return nil, err
	}
	timeout := backend.CommandTimeout
	if timeout < 0 {
		return nil, relay.ErrTransportUnavailable
	}
	if timeout == 0 {
		timeout = defaultControlCommandTimeout
	}
	waitContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deadline, ok := waitContext.Deadline()
	if !ok {
		return nil, relay.ErrTransportUnavailable
	}

	kind := relay.KindRead
	recovery := operations.Recovery{}
	if submission.Correlation.OperationID != "" {
		kind = relay.KindMutation
		recovery = operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered)
	}
	handle, err := backend.Registry.Enqueue(Request{
		Correlation: submission.Correlation,
		Kind:        kind,
		Payload:     append(json.RawMessage(nil), submission.Payload...),
		Tool:        submission.Tool,
		Arguments:   append(json.RawMessage(nil), submission.Arguments...),
		Recovery:    recovery,
		Deadline:    deadline,
	})
	if err != nil {
		var known *OperationKnownError
		if errors.As(err, &known) && known.Status.ResultAvailable {
			return correlateCachedResult(known.Status.Body, submission.Correlation)
		}
		return nil, mapTransportError(err)
	}
	result, err := handle.Wait(waitContext)
	if err != nil {
		if kind == relay.KindMutation && errors.Is(err, ErrOutcomeUnknown) {
			return backend.mutationFailureResult(submission, "OPERATION_OUTCOME_UNKNOWN", "The mutation may have reached Excel; query operation status before retrying")
		}
		if kind == relay.KindMutation && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return backend.mutationFailureResult(submission, "TIMEOUT", "The mutation expired before dispatch")
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, mapTransportError(err)
	}
	payload := append([]byte(nil), result.Payload...)
	if submission.Tool == "execute_officejs" {
		return backend.decorateOfficeJsPreview(payload, submission)
	}
	return payload, nil
}

func (backend ControlBackend) decorateOfficeJsPreview(payload []byte, submission relay.CommandSubmission) ([]byte, error) {
	var arguments struct {
		Code  string `json:"code"`
		Force bool   `json:"force"`
	}
	if json.Unmarshal(submission.Arguments, &arguments) != nil || arguments.Code == "" {
		return nil, relay.ErrTransportUnavailable
	}
	if arguments.Force {
		return payload, nil
	}

	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			RequiresConfirmation bool   `json:"requires_confirmation"`
			Session              string `json:"session"`
			Scope                string `json:"scope"`
			RestoreSupported     bool   `json:"restore_supported"`
			Effects              string `json:"effects"`
			CodeHash             string `json:"code_hash"`
			ConfirmationToken    string `json:"confirmation_token"`
		} `json:"result"`
	}
	if json.Unmarshal(payload, &envelope) != nil {
		return nil, relay.ErrTransportUnavailable
	}
	if !envelope.OK {
		return payload, nil
	}
	digest := sha256.Sum256([]byte(arguments.Code))
	codeHash := fmt.Sprintf("%x", digest[:])
	preview := envelope.Result
	if !preview.RequiresConfirmation || preview.Session != string(submission.Correlation.SessionID) ||
		preview.Scope != "workbook" || preview.RestoreSupported || preview.Effects != "unknown" ||
		preview.CodeHash != codeHash || preview.ConfirmationToken != "relay-pending" || backend.ConfirmationTokens == nil {
		return nil, relay.ErrTransportUnavailable
	}

	token, err := backend.ConfirmationTokens.Issue(confirmation.Claims{
		ClientConnectionID: submission.ClientConnectionID,
		SessionID:          string(submission.Correlation.SessionID),
		CodeHash:           codeHash,
	})
	if err != nil {
		return nil, relay.ErrTransportUnavailable
	}

	var object map[string]any
	if json.Unmarshal(payload, &object) != nil {
		return nil, relay.ErrTransportUnavailable
	}
	result, ok := object["result"].(map[string]any)
	if !ok {
		return nil, relay.ErrTransportUnavailable
	}
	result["code_hash"] = codeHash
	result["confirmation_token"] = token
	decorated, err := json.Marshal(object)
	if err != nil || protocol.ValidateResult(decorated) != nil {
		return nil, relay.ErrTransportUnavailable
	}
	return decorated, nil
}

func correlateCachedResult(payload []byte, correlation relay.Correlation) ([]byte, error) {
	if err := protocol.ValidateResult(payload); err != nil {
		return nil, relay.ErrTransportUnavailable
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(payload, &result); err != nil {
		return nil, relay.ErrTransportUnavailable
	}
	fields := map[string]any{
		"id":           correlation.RequestID,
		"session":      correlation.SessionID,
		"nonce":        correlation.Nonce,
		"delivery_id":  correlation.DeliveryID,
		"operation_id": correlation.OperationID,
	}
	for name, value := range fields {
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, relay.ErrTransportUnavailable
		}
		result[name] = encoded
	}
	correlated, err := json.Marshal(result)
	if err != nil {
		return nil, relay.ErrTransportUnavailable
	}
	if err := protocol.ValidateResult(correlated); err != nil {
		return nil, relay.ErrTransportUnavailable
	}
	return correlated, nil
}

func (backend ControlBackend) mutationFailureResult(submission relay.CommandSubmission, code, message string) ([]byte, error) {
	status, err := backend.Registry.OperationStatus(submission.Correlation.OperationID)
	if err != nil {
		return nil, mapTransportError(err)
	}
	result := map[string]any{
		"version":          protocol.CurrentVersion,
		"id":               submission.Correlation.RequestID,
		"session":          submission.Correlation.SessionID,
		"nonce":            submission.Correlation.Nonce,
		"delivery_id":      submission.Correlation.DeliveryID,
		"ok":               false,
		"error":            map[string]any{"code": code, "message": message},
		"operation_id":     submission.Correlation.OperationID,
		"execution_state":  status.Record.Execution,
		"mutation_outcome": status.Record.Outcome,
		"recovery":         status.Record.Recovery,
		"retry_safe":       status.Record.Execution == relay.ExecutionNotStarted,
	}
	payload, err := json.Marshal(result)
	if err != nil {
		return nil, relay.ErrTransportUnavailable
	}
	if err := protocol.ValidateResult(payload); err != nil {
		return nil, relay.ErrTransportUnavailable
	}
	return payload, nil
}
