package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"

	"excel-mcp/internal/relay"
)

const (
	MaxEnrollmentBodyBytes = 4 << 10
	enrollmentHTTPTimeout  = 5 * time.Second
	enrollmentHTTPRate     = 60
	enrollmentHTTPParallel = 4
	// An open panel without a usable invitation asks again every 30 seconds.
	panelRefusalFresh = 90 * time.Second
)

type EnrollmentHTTPConfig struct {
	Registry       *EnrollmentRegistry
	OwnerValidator relay.BearerValidator
	Listen         string
	Origin         string
	// Testable bounds may only be made stricter, never disabled or enlarged.
	RequestsPerMinute int
	MaxConcurrent     int
	Clock             func() time.Time
}

type enrollmentHTTPGate struct {
	started time.Time
	count   int
	slots   chan struct{}
}

type EnrollmentHTTPHandler struct {
	registry *EnrollmentRegistry
	owner    relay.BearerValidator
	listen   string
	origin   string
	clock    func() time.Time
	rate     int
	mu       sync.Mutex
	gates    [3]enrollmentHTTPGate // browser, owner and waiting-panel budgets remain independent
	refused  time.Time             // last refused enrollment, memory only
	waiting  *waitingPanel         // the one panel asking to connect, memory only
}

func NewEnrollmentHTTPHandler(config EnrollmentHTTPConfig) (*EnrollmentHTTPHandler, error) {
	if config.Registry == nil || config.OwnerValidator == nil || config.Registry.runtime.Validate() != nil ||
		config.Listen != config.Registry.runtime.Listen || config.Origin != config.Registry.runtime.Origin ||
		config.RequestsPerMinute < 0 || config.RequestsPerMinute > enrollmentHTTPRate ||
		config.MaxConcurrent < 0 || config.MaxConcurrent > enrollmentHTTPParallel {
		return nil, ErrInvalidModel
	}
	if config.RequestsPerMinute == 0 {
		config.RequestsPerMinute = enrollmentHTTPRate
	}
	if config.MaxConcurrent == 0 {
		config.MaxConcurrent = enrollmentHTTPParallel
	}
	if config.Clock == nil {
		config.Clock = func() time.Time { return time.Now().UTC() }
	}
	handler := &EnrollmentHTTPHandler{registry: config.Registry, owner: config.OwnerValidator,
		listen: config.Listen, origin: config.Origin, clock: config.Clock, rate: config.RequestsPerMinute}
	for index := range handler.gates {
		handler.gates[index].slots = make(chan struct{}, config.MaxConcurrent)
	}
	return handler, nil
}

type enrollmentHTTPRequest struct {
	Version    int    `json:"version"`
	Invitation string `json:"invitation"`
	Credential string `json:"credential"`
}
type enrollmentHTTPVersion struct {
	Version int `json:"version"`
}
type enrollmentHTTPPanelRequest struct {
	Version    int    `json:"version"`
	Credential string `json:"credential"`
}
type enrollmentHTTPPanelApproval struct {
	Version  int    `json:"version"`
	Identity string `json:"identity"`
	Code     string `json:"code"`
}
type enrollmentHTTPRevoke struct {
	Version  int    `json:"version"`
	Identity string `json:"identity"`
}

func (handler *EnrollmentHTTPHandler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	for _, name := range []string{"Access-Control-Allow-Origin", "Access-Control-Allow-Methods", "Access-Control-Allow-Headers", "Access-Control-Max-Age", "Access-Control-Allow-Credentials"} {
		response.Header().Del(name)
	}
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("Pragma", "no-cache")
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.Header().Set("Referrer-Policy", "no-referrer")
	controller := http.NewResponseController(response)
	// Bound slow bodies even on early denials: net/http may drain an unread
	// body after ServeHTTP returns. The server resets deadlines for the next
	// request; clearing them here would leave that drain unbounded.
	deadline := time.Now().Add(enrollmentHTTPTimeout)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
	if handler == nil || request == nil || request.URL == nil || request.TLS == nil || request.Host != handler.listen {
		enrollmentHTTPError(response, http.StatusForbidden, "REQUEST_DENIED")
		return
	}
	if request.URL.RawQuery != "" || request.URL.ForceQuery || request.URL.Fragment != "" || request.URL.EscapedPath() != request.URL.Path {
		enrollmentHTTPError(response, http.StatusBadRequest, "INVALID_REQUEST")
		return
	}
	path := request.URL.Path
	browser := path == relay.EnrollmentPath || path == relay.EnrollmentStatusPath || path == relay.PanelRequestPath
	owner := path == relay.PanelApprovePath || path == relay.InvitationIssuePath || path == relay.InvitationCancelPath || path == relay.EnrollmentRevokePath || path == relay.EnrollmentAdminStatusPath
	if !browser && !owner {
		enrollmentHTTPError(response, http.StatusNotFound, "NOT_FOUND")
		return
	}
	origins := request.Header.Values("Origin")
	if browser && (len(origins) != 1 || origins[0] != handler.origin) || owner && len(origins) != 0 {
		enrollmentHTTPError(response, http.StatusForbidden, "ORIGIN_DENIED")
		return
	}
	if owner {
		token, ok := enrollmentHTTPBearer(request)
		if !ok || !strings.HasPrefix(token, "pair-v1.") || !handler.owner.ValidateBearer(request.Context(), token) {
			enrollmentHTTPError(response, http.StatusUnauthorized, "AUTHENTICATION_DENIED")
			return
		}
	}
	method := http.MethodPost
	if path == relay.EnrollmentAdminStatusPath {
		method = http.MethodGet
	}
	if request.Method != method {
		response.Header().Set("Allow", method)
		enrollmentHTTPError(response, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED")
		return
	}
	gate := 0
	if owner {
		gate = 1
	} else if path == relay.PanelRequestPath {
		gate = 2 // Its repeats must not use up the budget of a normal connection.
	}
	if !handler.admit(gate) {
		response.Header().Set("Retry-After", "60")
		enrollmentHTTPError(response, http.StatusTooManyRequests, "REQUEST_LIMIT")
		return
	}
	defer func() { <-handler.gates[gate].slots }()
	ctx, cancel := context.WithTimeout(request.Context(), enrollmentHTTPTimeout)
	defer cancel()
	request = request.WithContext(ctx)
	if request.Body != nil {
		body := request.Body
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			_ = controller.SetReadDeadline(time.Now())
			_ = body.Close()
			close(done)
		})
		defer func() {
			if !stop() {
				<-done
			}
			_ = body.Close()
		}()
	}
	if path == relay.EnrollmentAdminStatusPath {
		if request.Body != nil {
			raw, err := io.ReadAll(io.LimitReader(request.Body, 1))
			if err != nil || len(raw) != 0 {
				enrollmentHTTPError(response, http.StatusBadRequest, "INVALID_REQUEST")
				return
			}
		}
		result, err := handler.registry.ownerHTTPStatus(ctx)
		if err != nil {
			enrollmentHTTPRegistryError(response, err)
			return
		}
		result.PanelRefused, result.PanelRequest = handler.panelRefused(), handler.panelWaiting()
		enrollmentHTTPJSON(response, result)
		return
	}
	var payload any
	switch path {
	case relay.EnrollmentPath:
		payload = &enrollmentHTTPRequest{}
	case relay.EnrollmentRevokePath:
		payload = &enrollmentHTTPRevoke{}
	case relay.PanelRequestPath:
		payload = &enrollmentHTTPPanelRequest{}
	case relay.PanelApprovePath:
		payload = &enrollmentHTTPPanelApproval{}
	default:
		payload = &enrollmentHTTPVersion{}
	}
	if code := readEnrollmentHTTPBody(response, request, payload); code != 0 {
		enrollmentHTTPError(response, code, "INVALID_REQUEST")
		return
	}
	var err error
	switch value := payload.(type) {
	case *enrollmentHTTPRequest:
		if value.Version != ModelVersion || len(request.Header.Values("Authorization")) != 0 {
			enrollmentHTTPError(response, http.StatusBadRequest, "INVALID_REQUEST")
			return
		}
		invitation, invitationErr := ParseInvitation(value.Invitation)
		credential, credentialErr := ParseAddinCredential(value.Credential)
		if invitationErr != nil || credentialErr != nil {
			err = ErrEnrollmentDenied
		} else {
			err = handler.registry.Redeem(ctx, invitation, credential)
		}
		handler.noteRedemption(err)
	case *enrollmentHTTPPanelRequest:
		if value.Version != ModelVersion || len(request.Header.Values("Authorization")) != 0 {
			enrollmentHTTPError(response, http.StatusBadRequest, "INVALID_REQUEST")
			return
		}
		var reply panelRequestResponse
		if reply, err = handler.requestPanel(ctx, value.Credential); err == nil {
			enrollmentHTTPJSON(response, reply)
			return
		}
	case *enrollmentHTTPPanelApproval:
		approval := PanelRequest{Identity: value.Identity, Code: value.Code}
		if value.Version != ModelVersion || approval.Validate() != nil {
			enrollmentHTTPError(response, http.StatusBadRequest, "INVALID_REQUEST")
			return
		}
		err = handler.approvePanel(ctx, approval)
	case *enrollmentHTTPRevoke:
		if value.Version != ModelVersion || !digest(value.Identity) {
			enrollmentHTTPError(response, http.StatusBadRequest, "INVALID_REQUEST")
			return
		}
		err = handler.registry.Revoke(ctx, value.Identity)
	case *enrollmentHTTPVersion:
		if value.Version != ModelVersion {
			enrollmentHTTPError(response, http.StatusBadRequest, "INVALID_REQUEST")
			return
		}
		switch path {
		case relay.InvitationIssuePath:
			var invitation EnrollmentSecret
			invitation, err = handler.registry.Issue(ctx, MaxInvitationLifetime)
			if err == nil {
				// The sole intentional secret response, only to the authenticated
				// owner for the invitation-to-owned-manifest path, never diagnostics.
				enrollmentHTTPJSON(response, struct {
					Version    int    `json:"version"`
					Invitation string `json:"invitation"`
				}{ModelVersion, invitation.Reveal()})
				return
			}
		case relay.InvitationCancelPath:
			err = handler.registry.CancelPending(ctx)
		case relay.EnrollmentStatusPath:
			token, ok := enrollmentHTTPBearer(request)
			credential, parseErr := ParseAddinCredential(token)
			if !ok || parseErr != nil {
				enrollmentHTTPError(response, http.StatusUnauthorized, "AUTHENTICATION_DENIED")
				return
			}
			var status EnrollmentStatus
			status, err = handler.registry.Status(ctx, credential)
			if errors.Is(err, ErrEnrollmentDenied) {
				enrollmentHTTPError(response, http.StatusUnauthorized, "AUTHENTICATION_DENIED")
				return
			}
			if err == nil {
				enrollmentHTTPJSON(response, struct {
					Version int              `json:"version"`
					Status  EnrollmentStatus `json:"status"`
				}{ModelVersion, status})
				return
			}
		}
	}
	if err != nil {
		enrollmentHTTPRegistryError(response, err)
		return
	}
	enrollmentHTTPJSON(response, struct {
		Version int    `json:"version"`
		Status  string `json:"status"`
	}{ModelVersion, "ok"})
}

func (handler *EnrollmentHTTPHandler) noteRedemption(err error) {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	if errors.Is(err, ErrEnrollmentDenied) {
		handler.refused = handler.clock()
	} else if err == nil {
		handler.refused = time.Time{}
	}
}

func (handler *EnrollmentHTTPHandler) panelRefused() bool {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	return !handler.refused.IsZero() && handler.clock().Sub(handler.refused) <= panelRefusalFresh
}

func (handler *EnrollmentHTTPHandler) admit(index int) bool {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	gate, now := &handler.gates[index], handler.clock()
	if !timestamp(now) || !gate.started.IsZero() && now.Before(gate.started) {
		return false
	}
	if gate.started.IsZero() || now.Sub(gate.started) >= time.Minute {
		gate.started, gate.count = now, 0
	}
	if gate.count >= handler.rate {
		return false
	}
	gate.count++
	select {
	case gate.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func enrollmentHTTPBearer(request *http.Request) (string, bool) {
	values := request.Header.Values("Authorization")
	if len(values) != 1 || len(values[0]) > 128 {
		return "", false
	}
	parts := strings.Fields(values[0])
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	return parts[1], true
}

func readEnrollmentHTTPBody(response http.ResponseWriter, request *http.Request, payload any) int {
	values := request.Header.Values("Content-Type")
	if len(values) != 1 || len(request.Header.Values("Content-Encoding")) != 0 || request.Body == nil {
		return http.StatusUnsupportedMediaType
	}
	media, params, err := mime.ParseMediaType(values[0])
	if err != nil || media != "application/json" || len(params) > 1 || len(params) == 1 && !strings.EqualFold(params["charset"], "utf-8") {
		return http.StatusUnsupportedMediaType
	}
	raw, err := io.ReadAll(http.MaxBytesReader(response, request.Body, MaxEnrollmentBodyBytes))
	if err != nil {
		var size *http.MaxBytesError
		if errors.As(err, &size) {
			return http.StatusRequestEntityTooLarge
		}
		return http.StatusBadRequest
	}
	if request.Context().Err() != nil || decode(bytes.NewReader(raw), payload) != nil {
		return http.StatusBadRequest
	}
	return 0
}

func enrollmentHTTPError(response http.ResponseWriter, status int, code string) {
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(struct {
		Version int    `json:"version"`
		Code    string `json:"code"`
	}{ModelVersion, code})
}

func enrollmentHTTPRegistryError(response http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrEnrollmentDenied):
		enrollmentHTTPError(response, http.StatusForbidden, "ENROLLMENT_DENIED")
	case errors.Is(err, ErrEnrollmentLimit), errors.Is(err, ErrEnrollmentConflict):
		enrollmentHTTPError(response, http.StatusConflict, "REVIEW_REQUIRED")
	default:
		enrollmentHTTPError(response, http.StatusServiceUnavailable, "ENROLLMENT_UNAVAILABLE")
	}
}

func enrollmentHTTPJSON(response http.ResponseWriter, payload any) {
	_ = json.NewEncoder(response).Encode(payload)
}

type enrollmentHTTPOwnerStatus struct {
	Version  int    `json:"version"`
	Sequence uint64 `json:"sequence"`
	Pending  bool   `json:"pending_invitation"`
	// PanelRefused: a panel is open in Excel now, but its invitation is no good.
	PanelRefused bool `json:"panel_refused,omitempty"`
	// PanelRequest: an open panel waits for the owner to confirm its code.
	PanelRequest *PanelRequest `json:"panel_request,omitempty"`
	Credentials  []struct {
		Identity string           `json:"identity"`
		Status   EnrollmentStatus `json:"status"`
	} `json:"credentials"`
}

func (registry *EnrollmentRegistry) ownerHTTPStatus(ctx context.Context) (enrollmentHTTPOwnerStatus, error) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	snapshot, now, err := registry.load(ctx)
	if err != nil || !registry.available(ctx) {
		return enrollmentHTTPOwnerStatus{}, ErrEnrollment
	}
	result := enrollmentHTTPOwnerStatus{Version: ModelVersion, Sequence: snapshot.Document.Sequence}
	result.Credentials = make([]struct {
		Identity string           `json:"identity"`
		Status   EnrollmentStatus `json:"status"`
	}, 0, len(snapshot.Document.Credentials))
	for _, invitation := range snapshot.Document.Invitations {
		if invitation.Phase == InvitationPending && now.Before(invitation.ExpiresAt) {
			result.Pending = true
		}
	}
	for _, credential := range snapshot.Document.Credentials {
		status := EnrollmentValid
		if credential.RevokedAt != nil {
			status = EnrollmentRevoked
		}
		result.Credentials = append(result.Credentials, struct {
			Identity string           `json:"identity"`
			Status   EnrollmentStatus `json:"status"`
		}{credential.Digest, status})
	}
	return result, nil
}
