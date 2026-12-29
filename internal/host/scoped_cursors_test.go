//go:build darwin || linux

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"excel-mcp/internal/pagination"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/setup"
)

func hostCursorCall(t *testing.T, client *http.Client, origin, key, session, connection, path, method, body string, expected int) []byte {
	t.Helper()
	request, err := http.NewRequest(method, origin+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	if session != "" {
		request.Header.Set(relay.CursorSessionHeader, session)
	}
	if connection != "" {
		request.Header.Set(relay.CursorConnectionHeader, connection)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != expected {
		t.Fatalf("cursor request status=%d expected=%d error=%v", response.StatusCode, expected, err)
	}
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("cursor response cacheable")
	}
	if bytes.Contains(raw, []byte(key)) || bytes.Contains(raw, []byte("pair-v1.")) {
		t.Fatal("cursor response exposed authority")
	}
	return raw
}

func hostCursorToken(t *testing.T, raw []byte) string {
	t.Helper()
	var body struct {
		Cursor string `json:"cursor"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Cursor == "" {
		t.Fatal("cursor response missing token")
	}
	return body.Cursor
}

func TestScopedCursorsNativeHTTPSAreSessionBoundAndLegacyRoutesStayOwnerOnly(t *testing.T) {
	config, _, _, client, key := hostEnrollTransportFixture(t)
	other := hostAnotherScopedKey(t, client, config.ProductionOrigin, 0x45)
	a := hostScopedBook(t, client, config.ProductionOrigin, key, "book-a")
	b := hostScopedBook(t, client, config.ProductionOrigin, key, "book-b")
	c := hostScopedBook(t, client, config.ProductionOrigin, other, "book-c")
	owner := hostTestPairingSecret(0x33)
	legacy := hostScopedBook(t, client, config.ProductionOrigin, owner, "legacy-book")
	path := relay.AddinCursorsPath
	body := `{"version":"` + protocol.CurrentVersion + `","kind":"range","state":{"sentinel":"book-a-only"}}`
	limits := hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path, http.MethodGet, "", 200)
	var parsed struct {
		MaxCells int `json:"max_cells"`
		MaxBytes int `json:"max_bytes"`
		TTL      int `json:"cursor_ttl_seconds"`
	}
	if json.Unmarshal(limits, &parsed) != nil || parsed.MaxCells <= 0 || parsed.MaxBytes < relay.MinimumRangeResponseBytes || parsed.TTL <= 0 {
		t.Fatal("ordinary range limits unavailable")
	}
	token := hostCursorToken(t, hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path, http.MethodPost, body, 200))
	consume := `{"version":"` + protocol.CurrentVersion + `","kind":"range"}`
	// Same credential but another book cannot take/delete this token.
	for _, book := range []struct {
		key        string
		book       scopedBook
		connection string
	}{{key, b, "book-b"}, {other, c, "book-c"}} {
		hostCursorCall(t, client, config.ProductionOrigin, book.key, string(book.book.Session), book.connection, path+"/"+token, http.MethodPost, consume, 400)
		hostCursorCall(t, client, config.ProductionOrigin, book.key, string(book.book.Session), book.connection, path+"/"+token, http.MethodDelete, "", 400)
	}
	// A foreign credential cannot target A at all; neither can stale/unbound IDs.
	hostCursorCall(t, client, config.ProductionOrigin, other, string(a.Session), "book-a", path, http.MethodGet, "", 403)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "stale", path, http.MethodPost, body, 403)
	hostCursorCall(t, client, config.ProductionOrigin, key, "", "book-a", path, http.MethodGet, "", 403)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(legacy.Session), "legacy-book", path, http.MethodGet, "", 403)
	hostCursorCall(t, client, config.ProductionOrigin, owner, string(a.Session), "book-a", path, http.MethodGet, "", 401)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.CursorsPath, http.MethodGet, key, "", 401)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.CursorsPath+"/"+token, http.MethodPost, owner, consume, 400)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.CursorsPath+"/"+token, http.MethodDelete, owner, "", 400)
	state := hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path+"/"+token, http.MethodPost, consume, 200)
	if !bytes.Contains(state, []byte("book-a-only")) {
		t.Fatal("foreign rejection consumed own cursor")
	}
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path+"/"+token, http.MethodPost, consume, 410)
	// Legacy owner cursors still work, but cannot be adopted through the new path.
	legacyToken := hostCursorToken(t, hostAuthorityCall(t, client, config.ProductionOrigin, relay.CursorsPath, http.MethodPost, owner, body, 200))
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path+"/"+legacyToken, http.MethodPost, consume, 400)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.CursorsPath+"/"+legacyToken, http.MethodPost, owner, consume, 200)
}

func TestScopedCursorsResumeRebindsConnectionAndRestartInvalidatesContinuation(t *testing.T) {
	config, managed, instance, client, key := hostEnrollTransportFixture(t)
	a := hostScopedBook(t, client, config.ProductionOrigin, key, "book-a")
	body := `{"version":"` + protocol.CurrentVersion + `","kind":"find","state":{"sentinel":"search-progress"}}`
	consume := `{"version":"` + protocol.CurrentVersion + `","kind":"find"}`
	path := relay.AddinCursorsPath
	token := hostCursorToken(t, hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path, http.MethodPost, body, 200))
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodPost, key, hostScopedRegistrationBody("book-a-new", a.Resume), 200)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path+"/"+token, http.MethodPost, consume, 403)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a-new", path+"/"+token, http.MethodPost, consume, 200)
	token = hostCursorToken(t, hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a-new", path, http.MethodPost, body, 200))
	client.CloseIdleConnections()
	if err := instance.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	var err error
	config.Enrollment, err = setup.NewEnrollmentRegistry(managed.Enrollment, managed.Config, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	hostStartBootstrap(t, config)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodPost, key, hostScopedRegistrationBody("book-a-restart", a.Resume), 200)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a-restart", path+"/"+token, http.MethodPost, consume, 410)
}

func TestScopedCursorsDenialsBoundsAndRevokeWithholdState(t *testing.T) {
	config, _, _, client, key := hostEnrollTransportFixture(t)
	a := hostScopedBook(t, client, config.ProductionOrigin, key, "book-a")
	path := relay.AddinCursorsPath
	body := `{"version":"` + protocol.CurrentVersion + `","kind":"range","state":{}}`
	for _, invalid := range []string{"addin-v1.bad", "invite-v1.bad", "resume-v1.bad", hostTestPairingSecret(0x33)} {
		hostCursorCall(t, client, config.ProductionOrigin, invalid, string(a.Session), "book-a", path, http.MethodGet, "", 401)
	}
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path+"?session=anything", http.MethodGet, "", 400)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path+"?", http.MethodGet, "", 400)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path, http.MethodPut, "", 405)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path, http.MethodPost, strings.Repeat("x", 65537), 413)
	request, _ := http.NewRequest(http.MethodGet, config.ProductionOrigin+path, nil)
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Add(relay.CursorSessionHeader, string(a.Session))
	request.Header.Add(relay.CursorSessionHeader, string(a.Session))
	request.Header.Set(relay.CursorConnectionHeader, "book-a")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatal("duplicate target headers accepted")
	}
	var retainedToken string
	for i := 0; i < pagination.MaxCursorsPerBinding; i++ {
		retainedToken = hostCursorToken(t, hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path, http.MethodPost, body, 200))
	}
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path, http.MethodPost, body, 429)
	admin := hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentAdminStatusPath, http.MethodGet, "", hostTestPairingSecret(0x33), "", 200)
	var status struct {
		Credentials []struct {
			Identity string `json:"identity"`
		} `json:"credentials"`
	}
	if json.Unmarshal(admin, &status) != nil || len(status.Credentials) != 1 {
		t.Fatal("admin status")
	}
	revoke, _ := json.Marshal(map[string]any{"version": 1, "identity": status.Credentials[0].Identity})
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentRevokePath, http.MethodPost, string(revoke), hostTestPairingSecret(0x33), "", 200)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path, http.MethodGet, "", 401)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path, http.MethodPost, body, 401)
	consume := `{"version":"` + protocol.CurrentVersion + `","kind":"range"}`
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path+"/"+retainedToken, http.MethodPost, consume, 401)
	hostCursorCall(t, client, config.ProductionOrigin, key, string(a.Session), "book-a", path+"/"+retainedToken, http.MethodDelete, "", 401)
}

type cursorHeldBody struct {
	entered chan struct{}
	release chan struct{}
	reader  *strings.Reader
	once    sync.Once
}

func (body *cursorHeldBody) Read(buffer []byte) (int, error) {
	body.once.Do(func() { close(body.entered) })
	<-body.release
	return body.reader.Read(buffer)
}
func (body *cursorHeldBody) Close() error { return nil }

type cursorDeadlineRecorder struct {
	*httptest.ResponseRecorder
	release chan struct{}
	once    sync.Once
}

func (recorder *cursorDeadlineRecorder) SetReadDeadline(deadline time.Time) error {
	if !deadline.After(time.Now().Add(time.Second)) {
		recorder.once.Do(func() { close(recorder.release) })
	}
	return nil
}
func (recorder *cursorDeadlineRecorder) SetWriteDeadline(time.Time) error { return nil }

func TestScopedCursorAdmittedBodyIsInterruptedByDurableRevokeBeforeSaving(t *testing.T) {
	config, _, instance, client, key := hostEnrollTransportFixture(t)
	book := hostScopedBook(t, client, config.ProductionOrigin, key, "book-a")
	body := &cursorHeldBody{entered: make(chan struct{}), release: make(chan struct{}), reader: strings.NewReader(`{"version":"` + protocol.CurrentVersion + `","kind":"range","state":{"sentinel":"must-not-be-published"}}`)}
	request := httptest.NewRequest(http.MethodPost, config.ProductionOrigin+relay.AddinCursorsPath, body)
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(relay.CursorSessionHeader, string(book.Session))
	request.Header.Set(relay.CursorConnectionHeader, "book-a")
	response := &cursorDeadlineRecorder{ResponseRecorder: httptest.NewRecorder(), release: body.release}
	done := make(chan struct{})
	go func() {
		defer close(done)
		scopedCursorHandler{enrollment: config.Enrollment, registry: instance.registry, store: instance.cursors}.ServeHTTP(response, request)
	}()
	select {
	case <-body.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("cursor body was not admitted")
	}
	admin := hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentAdminStatusPath, http.MethodGet, "", hostTestPairingSecret(0x33), "", 200)
	var status struct {
		Credentials []struct {
			Identity string `json:"identity"`
		} `json:"credentials"`
	}
	if json.Unmarshal(admin, &status) != nil || len(status.Credentials) != 1 {
		t.Fatal("admin status")
	}
	revoke, _ := json.Marshal(map[string]any{"version": 1, "identity": status.Credentials[0].Identity})
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentRevokePath, http.MethodPost, string(revoke), hostTestPairingSecret(0x33), "", 200)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("admitted cursor body was not interrupted")
	}
	if response.Code != 403 || strings.Contains(response.Body.String(), "must-not-be-published") {
		t.Fatal("revoked in-flight request saved or disclosed state")
	}
}
