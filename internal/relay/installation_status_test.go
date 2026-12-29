package relay

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"excel-mcp/internal/protocol"
)

type installationSourceFunc func(context.Context) (InstallationStatus, error)

func (source installationSourceFunc) InstallationStatus(ctx context.Context) (InstallationStatus, error) {
	return source(ctx)
}

func TestInstallationStatusRequiresOwnerAndContainsOnlyBoundedIdentity(t *testing.T) {
	value := InstallationStatus{Version: protocol.CurrentVersion, InstallationID: "install-v1." + strings.Repeat("a", 32), Generation: 7, Origin: "https://127.0.0.1:33017", ProcessID: 123}
	calls := 0
	handler, err := NewControlHTTPHandler(ControlHTTPConfig{Backend: &fakeControlBackend{},
		BearerValidator: BearerValidatorFunc(func(_ context.Context, token string) bool { return token == "secret" }),
		Installation:    installationSourceFunc(func(context.Context) (InstallationStatus, error) { calls++; return value, nil })})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodGet, InstallationStatusPath, ""))
	parsed, err := ParseInstallationStatus(response.Body.Bytes())
	if err != nil || parsed != value || response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" || len(handler.observations) != 0 {
		t.Fatal("identity response", err)
	}
	for name, request := range map[string]*http.Request{
		"anonymous":   httptest.NewRequest(http.MethodGet, InstallationStatusPath, nil),
		"addin":       controlRequest(http.MethodGet, InstallationStatusPath, ""),
		"post":        controlRequest(http.MethodPost, InstallationStatusPath, ""),
		"query":       controlRequest(http.MethodGet, InstallationStatusPath+"?credential=DO-NOT-ECHO", ""),
		"empty query": controlRequest(http.MethodGet, InstallationStatusPath+"?", ""),
		"body":        controlRequest(http.MethodGet, InstallationStatusPath, "DO-NOT-ECHO"),
	} {
		t.Run(name, func(t *testing.T) {
			if name == "addin" {
				request.Header.Set("Authorization", "Bearer addin-v1.DO-NOT-ECHO")
			}
			out := httptest.NewRecorder()
			handler.ServeHTTP(out, request)
			if out.Code < 400 || strings.Contains(out.Body.String(), "DO-NOT-ECHO") {
				t.Fatal("invalid request accepted/leaked")
			}
		})
	}
	if calls != 1 {
		t.Fatal("invalid request queried installation")
	}
	handler.installation = nil
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodGet, InstallationStatusPath, ""))
	if response.Code != 404 {
		t.Fatal("legacy install invented identity")
	}
	handler.installation = installationSourceFunc(func(context.Context) (InstallationStatus, error) {
		return InstallationStatus{}, errors.New("DO-NOT-ECHO")
	})
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, controlRequest(http.MethodGet, InstallationStatusPath, ""))
	if response.Code != 503 || strings.Contains(response.Body.String(), "DO-NOT-ECHO") {
		t.Fatal("source error leaked")
	}
}

func TestInstallationStatusRejectsMalformedForeignAndOversizedEvidence(t *testing.T) {
	valid := InstallationStatus{Version: protocol.CurrentVersion, InstallationID: "install-v1." + strings.Repeat("a", 32), Generation: 1, Origin: "https://127.0.0.1:3000", ProcessID: 1}
	raw, _ := json.Marshal(valid)
	for _, data := range [][]byte{
		[]byte(strings.Replace(string(raw), `"generation":1`, `"generation":1,"generation":2`, 1)),
		[]byte(strings.Replace(string(raw), `"generation":1`, `"Generation":1`, 1)),
		[]byte(strings.Replace(string(raw), `"generation":1`, `"generation":0`, 1)),
		[]byte(strings.Replace(string(raw), `"process_id":1`, `"process_id":0`, 1)),
		[]byte(strings.Replace(string(raw), `"process_id":1`, `"process_id":2147483648`, 1)),
		[]byte(strings.Replace(string(raw), `:3000`, `:0999`, 1)),
		[]byte(strings.Replace(string(raw), `:3000`, `:65536`, 1)),
		[]byte(strings.Replace(string(raw), `127.0.0.1`, `localhost`, 1)),
		[]byte(strings.Replace(string(raw), `"version":"1.0.0"`, `"version":"2.0.0"`, 1)),
		append(raw, []byte(` {}`)...), []byte(strings.Repeat("x", MaxInstallationStatusBytes+1)),
	} {
		if _, err := ParseInstallationStatus(data); err == nil {
			t.Fatal("invalid identity accepted")
		}
	}
}

func FuzzInstallationIdentity(f *testing.F) {
	value := InstallationStatus{Version: protocol.CurrentVersion, InstallationID: "install-v1." + strings.Repeat("a", 32), Generation: 1, Origin: "https://127.0.0.1:3000", ProcessID: 123}
	raw, _ := json.Marshal(value)
	f.Add(raw)
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		status, err := ParseInstallationStatus(raw)
		if err == nil && (status.Generation == 0 || status.ProcessID <= 0 || len(raw) > MaxInstallationStatusBytes) {
			t.Fatal("invalid identity accepted")
		}
		if err != nil && err != ErrInstallationStatus {
			t.Fatal("parser leaked diagnostics")
		}
	})
}
