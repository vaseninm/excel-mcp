//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/mcpserver"
	"excel-mcp/internal/setup"
)

func managedCommandFixture(t *testing.T) (dependencies, setup.RuntimeConfig, string) {
	t.Helper()
	secret := subprocessPairingSecret(0x31)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			_, _ = w.Write([]byte(`{"status":"ok"}`))
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+secret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/v1/sessions" {
			_, _ = w.Write([]byte(`{"version":"1.0.0","sessions":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	platform := setup.Platform{OS: "darwin", Arch: "arm64", HomeDir: base, ConfigDir: base, UserID: os.Getuid()}
	config := managedCLIConfig().Config
	config.StateDir = filepath.Join(base, "excel-live-mcp")
	config.AppBundle = filepath.Join(base, "Applications/Excel MCP.app")
	config.Executable = filepath.Join(config.AppBundle, "Contents/MacOS/excel-live-mcp")
	config.Origin = server.URL
	config.Listen = strings.TrimPrefix(server.URL, "https://")
	config.TLS = setup.TLSPaths{CA: filepath.Join(config.StateDir, "tls/ca.pem"), Certificate: filepath.Join(config.StateDir, "tls/server-chain.pem"), PrivateKey: filepath.Join(config.StateDir, "tls/server-key.pem")}
	store, err := setup.OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Now().UTC()
	snapshot, err := store.Initialize(config, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.OpenPairing(auth.PairingConfig{Directory: filepath.Join(config.StateDir, "auth"), Random: bytes.NewReader(bytes.Repeat([]byte{0x31}, 32))}); err != nil {
		t.Fatal(err)
	}
	keyring, err := auth.InitializeKeyring(auth.KeyringConfig{Directory: filepath.Join(config.StateDir, "recovery")})
	if err != nil {
		t.Fatal(err)
	}
	keyring.Close()
	if err := os.Mkdir(filepath.Join(config.StateDir, "tls"), 0o700); err != nil {
		t.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(config.TLS.CA, ca, 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(base, "owned.xml")
	xml := []byte(`<OfficeApp><SourceLocation DefaultValue="` + server.URL + `/taskpane.html"/></OfficeApp>`)
	if err := os.WriteFile(manifest, xml, 0o600); err != nil {
		t.Fatal(err)
	}
	config.Generation++
	snapshot.Installation.Generation = config.Generation
	snapshot.Installation.UpdatedAt = now.Add(time.Second)
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	snapshot.Installation.RuntimeSHA256 = hex.EncodeToString(digest[:])
	manifestDigest := sha256.Sum256(xml)
	snapshot.Installation.Resources = []setup.OwnedResource{{Kind: setup.ResourceManifest, Stamp: setup.ResourceStamp{Path: manifest, Identity: "addin-id-fixture", SHA256: hex.EncodeToString(manifestDigest[:])}}}
	if _, err := store.Publish(snapshot, config, snapshot.Installation); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	deps := defaultDependencies()
	deps.getenv = func(string) string { t.Fatal("managed command read a credential environment override"); return "" }
	deps.userConfigDir = func() (string, error) { return base, nil }
	deps.loadManagedRuntime = func(filename string, use setup.RuntimeUse) (setup.ManagedRuntime, error) {
		return setup.LoadManagedRuntime(filename, platform, nil, use)
	}
	deps.receiveInitialListener = func(ctx context.Context, expected setup.RuntimeConfig) (net.Listener, error) {
		return setup.ReceiveInitialListener(ctx, platform, nil, expected)
	}
	return deps, config, filepath.Join(config.StateDir, "runtime.json")
}

func TestManagedMCPAndDoctorUsePrivateCredentialWithNoLiveReadinessClaim(t *testing.T) {
	deps, config, filename := managedCommandFixture(t)
	process := &fakeMCPProcess{}
	deps.newMCPServer = func(server mcpserver.ServerConfig) (mcpProcess, error) {
		if len(server.Handlers) != 13 || server.Handlers["modify_sheet"] == nil ||
			server.Handlers["delete_rows"] == nil || server.Handlers["set_data_validation"] == nil {
			t.Fatal("public tool registry changed")
		}
		return process, nil
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"mcp", "--config", filename}, &stdout, &stderr, deps); code != 0 || !process.run || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("managed mcp: %d %s", code, stderr.String())
	}
	if code := run(context.Background(), []string{"doctor", "--config", filename}, &stdout, &stderr, deps); code != 1 {
		t.Fatalf("doctor false readiness: %d %s", code, stdout.String())
	}
	if !strings.Contains(stdout.String(), "PASS manifest origin: "+config.Origin) || !strings.Contains(stdout.String(), "PASS pairing configuration: persisted") || !strings.Contains(stdout.String(), "PASS HTTPS certificate: verified") || !strings.Contains(stdout.String(), "PASS relay health: ok") || !strings.Contains(stdout.String(), "no Excel workbook is connected") {
		t.Fatalf("incomplete managed doctor: %s", stdout.String())
	}
	if strings.Contains(stdout.String(), "pair-v1.") || strings.Contains(stderr.String(), "pair-v1.") {
		t.Fatal("managed diagnostics exposed owner credential")
	}
}

func TestManagedServeParsingCarriesEnrollmentCapabilityWithoutInitialization(t *testing.T) {
	deps, config, filename := managedCommandFixture(t)
	for _, name := range []string{config.TLS.Certificate, config.TLS.PrivateKey} {
		if err := os.WriteFile(name, []byte("protected test TLS placeholder"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	options, help, err := parseServeOptions([]string{"--config", filename}, &bytes.Buffer{}, deps)
	if err != nil || help || options.enrollment == nil {
		t.Fatal("managed serve lost enrollment capability", err)
	}
	if _, err := os.Lstat(filepath.Join(config.StateDir, "auth/bootstrap")); !os.IsNotExist(err) {
		t.Fatal("serve parsing created bootstrap state")
	}
	if _, err := options.enrollment.Issue(context.Background(), time.Minute); err == nil {
		t.Fatal("missing registry regenerated")
	}
	if _, err := os.Lstat(filepath.Join(config.StateDir, "auth/bootstrap")); !os.IsNotExist(err) {
		t.Fatal("failed issue created bootstrap state")
	}
}
