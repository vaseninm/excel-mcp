package host

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"excel-mcp/internal/pagination"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/sessions"
	"excel-mcp/internal/setup"
)

// This separate route never admits owner/legacy credentials. The old owner
// cursor routes are not wrapped or widened. Only the server-issued, currently
// connected session owned by the enrolled identity can reach the backend.
type scopedCursorHandler struct {
	enrollment         *setup.EnrollmentRegistry
	registry           *sessions.Registry
	store              *pagination.Store
	maxCells, maxBytes int
}

func (handler scopedCursorHandler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.Header().Set("Referrer-Policy", "no-referrer")
	controller := http.NewResponseController(response)
	// Include early denials: net/http may drain unread bodies after return.
	// Its native server resets deadlines for the subsequent HTTP request.
	_ = controller.SetReadDeadline(time.Now().Add(5 * time.Second))
	_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
	values := request.Header.Values("Authorization")
	if len(values) != 1 {
		http.Error(response, "cursor authentication denied", 401)
		return
	}
	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || !strings.HasPrefix(parts[1], setup.AddinCredentialPrefix) {
		http.Error(response, "cursor authentication denied", 401)
		return
	}
	lease, err := handler.enrollment.OpenTransport(request.Context(), parts[1])
	if err != nil {
		if errors.Is(err, setup.ErrEnrollmentDenied) {
			http.Error(response, "cursor authentication denied", 401)
		} else {
			writeScopedCursorError(response, err)
		}
		return
	}
	defer lease.Close()
	sessionValues := request.Header.Values(relay.CursorSessionHeader)
	connectionValues := request.Header.Values(relay.CursorConnectionHeader)
	if len(sessionValues) != 1 || len(connectionValues) != 1 || connectionValues[0] == "" || len(connectionValues[0]) > 128 {
		http.Error(response, "cursor target denied", 403)
		return
	}
	backend := scopedCursorBackend{lease: lease, registry: handler.registry, store: handler.store, session: sessionValues[0], connection: connectionValues[0]}
	if err := backend.withSession(nil); err != nil {
		writeScopedCursorError(response, err)
		return
	}
	if request.URL.RawPath != "" || request.URL.RawQuery != "" || request.URL.ForceQuery || (request.URL.Path != relay.AddinCursorsPath && !strings.HasPrefix(request.URL.Path, relay.AddinCursorsPath+"/")) {
		http.Error(response, "cursor path rejected", 400)
		return
	}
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
	cursors, err := relay.NewRangeCursorHTTPHandler(relay.RangeCursorHTTPConfig{Backend: backend,
		BearerValidator: relay.BearerValidatorFunc(func(ctx context.Context, _ string) bool { return ctx.Err() == nil }),
		MaxCells:        handler.maxCells, MaxBytes: handler.maxBytes})
	if err != nil {
		http.Error(response, "cursor transport unavailable", 503)
		return
	}
	// Reuse the legacy body/byte/TTL/typed-consume contract, not its authority.
	cloned := request.Clone(lease.Context())
	cloned.URL.Path = relay.CursorsPath + strings.TrimPrefix(request.URL.Path, relay.AddinCursorsPath)
	cursors.ServeHTTP(response, cloned)
}

func writeScopedCursorError(response http.ResponseWriter, err error) {
	status := http.StatusServiceUnavailable
	if errors.Is(err, setup.ErrEnrollmentDenied) || errors.Is(err, relay.ErrTransportCredentialRejected) {
		status = http.StatusForbidden
	}
	if errors.Is(err, setup.ErrEnrollmentLimit) {
		status = http.StatusTooManyRequests
	}
	http.Error(response, "cursor authority unavailable or denied", status)
}

type scopedCursorBackend struct {
	lease               *setup.EnrollmentTransportLease
	registry            *sessions.Registry
	store               *pagination.Store
	session, connection string
}

func (backend scopedCursorBackend) withSession(action func() error) error {
	return scopedTransportError(backend.lease.WithSession(backend.session, func() error {
		if backend.registry.AuthorizeConnection(relay.SessionID(backend.session), sessions.ConnectionID(backend.connection)) != nil {
			return setup.ErrEnrollmentDenied
		}
		if action != nil {
			return action()
		}
		return nil
	}))
}

func (backend scopedCursorBackend) Save(kind pagination.Kind, state json.RawMessage) (token string, err error) {
	err = backend.withSession(func() error { token, err = backend.store.SaveBound(kind, state, backend.session); return err })
	return
}

func (backend scopedCursorBackend) Take(kind pagination.Kind, token string) (state json.RawMessage, err error) {
	err = backend.withSession(func() error { state, err = backend.store.TakeBound(kind, token, backend.session); return err })
	return
}

func (backend scopedCursorBackend) Delete(token string) error {
	return backend.withSession(func() error { return backend.store.DeleteBound(token, backend.session) })
}

func (backend scopedCursorBackend) TTL() time.Duration { return backend.store.TTL() }
