package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"excel-mcp/internal/pagination"
)

func TestCursorHTTPAtomicallyConsumesStateAndReportsLimits(t *testing.T) {
	store := newCursorTestStore(t, nil)
	handler, err := NewRangeCursorHTTPHandler(RangeCursorHTTPConfig{
		Backend: store, BearerValidator: testRangeBearer(), MaxCells: 7, MaxBytes: 4096,
	})
	if err != nil {
		t.Fatalf("NewRangeCursorHTTPHandler: %v", err)
	}

	limits := cursorRequest(t, handler, http.MethodGet, CursorsPath, nil)
	if limits.Code != http.StatusOK || !bytes.Contains(limits.Body.Bytes(), []byte(`"max_cells":7`)) ||
		!bytes.Contains(limits.Body.Bytes(), []byte(`"cursor_ttl_seconds":60`)) {
		t.Fatalf("limits = %d %s", limits.Code, limits.Body.String())
	}
	created := cursorRequest(t, handler, http.MethodPost, CursorsPath, []byte(`{"version":"1.0.0","kind":"range","state":{"remaining":["B1"]}}`))
	if created.Code != http.StatusOK {
		t.Fatalf("create = %d %s", created.Code, created.Body.String())
	}
	var result struct {
		Cursor string `json:"cursor"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || result.Cursor == "" {
		t.Fatalf("cursor result = %q, %v", created.Body.String(), err)
	}
	loaded := cursorRequest(t, handler, http.MethodPost, CursorsPath+"/"+result.Cursor, []byte(`{"version":"1.0.0","kind":"range"}`))
	if loaded.Code != http.StatusOK || !bytes.Contains(loaded.Body.Bytes(), []byte(`"remaining":["B1"]`)) {
		t.Fatalf("consume = %d %s", loaded.Code, loaded.Body.String())
	}
	repeated := cursorRequest(t, handler, http.MethodPost, CursorsPath+"/"+result.Cursor, []byte(`{"version":"1.0.0","kind":"range"}`))
	assertCursorError(t, repeated, http.StatusGone, "CURSOR_EXPIRED")
}

func TestCursorHTTPDistinguishesInvalidExpiredAndWrongKind(t *testing.T) {
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	store := newCursorTestStore(t, func() time.Time { return now })
	handler, err := NewRangeCursorHTTPHandler(RangeCursorHTTPConfig{
		Backend: store, BearerValidator: testRangeBearer(), MaxBytes: 4096,
	})
	if err != nil {
		t.Fatal(err)
	}
	created := cursorRequest(t, handler, http.MethodPost, CursorsPath, []byte(`{"version":"1.0.0","kind":"range","state":{"page":1}}`))
	var result struct {
		Cursor string `json:"cursor"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	wrongKind := cursorRequest(t, handler, http.MethodPost, CursorsPath+"/"+result.Cursor, []byte(`{"version":"1.0.0","kind":"find"}`))
	assertCursorError(t, wrongKind, http.StatusBadRequest, "CURSOR_INVALID")
	now = now.Add(time.Minute)
	expired := cursorRequest(t, handler, http.MethodPost, CursorsPath+"/"+result.Cursor, []byte(`{"version":"1.0.0","kind":"range"}`))
	assertCursorError(t, expired, http.StatusGone, "CURSOR_EXPIRED")
	invalid := cursorRequest(t, handler, http.MethodPost, CursorsPath+"/bad", []byte(`{"version":"1.0.0","kind":"range"}`))
	assertCursorError(t, invalid, http.StatusBadRequest, "CURSOR_INVALID")
}

func TestCursorHTTPRequiresAuthExactBodiesAndMinimumEnvelope(t *testing.T) {
	store := newCursorTestStore(t, nil)
	handler, err := NewRangeCursorHTTPHandler(RangeCursorHTTPConfig{
		Backend: store, BearerValidator: testRangeBearer(),
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, CursorsPath, nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", response.Code)
	}
	invalid := cursorRequest(t, handler, http.MethodPost, CursorsPath, []byte(`{"version":"1.0.0","kind":"range","state":{},"extra":true}`))
	assertCursorError(t, invalid, http.StatusBadRequest, "CURSOR_INVALID")
	if _, err := NewRangeCursorHTTPHandler(RangeCursorHTTPConfig{
		Backend: store, BearerValidator: testRangeBearer(), MaxBytes: MinimumRangeResponseBytes - 1,
	}); err == nil {
		t.Fatal("byte limit smaller than the minimum error envelope was accepted")
	}
}

func newCursorTestStore(t *testing.T, now func() time.Time) *pagination.Store {
	t.Helper()
	if now == nil {
		fixed := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
		now = func() time.Time { return fixed }
	}
	store, err := pagination.NewStore(pagination.Config{
		Random: bytes.NewReader(bytes.Repeat([]byte{9}, 24*8)),
		TTL:    time.Minute,
		Now:    now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func assertCursorError(t *testing.T, response *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if response.Code != status || !bytes.Contains(response.Body.Bytes(), []byte(`"code":"`+code+`"`)) {
		t.Fatalf("cursor error = %d %s", response.Code, response.Body.String())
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
