package host

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"excel-mcp/internal/relay"
	"excel-mcp/internal/sessions"
	"excel-mcp/internal/setup"
)

type scopedTransportHandler struct {
	legacy     http.Handler
	config     relay.TransportHTTPConfig
	enrollment *setup.EnrollmentRegistry
	registry   *sessions.Registry
}

func (handler scopedTransportHandler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	values := request.Header.Values("Authorization")
	if len(values) != 1 {
		handler.legacy.ServeHTTP(response, request)
		return
	}
	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || !strings.HasPrefix(parts[1], setup.AddinCredentialPrefix) {
		handler.legacy.ServeHTTP(response, request)
		return
	}
	lease, err := handler.enrollment.OpenTransport(request.Context(), parts[1])
	if err != nil {
		response.Header().Set("Cache-Control", "no-store")
		response.Header().Set("X-Content-Type-Options", "nosniff")
		status := http.StatusServiceUnavailable
		if errors.Is(err, setup.ErrEnrollmentDenied) {
			status = http.StatusUnauthorized
		}
		if errors.Is(err, setup.ErrEnrollmentLimit) {
			status = http.StatusTooManyRequests
		}
		http.Error(response, "transport authentication unavailable or denied", status)
		return
	}
	defer lease.Close()
	controller := http.NewResponseController(response)
	done := make(chan struct{})
	stop := context.AfterFunc(lease.Context(), func() {
		_ = controller.SetReadDeadline(time.Now())
		_ = controller.SetWriteDeadline(time.Now())
		close(done)
	})
	defer func() {
		if !stop() {
			<-done
		}
	}()
	config := handler.config
	config.Backend = scopedTransportBackend{TransportBackend: sessions.TransportBackend{Registry: handler.registry}, lease: lease}
	transport, err := relay.NewTransportHTTPHandler(config)
	if err != nil {
		response.Header().Set("Cache-Control", "no-store")
		http.Error(response, "transport unavailable", http.StatusServiceUnavailable)
		return
	}
	transport.ServeHTTP(response, request.WithContext(lease.Context()))
}

type scopedTransportBackend struct {
	sessions.TransportBackend
	lease *setup.EnrollmentTransportLease
}

func scopedTransportError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, setup.ErrEnrollmentDenied) {
		return relay.ErrTransportCredentialRejected
	}
	if errors.Is(err, setup.ErrEnrollment) || errors.Is(err, setup.ErrEnrollmentOutcome) || errors.Is(err, setup.ErrEnrollmentLimit) || errors.Is(err, setup.ErrEnrollmentConflict) {
		return relay.ErrTransportUnavailable
	}
	return err
}

func (backend scopedTransportBackend) AuthorizeTarget(_ context.Context, sessionID relay.SessionID, connectionID string) error {
	return scopedTransportError(backend.lease.WithSession(string(sessionID), func() error {
		if connectionID != "" && backend.Registry.AuthorizeConnection(sessionID, sessions.ConnectionID(connectionID)) != nil {
			return setup.ErrEnrollmentDenied
		}
		return nil
	}))
}

func (backend scopedTransportBackend) RegisterSession(connectionID, name, activeSheet string) (result relay.TransportRegistration, err error) {
	err = backend.lease.Register(func() (string, error) {
		var registrationErr error
		result, registrationErr = backend.TransportBackend.RegisterSession(connectionID, name, activeSheet)
		return string(result.SessionID), registrationErr
	})
	if err != nil {
		return relay.TransportRegistration{}, scopedTransportError(err)
	}
	return result, nil
}

func (backend scopedTransportBackend) ResumeSession(credential, connectionID, name, activeSheet string) (result relay.TransportRegistration, err error) {
	sessionID, err := backend.Registry.VerifyResume(sessions.ResumeCredential(credential))
	if err != nil {
		return result, relay.ErrTransportCredentialRejected
	}
	err = backend.lease.WithSession(string(sessionID), func() error {
		result, err = backend.TransportBackend.ResumeSession(credential, connectionID, name, activeSheet)
		return err
	})
	return result, scopedTransportError(err)
}

func (backend scopedTransportBackend) NextDelivery(ctx context.Context, sessionID relay.SessionID, connectionID string) (relay.TransportDelivery, error) {
	if err := backend.AuthorizeTarget(ctx, sessionID, connectionID); err != nil {
		return relay.TransportDelivery{}, err
	}
	delivery, err := backend.TransportBackend.NextDelivery(ctx, sessionID, connectionID)
	if err == nil {
		err = backend.AuthorizeTarget(ctx, sessionID, connectionID)
	}
	return delivery, err
}

func (backend scopedTransportBackend) AcknowledgeDelivery(correlation relay.Correlation) error {
	return scopedTransportError(backend.lease.WithSession(string(correlation.SessionID), func() error { return backend.TransportBackend.AcknowledgeDelivery(correlation) }))
}

func (backend scopedTransportBackend) CompleteDelivery(correlation relay.Correlation, completion relay.Completion, payload []byte, recovery relay.TransportRecovery) (result relay.CompletionDisposition, err error) {
	err = backend.lease.WithSession(string(correlation.SessionID), func() error {
		result, err = backend.TransportBackend.CompleteDelivery(correlation, completion, payload, recovery)
		return err
	})
	return result, scopedTransportError(err)
}

func (backend scopedTransportBackend) RegisterRecoverySnapshot(correlation relay.Correlation, connectionID string, binding relay.RecoverySnapshotBinding) error {
	return scopedTransportError(backend.lease.WithSession(string(correlation.SessionID), func() error {
		return backend.TransportBackend.RegisterRecoverySnapshot(correlation, connectionID, binding)
	}))
}

func (backend scopedTransportBackend) RegisterRecoveryBaseline(correlation relay.Correlation, connectionID string, binding relay.RecoveryBaselineBinding) error {
	return scopedTransportError(backend.lease.WithSession(string(correlation.SessionID), func() error {
		return backend.TransportBackend.RegisterRecoveryBaseline(correlation, connectionID, binding)
	}))
}

func (backend scopedTransportBackend) RecoveryBaselineAttestation(correlation relay.Correlation, connectionID string, claims relay.RestoreTokenClaims, token string) (result string, err error) {
	err = backend.lease.WithSession(string(correlation.SessionID), func() error {
		result, err = backend.TransportBackend.RecoveryBaselineAttestation(correlation, connectionID, claims, token)
		return err
	})
	return result, scopedTransportError(err)
}

func (backend scopedTransportBackend) AuthorizeRecoveryRestore(correlation relay.Correlation, connectionID string, claims relay.RestoreTokenClaims, attestation relay.BaselineAttestationClaims, token string) error {
	return scopedTransportError(backend.lease.WithSession(string(correlation.SessionID), func() error {
		return backend.TransportBackend.AuthorizeRecoveryRestore(correlation, connectionID, claims, attestation, token)
	}))
}

func (backend scopedTransportBackend) MarkRecoveryRestored(correlation relay.Correlation, connectionID string, claims relay.RestoreTokenClaims, token string) error {
	return scopedTransportError(backend.lease.WithSession(string(correlation.SessionID), func() error {
		return backend.TransportBackend.MarkRecoveryRestored(correlation, connectionID, claims, token)
	}))
}
