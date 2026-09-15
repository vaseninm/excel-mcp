package relay

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"excel-mcp/internal/pagination"
	"excel-mcp/internal/protocol"
)

const (
	RangeCursorsPath        = "/v1/range-cursors"
	defaultRangeMaxCells    = 10_000
	defaultRangeMaxBytes    = 1 << 20
	defaultCursorStateBytes = 64 << 10
)

type RangeCursorBackend interface {
	Save(json.RawMessage) (string, error)
	Load(string) (json.RawMessage, error)
	Delete(string) error
}

type RangeCursorHTTPConfig struct {
	Backend         RangeCursorBackend
	BearerValidator BearerValidator
	MaxCells        int
	MaxBytes        int
	MaxStateBytes   int64
}

type RangeCursorHTTPHandler struct {
	backend         RangeCursorBackend
	bearerValidator BearerValidator
	maxCells        int
	maxBytes        int
	maxStateBytes   int64
}

func NewRangeCursorHTTPHandler(config RangeCursorHTTPConfig) (*RangeCursorHTTPHandler, error) {
	if config.Backend == nil || config.BearerValidator == nil {
		return nil, fmt.Errorf("%w: range cursor backend and bearer validator are required", ErrInvalidTransportConfig)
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
	if config.MaxStateBytes == 0 {
		config.MaxStateBytes = defaultCursorStateBytes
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
		http.Error(response, "range cursor endpoint does not accept query parameters", http.StatusBadRequest)
		return
	}
	if request.URL.Path == RangeCursorsPath {
		handler.serveCollection(response, request)
		return
	}
	prefix := RangeCursorsPath + "/"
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
		handler.writeJSON(response, map[string]any{
			"version":   protocol.CurrentVersion,
			"max_cells": handler.maxCells,
			"max_bytes": handler.maxBytes,
		})
	case http.MethodPost:
		payload, ok := readJSONBody(response, request, handler.maxStateBytes)
		if !ok {
			return
		}
		var body struct {
			Version string          `json:"version"`
			State   json.RawMessage `json:"state"`
		}
		if json.Unmarshal(payload, &body) != nil || body.Version != protocol.CurrentVersion || !exactObjectKeys(payload, "version", "state") {
			http.Error(response, "invalid range cursor state", http.StatusBadRequest)
			return
		}
		token, err := handler.backend.Save(body.State)
		if err != nil {
			writeControlError(response, err)
			return
		}
		handler.writeJSON(response, map[string]any{"version": protocol.CurrentVersion, "cursor": token})
	default:
		rangeMethodNotAllowed(response, http.MethodGet+", "+http.MethodPost)
	}
}

func (handler *RangeCursorHTTPHandler) serveItem(response http.ResponseWriter, request *http.Request, token string) {
	switch request.Method {
	case http.MethodGet:
		state, err := handler.backend.Load(token)
		if errors.Is(err, pagination.ErrNotFound) {
			http.Error(response, "range cursor not found", http.StatusNotFound)
			return
		}
		if err != nil {
			writeControlError(response, err)
			return
		}
		handler.writeJSON(response, map[string]any{"version": protocol.CurrentVersion, "state": state})
	case http.MethodDelete:
		if err := handler.backend.Delete(token); err != nil && !errors.Is(err, pagination.ErrNotFound) {
			writeControlError(response, err)
			return
		}
		response.WriteHeader(http.StatusNoContent)
	default:
		rangeMethodNotAllowed(response, http.MethodGet+", "+http.MethodDelete)
	}
}

func rangeMethodNotAllowed(response http.ResponseWriter, allowed string) {
	response.Header().Set("Allow", allowed)
	http.Error(response, "method not allowed", http.StatusMethodNotAllowed)
}

func (handler *RangeCursorHTTPHandler) writeJSON(response http.ResponseWriter, value any) {
	payload, err := json.Marshal(value)
	if err != nil {
		writeControlError(response, err)
		return
	}
	response.Header().Set("Cache-Control", "no-store")
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("X-Content-Type-Options", "nosniff")
	response.WriteHeader(http.StatusOK)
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
