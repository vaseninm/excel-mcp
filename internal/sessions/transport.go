package sessions

import (
	"context"
	"errors"
	"fmt"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/relay"
)

// TransportBackend adapts Registry to relay.TransportBackend without moving
// HTTP concerns into the session state machine.
type TransportBackend struct {
	Registry *Registry
}

// RegisterSession issues a brand new workbook session. The relay chooses the
// session id; the Add-in supplies only its connection id and display metadata.
func (backend TransportBackend) RegisterSession(connectionID, name, activeSheet string) (relay.TransportRegistration, error) {
	if backend.Registry == nil {
		return relay.TransportRegistration{}, relay.ErrTransportUnavailable
	}
	workbook, credential, err := backend.Registry.RegisterNew(ConnectionID(connectionID), name, activeSheet)
	if err != nil {
		return relay.TransportRegistration{}, mapRegistrationError(err)
	}
	return relay.TransportRegistration{SessionID: workbook.ID, ResumeCredential: string(credential)}, nil
}

// ResumeSession restores the exact session the credential proves. Workbook
// name and active sheet are refreshed display metadata and never select a
// session, so two books with the same name stay unrelated.
func (backend TransportBackend) ResumeSession(credential, connectionID, name, activeSheet string) (relay.TransportRegistration, error) {
	if backend.Registry == nil {
		return relay.TransportRegistration{}, relay.ErrTransportUnavailable
	}
	workbook, err := backend.Registry.Resume(ResumeCredential(credential), ConnectionID(connectionID), name, activeSheet)
	if err != nil {
		return relay.TransportRegistration{}, mapRegistrationError(err)
	}
	return relay.TransportRegistration{SessionID: workbook.ID, Resumed: true}, nil
}

func mapRegistrationError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, ErrResumeCredentialInvalid):
		return fmt.Errorf("%w: %v", relay.ErrTransportCredentialRejected, err)
	case errors.Is(err, ErrInvalidSession), errors.Is(err, ErrSessionExists):
		return fmt.Errorf("%w: %v", relay.ErrTransportConflict, err)
	default:
		return fmt.Errorf("%w: %v", relay.ErrTransportUnavailable, err)
	}
}

func (backend TransportBackend) NextDelivery(ctx context.Context, sessionID relay.SessionID, connectionID string) (relay.TransportDelivery, error) {
	if backend.Registry == nil {
		return relay.TransportDelivery{}, relay.ErrTransportUnavailable
	}
	delivery, err := backend.Registry.Next(ctx, sessionID, ConnectionID(connectionID))
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return relay.TransportDelivery{}, err
		}
		return relay.TransportDelivery{}, mapTransportError(err)
	}
	return relay.TransportDelivery{Snapshot: delivery.Snapshot, Payload: delivery.Payload}, nil
}

func (backend TransportBackend) AcknowledgeDelivery(correlation relay.Correlation) error {
	if backend.Registry == nil {
		return relay.ErrTransportUnavailable
	}
	return mapTransportError(backend.Registry.Acknowledge(correlation))
}

func (backend TransportBackend) RegisterRecoverySnapshot(correlation relay.Correlation, connectionID string, binding relay.RecoverySnapshotBinding) error {
	if backend.Registry == nil {
		return relay.ErrTransportUnavailable
	}
	return mapTransportError(backend.Registry.RegisterRecoverySnapshot(
		correlation,
		ConnectionID(connectionID),
		binding,
	))
}

func (backend TransportBackend) RegisterRecoveryBaseline(correlation relay.Correlation, connectionID string, binding relay.RecoveryBaselineBinding) error {
	if backend.Registry == nil {
		return relay.ErrTransportUnavailable
	}
	return mapTransportError(backend.Registry.RegisterRecoveryBaseline(
		correlation,
		ConnectionID(connectionID),
		binding,
	))
}

func (backend TransportBackend) RecoveryBaselineAttestation(correlation relay.Correlation, connectionID string, claims relay.RestoreTokenClaims, restoreToken string) (string, error) {
	if backend.Registry == nil {
		return "", relay.ErrTransportUnavailable
	}
	attestation, err := backend.Registry.RecoveryBaselineAttestation(correlation, ConnectionID(connectionID), claims, restoreToken)
	return attestation, mapTransportError(err)
}

func (backend TransportBackend) AuthorizeRecoveryRestore(correlation relay.Correlation, connectionID string, claims relay.RestoreTokenClaims, attestation relay.BaselineAttestationClaims, restoreToken string) error {
	if backend.Registry == nil {
		return relay.ErrTransportUnavailable
	}
	return mapTransportError(backend.Registry.AuthorizeRecoveryRestore(
		correlation,
		ConnectionID(connectionID),
		claims,
		attestation,
		restoreToken,
	))
}

func (backend TransportBackend) MarkRecoveryRestored(correlation relay.Correlation, connectionID string, claims relay.RestoreTokenClaims, restoreToken string) error {
	if backend.Registry == nil {
		return relay.ErrTransportUnavailable
	}
	return mapTransportError(backend.Registry.MarkRecoveryRestored(
		correlation,
		ConnectionID(connectionID),
		claims,
		restoreToken,
	))
}

func (backend TransportBackend) CompleteDelivery(correlation relay.Correlation, completion relay.Completion, payload []byte, recovery relay.TransportRecovery) (relay.CompletionDisposition, error) {
	if backend.Registry == nil {
		return "", relay.ErrTransportUnavailable
	}
	operationRecovery := operations.Recovery{
		State:        recovery.State,
		SnapshotID:   recovery.SnapshotID,
		RestoreToken: recovery.RestoreToken,
		Reason:       recovery.Reason,
	}
	disposition, err := backend.Registry.CompleteWithRecovery(correlation, completion, payload, operationRecovery)
	if errors.Is(err, ErrRequestNotFound) && correlation.OperationID != "" {
		disposition, err = backend.Registry.CompleteRecoveredOperation(correlation, completion, payload, operationRecovery)
	}
	if err != nil {
		return "", mapTransportError(err)
	}
	return disposition, nil
}

func (backend TransportBackend) DisconnectStream(sessionID relay.SessionID, connectionID string) error {
	if backend.Registry == nil {
		return relay.ErrTransportUnavailable
	}
	return mapTransportError(backend.Registry.Disconnect(sessionID, ConnectionID(connectionID)))
}

func mapTransportError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, ErrRequestNotFound), errors.Is(err, ErrSessionNotFound), errors.Is(err, operations.ErrOperationNotFound):
		return fmt.Errorf("%w: %v", relay.ErrTransportNotFound, err)
	case errors.Is(err, ErrSessionDisconnected):
		return fmt.Errorf("%w: %v", relay.ErrTransportDisconnected, err)
	case errors.Is(err, ErrRequestExpired):
		return fmt.Errorf("%w: %v", context.DeadlineExceeded, err)
	case errors.Is(err, relay.ErrInvalidCorrelation),
		errors.Is(err, relay.ErrCorrelationMismatch),
		errors.Is(err, relay.ErrStaleAcknowledgement),
		errors.Is(err, relay.ErrStaleCompletion),
		errors.Is(err, relay.ErrConflictingCompletion),
		errors.Is(err, relay.ErrInvalidCompletion),
		errors.Is(err, operations.ErrInvalidIdentity),
		errors.Is(err, operations.ErrOperationConflict),
		errors.Is(err, operations.ErrCompletionConflict):
		return fmt.Errorf("%w: %v", relay.ErrTransportConflict, err)
	default:
		return fmt.Errorf("%w: %v", relay.ErrTransportUnavailable, err)
	}
}
