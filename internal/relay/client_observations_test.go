package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClientObservationsAreAuthenticatedBoundedAndInformational(t *testing.T) {
	now := time.Now().UTC()
	handler, err := NewControlHTTPHandler(ControlHTTPConfig{Backend: &fakeControlBackend{}, Clock: func() time.Time { return now },
		BearerValidator: BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" })})
	if err != nil {
		t.Fatal(err)
	}
	labels := []string{"", "codex", "claude-desktop", "claude-code", "gemini-cli", "antigravity", "setup-probe"}
	for _, label := range labels {
		request := controlRequest(http.MethodPost, ClientsPath, "")
		if label != "" {
			request.Header.Set(ClientLabelHeader, label)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatal(response.Code)
		}
		// Registration response remains exactly the legacy schema.
		var registration map[string]any
		if json.Unmarshal(response.Body.Bytes(), &registration) != nil || len(registration) != 2 {
			t.Fatal("legacy response changed")
		}
	}
	status := httptest.NewRecorder()
	handler.ServeHTTP(status, controlRequest(http.MethodGet, ClientStatusPath, ""))
	parsed, err := ParseClientStatus(status.Body.Bytes(), now)
	if status.Code != http.StatusOK || err != nil || len(parsed.Connections) != len(labels) || status.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("invalid status", err)
	}
	for _, observation := range parsed.Connections {
		if !observation.LeaseUpdatedAt.Equal(now) || observation.LastRequestAt != nil {
			t.Fatal("incorrect observation timestamp")
		}
	}
	for _, raw := range []string{"selected", "workbook", "secret", "permission"} {
		if strings.Contains(status.Body.String(), raw) {
			t.Fatal("status conveys authority or payload")
		}
	}
	for name, request := range map[string]*http.Request{
		"unauthenticated register with label": httptest.NewRequest(http.MethodPost, ClientsPath, nil),
		"unauthenticated status":              httptest.NewRequest(http.MethodGet, ClientStatusPath, nil),
		"invalid label":                       controlRequest(http.MethodPost, ClientsPath, ""),
		"duplicate label":                     controlRequest(http.MethodPost, ClientsPath, ""),
		"query":                               controlRequest(http.MethodGet, ClientStatusPath+"?client=codex", ""),
		"status body":                         controlRequest(http.MethodGet, ClientStatusPath, `{}`),
		"status post":                         controlRequest(http.MethodPost, ClientStatusPath, ""),
	} {
		t.Run(name, func(t *testing.T) {
			request.Header.Set(ClientLabelHeader, "codex")
			if name == "invalid label" {
				request.Header.Set(ClientLabelHeader, "pair-v1.should-never-be-echoed")
			}
			if name == "duplicate label" {
				request.Header.Add(ClientLabelHeader, "codex")
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code < 400 || strings.Contains(response.Body.String(), "pair-v1.") {
				t.Fatal("invalid metadata accepted or echoed")
			}
		})
	}
	if len(handler.observations) != len(labels) {
		t.Fatal("rejected request recorded")
	}
	now = now.Add(ClientLeaseTTL)
	status = httptest.NewRecorder()
	handler.ServeHTTP(status, controlRequest(http.MethodGet, ClientStatusPath, ""))
	parsed, err = ParseClientStatus(status.Body.Bytes(), now)
	if err != nil || len(parsed.Connections) != 0 || len(handler.observations) != 0 {
		t.Fatal("stale observations retained")
	}
}

func TestClientLeaseSeparatesPresenceFromApplicationActivityAndRecoversAfterRestart(t *testing.T) {
	now := time.Now().UTC()
	handler, err := NewControlHTTPHandler(ControlHTTPConfig{Backend: &fakeControlBackend{}, Clock: func() time.Time { return now },
		BearerValidator: BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" })})
	if err != nil {
		t.Fatal(err)
	}
	request := controlRequest(http.MethodPost, ClientHeartbeatPath, "")
	request.Header.Set(ClientIDHeader, "client-survived-restart")
	request.Header.Set(ClientLabelHeader, "codex")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatal("heartbeat did not recreate lease", response.Code)
	}
	observation := handler.observations["client-survived-restart"]
	if !observation.LeaseUpdatedAt.Equal(now) || observation.LastRequestAt != nil {
		t.Fatal("heartbeat was recorded as application activity")
	}

	now = now.Add(10 * time.Second)
	request = controlRequest(http.MethodGet, SessionsPath, "")
	request.Header.Set(ClientIDHeader, "client-survived-restart")
	request.Header.Set(ClientLabelHeader, "codex")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	observation = handler.observations["client-survived-restart"]
	if response.Code != http.StatusOK || observation.LastRequestAt == nil || !observation.LastRequestAt.Equal(now) {
		t.Fatal("application request did not refresh activity")
	}
	lastRequestAt := *observation.LastRequestAt
	mismatch := controlRequest(http.MethodPost, ClientHeartbeatPath, "")
	mismatch.Header.Set(ClientIDHeader, "client-survived-restart")
	mismatch.Header.Set(ClientLabelHeader, "claude-code")
	mismatchResponse := httptest.NewRecorder()
	handler.ServeHTTP(mismatchResponse, mismatch)
	if mismatchResponse.Code != http.StatusBadRequest || handler.observations["client-survived-restart"].Label != "codex" {
		t.Fatal("conflicting lease metadata was accepted")
	}

	now = now.Add(10 * time.Second)
	request = controlRequest(http.MethodPost, ClientHeartbeatPath, "")
	request.Header.Set(ClientIDHeader, "client-survived-restart")
	request.Header.Set(ClientLabelHeader, "codex")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	observation = handler.observations["client-survived-restart"]
	if response.Code != http.StatusNoContent || !observation.LeaseUpdatedAt.Equal(now) || observation.LastRequestAt == nil || !observation.LastRequestAt.Equal(lastRequestAt) {
		t.Fatal("heartbeat changed last request activity")
	}

	now = now.Add(ClientLeaseTTL)
	status := httptest.NewRecorder()
	handler.ServeHTTP(status, controlRequest(http.MethodGet, ClientStatusPath, ""))
	parsed, err := ParseClientStatus(status.Body.Bytes(), now)
	if err != nil || len(parsed.Connections) != 0 {
		t.Fatal("stopped process lease did not expire", err)
	}
}

func TestClientObservationEvictionIsDeterministic(t *testing.T) {
	now := time.Now().UTC()
	handler, err := NewControlHTTPHandler(ControlHTTPConfig{Backend: &fakeControlBackend{}, Clock: func() time.Time { return now },
		BearerValidator: BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" })})
	if err != nil {
		t.Fatal(err)
	}
	for index := range MaxClientObservations {
		id := fmt.Sprintf("client-%03d", index)
		handler.observations[id] = ClientObservation{ClientConnectionID: id, Label: "codex", LeaseUpdatedAt: now}
	}
	if !handler.renewClient("client-zzz", "codex", false) {
		t.Fatal("new lease refused")
	}
	if len(handler.observations) != MaxClientObservations {
		t.Fatal("registry exceeded bound")
	}
	if _, exists := handler.observations["client-000"]; exists {
		t.Fatal("lexicographically first oldest lease was not evicted")
	}
	if _, exists := handler.observations["client-zzz"]; !exists {
		t.Fatal("new lease missing after eviction")
	}
}

func TestClientObservationRegistryIsBoundedUnderConcurrentRegistration(t *testing.T) {
	handler := testControlHandler(t, &fakeControlBackend{})
	var group sync.WaitGroup
	for range MaxClientObservations + 16 {
		group.Go(func() {
			response := httptest.NewRecorder()
			request := controlRequest(http.MethodPost, ClientsPath, "")
			request.Header.Set(ClientLabelHeader, "setup-probe")
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusOK {
				t.Error("registration failed")
			}
		})
	}
	group.Wait()
	status := httptest.NewRecorder()
	handler.ServeHTTP(status, controlRequest(http.MethodGet, ClientStatusPath, ""))
	parsed, err := ParseClientStatus(status.Body.Bytes(), time.Now().UTC())
	if err != nil || len(parsed.Connections) != MaxClientObservations {
		t.Fatal("unbounded registry", err)
	}
}

func TestClientStatusValidationRejectsUntrustedEvidence(t *testing.T) {
	now := time.Now().UTC()
	entry := fmt.Sprintf(`{"client_connection_id":"client-a","label":"codex","lease_updated_at":%q}`, now.Format(time.RFC3339Nano))
	for _, raw := range []string{
		`{"version":"2.0.0","connections":[]}`, `{"version":"1.0.0","connections":null}`,
		`{"version":"1.0.0","connections":[],"secret":"private"}`, `{"version":"1.0.0","version":"1.0.0","connections":[]}`,
		`{"version":"1.0.0","Connections":[]}`, `{"version":"1.0.0","connections":[]} {}`,
		`{"version":"1.0.0","connections":[` + entry + `,` + entry + `]}`,
		strings.Replace(`{"version":"1.0.0","connections":[`+entry+`]}`, `"codex"`, `"unknown"`, 1),
		strings.Replace(`{"version":"1.0.0","connections":[`+entry+`]}`, now.Format(time.RFC3339Nano), now.Add(time.Second).Format(time.RFC3339Nano), 1),
		strings.Replace(`{"version":"1.0.0","connections":[`+entry+`]}`, now.Format(time.RFC3339Nano), now.Add(-ClientLeaseTTL).Format(time.RFC3339Nano), 1),
		fmt.Sprintf(`{"version":"1.0.0","connections":[{"client_connection_id":"client-a","label":"codex","lease_updated_at":%q,"last_request_at":%q}]}`, now.Add(-time.Second).Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)),
		string(bytes.Repeat([]byte{'x'}, MaxClientStatusBytes+1)),
	} {
		if _, err := ParseClientStatus([]byte(raw), now); err != ErrClientStatus {
			t.Fatal("untrusted evidence accepted")
		}
	}
}
