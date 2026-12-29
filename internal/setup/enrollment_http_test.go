package setup

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"excel-mcp/internal/relay"
)

func enrollmentHTTPFixture(t *testing.T, document EnrollmentDocument) (*EnrollmentHTTPHandler, *memoryEnrollmentStore, *time.Time) {
	t.Helper()
	registry, store, now := registryFixture(t, document, bytes.NewReader(append(bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{8}, 32)...)))
	handler, err := NewEnrollmentHTTPHandler(EnrollmentHTTPConfig{Registry: registry,
		OwnerValidator: relay.BearerValidatorFunc(func(_ context.Context, token string) bool { return token == enrollmentToken("pair-v1.", 9) }),
		Listen:         testRuntime().Listen, Origin: testRuntime().Origin, Clock: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	return handler, store, now
}

func enrollmentHTTPRequestFixture(path, body string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, testRuntime().Origin+path, strings.NewReader(body))
	request.TLS = &tls.ConnectionState{}
	request.Header.Set("Content-Type", "application/json")
	if path == relay.EnrollmentPath || path == relay.EnrollmentStatusPath || path == relay.PanelRequestPath {
		request.Header.Set("Origin", testRuntime().Origin)
	} else {
		request.Header.Set("Authorization", "Bearer "+enrollmentToken("pair-v1.", 9))
	}
	if path == relay.EnrollmentAdminStatusPath {
		request.Method = http.MethodGet
	}
	return request
}

func enrollmentHTTPCall(t *testing.T, handler http.Handler, request *http.Request, expected int) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	// An accidentally inherited dev-CORS header must not survive this boundary.
	response.Header().Set("Access-Control-Allow-Origin", "*")
	handler.ServeHTTP(response, request)
	if response.Code != expected {
		t.Fatalf("%s %s: status %d, expected %d; body %s", request.Method, request.URL.Path, response.Code, expected, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("Pragma") != "no-cache" || response.Header().Get("X-Content-Type-Options") != "nosniff" || response.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("missing response safety headers")
	}
	for name := range response.Header() {
		if strings.HasPrefix(name, "Access-Control-Allow-") {
			t.Fatal("bootstrap emitted CORS permission", name)
		}
	}
	if !json.Valid(response.Body.Bytes()) || response.Body.Len() > MaxEnrollmentBodyBytes {
		t.Fatal("unbounded or invalid JSON response")
	}
	if expected != http.StatusOK && (strings.Contains(response.Body.String(), "pair-v1.") || strings.Contains(response.Body.String(), InvitationPrefix) || strings.Contains(response.Body.String(), AddinCredentialPrefix)) {
		t.Fatal("error exposed a secret")
	}
	return response
}

func TestEnrollmentHTTPProtectedLifecycleAndPossessionBoundStatus(t *testing.T) {
	handler, store, _ := enrollmentHTTPFixture(t, emptyEnrollment())
	response := enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.InvitationIssuePath, `{"version":1}`), http.StatusOK)
	var issued struct {
		Version    int    `json:"version"`
		Invitation string `json:"invitation"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &issued); err != nil || issued.Version != 1 || issued.Invitation != enrollmentToken(InvitationPrefix, 7) {
		t.Fatal("owner did not receive a fresh invitation", err)
	}
	credential := enrollmentToken(AddinCredentialPrefix, 44)
	body, _ := json.Marshal(enrollmentHTTPRequest{1, issued.Invitation, credential})
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentPath, string(body)), http.StatusOK)
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentPath, string(body)), http.StatusForbidden)
	checkStatus := func(expected string) {
		t.Helper()
		request := enrollmentHTTPRequestFixture(relay.EnrollmentStatusPath, `{"version":1}`)
		request.Header.Set("Authorization", "Bearer "+credential)
		result := enrollmentHTTPCall(t, handler, request, http.StatusOK)
		if result.Body.String() != "{\"version\":1,\"status\":\""+expected+"\"}\n" {
			t.Fatal("status exposed more than possession-bound state")
		}
	}
	checkStatus("valid")
	response = enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentAdminStatusPath, ""), http.StatusOK)
	var status enrollmentHTTPOwnerStatus
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil || status.Pending || len(status.Credentials) != 1 || status.Credentials[0].Status != EnrollmentValid || !digest(status.Credentials[0].Identity) {
		t.Fatal("invalid redacted owner status", err)
	}
	for _, secret := range []string{issued.Invitation, credential, enrollmentToken("pair-v1.", 9), store.current.Document.Invitations[0].Digest} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("owner status disclosed invitation/credential material")
		}
	}
	body, _ = json.Marshal(enrollmentHTTPRevoke{1, status.Credentials[0].Identity})
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentRevokePath, string(body)), http.StatusOK)
	checkStatus("revoked")
	request := enrollmentHTTPRequestFixture(relay.EnrollmentStatusPath, `{"version":1}`)
	request.Header.Set("Authorization", "Bearer "+enrollmentToken(AddinCredentialPrefix, 45))
	enrollmentHTTPCall(t, handler, request, http.StatusUnauthorized)
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.InvitationIssuePath, `{"version":1}`), http.StatusOK)
	response = enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentAdminStatusPath, ""), http.StatusOK)
	if json.Unmarshal(response.Body.Bytes(), &status) != nil || !status.Pending || status.Credentials[0].Status != EnrollmentRevoked {
		t.Fatal("refresh changed revoked credential")
	}
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.InvitationCancelPath, `{"version":1}`), http.StatusOK)
	if store.current.Document.Invitations[1].Phase != InvitationCancelled {
		t.Fatal("cancellation was not durable")
	}
}

// The Mac app asks this to explain an open panel that has no usable invitation.
func TestEnrollmentHTTPOwnerSeesAFreshPanelRefusal(t *testing.T) {
	handler, _, now := enrollmentHTTPFixture(t, emptyEnrollment())
	owner := func() enrollmentHTTPOwnerStatus {
		t.Helper()
		var status enrollmentHTTPOwnerStatus
		response := enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentAdminStatusPath, ""), http.StatusOK)
		if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	redeem := func(invitation string, expected int) {
		t.Helper()
		body, _ := json.Marshal(enrollmentHTTPRequest{1, invitation, enrollmentToken(AddinCredentialPrefix, 44)})
		enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentPath, string(body)), expected)
	}
	if owner().PanelRefused {
		t.Fatal("refusal without a panel")
	}
	redeem(enrollmentToken(InvitationPrefix, 60), http.StatusForbidden)
	if status := owner(); !status.PanelRefused || status.Pending {
		t.Fatal("open panel's refusal is hidden", status)
	}
	*now = now.Add(panelRefusalFresh + time.Second)
	if owner().PanelRefused {
		t.Fatal("a closed panel is still reported")
	}
	redeem(enrollmentToken(InvitationPrefix, 60), http.StatusForbidden)
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.InvitationIssuePath, `{"version":1}`), http.StatusOK)
	if status := owner(); !status.PanelRefused || !status.Pending {
		t.Fatal("the panel still holds the old invitation", status)
	}
	redeem(enrollmentToken(InvitationPrefix, 7), http.StatusOK)
	if owner().PanelRefused {
		t.Fatal("a connected panel is reported as refused")
	}
}

func TestEnrollmentHTTPOriginAndAuthorityNegativeMatrix(t *testing.T) {
	for name, origins := range map[string][]string{
		"absent": nil, "empty": {""}, "null": {"null"}, "foreign": {"https://evil.test"},
		"dev": {"http://127.0.0.1:5173"}, "DNS-alias": {"https://localhost:3000"},
		"trailing-slash": {testRuntime().Origin + "/"}, "path": {testRuntime().Origin + "/taskpane.html"},
		"duplicate": {testRuntime().Origin, testRuntime().Origin}, "comma": {testRuntime().Origin + ", https://evil.test"},
		"userinfo": {"https://owner@127.0.0.1:3000"}, "whitespace": {" " + testRuntime().Origin},
	} {
		t.Run(name, func(t *testing.T) {
			handler, store, _ := enrollmentHTTPFixture(t, pendingEnrollment())
			for _, path := range []string{relay.EnrollmentPath, relay.EnrollmentStatusPath, relay.PanelRequestPath} {
				request := enrollmentHTTPRequestFixture(path, `{"version":1}`)
				request.Header["Origin"] = origins
				enrollmentHTTPCall(t, handler, request, http.StatusForbidden)
			}
			if store.publishes != 0 {
				t.Fatal("invalid Origin mutated authority")
			}
		})
	}
	for _, path := range []string{relay.InvitationIssuePath, relay.InvitationCancelPath, relay.EnrollmentRevokePath, relay.PanelApprovePath, relay.EnrollmentAdminStatusPath} {
		t.Run(path, func(t *testing.T) {
			handler, store, _ := enrollmentHTTPFixture(t, emptyEnrollment())
			for _, authorization := range [][]string{nil, {""}, {"Basic owner"}, {"Bearer " + enrollmentToken(AddinCredentialPrefix, 9)}, {"Bearer " + enrollmentToken(InvitationPrefix, 9)}, {"Bearer " + enrollmentToken("pair-v1.", 10)}, {"Bearer " + strings.Repeat("x", 200)}, {"Bearer " + enrollmentToken("pair-v1.", 9), "Bearer other"}} {
				request := enrollmentHTTPRequestFixture(path, `{"version":1}`)
				request.Header["Authorization"] = authorization
				enrollmentHTTPCall(t, handler, request, http.StatusUnauthorized)
			}
			for _, origin := range []string{"", testRuntime().Origin, "http://127.0.0.1:5173"} {
				request := enrollmentHTTPRequestFixture(path, `{"version":1}`)
				request.Header["Origin"] = []string{origin}
				enrollmentHTTPCall(t, handler, request, http.StatusForbidden)
			}
			if store.publishes != 0 {
				t.Fatal("non-owner mutated authority")
			}
		})
	}
	handler, store, _ := enrollmentHTTPFixture(t, consumedEnrollment())
	for _, authorization := range [][]string{nil, {"Bearer " + enrollmentToken("pair-v1.", 9)}, {"Bearer " + enrollmentToken(InvitationPrefix, 1)}, {"Bearer " + enrollmentToken(AddinCredentialPrefix, 3)}, {"Bearer " + enrollmentToken(AddinCredentialPrefix, 2), "Bearer other"}} {
		request := enrollmentHTTPRequestFixture(relay.EnrollmentStatusPath, `{"version":1}`)
		request.Header["Authorization"] = authorization
		enrollmentHTTPCall(t, handler, request, http.StatusUnauthorized)
	}
	if store.publishes != 0 {
		t.Fatal("status mutated authority")
	}
}

func TestEnrollmentHTTPMethodsRoutingAndTLSAreFailClosed(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(*http.Request)
		status  int
	}{
		{"plain-HTTP", func(r *http.Request) { r.TLS = nil }, 403},
		{"foreign-host", func(r *http.Request) { r.Host = "evil.test:3000" }, 403},
		{"host-alias", func(r *http.Request) { r.Host = "localhost:3000" }, 403},
		{"query-secret", func(r *http.Request) { r.URL.RawQuery = "invitation=" + enrollmentToken(InvitationPrefix, 1) }, 400},
		{"empty-query", func(r *http.Request) { r.URL.ForceQuery = true }, 400},
		{"fragment", func(r *http.Request) { r.URL.Fragment = "invite" }, 400},
		{"encoded-path", func(r *http.Request) { r.URL.RawPath = "/v1/bootstrap/%65nroll" }, 400},
		{"GET", func(r *http.Request) { r.Method = http.MethodGet }, 405},
		{"HEAD", func(r *http.Request) { r.Method = http.MethodHead }, 405},
		{"OPTIONS", func(r *http.Request) { r.Method = http.MethodOptions }, 405},
		{"PUT", func(r *http.Request) { r.Method = http.MethodPut }, 405},
		{"unknown-key-discovery", func(r *http.Request) { r.URL.Path = "/v1/bootstrap/key" }, 404},
		{"namespace", func(r *http.Request) { r.URL.Path = relay.BootstrapPrefix }, 404},
		{"trailing-slash", func(r *http.Request) { r.URL.Path += "/" }, 404},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			handler, store, _ := enrollmentHTTPFixture(t, pendingEnrollment())
			request := enrollmentHTTPRequestFixture(relay.EnrollmentPath, `{"version":1}`)
			item.prepare(request)
			response := enrollmentHTTPCall(t, handler, request, item.status)
			if item.status == 405 && response.Header().Get("Allow") != http.MethodPost {
				t.Fatal("invalid method advertisement")
			}
			if store.publishes != 0 {
				t.Fatal("denied request mutated authority")
			}
		})
	}
	handler, _, _ := enrollmentHTTPFixture(t, emptyEnrollment())
	request := enrollmentHTTPRequestFixture(relay.EnrollmentAdminStatusPath, "")
	request.Method = http.MethodPost
	response := enrollmentHTTPCall(t, handler, request, 405)
	if response.Header().Get("Allow") != http.MethodGet {
		t.Fatal("owner status is not GET-only")
	}
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentAdminStatusPath, "x"), 400)
}

func TestEnrollmentHTTPBoundedStrictJSONAndContentType(t *testing.T) {
	for name, body := range map[string]string{
		"empty": "", "null": "null", "array": "[]", "missing-version": "{}", "wrong-version": `{"version":2}`,
		"duplicate": `{"version":1,"version":1}`, "case-alias": `{"Version":1}`, "unknown": `{"version":1,"secret":"pair-v1.x"}`,
		"null-version": `{"version":null}`, "string-version": `{"version":"1"}`, "trailing": `{"version":1} {}`,
		"invalid-UTF8": "{\"version\":1,\"\xff\":1}", "fraction": `{"version":1.5}`,
	} {
		t.Run(name, func(t *testing.T) {
			handler, store, _ := enrollmentHTTPFixture(t, emptyEnrollment())
			enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.InvitationIssuePath, body), 400)
			if store.publishes != 0 {
				t.Fatal("bad JSON published invitation")
			}
		})
	}
	for name, prepare := range map[string]func(*http.Request){
		"absent":          func(r *http.Request) { r.Header.Del("Content-Type") },
		"text":            func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
		"charset":         func(r *http.Request) { r.Header.Set("Content-Type", "application/json; charset=latin1") },
		"extra-parameter": func(r *http.Request) { r.Header.Set("Content-Type", "application/json; foo=bar") },
		"duplicate":       func(r *http.Request) { r.Header.Add("Content-Type", "application/json") },
		"compression":     func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") },
		"nil-body":        func(r *http.Request) { r.Body = nil },
	} {
		t.Run(name, func(t *testing.T) {
			handler, store, _ := enrollmentHTTPFixture(t, emptyEnrollment())
			request := enrollmentHTTPRequestFixture(relay.InvitationIssuePath, `{"version":1}`)
			prepare(request)
			enrollmentHTTPCall(t, handler, request, 415)
			if store.publishes != 0 {
				t.Fatal("bad media type published invitation")
			}
		})
	}
	for _, size := range []int{MaxEnrollmentBodyBytes, MaxEnrollmentBodyBytes + 1} {
		handler, store, _ := enrollmentHTTPFixture(t, emptyEnrollment())
		body := `{"version":1}` + strings.Repeat(" ", size-len(`{"version":1}`))
		request := enrollmentHTTPRequestFixture(relay.InvitationIssuePath, body)
		request.Header.Set("Content-Type", "application/json; charset=UTF-8")
		expected := 200
		if size > MaxEnrollmentBodyBytes {
			expected = 413
		}
		enrollmentHTTPCall(t, handler, request, expected)
		if expected != 200 && store.publishes != 0 {
			t.Fatal("oversized body mutated state")
		}
	}
}

func TestEnrollmentHTTPInvalidCredentialsAndUnavailableStateAreRedacted(t *testing.T) {
	for name, prepare := range map[string]func(*EnrollmentHTTPHandler, *memoryEnrollmentStore, *http.Request){
		"wrong-invitation": func(_ *EnrollmentHTTPHandler, _ *memoryEnrollmentStore, r *http.Request) {
			r.Body = io.NopCloser(strings.NewReader(`{"version":1,"invitation":"invite-v1.bad","credential":"addin-v1.bad"}`))
		},
		"owner-key-as-credential": func(_ *EnrollmentHTTPHandler, _ *memoryEnrollmentStore, r *http.Request) {
			raw, _ := json.Marshal(enrollmentHTTPRequest{1, enrollmentToken(InvitationPrefix, 1), enrollmentToken("pair-v1.", 9)})
			r.Body = io.NopCloser(bytes.NewReader(raw))
		},
		"extraneous-authorization": func(_ *EnrollmentHTTPHandler, _ *memoryEnrollmentStore, r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+enrollmentToken("pair-v1.", 9))
		},
		"corrupt-registry": func(_ *EnrollmentHTTPHandler, s *memoryEnrollmentStore, _ *http.Request) {
			s.current.Document.Version++
		},
		"missing-registry": func(_ *EnrollmentHTTPHandler, s *memoryEnrollmentStore, _ *http.Request) {
			s.current = EnrollmentSnapshot{}
		},
		"read-failure": func(_ *EnrollmentHTTPHandler, s *memoryEnrollmentStore, _ *http.Request) {
			s.loadErr = errors.New("pair-v1.secret internal path /private/owner")
		},
		"write-failure": func(_ *EnrollmentHTTPHandler, s *memoryEnrollmentStore, _ *http.Request) {
			s.publishErr = errors.New("addin-v1.secret internal write")
		},
	} {
		t.Run(name, func(t *testing.T) {
			handler, store, _ := enrollmentHTTPFixture(t, pendingEnrollment())
			raw, _ := json.Marshal(enrollmentHTTPRequest{1, enrollmentToken(InvitationPrefix, 1), enrollmentToken(AddinCredentialPrefix, 2)})
			request := enrollmentHTTPRequestFixture(relay.EnrollmentPath, string(raw))
			prepare(handler, store, request)
			before, _ := json.Marshal(store.current.Document)
			expected := 503
			if name == "wrong-invitation" || name == "owner-key-as-credential" {
				expected = 403
			}
			if name == "extraneous-authorization" {
				expected = 400
			}
			result := enrollmentHTTPCall(t, handler, request, expected)
			after, _ := json.Marshal(store.current.Document)
			if strings.Contains(result.Body.String(), "/private/") || !bytes.Equal(before, after) {
				t.Fatal("failure leaked details or created authority")
			}
		})
	}
	handler, store, _ := enrollmentHTTPFixture(t, emptyEnrollment())
	store.publishErr = errors.New("private invitation write failure")
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.InvitationIssuePath, `{"version":1}`), 503)
}

func TestEnrollmentHTTPLimitsCannotBeDisabledOrEnlarged(t *testing.T) {
	handler, _, _ := enrollmentHTTPFixture(t, emptyEnrollment())
	valid := EnrollmentHTTPConfig{Registry: handler.registry, OwnerValidator: handler.owner, Listen: handler.listen, Origin: handler.origin}
	for _, modify := range []func(*EnrollmentHTTPConfig){
		func(c *EnrollmentHTTPConfig) { c.Registry = nil }, func(c *EnrollmentHTTPConfig) { c.OwnerValidator = nil },
		func(c *EnrollmentHTTPConfig) { c.Listen = "localhost:3000" }, func(c *EnrollmentHTTPConfig) { c.Origin = "https://127.0.0.1:4000" },
		func(c *EnrollmentHTTPConfig) { c.RequestsPerMinute = -1 }, func(c *EnrollmentHTTPConfig) { c.RequestsPerMinute = enrollmentHTTPRate + 1 },
		func(c *EnrollmentHTTPConfig) { c.MaxConcurrent = -1 }, func(c *EnrollmentHTTPConfig) { c.MaxConcurrent = enrollmentHTTPParallel + 1 },
	} {
		config := valid
		modify(&config)
		if _, err := NewEnrollmentHTTPHandler(config); err == nil {
			t.Fatal("unsafe HTTP config accepted")
		}
	}
	if handler.rate != 60 || cap(handler.gates[0].slots) != 4 || cap(handler.gates[1].slots) != 4 {
		t.Fatal("default request limits changed")
	}
}

func TestEnrollmentHTTPOwnerStatusAndHistoryRemainBounded(t *testing.T) {
	document := emptyEnrollment()
	for index := range MaxEnrollmentRecords {
		invitation, _ := ParseInvitation(enrollmentToken(InvitationPrefix, byte(index)))
		credential, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, byte(index)))
		inviteDigest := enrollmentDigest(document.InstallationID, document.Origin, invitation)
		credentialDigest := enrollmentDigest(document.InstallationID, document.Origin, credential)
		document.Invitations = append(document.Invitations, InvitationRecord{Digest: inviteDigest, CredentialDigest: credentialDigest,
			Phase: InvitationConsumed, CreatedAt: testNow(), UpdatedAt: testNow(), ExpiresAt: testNow().Add(time.Minute)})
		document.Credentials = append(document.Credentials, EnrollmentRecord{Digest: credentialDigest, InvitationDigest: inviteDigest, CreatedAt: testNow()})
	}
	handler, store, _ := enrollmentHTTPFixture(t, document)
	response := enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentAdminStatusPath, ""), 200)
	var status enrollmentHTTPOwnerStatus
	if json.Unmarshal(response.Body.Bytes(), &status) != nil || len(status.Credentials) != MaxEnrollmentRecords {
		t.Fatal("owner status dropped identities")
	}
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.InvitationIssuePath, `{"version":1}`), 409)
	if store.publishes != 0 || len(store.current.Document.Credentials) != MaxEnrollmentRecords {
		t.Fatal("full history silently pruned")
	}
	handler, store, _ = enrollmentHTTPFixture(t, pendingEnrollment())
	handler.registry.random = bytes.NewReader(bytes.Repeat([]byte{1}, 32))
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.InvitationIssuePath, `{"version":1}`), 409)
	if store.publishes != 0 {
		t.Fatal("entropy collision published authority")
	}
	for _, body := range []string{`{"version":2,"identity":"bad"}`, `{"version":1,"identity":"bad"}`} {
		enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentRevokePath, body), 400)
	}
	body, _ := json.Marshal(enrollmentHTTPRevoke{1, strings.Repeat("f", 64)})
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentRevokePath, string(body)), 403)
	store.loadErr = errors.New("owner state unavailable")
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentAdminStatusPath, ""), 503)
}

func TestEnrollmentHTTPRateWindowAndOwnerBudgetAreIndependent(t *testing.T) {
	handler, _, now := enrollmentHTTPFixture(t, consumedEnrollment())
	handler.rate = 1
	check := func(expected int) {
		request := enrollmentHTTPRequestFixture(relay.EnrollmentStatusPath, `{"version":1}`)
		request.Header.Set("Authorization", "Bearer "+enrollmentToken(AddinCredentialPrefix, 2))
		result := enrollmentHTTPCall(t, handler, request, expected)
		if expected == 429 && result.Header().Get("Retry-After") != "60" {
			t.Fatal("rate retry hint missing")
		}
	}
	check(200)
	check(429)
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentAdminStatusPath, ""), 200)
	*now = now.Add(time.Minute)
	check(200)
	*now = now.Add(-time.Second)
	check(429)
	*now = time.Time{}
	check(429)
}

type enrollmentBlockingBody struct {
	started   chan struct{}
	closed    chan struct{}
	startOnce sync.Once
	closeOnce sync.Once
}

func (body *enrollmentBlockingBody) Read([]byte) (int, error) {
	body.startOnce.Do(func() { close(body.started) })
	<-body.closed
	return 0, io.ErrClosedPipe
}
func (body *enrollmentBlockingBody) Close() error {
	body.closeOnce.Do(func() { close(body.closed) })
	return nil
}

func TestEnrollmentHTTPConcurrencyAndCancellationReleaseAdmission(t *testing.T) {
	handler, store, _ := enrollmentHTTPFixture(t, emptyEnrollment())
	handler.gates[0].slots = make(chan struct{}, 1)
	body := &enrollmentBlockingBody{started: make(chan struct{}), closed: make(chan struct{})}
	request := enrollmentHTTPRequestFixture(relay.EnrollmentPath, "")
	request.Body = body
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request = request.WithContext(ctx)
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { handler.ServeHTTP(response, request); close(done) }()
	select {
	case <-body.started:
	case <-time.After(time.Second):
		t.Fatal("body read did not start")
	}
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentPath, `{"version":1}`), 429)
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentAdminStatusPath, ""), 200)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("cancelled body retained admission")
	}
	if response.Code != 400 || len(handler.gates[0].slots) != 0 || store.publishes != 0 {
		t.Fatal("cancellation changed authority or leaked a slot")
	}
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentPath, `{"version":1}`), 403)
}

func FuzzEnrollmentHTTPStatusBoundary(f *testing.F) {
	for _, body := range []string{`{"version":1}`, `{"version":1,"version":1}`, "null", strings.Repeat("x", MaxEnrollmentBodyBytes+1)} {
		f.Add(body, testRuntime().Origin, "Bearer "+enrollmentToken(AddinCredentialPrefix, 2))
	}
	f.Fuzz(func(t *testing.T, body, origin, authorization string) {
		if len(body) > MaxEnrollmentBodyBytes+32 || len(origin) > 256 || len(authorization) > 256 {
			return
		}
		handler, store, _ := enrollmentHTTPFixture(t, consumedEnrollment())
		before := cloneEnrollment(store.current.Document)
		request := enrollmentHTTPRequestFixture(relay.EnrollmentStatusPath, body)
		request.Header.Set("Origin", origin)
		request.Header.Set("Authorization", authorization)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if store.publishes != 0 || !reflect.DeepEqual(before, store.current.Document) || !json.Valid(response.Body.Bytes()) || response.Body.Len() > MaxEnrollmentBodyBytes || response.Header().Get("Cache-Control") != "no-store" || strings.Contains(response.Body.String(), AddinCredentialPrefix) {
			t.Fatal("status boundary changed authority or exposed input")
		}
		token, validBearer := enrollmentHTTPBearer(request)
		if response.Code == 200 && (origin != testRuntime().Origin || !validBearer || token != enrollmentToken(AddinCredentialPrefix, 2)) {
			t.Fatal("foreign origin or credential authenticated")
		}
	})
}
