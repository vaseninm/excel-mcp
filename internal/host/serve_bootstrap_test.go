//go:build darwin || linux

package host

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/setup"
)

func hostManagedBootstrapFixture(t *testing.T) (ServeConfig, setup.ManagedRuntime, *tls.Config) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	platform := setup.Platform{OS: "darwin", Arch: "arm64", HomeDir: base, ConfigDir: base, UserID: os.Getuid()}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "excel-live-mcp")
	bundle := filepath.Join(base, "Applications/Excel MCP.app")
	runtime := setup.RuntimeConfig{Version: 1, InstallationID: "install-v1." + strings.Repeat("a", 32), Generation: 1,
		Listen: address, Origin: "https://" + address, StateDir: root, AppBundle: bundle, Executable: filepath.Join(bundle, "Contents/MacOS/excel-live-mcp"),
		TLS: setup.TLSPaths{CA: filepath.Join(root, "tls/ca.pem"), Certificate: filepath.Join(root, "tls/server-chain.pem"), PrivateKey: filepath.Join(root, "tls/server-key.pem")}}
	state, err := setup.OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.Initialize(runtime, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.OpenPairing(auth.PairingConfig{Directory: filepath.Join(root, "auth"), Random: bytes.NewReader(bytes.Repeat([]byte{0x33}, 32))}); err != nil {
		t.Fatal(err)
	}
	keyring, err := auth.InitializeKeyring(auth.KeyringConfig{Directory: filepath.Join(root, "recovery")})
	if err != nil {
		t.Fatal(err)
	}
	keyring.Close()
	if err := os.Mkdir(filepath.Join(root, "tls"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, filename := range []string{runtime.TLS.CA, runtime.TLS.Certificate, runtime.TLS.PrivateKey} {
		if err := os.WriteFile(filename, []byte("protected TLS fixture; injected test certificate"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	managed, err := setup.LoadManagedRuntime(filepath.Join(root, "runtime.json"), platform, nil, setup.RuntimeServe)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := setup.NewEnrollmentRegistry(managed.Enrollment, managed.Config, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	serverTLS, clientTLS := hostTestTLS(t)
	return ServeConfig{Address: address, StateDirectory: root, TLSConfig: serverTLS, Assets: hostTestAssets(),
		RequireExistingPairing: true, ProductionOrigin: runtime.Origin, Enrollment: registry,
		DevelopmentOrigins: []string{"http://127.0.0.1:5173"}}, managed, clientTLS
}

func hostStartBootstrap(t *testing.T, config ServeConfig) *ServeRuntime {
	t.Helper()
	instance, err := NewServeRuntime(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = instance.Shutdown(ctx)
	})
	return instance
}

func hostBootstrapCall(t *testing.T, client *http.Client, origin, path, method, body, bearer, browserOrigin string, status int) []byte {
	t.Helper()
	request, err := http.NewRequest(method, origin+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	if browserOrigin != "" {
		request.Header.Set("Origin", browserOrigin)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != status || response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("HTTPS bootstrap %s: status %d expected %d, body %s, error %v", path, response.StatusCode, status, raw, err)
	}
	if status != 200 && (bytes.Contains(raw, []byte("pair-v1.")) || bytes.Contains(raw, []byte(setup.InvitationPrefix)) || bytes.Contains(raw, []byte(setup.AddinCredentialPrefix))) {
		t.Fatal("HTTPS error exposed secret")
	}
	return raw
}

func TestManagedHTTPSBootstrapPersistedLifecycleAndDevIsolation(t *testing.T) {
	config, managed, clientTLS := hostManagedBootstrapFixture(t)
	if err := config.Enrollment.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	ownerFile := filepath.Join(config.StateDirectory, "auth/pairing.json")
	ownerBefore, err := os.ReadFile(ownerFile)
	if err != nil {
		t.Fatal(err)
	}
	instance := hostStartBootstrap(t, config)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}, Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	owner := hostTestPairingSecret(0x33)
	for _, path := range []string{relay.EnrollmentPath, relay.EnrollmentStatusPath, relay.InvitationIssuePath, relay.EnrollmentAdminStatusPath} {
		for _, method := range []string{http.MethodPost, http.MethodOptions} {
			hostBootstrapCall(t, client, config.ProductionOrigin, path, method, `{"version":1}`, owner, "http://127.0.0.1:5173", 403)
		}
	}
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentPath, http.MethodPost, `{"version":1}`, "", "", 403)
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.InvitationIssuePath, http.MethodPost, `{"version":1}`, "", "", 401)
	issued := hostBootstrapCall(t, client, config.ProductionOrigin, relay.InvitationIssuePath, http.MethodPost, `{"version":1}`, owner, "", 200)
	var invitation struct {
		Version    int    `json:"version"`
		Invitation string `json:"invitation"`
	}
	if err := json.Unmarshal(issued, &invitation); err != nil || invitation.Version != 1 || !strings.HasPrefix(invitation.Invitation, setup.InvitationPrefix) {
		t.Fatal("invalid invitation", err)
	}
	credential := setup.AddinCredentialPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x44}, 32))
	body, _ := json.Marshal(map[string]any{"version": 1, "invitation": invitation.Invitation, "credential": credential})
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentPath, http.MethodPost, string(body), "", config.ProductionOrigin, 200)
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentPath, http.MethodPost, string(body), "", config.ProductionOrigin, 403)
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentStatusPath, http.MethodPost, `{"version":1}`, credential, config.ProductionOrigin, 200)
	// Task 4.4 is separate: enrollment must not accidentally grant MCP control.
	request, _ := http.NewRequest(http.MethodGet, config.ProductionOrigin+relay.SessionsPath, nil)
	request.Header.Set("Authorization", "Bearer "+credential)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatal("Add-in key acquired owner control authority")
	}
	if err := instance.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	config.Enrollment, err = setup.NewEnrollmentRegistry(managed.Enrollment, managed.Config, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	hostStartBootstrap(t, config)
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentStatusPath, http.MethodPost, `{"version":1}`, credential, config.ProductionOrigin, 200)
	hostApprovePanelByCode(t, client, config.ProductionOrigin, owner)
	status := hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentAdminStatusPath, http.MethodGet, "", owner, "", 200)
	var identities struct {
		Credentials []struct {
			Identity string `json:"identity"`
		} `json:"credentials"`
	}
	if json.Unmarshal(status, &identities) != nil || len(identities.Credentials) != 2 || bytes.Contains(status, []byte(credential)) || bytes.Contains(status, []byte(invitation.Invitation)) {
		t.Fatal("status disclosed secrets")
	}
	body, _ = json.Marshal(map[string]any{"version": 1, "identity": identities.Credentials[0].Identity})
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentRevokePath, http.MethodPost, string(body), owner, "", 200)
	status = hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentStatusPath, http.MethodPost, `{"version":1}`, credential, config.ProductionOrigin, 200)
	if !bytes.Contains(status, []byte(`"status":"revoked"`)) {
		t.Fatal("revocation was not persisted")
	}
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.InvitationCancelPath, http.MethodPost, `{"version":1}`, owner, "", 200)
	ownerAfter, err := os.ReadFile(ownerFile)
	if err != nil || !bytes.Equal(ownerBefore, ownerAfter) {
		t.Fatal("bootstrap changed owner key", err)
	}
}

// A panel without an invitation connects by the code its owner confirms.
func hostApprovePanelByCode(t *testing.T, client *http.Client, origin, owner string) {
	t.Helper()
	credential := setup.AddinCredentialPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x55}, 32))
	ask := `{"version":1,"credential":"` + credential + `"}`
	hostBootstrapCall(t, client, origin, relay.EnrollmentStatusPath, http.MethodPost, `{"version":1}`, credential, origin, 401)
	hostBootstrapCall(t, client, origin, relay.PanelRequestPath, http.MethodPost, ask, "", "", 403)
	var panel, reply struct {
		Status string              `json:"status"`
		Code   string              `json:"code"`
		Panel  *setup.PanelRequest `json:"panel_request"`
	}
	if json.Unmarshal(hostBootstrapCall(t, client, origin, relay.PanelRequestPath, http.MethodPost, ask, "", origin, 200), &panel) != nil || panel.Status != "waiting" || len(panel.Code) != 4 {
		t.Fatal("panel got no code", panel)
	}
	if json.Unmarshal(hostBootstrapCall(t, client, origin, relay.EnrollmentAdminStatusPath, http.MethodGet, "", owner, "", 200), &reply) != nil || reply.Panel == nil || reply.Panel.Code != panel.Code {
		t.Fatal("owner does not see the waiting panel")
	}
	hostBootstrapCall(t, client, origin, relay.EnrollmentStatusPath, http.MethodPost, `{"version":1}`, credential, origin, 401)
	approve := `{"version":1,"identity":"` + reply.Panel.Identity + `","code":"` + reply.Panel.Code + `"}`
	hostBootstrapCall(t, client, origin, relay.PanelApprovePath, http.MethodPost, approve, credential, "", 401)
	hostBootstrapCall(t, client, origin, relay.PanelApprovePath, http.MethodPost, approve, owner, "", 200)
	hostBootstrapCall(t, client, origin, relay.EnrollmentStatusPath, http.MethodPost, `{"version":1}`, credential, origin, 200)
}

func TestManagedHTTPSBootstrapMissingStateNeverInitializes(t *testing.T) {
	config, _, clientTLS := hostManagedBootstrapFixture(t)
	hostStartBootstrap(t, config)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}, Timeout: time.Second}
	defer client.CloseIdleConnections()
	for _, path := range []string{relay.InvitationIssuePath, relay.EnrollmentAdminStatusPath} {
		method, body := http.MethodPost, `{"version":1}`
		if path == relay.EnrollmentAdminStatusPath {
			method, body = http.MethodGet, ""
		}
		hostBootstrapCall(t, client, config.ProductionOrigin, path, method, body, hostTestPairingSecret(0x33), "", 503)
	}
	if _, err := os.Lstat(filepath.Join(config.StateDirectory, "auth/bootstrap")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("HTTP initialized missing registry")
	}
}

func TestBootstrapRequiresManagedPairingAndMatchingEndpoint(t *testing.T) {
	config, _, _ := hostManagedBootstrapFixture(t)
	config.RequireExistingPairing = false
	if _, err := NewServeRuntime(config); err == nil {
		t.Fatal("legacy mode enabled bootstrap")
	}
	config.RequireExistingPairing = true
	config.ProductionOrigin = "https://127.0.0.1:3001"
	if _, err := NewServeRuntime(config); !errors.Is(err, setup.ErrInvalidModel) {
		t.Fatal("mismatched bootstrap origin accepted", err)
	}
}

func TestLegacyHTTPSDoesNotExposeBootstrap(t *testing.T) {
	serverTLS, clientTLS := hostTestTLS(t)
	config := ServeConfig{Address: "127.0.0.1:0", StateDirectory: hostTestState(t), TLSConfig: serverTLS, Assets: hostTestAssets(), PairingSecret: hostTestPairingSecret(0x33)}
	instance := hostStartBootstrap(t, config)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}, Timeout: time.Second}
	defer client.CloseIdleConnections()
	request, _ := http.NewRequest(http.MethodPost, "https://"+instance.Addr().String()+relay.InvitationIssuePath, strings.NewReader(`{"version":1}`))
	request.Header.Set("Authorization", "Bearer "+config.PairingSecret)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound && response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatal("legacy mode exposes bootstrap", response.StatusCode)
	}
}

func TestManagedHTTPSBootstrapBoundsSlowBodyAndEarlyDenialDrain(t *testing.T) {
	config, _, clientTLS := hostManagedBootstrapFixture(t)
	if err := config.Enrollment.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	hostStartBootstrap(t, config)
	type outcome struct {
		elapsed time.Duration
		raw     []byte
		err     error
	}
	results := make(chan outcome, 2)
	for _, origin := range []string{config.ProductionOrigin, "https://evil.test"} {
		connection, err := tls.Dial("tcp", config.Address, clientTLS)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = connection.Close() })
		if err := connection.SetDeadline(time.Now().Add(8 * time.Second)); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		// Headers are complete, but the declared small body is never delivered.
		if _, err := fmt.Fprintf(connection, "POST %s HTTP/1.1\r\nHost: %s\r\nOrigin: %s\r\nContent-Type: application/json\r\nContent-Length: 12\r\nConnection: close\r\n\r\n{", relay.EnrollmentPath, config.Address, origin); err != nil {
			t.Fatal(err)
		}
		go func() { raw, err := io.ReadAll(connection); results <- outcome{time.Since(start), raw, err} }()
	}
	for range 2 {
		result := <-results
		if result.elapsed > 7*time.Second || bytes.Contains(result.raw, []byte("200 OK")) {
			t.Fatal("slow/denied body escaped request deadline", result.elapsed, result.err)
		}
		if network, ok := result.err.(net.Error); ok && network.Timeout() {
			t.Fatal("only the client timeout bounded the request")
		}
	}
}

func TestManagedHTTPSConcurrentInvitationClaimantsCreateOneIdentity(t *testing.T) {
	config, managed, clientTLS := hostManagedBootstrapFixture(t)
	if err := config.Enrollment.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	hostStartBootstrap(t, config)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	issued := hostBootstrapCall(t, client, config.ProductionOrigin, relay.InvitationIssuePath, http.MethodPost, `{"version":1}`, hostTestPairingSecret(0x33), "", 200)
	var invitation struct {
		Invitation string `json:"invitation"`
	}
	if err := json.Unmarshal(issued, &invitation); err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		status int
		err    error
	}
	results := make(chan outcome, 12)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for index := range 12 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			credential := setup.AddinCredentialPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{byte(index + 1)}, 32))
			body, _ := json.Marshal(map[string]any{"version": 1, "invitation": invitation.Invitation, "credential": credential})
			request, _ := http.NewRequest(http.MethodPost, config.ProductionOrigin+relay.EnrollmentPath, bytes.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Origin", config.ProductionOrigin)
			<-start
			response, err := client.Do(request)
			if err != nil {
				results <- outcome{err: err}
				return
			}
			_, err = io.Copy(io.Discard, response.Body)
			response.Body.Close()
			results <- outcome{response.StatusCode, err}
		}()
	}
	close(start)
	workers.Wait()
	winners := 0
	for range 12 {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		switch result.status {
		case 200:
			winners++
		case 403, 429:
		default:
			t.Fatal("unexpected claimant result", result.status)
		}
	}
	snapshot, err := managed.Enrollment.Load(context.Background())
	if err != nil || winners != 1 || len(snapshot.Document.Credentials) != 1 || snapshot.Document.Invitations[0].Phase != setup.InvitationConsumed {
		t.Fatal("HTTP claims created multiple identities", winners, err)
	}
}
