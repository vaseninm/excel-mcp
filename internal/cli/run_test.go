package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/host"
	"excel-mcp/internal/mcpserver"
	"excel-mcp/internal/perfharness"
)

type fakeServeProcess struct {
	started bool
	waited  bool
}

type fakeKeyringBootstrap struct {
	closed bool
}

func (keyring *fakeKeyringBootstrap) Close() { keyring.closed = true }

func TestInitCommandCreatesKeyringIdempotentlyWithoutPrintingKeyMaterial(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	deps := defaultDependencies()
	var firstDiagnostics bytes.Buffer
	if code := run(context.Background(), []string{"init", "--state-dir", state}, &bytes.Buffer{}, &firstDiagnostics, deps); code != 0 {
		t.Fatalf("first init exit = %d stderr=%q", code, firstDiagnostics.String())
	}
	statePath := filepath.Join(state, "recovery", "signing-keyring.json")
	firstState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var secondDiagnostics bytes.Buffer
	if code := run(context.Background(), []string{"init", "--state-dir", state}, &bytes.Buffer{}, &secondDiagnostics, deps); code != 0 {
		t.Fatalf("second init exit = %d stderr=%q", code, secondDiagnostics.String())
	}
	secondState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(firstState, secondState) {
		t.Fatal("idempotent init replaced the existing signing keyring")
	}
	for _, diagnostics := range []string{firstDiagnostics.String(), secondDiagnostics.String()} {
		if strings.Contains(diagnostics, "key-v1.") || strings.Contains(diagnostics, `"secret"`) {
			t.Fatalf("init printed key material or key id: %q", diagnostics)
		}
	}
}

func TestInitCommandUsesAbsoluteRecoveryDirectoryAndClosesKeyring(t *testing.T) {
	bootstrap := &fakeKeyringBootstrap{}
	var received auth.KeyringConfig
	deps := dependencies{
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		initializeKeyring: func(config auth.KeyringConfig) (keyringBootstrap, error) {
			received = config
			return bootstrap, nil
		},
	}
	var stderr bytes.Buffer
	if code := run(context.Background(), []string{"init", "--state-dir", "relative-state"}, &bytes.Buffer{}, &stderr, deps); code != 0 {
		t.Fatalf("init exit = %d stderr=%q", code, stderr.String())
	}
	if !filepath.IsAbs(received.Directory) || filepath.Base(received.Directory) != "recovery" {
		t.Fatalf("keyring directory = %q", received.Directory)
	}
	if !bootstrap.closed {
		t.Fatal("initialized keyring was not closed")
	}
}

func (process *fakeServeProcess) Start() error {
	process.started = true
	return nil
}
func (process *fakeServeProcess) Wait(context.Context) error {
	process.waited = true
	return nil
}
func (*fakeServeProcess) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3443}
}
func (*fakeServeProcess) PairingSource() auth.PairingSource { return auth.PairingSourceConfigured }

func TestServeCommandBuildsRuntimeWithoutPrintingSecret(t *testing.T) {
	assets := filepath.Join(t.TempDir(), "assets")
	if err := os.Mkdir(assets, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "taskpane.html"), []byte("taskpane"), 0o600); err != nil {
		t.Fatal(err)
	}
	secret := "pair-v1.this-secret-must-never-be-printed"
	process := &fakeServeProcess{}
	var received host.ServeConfig
	deps := dependencies{
		getenv:        func(name string) string { return map[string]string{pairingSecretEnvironment: secret}[name] },
		userConfigDir: func() (string, error) { return filepath.Join(t.TempDir(), "config"), nil },
		loadKeyPair: func(certificatePath, keyPath string) (tls.Certificate, error) {
			if !filepath.IsAbs(certificatePath) || !filepath.IsAbs(keyPath) {
				t.Fatalf("TLS paths are not absolute: %q %q", certificatePath, keyPath)
			}
			return tls.Certificate{}, nil
		},
		newServe: func(config host.ServeConfig) (serveProcess, error) {
			received = config
			return process, nil
		},
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{
		"serve", "--listen", "127.0.0.1:0", "--state-dir", filepath.Join(t.TempDir(), "state"),
		"--assets-dir", assets, "--tls-cert", "certificate.pem", "--tls-key", "private-key.pem",
		"--dev-origin", "http://127.0.0.1:5173", "--dev-origin", "http://localhost:5173",
		"--cursor-ttl", "2m", "--range-max-cells", "17", "--range-max-bytes", "2048",
	}, &stdout, &stderr, deps)
	if code != 0 || !process.started || !process.waited {
		t.Fatalf("run = code %d started=%v waited=%v stderr=%q", code, process.started, process.waited, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, must remain unused", stdout.String())
	}
	if strings.Contains(stderr.String(), secret) || !strings.Contains(stderr.String(), "pairing source: configured") {
		t.Fatalf("unsafe or incomplete diagnostics = %q", stderr.String())
	}
	if received.PairingSecret != secret || received.Address != "127.0.0.1:0" || len(received.DevelopmentOrigins) != 2 ||
		received.CursorTTL != 2*time.Minute || received.RangeMaxCells != 17 || received.RangeMaxBytes != 2048 {
		t.Fatalf("serve config = %+v", received)
	}
}

func TestServeCommandValidatesArgumentsBeforeLoadingSecrets(t *testing.T) {
	var secretReads, certificateLoads int
	deps := dependencies{
		getenv: func(string) string {
			secretReads++
			return ""
		},
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		loadKeyPair: func(string, string) (tls.Certificate, error) {
			certificateLoads++
			return tls.Certificate{}, nil
		},
		newServe: func(host.ServeConfig) (serveProcess, error) { return nil, errors.New("must not run") },
	}
	var stderr bytes.Buffer
	if code := run(context.Background(), []string{"serve"}, &bytes.Buffer{}, &stderr, deps); code != 2 {
		t.Fatalf("missing TLS flags exit = %d", code)
	}
	if secretReads != 0 || certificateLoads != 0 {
		t.Fatalf("invalid arguments touched sensitive dependencies: secret=%d cert=%d", secretReads, certificateLoads)
	}
}

func TestServeCommandRequiresEmbeddedOrExplicitDevelopmentAssets(t *testing.T) {
	var serveCalls int
	deps := dependencies{
		getenv:        func(string) string { return "must-not-be-read" },
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		loadKeyPair: func(string, string) (tls.Certificate, error) {
			return tls.Certificate{}, nil
		},
		newServe: func(host.ServeConfig) (serveProcess, error) {
			serveCalls++
			return nil, errors.New("must not run")
		},
	}
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"serve", "--tls-cert", "cert", "--tls-key", "key"}, &bytes.Buffer{}, &stderr, deps)
	if code != 1 || serveCalls != 0 || !strings.Contains(stderr.String(), "production Add-in assets are not embedded") {
		t.Fatalf("development serve without assets = code %d calls=%d stderr=%q", code, serveCalls, stderr.String())
	}
}

func TestServeCommandRejectsSymlinkedAssets(t *testing.T) {
	realAssets := filepath.Join(t.TempDir(), "real-assets")
	if err := os.Mkdir(realAssets, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realAssets, "taskpane.html"), []byte("taskpane"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlink := filepath.Join(t.TempDir(), "assets-link")
	if err := os.Symlink(realAssets, symlink); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	deps := dependencies{
		getenv:        func(string) string { return "" },
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		loadKeyPair:   tls.LoadX509KeyPair,
		newServe:      func(host.ServeConfig) (serveProcess, error) { return nil, errors.New("must not run") },
	}
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"serve", "--assets-dir", symlink, "--tls-cert", "cert", "--tls-key", "key"}, &bytes.Buffer{}, &stderr, deps)
	if code != 2 || !strings.Contains(stderr.String(), "assets directory must be a regular directory") {
		t.Fatalf("symlink assets = code %d stderr %q", code, stderr.String())
	}
}

type fakePairingCredential struct {
	closed bool
}

func (*fakePairingCredential) Authorize(request *http.Request) {
	request.Header.Set("Authorization", "Bearer delegated")
}
func (credential *fakePairingCredential) Close() { credential.closed = true }
func (*fakePairingCredential) Source() auth.PairingSource {
	return auth.PairingSourceConfigured
}
func (*fakePairingCredential) Reveal() string { return "pair-v1.test" }

func TestPairingShowRevealsPersistedSecretOnlyOnExplicitCommand(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	pairing, err := auth.OpenPairing(auth.PairingConfig{
		Directory: filepath.Join(state, "auth"),
		Random:    bytes.NewReader(bytes.Repeat([]byte{0x31}, 32)),
	})
	if err != nil {
		t.Fatal(err)
	}
	deps := defaultDependencies()
	deps.getenv = func(string) string { return "" }
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"pairing", "show", "--state-dir", state}, &stdout, &stderr, deps); code != 0 {
		t.Fatalf("pairing show exit=%d stderr=%q", code, stderr.String())
	}
	secret := strings.TrimSpace(stdout.String())
	if !pairing.ValidateBearer(context.Background(), secret) || stderr.Len() != 0 || stdout.String() != secret+"\n" {
		t.Fatal("pairing show did not print exactly the active credential")
	}
}

func TestPairingShowFailsClosedWithoutStateAndDoesNotGenerateSecret(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	deps := defaultDependencies()
	deps.getenv = func(string) string { return "" }
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"pairing", "show", "--state-dir", state}, &stdout, &stderr, deps); code != 1 {
		t.Fatalf("missing state exit=%d stderr=%q", code, stderr.String())
	}
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "pairing state missing") {
		t.Fatalf("missing state stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	if _, err := os.Stat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pairing show created state: %v", err)
	}
}

func TestPairingShowUsesConfiguredSecretWithoutPersistingIt(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	secret := "pair-v1." + strings.Repeat("A", 43)
	deps := defaultDependencies()
	deps.getenv = func(name string) string {
		if name == pairingSecretEnvironment {
			return secret
		}
		return ""
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"pairing", "show", "--state-dir", state}, &stdout, &stderr, deps); code != 0 {
		t.Fatalf("configured pairing show exit=%d stderr=%q", code, stderr.String())
	}
	if stdout.String() != secret+"\n" || stderr.Len() != 0 {
		t.Fatal("configured pairing show did not print exactly the configured secret")
	}
	if _, err := os.Stat(state); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("configured pairing show created state: %v", err)
	}
}

func TestPairingShowRejectsUnexpectedArgumentsBeforeLoadingCredential(t *testing.T) {
	loads := 0
	deps := dependencies{
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		loadCredential: func(auth.PairingConfig) (pairingCredential, error) {
			loads++
			return nil, errors.New("must not load")
		},
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"pairing", "show", "extra"}, &stdout, &stderr, deps); code != 2 {
		t.Fatalf("unexpected argument exit=%d stderr=%q", code, stderr.String())
	}
	if loads != 0 || stdout.Len() != 0 {
		t.Fatalf("unexpected argument loaded credential=%d stdout=%q", loads, stdout.String())
	}
}

type fakeMCPProcess struct {
	run    bool
	runErr error
}

func (process *fakeMCPProcess) RunStdio(context.Context) error {
	process.run = true
	return process.runErr
}

func TestMCPCommandTreatsSignalCancellationAsCleanShutdown(t *testing.T) {
	credential := &fakePairingCredential{}
	process := &fakeMCPProcess{runErr: context.Canceled}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	deps := dependencies{
		getenv:        func(string) string { return "configured-secret" },
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		loadCredential: func(auth.PairingConfig) (pairingCredential, error) {
			return credential, nil
		},
		newMCPServer: func(mcpserver.ServerConfig) (mcpProcess, error) { return process, nil },
		random:       bytes.NewReader(bytes.Repeat([]byte{0x43}, 16)),
	}
	var stderr bytes.Buffer
	if code := run(ctx, []string{"mcp"}, &bytes.Buffer{}, &stderr, deps); code != 0 {
		t.Fatalf("cancelled mcp exit = %d stderr=%q", code, stderr.String())
	}
	if stderr.Len() != 0 || !credential.closed {
		t.Fatalf("cancelled mcp diagnostics=%q credential closed=%v", stderr.String(), credential.closed)
	}
}

func TestMCPCommandLoadsCredentialAndRunsOnlyImplementedRegistry(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	credential := &fakePairingCredential{}
	process := &fakeMCPProcess{}
	var credentialConfig auth.PairingConfig
	var serverConfig mcpserver.ServerConfig
	deps := dependencies{
		getenv: func(name string) string {
			return map[string]string{pairingSecretEnvironment: "configured-secret"}[name]
		},
		userConfigDir: func() (string, error) { return filepath.Join(t.TempDir(), "config"), nil },
		loadCredential: func(config auth.PairingConfig) (pairingCredential, error) {
			credentialConfig = config
			return credential, nil
		},
		newMCPServer: func(config mcpserver.ServerConfig) (mcpProcess, error) {
			serverConfig = config
			return process, nil
		},
		random: bytes.NewReader(bytes.Repeat([]byte{0x42}, 16)),
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"mcp", "--relay", "https://localhost:3000", "--state-dir", state}, &stdout, &stderr, deps)
	if code != 0 || !process.run || !credential.closed {
		t.Fatalf("run = code %d process=%v closed=%v stderr=%q", code, process.run, credential.closed, stderr.String())
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("stdio polluted: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	if credentialConfig.Directory != filepath.Join(state, "auth") || credentialConfig.ConfiguredSecret != "configured-secret" {
		t.Fatalf("credential config = %+v", credentialConfig)
	}
	if len(serverConfig.Handlers) != 12 || serverConfig.Handlers["list_workbooks"] == nil || serverConfig.Handlers["switch_workbook"] == nil ||
		serverConfig.Handlers["get_operation_status"] == nil || serverConfig.Handlers["get_workbook_context"] == nil ||
		serverConfig.Handlers["get_selection"] == nil || serverConfig.Handlers["get_range"] == nil ||
		serverConfig.Handlers["find"] == nil || serverConfig.Handlers["inspect_formula"] == nil ||
		serverConfig.Handlers["set_range"] == nil || serverConfig.Handlers["restore_operation"] == nil ||
		serverConfig.Handlers["delete_rows"] == nil || serverConfig.Handlers["set_data_validation"] == nil {
		t.Fatalf("published handlers = %+v", serverConfig.Handlers)
	}
}

func TestPerformanceCommandEmitsJSONAndPassesResolvedOptions(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "excel-live-mcp")
	var captured perfharness.Config
	deps := dependencies{
		userConfigDir: func() (string, error) { return root, nil },
		executable:    func() (string, error) { return binary, nil },
		runPerformance: func(_ context.Context, config perfharness.Config) (perfharness.Report, error) {
			captured = config
			return perfharness.Report{
				SchemaVersion: "1.0.0", FunctionalPass: true, TargetsPass: true,
			}, nil
		},
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{
		"perf", "--session", "session-a", "--sheet", "Data", "--range", "A1:B2",
	}, &stdout, &stderr, deps)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("perf = code %d stderr=%q", code, stderr.String())
	}
	if captured.Binary != binary || captured.Session != "session-a" || captured.Sheet != "Data" || captured.Range != "A1:B2" ||
		captured.Warmup != 3 || captured.Samples != 15 || captured.CallTimeout != 35*time.Second {
		t.Fatalf("performance config = %+v", captured)
	}
	if !strings.Contains(stdout.String(), `"schema_version": "1.0.0"`) ||
		!strings.Contains(stdout.String(), `"functional_pass": true`) {
		t.Fatalf("performance report = %s", stdout.String())
	}
}

func TestPerformanceTargetsAreAdvisoryUnlessEnforced(t *testing.T) {
	root := t.TempDir()
	deps := dependencies{
		userConfigDir: func() (string, error) { return root, nil },
		executable:    func() (string, error) { return filepath.Join(root, "host"), nil },
		runPerformance: func(_ context.Context, _ perfharness.Config) (perfharness.Report, error) {
			return perfharness.Report{SchemaVersion: "1.0.0", FunctionalPass: true}, nil
		},
	}
	base := []string{"perf", "--session", "session-a", "--sheet", "Data", "--range", "A1"}
	if code := run(context.Background(), base, &bytes.Buffer{}, &bytes.Buffer{}, deps); code != 0 {
		t.Fatalf("advisory target miss exit = %d", code)
	}
	var stderr bytes.Buffer
	if code := run(context.Background(), append(base, "--enforce-targets"), &bytes.Buffer{}, &stderr, deps); code != 1 ||
		!strings.Contains(stderr.String(), "latency targets were not met") {
		t.Fatalf("enforced target miss = %d stderr=%q", code, stderr.String())
	}
}

func TestPerformanceCommandRejectsMissingLiveTargetBeforeRunner(t *testing.T) {
	called := false
	deps := dependencies{
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		executable:    func() (string, error) { return "/tmp/excel-live-mcp", nil },
		runPerformance: func(context.Context, perfharness.Config) (perfharness.Report, error) {
			called = true
			return perfharness.Report{}, nil
		},
	}
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"perf", "--sheet", "Data", "--range", "A1"}, &bytes.Buffer{}, &stderr, deps)
	if code != 2 || called || !strings.Contains(stderr.String(), "--session is required") {
		t.Fatalf("missing target = code %d called=%v stderr=%q", code, called, stderr.String())
	}
}

func TestMCPCommandRejectsInvalidCAWithoutLoadingCredential(t *testing.T) {
	caPath := filepath.Join(t.TempDir(), "not-a-ca.pem")
	if err := os.WriteFile(caPath, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	credentialLoads := 0
	deps := dependencies{
		getenv:        func(string) string { return "" },
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		loadCredential: func(auth.PairingConfig) (pairingCredential, error) {
			credentialLoads++
			return nil, errors.New("must not load")
		},
	}
	var stderr bytes.Buffer
	if code := run(context.Background(), []string{"mcp", "--tls-ca", caPath}, &bytes.Buffer{}, &stderr, deps); code != 1 {
		t.Fatalf("exit code = %d stderr=%q", code, stderr.String())
	}
	if credentialLoads != 0 || !strings.Contains(stderr.String(), "contains no certificates") {
		t.Fatalf("credential loads=%d stderr=%q", credentialLoads, stderr.String())
	}
}

func TestDoctorChecksManifestPairingTLSHealthAndSessions(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/health":
			_, _ = io.WriteString(response, `{"status":"ok"}`)
		case "/v1/sessions":
			if request.Header.Get("Authorization") != "Bearer delegated" {
				response.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(response, `{"version":"1.0.0","sessions":[{"session":"session-a","name":"A.xlsx","active_sheet":"Sheet1"}]}`)
		default:
			http.NotFound(response, request)
		}
	}))
	defer server.Close()
	caPath := writeDoctorCA(t, server)
	manifestPath := filepath.Join(t.TempDir(), "manifest.xml")
	manifest := `<OfficeApp><DefaultSettings><SourceLocation DefaultValue="` + server.URL + `/taskpane.html"/></DefaultSettings></OfficeApp>`
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	credential := &fakePairingCredential{}
	deps := dependencies{
		getenv:        func(string) string { return "configured-secret-never-print" },
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		loadCredential: func(auth.PairingConfig) (pairingCredential, error) {
			return credential, nil
		},
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{
		"doctor", "--relay", server.URL, "--tls-ca", caPath, "--manifest", manifestPath, "--state-dir", filepath.Join(t.TempDir(), "state"),
	}, &stdout, &stderr, deps)
	if code != 0 || stderr.Len() != 0 || !credential.closed {
		t.Fatalf("doctor = code %d stdout=%q stderr=%q closed=%v", code, stdout.String(), stderr.String(), credential.closed)
	}
	for _, expected := range []string{
		"PASS manifest origin:", "PASS pairing configuration: configured", "PASS HTTPS certificate: verified",
		"PASS relay health: ok", "PASS workbook sessions: 1 connected", "doctor: all checks passed",
	} {
		if !strings.Contains(stdout.String(), expected) {
			t.Fatalf("doctor output missing %q: %s", expected, stdout.String())
		}
	}
	if strings.Contains(stdout.String(), "configured-secret-never-print") {
		t.Fatalf("doctor exposed secret: %s", stdout.String())
	}
}

func TestDoctorReportsAllIndependentFailuresAndZeroSessions(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/health":
			response.WriteHeader(http.StatusServiceUnavailable)
		case "/v1/sessions":
			_, _ = io.WriteString(response, `{"version":"1.0.0","sessions":[]}`)
		}
	}))
	defer server.Close()
	caPath := writeDoctorCA(t, server)
	manifestPath := filepath.Join(t.TempDir(), "manifest.xml")
	if err := os.WriteFile(manifestPath, []byte(`<OfficeApp><SourceLocation DefaultValue="https://localhost:3000/taskpane.html"/></OfficeApp>`), 0o600); err != nil {
		t.Fatal(err)
	}
	deps := dependencies{
		getenv:        func(string) string { return "" },
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		loadCredential: func(auth.PairingConfig) (pairingCredential, error) {
			return &fakePairingCredential{}, nil
		},
	}
	var stdout bytes.Buffer
	code := run(context.Background(), []string{"doctor", "--relay", server.URL, "--tls-ca", caPath, "--manifest", manifestPath}, &stdout, &bytes.Buffer{}, deps)
	if code != 1 {
		t.Fatalf("doctor exit = %d output=%s", code, stdout.String())
	}
	for _, expected := range []string{"FAIL manifest origin:", "FAIL relay health:", "FAIL workbook sessions: no Excel workbook is connected", "doctor: 3 check(s) failed"} {
		if !strings.Contains(stdout.String(), expected) {
			t.Fatalf("doctor output missing %q: %s", expected, stdout.String())
		}
	}
}

func writeDoctorCA(t *testing.T, server *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "relay-ca.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
