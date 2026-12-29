//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/relay"
)

func connectNativeFixture(t *testing.T) (DiscoveryEnvironment, SetupConnectRequest, *atomic.Int32, *atomic.Value) {
	t.Helper()
	fixture, _, _ := diagnosticNativeFixture(t, "127.0.0.1")
	catalog := &discoveryCatalog{t: t, dir: t.TempDir(), files: map[string]string{}}
	catalog.app(fixture.snapshot.Runtime.AppBundle, "Contents/MacOS/excel-live-mcp")
	catalog.app("/Applications/Microsoft Excel.app", "Contents/MacOS/Microsoft Excel")
	status, body := &atomic.Int32{}, &atomic.Value{}
	status.Store(200)
	body.Store("")
	other := fixture.server.Config.Handler
	fixture.server.Config.Handler = http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
		if request.URL.Path != relay.PanelApprovePath {
			other.ServeHTTP(out, request)
			return
		}
		credential, err := auth.OpenExistingPairing(auth.PairingConfig{Directory: filepath.Join(fixture.snapshot.Runtime.StateDir, "auth")})
		if err != nil || request.Method != http.MethodPost || len(request.Header.Values("Origin")) != 0 || request.Header.Get("Content-Type") != "application/json" ||
			!credential.ValidateBearer(request.Context(), strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")) {
			t.Error("approval was not an owner request")
			out.WriteHeader(401)
			return
		}
		raw, _ := io.ReadAll(request.Body)
		body.Store(string(raw))
		if code := int(status.Load()); code != 200 {
			out.WriteHeader(code)
			out.Write([]byte(`{"version":1,"code":"DO-NOT-ECHO"}`))
			return
		}
		out.Write([]byte(`{"version":1,"status":"ok"}`))
	})
	environment := DiscoveryEnvironment{Environment: Environment{Platform: fixture.platform, Files: catalog}}
	return environment, SetupConnectRequest{Version: ModelVersion, Discovery: DiscoveryRequest{AppBundle: fixture.snapshot.Runtime.AppBundle, Clients: []Client{}},
		PanelRequest: PanelRequest{Identity: strings.Repeat("a", 64), Code: "0421"}}, status, body
}

func TestSetupConnectApprovesExactlyTheShownPanel(t *testing.T) {
	environment, request, status, body := connectNativeFixture(t)
	response, err := RunSetupConnect(context.Background(), environment, request)
	if err != nil || response.Stage != "connected" || response.ErrorCode != "" {
		t.Fatal(response, err)
	}
	if want := `{"version":1,"identity":"` + strings.Repeat("a", 64) + `","code":"0421"}`; body.Load() != want {
		t.Fatal("approved something else", body.Load())
	}
	var output bytes.Buffer
	if err := WriteSetupConnectResponse(&output, response); err != nil || output.String() != "{\"version\":1,\"action\":\"connect\",\"stage\":\"connected\"}\n" {
		t.Fatal(output.String(), err)
	}
	for code, want := range map[int32]string{403: "PANEL_REQUEST_CHANGED", 409: "PANEL_LIMIT_REACHED", 401: "CONNECT_FAILED", 404: "CONNECT_FAILED", 503: "CONNECT_FAILED"} {
		status.Store(code)
		response, err := RunSetupConnect(context.Background(), environment, request)
		output.Reset()
		if err == nil || response.Stage != "failed" || response.ErrorCode != want || WriteSetupConnectResponse(&output, response) != nil || strings.Contains(output.String(), "DO-NOT-ECHO") {
			t.Fatal(code, response, err)
		}
	}
}

func TestSetupConnectRefusesInvalidRequestsBeforeTheNetwork(t *testing.T) {
	environment, request, _, body := connectNativeFixture(t)
	for name, change := range map[string]func(*SetupConnectRequest){
		"version": func(request *SetupConnectRequest) { request.Version = 2 },
		"code":    func(request *SetupConnectRequest) { request.PanelRequest.Code = "12345" },
		"key":     func(request *SetupConnectRequest) { request.PanelRequest.Identity = "x" },
		"clients": func(request *SetupConnectRequest) { request.Discovery.Clients = []Client{ClientCodex} },
	} {
		changed := request
		change(&changed)
		raw, _ := json.Marshal(changed)
		if _, err := ReadSetupConnectRequest(bytes.NewReader(raw)); err == nil {
			t.Fatal("accepted", name)
		}
		if response, err := RunSetupConnect(context.Background(), environment, changed); err == nil || response.ErrorCode != "CONNECT_REVIEW_REQUIRED" {
			t.Fatal("ran", name, response)
		}
	}
	if body.Load() != "" {
		t.Fatal("an invalid request reached the service")
	}
	if WriteSetupConnectResponse(io.Discard, SetupConnectResponse{Version: 1, Action: "connect", Stage: "connected", ErrorCode: "CONNECT_FAILED"}) == nil ||
		WriteSetupConnectResponse(io.Discard, SetupConnectResponse{Version: 1, Action: "connect", Stage: "failed", ErrorCode: "DO-NOT-ECHO"}) == nil {
		t.Fatal("inconsistent response written")
	}
}
