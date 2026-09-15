package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"excel-mcp/internal/pagination"
)

func TestRangeCursorHTTPRoundTripAndLimits(t *testing.T) {
	store := pagination.NewStore(bytes.NewReader(bytes.Repeat([]byte{9}, 48)))
	handler, err := NewRangeCursorHTTPHandler(RangeCursorHTTPConfig{
		Backend: store, BearerValidator: testRangeBearer(), MaxCells: 7, MaxBytes: 900,
	})
	if err != nil {
		t.Fatalf("NewRangeCursorHTTPHandler: %v", err)
	}

	limits := cursorRequest(t, handler, http.MethodGet, RangeCursorsPath, nil)
	if limits.Code != http.StatusOK || !bytes.Contains(limits.Body.Bytes(), []byte(`"max_cells":7`)) {
		t.Fatalf("limits = %d %s", limits.Code, limits.Body.String())
	}
	created := cursorRequest(t, handler, http.MethodPost, RangeCursorsPath, []byte(`{"version":"1.0.0","state":{"remaining":["B1"]}}`))
	if created.Code != http.StatusOK {
		t.Fatalf("create = %d %s", created.Code, created.Body.String())
	}
	var result struct {
		Cursor string `json:"cursor"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || result.Cursor == "" {
		t.Fatalf("cursor result = %q, %v", created.Body.String(), err)
	}
	loaded := cursorRequest(t, handler, http.MethodGet, RangeCursorsPath+"/"+result.Cursor, nil)
	if loaded.Code != http.StatusOK || !bytes.Contains(loaded.Body.Bytes(), []byte(`"remaining":["B1"]`)) {
		t.Fatalf("load = %d %s", loaded.Code, loaded.Body.String())
	}
	deleted := cursorRequest(t, handler, http.MethodDelete, RangeCursorsPath+"/"+result.Cursor, nil)
	if deleted.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", deleted.Code, deleted.Body.String())
	}
	missing := cursorRequest(t, handler, http.MethodGet, RangeCursorsPath+"/"+result.Cursor, nil)
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing = %d %s", missing.Code, missing.Body.String())
	}
}

func TestRangeCursorHTTPRequiresAuthAndExactCreateBody(t *testing.T) {
	handler, err := NewRangeCursorHTTPHandler(RangeCursorHTTPConfig{
		Backend: pagination.NewStore(nil), BearerValidator: testRangeBearer(),
	})
	if err != nil {
		t.Fatalf("NewRangeCursorHTTPHandler: %v", err)
	}
	request := httptest.NewRequest(http.MethodGet, RangeCursorsPath, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", response.Code)
	}
	invalid := cursorRequest(t, handler, http.MethodPost, RangeCursorsPath, []byte(`{"version":"1.0.0","state":{},"extra":true}`))
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d", invalid.Code)
	}
}

func testRangeBearer() BearerValidator {
	return BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" })
}

func cursorRequest(t *testing.T, handler http.Handler, method, path string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
