package relay

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"excel-mcp/internal/pagination"
	"excel-mcp/internal/protocol"
)

const (
	CursorsPath               = "/v1/cursors"
	AddinCursorsPath          = "/v1/addin/cursors"
	CursorSessionHeader       = "X-Excel-Session"
	CursorConnectionHeader    = "X-Excel-Connection"
	RangeCursorsPath          = CursorsPath // compatibility name for existing callers
	defaultRangeMaxCells      = 10_000
	defaultRangeMaxBytes      = 1 << 20
	defaultCursorStateBytes   = 64 << 10
	MinimumRangeResponseBytes = 2 << 10
)

type CursorBackend interface {
	Save(pagination.Kind, json.RawMessage) (string, error)
	Take(pagination.Kind, string) (json.RawMessage, error)
	Delete(string) error
	TTL() time.Duration
}

type RangeCursorHTTPConfig struct {
	Backend         CursorBackend
	BearerValidator BearerValidator
	MaxCells        int
	MaxBytes        int
	MaxStateBytes   int64
}

type RangeCursorHTTPHandler struct {
	backend         CursorBackend
	bearerValidator BearerValidator
	maxCells        int
	maxBytes        int
	maxStateBytes   int64
}

func NewRangeCursorHTTPHandler(config RangeCursorHTTPConfig) (*RangeCursorHTTPHandler, error) {
	if config.Backend == nil || config.BearerValidator == nil {
		return nil, fmt.Errorf("%w: cursor backend and bearer validator are required", ErrInvalidTransportConfig)
	}
	if config.MaxCells < 0 || config.MaxBytes < 0 || config.MaxStateBytes < 0 {
		return nil, fmt.Errorf("%w: range pagination limits cannot be negative", ErrInvalidTransportConfig)
	}
	if config.MaxCells == 0 {
		config.MaxCells = defaultRangeMaxCells
	}
	if config.MaxBytes == 0 {
		config.MaxBytes = defaultRangeMaxBytes
	}
	if config.MaxBytes < MinimumRangeResponseBytes {
		return nil, fmt.Errorf("%w: range byte limit must be at least %d", ErrInvalidTransportConfig, MinimumRangeResponseBytes)
	}
	if config.MaxStateBytes == 0 {
		config.MaxStateBytes = defaultCursorStateBytes
	}
	if config.Backend.TTL() <= 0 || config.Backend.TTL()%time.Second != 0 {
		return nil, fmt.Errorf("%w: cursor TTL must be a positive whole number of seconds", ErrInvalidTransportConfig)
	}
	return &RangeCursorHTTPHandler{
		backend:         config.Backend,
		bearerValidator: config.BearerValidator,
		maxCells:        config.MaxCells,
		maxBytes:        config.MaxBytes,
		maxStateBytes:   config.MaxStateBytes,
	}, nil
}

func (handler *RangeCursorHTTPHandler) ServeHTTP(response http.ResponseWriter, request *http.Request) {
	if !authorizeBearer(response, request, handler.bearerValidator) {
		return
	}
	if request.URL.RawQuery != "" {
		http.Error(response, "cursor endpoint does not accept query parameters", http.StatusBadRequest)
		return
	}
	if request.URL.Path == CursorsPath {
		handler.serveCollection(response, request)
		return
	}
	prefix := CursorsPath + "/"
	if !strings.HasPrefix(request.URL.Path, prefix) {
		http.NotFound(response, request)
		return
	}
	token := strings.TrimPrefix(request.URL.Path, prefix)
	if token == "" || strings.Contains(token, "/") {
		http.NotFound(response, request)
		return
	}
	handler.serveItem(response, request, token)
}

func (handler *RangeCursorHTTPHandler) serveCollection(response http.ResponseWriter, request *http.Request) {
	switch request.Method {
	case http.MethodGet:
		handler.writeJSON(response, http.StatusOK, map[string]any{
			"version":            protocol.CurrentVersion,
			"max_cells":          handler.maxCells,
			"max_bytes":          handler.maxBytes,
			"cursor_ttl_seconds": int64(handler.backend.TTL() / time.Second),
		})
	case http.MethodPost:
		payload, ok := readJSONBody(response, request, handler.maxStateBytes)
		if !ok {
			return
		}
		var body struct {
			Version string          `json:"version"`
			Kind    pagination.Kind `json:"kind"`
			State   json.RawMessage `json:"state"`
		}
		if json.Unmarshal(payload, &body) != nil || body.Version != protocol.CurrentVersion || !exactObjectKeys(payload, "version", "kind", "state") {
			handler.writeCursorError(response, http.StatusBadRequest, "CURSOR_INVALID", "invalid cursor state")
			return
		}
		token, err := handler.backend.Save(body.Kind, body.State)
		if errors.Is(err, pagination.ErrInvalidState) {
			handler.writeCursorError(response, http.StatusBadRequest, "CURSOR_INVALID", "invalid cursor state")
			return
		}
		if err != nil {
			handler.writeBackendError(response, err)
			return
		}
		handler.writeJSON(response, http.StatusOK, map[string]any{"version": protocol.CurrentVersion, "cursor": token})
	default:
		rangeMethodNotAllowed(response, http.MethodGet+", "+http.MethodPost)
	}
}

func (handler *RangeCursorHTTPHandler) serveItem(response http.ResponseWriter, request *http.Request, token string) {
	switch request.Method {
	case http.MethodPost:
		payload, ok := readJSONBody(response, request, handler.maxStateBytes)
		if !ok {
			return
		}
		var body struct {
			Version string          `json:"version"`
			Kind    pagination.Kind `json:"kind"`
		}
		if json.Unmarshal(payload, &body) != nil || body.Version != protocol.CurrentVersion || !exactObjectKeys(payload, "version", "kind") {
			handler.writeCursorError(response, http.StatusBadRequest, "CURSOR_INVALID", "invalid cursor consume request")
			return
		}
		state, err := handler.backend.Take(body.Kind, token)
		switch {
		case errors.Is(err, pagination.ErrExpired):
			handler.writeCursorError(response, http.StatusGone, "CURSOR_EXPIRED", "cursor state expired or is no longer available")
			return
		case errors.Is(err, pagination.ErrInvalidToken), errors.Is(err, pagination.ErrKindMismatch):
			handler.writeCursorError(response, http.StatusBadRequest, "CURSOR_INVALID", "cursor is invalid for this operation")
			return
		case err != nil:
			handler.writeBackendError(response, err)
			return
		}
		handler.writeJSON(response, http.StatusOK, map[string]any{"version": protocol.CurrentVersion, "state": state})
	case http.MethodDelete:
		if err := handler.backend.Delete(token); errors.Is(err, pagination.ErrInvalidToken) {
			handler.writeCursorError(response, http.StatusBadRequest, "CURSOR_INVALID", "invalid cursor token")
			return
		} else if err != nil {
			handler.writeBackendError(response, err)
			return
		}
		response.WriteHeader(http.StatusNoContent)
	default:
		rangeMethodNotAllowed(response, http.MethodPost+", "+http.MethodDelete)
	}
}

func (handler *RangeCursorHTTPHandler) writeBackendError(response http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrTransportCredentialRejected):
		writeBackendError(response, err)
	case errors.Is(err, pagination.ErrLimit):
		handler.writeCursorError(response, http.StatusTooManyRequests, "CURSOR_LIMIT", "cursor capacity reached")
	default:
		writeControlError(response, err)
	}
}

func rangeMethodNotAllowed(response http.ResponseWriter, allowed string) {
	response.Header().Set("Allow", allowed)
	http.Error(response, "method not allowed", http.StatusMethodNotAllowed)
}

func (handler *RangeCursorHTTPHandler) writeCursorError(response http.ResponseWriter, status int, code, message string) {
	handler.writeJSON(response, status, map[string]any{
		"version": protocol.CurrentVersion,
		"error":   map[string]any{"code": code, "message": message},
	})
}

func (handler *RangeCursorHTTPHandler) writeJSON(response http.ResponseWriter, status int, value any) {
	payload, err := json.Marshal(value)
	if err != nil {
		writeControlError(response, err)
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.WriteHeader(status)
	_, _ = response.Write(payload)
}

func exactObjectKeys(payload []byte, expected ...string) bool {
	var object map[string]json.RawMessage
	if json.Unmarshal(payload, &object) != nil || len(object) != len(expected) {
		return false
	}
	for _, key := range expected {
		if _, ok := object[key]; !ok {
			return false
		}
	}
	return true
}
