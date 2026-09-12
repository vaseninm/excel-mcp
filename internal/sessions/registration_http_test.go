package sessions

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

// Registration must issue one independent session per open workbook and must
// resume only the session a credential proves. Matching display names are
// never enough to reconnect to an existing session.
func TestRegistrationEndpointIsolatesWorkbooksAndResumesOnlyByCredential(t *testing.T) {
	registry, _ := newDurableTestRegistry(t)
	server := newRegistrationServer(t, registry)

	first := registerWorkbook(t, server, `{"version":"1.0.0","connection_id":"addin-1","name":"Same Name.xlsx","active_sheet":"Sheet1"}`, http.StatusOK)
	second := registerWorkbook(t, server, `{"version":"1.0.0","connection_id":"addin-2","name":"Same Name.xlsx","active_sheet":"Sheet1"}`, http.StatusOK)

	if first.Session == second.Session {
		t.Fatalf("two workbooks with the same name shared a session: %s", first.Session)
	}
	if first.ResumeCredential == "" || first.ResumeCredential == second.ResumeCredential {
		t.Fatalf("credentials were not independent: %q vs %q", first.ResumeCredential, second.ResumeCredential)
	}
	if first.Resumed || second.Resumed {
		t.Fatal("a brand new registration reported itself as resumed")
	}
	if sessions := registry.Sessions(); len(sessions) != 2 {
		t.Fatalf("registry holds %d sessions, want 2", len(sessions))
	}

	// The same runtime reconnecting with its credential keeps its exact session,
	// even though the other workbook has an identical display name.
	resumed := registerWorkbook(t, server, `{"version":"1.0.0","connection_id":"addin-1b","name":"Same Name.xlsx","active_sheet":"Costs","resume_credential":"`+first.ResumeCredential+`"}`, http.StatusOK)
	if resumed.Session != first.Session {
		t.Fatalf("resume returned session %s, want %s", resumed.Session, first.Session)
	}
	if !resumed.Resumed || resumed.ResumeCredential != "" {
		t.Fatalf("resume reissued a credential: %+v", resumed)
	}
	if sessions := registry.Sessions(); len(sessions) != 2 {
		t.Fatalf("resume created an extra session: %d", len(sessions))
	}

	// A forged credential is refused without disclosing whether the session exists.
	body := registerWorkbookRaw(t, server, `{"version":"1.0.0","connection_id":"addin-9","name":"Same Name.xlsx","active_sheet":"Sheet1","resume_credential":"resume-v1.forged.proof"}`, http.StatusForbidden)
	if strings.Contains(body, string(first.Session)) {
		t.Fatalf("rejection disclosed a live session id: %q", body)
	}
	if sessions := registry.Sessions(); len(sessions) != 2 {
		t.Fatalf("a rejected resume changed the registry: %d sessions", len(sessions))
	}

	// Registration never returns workbook display metadata back to the caller.
	for _, field := range []string{"name", "active_sheet"} {
		if _, present := first.Extra[field]; present {
			t.Fatalf("registration result echoed %q", field)
		}
	}
}

func newDurableTestRegistry(t *testing.T) (*Registry, *ResumeStore) {
	t.Helper()
	directory := t.TempDir()
	operationStore, err := operations.Open(operations.Config{Directory: filepath.Join(directory, "operations")})
	if err != nil {
		t.Fatal(err)
	}
	continuity, err := OpenResumeStore(ResumeStoreConfig{Directory: filepath.Join(directory, "sessions")})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := NewRegistry(Config{
		QueueCapacity:   4,
		OperationStore:  operationStore,
		ContinuityStore: continuity,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	return registry, continuity
}

func newRegistrationServer(t *testing.T, registry *Registry) *httptest.Server {
	t.Helper()
	handler, err := relay.NewTransportHTTPHandler(relay.TransportHTTPConfig{
		Backend:           TransportBackend{Registry: registry},
		BearerValidator:   relay.BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" }),
		HeartbeatInterval: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

type registrationResult struct {
	Session          relay.SessionID `json:"session"`
	ConnectionID     string          `json:"connection_id"`
	Resumed          bool            `json:"resumed"`
	ResumeCredential string          `json:"resume_credential"`
	Extra            map[string]any  `json:"-"`
}

func registerWorkbook(t *testing.T, server *httptest.Server, body string, wantStatus int) registrationResult {
	t.Helper()
	raw := registerWorkbookRaw(t, server, body, wantStatus)
	if err := protocol.ValidateSessionRegistrationResult([]byte(raw)); err != nil {
		t.Fatalf("registration result is not a valid envelope: %v", err)
	}
	var result registrationResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(raw), &result.Extra); err != nil {
		t.Fatal(err)
	}
	return result
}

func registerWorkbookRaw(t *testing.T, server *httptest.Server, body string, wantStatus int) string {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, server.URL+relay.RegistrationsPath, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer secret")
	request.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != wantStatus {
		t.Fatalf("registration status = %d body %q, want %d", response.StatusCode, payload, wantStatus)
	}
	return string(payload)
}
