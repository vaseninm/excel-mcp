package host

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/relay"
)

func TestServeRuntimeComposesHTTPSRelayAndAssets(t *testing.T) {
	serverTLS, clientTLS := hostTestTLS(t)
	secret := hostTestPairingSecret(0x31)
	state := hostTestState(t)
	runtime, err := NewServeRuntime(ServeConfig{
		Address:        "127.0.0.1:0",
		StateDirectory: state,
		TLSConfig:      serverTLS,
		Assets: fstest.MapFS{
			"taskpane.html":       {Data: []byte("<html>taskpane</html>")},
			"assets/taskpane.css": {Data: []byte("body{}")},
		},
		PairingSecret: secret,
	})
	if err != nil {
		t.Fatal(err)
	}
	if runtime.PairingSource() != auth.PairingSourceConfigured {
		t.Fatalf("pairing source = %q", runtime.PairingSource())
	}
	if err := runtime.Start(); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(); !errors.Is(err, relay.ErrHTTPServerStarted) {
		t.Fatalf("second Start error = %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = runtime.Shutdown(ctx)
	})
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}
	baseURL := "https://" + runtime.Addr().String()

	response, err := client.Get(baseURL + "/taskpane.html")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || string(body) != "<html>taskpane</html>" {
		t.Fatalf("taskpane = status %d body %q error %v", response.StatusCode, body, err)
	}
	if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("taskpane safety headers = %v", response.Header)
	}

	response, err = client.Get(baseURL + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("asset root status = %d, want 404 without directory listing", response.StatusCode)
	}

	response, err = client.Get(baseURL + relay.SessionsPath)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated sessions status = %d", response.StatusCode)
	}
	request, err := http.NewRequest(http.MethodGet, baseURL+relay.SessionsPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+secret)
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var listing struct {
		Version  string `json:"version"`
		Sessions []any  `json:"sessions"`
	}
	if err := json.NewDecoder(response.Body).Decode(&listing); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || listing.Version != "1.0.0" || len(listing.Sessions) != 0 {
		t.Fatalf("session listing = status %d body %+v", response.StatusCode, listing)
	}

	request, err = http.NewRequest(http.MethodPost, baseURL+relay.RegistrationsPath, bytes.NewBufferString(`{"version":"1.0.0","connection_id":"addin-1","name":"model.xlsx","active_sheet":"Revenue"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+secret)
	request.Header.Set("Content-Type", "application/json")
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var workbookRegistration struct {
		Version          string `json:"version"`
		Session          string `json:"session"`
		ResumeCredential string `json:"resume_credential"`
		ConnectionID     string `json:"connection_id"`
	}
	if err := json.NewDecoder(response.Body).Decode(&workbookRegistration); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || workbookRegistration.Version != "1.0.0" || workbookRegistration.Session == "" || workbookRegistration.ResumeCredential == "" || workbookRegistration.ConnectionID != "addin-1" {
		t.Fatalf("workbook registration = status %d body %+v", response.StatusCode, workbookRegistration)
	}

	request, err = http.NewRequest(http.MethodPost, baseURL+relay.ClientsPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+secret)
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var registration struct {
		Version            string `json:"version"`
		ClientConnectionID string `json:"client_connection_id"`
	}
	if err := json.NewDecoder(response.Body).Decode(&registration); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || registration.Version != "1.0.0" || registration.ClientConnectionID == "" {
		t.Fatalf("client registration = status %d body %+v", response.StatusCode, registration)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := runtime.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.keyring.Sign([]byte("after shutdown")); !errors.Is(err, auth.ErrSigningKeyUnavailable) {
		t.Fatalf("sign after shutdown error = %v", err)
	}
	if err := runtime.Shutdown(ctx); err != nil {
		t.Fatalf("repeated Shutdown error = %v", err)
	}
}

func TestServeRuntimeFailsClosedWithoutInitializedRestoreKeyring(t *testing.T) {
	serverTLS, _ := hostTestTLS(t)
	state := filepath.Join(t.TempDir(), "state")
	config := ServeConfig{Address: "127.0.0.1:0", StateDirectory: state, TLSConfig: serverTLS, Assets: hostTestAssets()}
	if _, err := NewServeRuntime(config); !errors.Is(err, auth.ErrKeyringStateMissing) {
		t.Fatalf("missing keyring error = %v", err)
	}
	if _, err := NewServeRuntime(config); errors.Is(err, ErrServeAlreadyRunning) {
		t.Fatalf("failed startup retained state lock: %v", err)
	}
}

func TestServeRuntimeLocksStateAndPersistsPairing(t *testing.T) {
	serverTLS, _ := hostTestTLS(t)
	state := hostTestState(t)
	config := ServeConfig{Address: "127.0.0.1:0", StateDirectory: state, TLSConfig: serverTLS, Assets: hostTestAssets()}
	first, err := NewServeRuntime(config)
	if err != nil {
		t.Fatal(err)
	}
	if first.PairingSource() != auth.PairingSourceGenerated {
		t.Fatalf("first pairing source = %q", first.PairingSource())
	}
	if _, err := NewServeRuntime(config); !errors.Is(err, ErrServeAlreadyRunning) {
		t.Fatalf("second owner error = %v, want already running", err)
	}
	if err := first.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	second, err := NewServeRuntime(config)
	if err != nil {
		t.Fatal(err)
	}
	if second.PairingSource() != auth.PairingSourcePersisted {
		t.Fatalf("restart pairing source = %q", second.PairingSource())
	}
	if err := second.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestServeRuntimeRejectsMissingTLSAssetsAndInsecureState(t *testing.T) {
	serverTLS, _ := hostTestTLS(t)
	if _, err := NewServeRuntime(ServeConfig{StateDirectory: filepath.Join(t.TempDir(), "state"), Assets: hostTestAssets()}); !errors.Is(err, relay.ErrTLSRequired) {
		t.Fatalf("missing TLS error = %v", err)
	}
	if _, err := NewServeRuntime(ServeConfig{StateDirectory: filepath.Join(t.TempDir(), "state"), TLSConfig: serverTLS, Assets: fstest.MapFS{}}); !errors.Is(err, ErrInvalidAssets) {
		t.Fatalf("missing taskpane error = %v", err)
	}
	state := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(state, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := NewServeRuntime(ServeConfig{StateDirectory: state, TLSConfig: serverTLS, Assets: hostTestAssets()}); !errors.Is(err, ErrInvalidStateDir) {
		t.Fatalf("insecure state error = %v", err)
	}
}

func TestServeRuntimeRunStopsOnContextAndReleasesState(t *testing.T) {
	serverTLS, _ := hostTestTLS(t)
	config := ServeConfig{Address: "127.0.0.1:0", StateDirectory: hostTestState(t), TLSConfig: serverTLS, Assets: hostTestAssets()}
	runtime, err := NewServeRuntime(config)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runtime.Run(ctx) }()
	deadline := time.Now().Add(time.Second)
	for runtime.Addr() == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if runtime.Addr() == nil {
		t.Fatal("serve did not start")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run after cancellation = %v", err)
	}
	reopened, err := NewServeRuntime(config)
	if err != nil {
		t.Fatalf("state lock was not released: %v", err)
	}
	if err := reopened.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestServeRuntimeShutdownClosesActiveSSE(t *testing.T) {
	serverTLS, clientTLS := hostTestTLS(t)
	secret := hostTestPairingSecret(0x45)
	state := hostTestState(t)
	runtime, err := NewServeRuntime(ServeConfig{
		Address: "127.0.0.1:0", StateDirectory: state,
		TLSConfig: serverTLS, Assets: hostTestAssets(), PairingSecret: secret,
	})
	if err != nil {
		t.Fatal(err)
	}
	workbook, _, err := runtime.registry.RegisterNew("connection-a", "A.xlsx", "Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}
	request, err := http.NewRequest(http.MethodGet, "https://"+runtime.Addr().String()+relay.EventsPath+"?session="+string(workbook.ID)+"&connection_id=connection-a", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+secret)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d", response.StatusCode)
	}
	shutdownContext, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := runtime.Shutdown(shutdownContext); err != nil {
		t.Fatalf("Shutdown with active SSE = %v", err)
	}
	if _, err := io.ReadAll(response.Body); err != nil {
		t.Fatalf("read closed SSE body: %v", err)
	}
}

func TestServeRuntimeForcedShutdownStillReleasesStateLock(t *testing.T) {
	serverTLS, clientTLS := hostTestTLS(t)
	state := hostTestState(t)
	assets := &blockingAssets{
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	config := ServeConfig{Address: "127.0.0.1:0", StateDirectory: state, TLSConfig: serverTLS, Assets: assets}
	runtime, err := NewServeRuntime(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}
	requestDone := make(chan struct{})
	go func() {
		response, _ := client.Get("https://" + runtime.Addr().String() + "/taskpane.html")
		if response != nil {
			_ = response.Body.Close()
		}
		close(requestDone)
	}()
	select {
	case <-assets.entered:
	case <-time.After(time.Second):
		t.Fatal("asset handler did not block")
	}
	shutdownContext, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := runtime.Shutdown(shutdownContext); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown error = %v, want deadline", err)
	}
	reopened, err := NewServeRuntime(config)
	if err != nil {
		t.Fatalf("forced shutdown retained state lock: %v", err)
	}
	if err := reopened.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	close(assets.release)
	select {
	case <-requestDone:
	case <-time.After(time.Second):
		t.Fatal("blocked request did not finish after release")
	}
}

type blockingAssets struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (assets *blockingAssets) Open(name string) (fs.File, error) {
	if name != "taskpane.html" {
		return nil, fs.ErrNotExist
	}
	return &blockingAssetFile{assets: assets, reader: bytes.NewReader([]byte("taskpane"))}, nil
}

type blockingAssetFile struct {
	assets *blockingAssets
	reader *bytes.Reader
}

func (file *blockingAssetFile) Stat() (fs.FileInfo, error) { return blockingAssetInfo{}, nil }
func (*blockingAssetFile) Close() error                    { return nil }
func (file *blockingAssetFile) Read(target []byte) (int, error) {
	file.assets.once.Do(func() { close(file.assets.entered) })
	<-file.assets.release
	return file.reader.Read(target)
}
func (file *blockingAssetFile) Seek(offset int64, whence int) (int64, error) {
	return file.reader.Seek(offset, whence)
}

type blockingAssetInfo struct{}

func (blockingAssetInfo) Name() string       { return "taskpane.html" }
func (blockingAssetInfo) Size() int64        { return int64(len("taskpane")) }
func (blockingAssetInfo) Mode() fs.FileMode  { return 0o600 }
func (blockingAssetInfo) ModTime() time.Time { return time.Time{} }
func (blockingAssetInfo) IsDir() bool        { return false }
func (blockingAssetInfo) Sys() any           { return nil }

func hostTestAssets() fstest.MapFS {
	return fstest.MapFS{"taskpane.html": {Data: []byte("taskpane")}}
}

func hostTestState(t *testing.T) string {
	t.Helper()
	state := filepath.Join(t.TempDir(), "state")
	keyring, err := auth.InitializeKeyring(auth.KeyringConfig{Directory: filepath.Join(state, "recovery")})
	if err != nil {
		t.Fatal(err)
	}
	keyring.Close()
	return state
}

func hostTestPairingSecret(value byte) string {
	return "pair-v1." + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{value}, 32))
}

func hostTestTLS(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Excel Live MCP host test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	certificateDER, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatal(err)
	}
	privateKeyDER, err := x509.MarshalECPrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificateDER}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: privateKeyDER}),
	)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	parsed, err := x509.ParseCertificate(certificateDER)
	if err != nil {
		t.Fatal(err)
	}
	roots.AddCert(parsed)
	return &tls.Config{Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12}, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
}
