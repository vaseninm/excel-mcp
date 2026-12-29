package setup

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/relay"
)

type panelRequestReply struct {
	Version int    `json:"version"`
	Status  string `json:"status"`
	Code    string `json:"code"`
}

func panelRequestCall(t *testing.T, handler http.Handler, key byte, expected int) panelRequestReply {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"version": 1, "credential": enrollmentToken(AddinCredentialPrefix, key)})
	response := enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.PanelRequestPath, string(body)), expected)
	if strings.Contains(response.Body.String(), enrollmentToken(AddinCredentialPrefix, key)) {
		t.Fatal("the request echoed a key")
	}
	var reply panelRequestReply
	if json.Unmarshal(response.Body.Bytes(), &reply) != nil || reply.Version != 1 {
		t.Fatal("invalid reply")
	}
	return reply
}

func panelRequestOwner(t *testing.T, handler http.Handler) *PanelRequest {
	t.Helper()
	response := enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentAdminStatusPath, ""), http.StatusOK)
	var status enrollmentHTTPOwnerStatus
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	return status.PanelRequest
}

func panelApproveCall(t *testing.T, handler http.Handler, request PanelRequest, expected int) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"version": 1, "identity": request.Identity, "code": request.Code})
	response := enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.PanelApprovePath, string(body)), expected)
	for _, secret := range []string{InvitationPrefix, AddinCredentialPrefix} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatal("approval disclosed a secret")
		}
	}
}

func TestPanelRequestIsApprovedOnlyByTheOwnerWithItsCode(t *testing.T) {
	handler, store, now := enrollmentHTTPFixture(t, emptyEnrollment())
	if panelRequestOwner(t, handler) != nil {
		t.Fatal("request without a panel")
	}
	before := store.current.Document.Sequence
	reply := panelRequestCall(t, handler, 44, http.StatusOK)
	shown := panelRequestOwner(t, handler)
	if reply.Status != "waiting" || shown == nil || shown.Validate() != nil || shown.Code != reply.Code {
		t.Fatal("the panel and the owner must see one code", reply, shown)
	}
	if store.current.Document.Sequence != before {
		t.Fatal("an unapproved request reached durable state")
	}
	if again := panelRequestCall(t, handler, 44, http.StatusOK); again != reply {
		t.Fatal("the code changed while the panel waits", again)
	}
	if busy := panelRequestCall(t, handler, 45, http.StatusOK); busy.Status != "busy" || busy.Code != "" {
		t.Fatal("a second key replaced the waiting one", busy)
	}
	wrong := *shown
	wrong.Code = "0000"
	if shown.Code == "0000" {
		wrong.Code = "0001"
	}
	panelApproveCall(t, handler, wrong, http.StatusForbidden)
	panelApproveCall(t, handler, PanelRequest{Identity: strings.Repeat("f", 64), Code: shown.Code}, http.StatusForbidden)
	if len(store.current.Document.Credentials) != 0 {
		t.Fatal("a mismatching approval connected a panel")
	}
	*now = now.Add(time.Second)
	panelApproveCall(t, handler, *shown, http.StatusOK)
	document := store.current.Document
	if document.Validate() != nil || len(document.Credentials) != 1 || document.Credentials[0].Digest != shown.Identity ||
		len(document.Invitations) != 1 || document.Invitations[0].Phase != InvitationConsumed {
		t.Fatal("approval was not durable", document)
	}
	if panelRequestOwner(t, handler) != nil {
		t.Fatal("a connected panel still asks")
	}
	if reply := panelRequestCall(t, handler, 44, http.StatusOK); reply.Status != "valid" || reply.Code != "" {
		t.Fatal("the panel did not learn about its approval", reply)
	}
	panelApproveCall(t, handler, *shown, http.StatusForbidden)
}

func TestPanelRequestExpiresWithTheClosedPanel(t *testing.T) {
	handler, store, now := enrollmentHTTPFixture(t, emptyEnrollment())
	panelRequestCall(t, handler, 44, http.StatusOK)
	shown := panelRequestOwner(t, handler)
	*now = now.Add(panelRefusalFresh)
	panelRequestCall(t, handler, 44, http.StatusOK) // Still open: lives on.
	*now = now.Add(panelRefusalFresh + time.Second)
	if panelRequestOwner(t, handler) != nil {
		t.Fatal("a closed panel still asks")
	}
	panelApproveCall(t, handler, *shown, http.StatusForbidden)
	if reply := panelRequestCall(t, handler, 45, http.StatusOK); reply.Status != "waiting" {
		t.Fatal("an expired request holds the place", reply)
	}
	if len(store.current.Document.Credentials) != 0 {
		t.Fatal("expired request was approved")
	}
}

func TestPanelRequestDeniesRevokedClosedAndMalformedKeys(t *testing.T) {
	handler, _, _ := enrollmentHTTPFixture(t, emptyEnrollment())
	panelRequestCall(t, handler, 44, http.StatusOK)
	shown := panelRequestOwner(t, handler)
	panelApproveCall(t, handler, *shown, http.StatusOK)
	body, _ := json.Marshal(enrollmentHTTPRevoke{1, shown.Identity})
	enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.EnrollmentRevokePath, string(body)), http.StatusOK)
	panelRequestCall(t, handler, 44, http.StatusForbidden)
	if panelRequestOwner(t, handler) != nil {
		t.Fatal("a revoked key asks again")
	}
	for body, expected := range map[string]int{`{"version":1,"credential":"x"}`: 403, `{"version":2,"credential":"x"}`: 400, `{"version":1}`: 403, `{"version":1,"code":"1234"}`: 400} {
		enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.PanelRequestPath, body), expected)
	}
	for _, body := range []string{`{"version":1}`, `{"version":1,"identity":"` + shown.Identity + `","code":"12a4"}`, `{"version":1,"identity":"` + shown.Identity + `","code":"１234"}`, `{"version":1,"identity":"bad","code":"1234"}`} {
		enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(relay.PanelApprovePath, body), 400)
	}
}

func TestPanelRequestKeepsOriginAndOwnerBoundariesAndItsOwnBudget(t *testing.T) {
	handler, _, _ := enrollmentHTTPFixture(t, emptyEnrollment())
	body, _ := json.Marshal(map[string]any{"version": 1, "credential": enrollmentToken(AddinCredentialPrefix, 44)})
	request := enrollmentHTTPRequestFixture(relay.PanelRequestPath, string(body))
	request.Header.Set("Origin", "http://127.0.0.1:5173")
	enrollmentHTTPCall(t, handler, request, http.StatusForbidden)
	request = enrollmentHTTPRequestFixture(relay.PanelRequestPath, string(body))
	request.Header.Set("Authorization", "Bearer "+enrollmentToken("pair-v1.", 9))
	enrollmentHTTPCall(t, handler, request, http.StatusBadRequest)
	panelRequestCall(t, handler, 44, http.StatusOK)
	shown := panelRequestOwner(t, handler)
	approve, _ := json.Marshal(map[string]any{"version": 1, "identity": shown.Identity, "code": shown.Code})
	for _, change := range []func(*http.Request){
		func(request *http.Request) { request.Header.Del("Authorization") },
		func(request *http.Request) {
			request.Header.Set("Authorization", "Bearer "+enrollmentToken(AddinCredentialPrefix, 44))
		},
	} {
		request := enrollmentHTTPRequestFixture(relay.PanelApprovePath, string(approve))
		change(request)
		enrollmentHTTPCall(t, handler, request, http.StatusUnauthorized)
	}
	request = enrollmentHTTPRequestFixture(relay.PanelApprovePath, string(approve))
	request.Header.Set("Origin", testRuntime().Origin)
	enrollmentHTTPCall(t, handler, request, http.StatusForbidden)

	handler.rate = 2
	panelRequestCall(t, handler, 44, http.StatusTooManyRequests)
	status := enrollmentHTTPRequestFixture(relay.EnrollmentStatusPath, `{"version":1}`)
	status.Header.Set("Authorization", "Bearer "+enrollmentToken(AddinCredentialPrefix, 44))
	enrollmentHTTPCall(t, handler, status, http.StatusUnauthorized) // Not the shared 429.
}

func TestPanelRequestReportsAFullHistoryInsteadOfACode(t *testing.T) {
	handler, store, now := enrollmentHTTPFixture(t, emptyEnrollment())
	handler.rate = 1000
	for key := byte(0); key < MaxEnrollmentRecords; key++ {
		handler.registry.random = strings.NewReader(strings.Repeat(string(rune('a'+key)), 32))
		*now = now.Add(time.Second)
		panelRequestCall(t, handler, 100+key, http.StatusOK)
		panelApproveCall(t, handler, *panelRequestOwner(t, handler), http.StatusOK)
	}
	if len(store.current.Document.Credentials) != MaxEnrollmentRecords {
		t.Fatal("fixture is not full")
	}
	panelRequestCall(t, handler, 200, http.StatusConflict)
	if panelRequestOwner(t, handler) != nil {
		t.Fatal("offered a connection which cannot succeed")
	}
}
