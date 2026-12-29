//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

func identityTLSFixture(t *testing.T, ip string) ([]byte, tls.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	root := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "isolated fixture CA"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, MaxPathLen: 0, MaxPathLenZero: true}
	ca, err := x509.CreateCertificate(rand.Reader, root, root, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.ParseIP(ip)}}
	cert, err := x509.CreateCertificate(rand.Reader, leaf, root, &leafKey.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca}), tls.Certificate{Certificate: [][]byte{cert, ca}, PrivateKey: leafKey}
}

type identityFixture struct {
	platform Platform
	snapshot Snapshot
	server   *httptest.Server
	verifier LocalRelayIdentityVerifier
	status   relay.InstallationStatus
	mode     atomic.Int32
	requests atomic.Int32
}

func newIdentityFixture(t *testing.T, ip string) *identityFixture {
	t.Helper()
	fixture := &identityFixture{platform: statePlatform(t)}
	ca, cert := identityTLSFixture(t, ip)
	fixture.server = httptest.NewUnstartedServer(http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
		fixture.requests.Add(1)
		if request.Method != http.MethodGet || request.URL.Path != relay.InstallationStatusPath || request.URL.RawQuery != "" {
			t.Error("identity verifier did other work")
			out.WriteHeader(400)
			return
		}
		credential, err := auth.OpenExistingPairing(auth.PairingConfig{Directory: filepath.Join(fixture.snapshot.Runtime.StateDir, "auth")})
		if err != nil || !credential.ValidateBearer(request.Context(), strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")) {
			out.WriteHeader(401)
			return
		}
		switch fixture.mode.Load() {
		case 1:
			out.WriteHeader(401)
			out.Write([]byte("DO-NOT-ECHO"))
			return
		case 2:
			http.Redirect(out, request, "https://127.0.0.1:1/DO-NOT-ECHO", http.StatusFound)
			return
		case 3:
			out.Write(bytes.Repeat([]byte("x"), relay.MaxInstallationStatusBytes+1))
			return
		case 4:
			out.Write([]byte(`{"version":"1.0.0","version":"1.0.1"}`))
			return
		case 5:
			out.WriteHeader(404)
			return
		case 6:
			select {
			case <-request.Context().Done():
			case <-time.After(time.Second):
			}
			return
		}
		value := fixture.status
		switch fixture.mode.Load() {
		case 7:
			value.Generation++
		case 8:
			value.InstallationID = "install-v1." + strings.Repeat("b", 32)
		case 9:
			value.Origin = "https://127.0.0.1:3001"
		case 10:
			value.ProcessID = 0
		}
		json.NewEncoder(out).Encode(value)
	}))
	fixture.server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	fixture.server.StartTLS()
	t.Cleanup(fixture.server.Close)
	config := stateRuntime(fixture.platform)
	config.Origin = fixture.server.URL
	config.Listen = strings.TrimPrefix(fixture.server.URL, "https://")
	state, err := OpenPrivateState(fixture.platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	fixture.snapshot, err = state.Initialize(config, testNow())
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.OpenPairing(auth.PairingConfig{Directory: filepath.Join(config.StateDir, "auth"), Random: bytes.NewReader(bytes.Repeat([]byte{42}, 32))}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(config.StateDir, "tls"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, config.TLS.CA, ca)
	fixture.status = relay.InstallationStatus{Version: protocol.CurrentVersion, InstallationID: config.InstallationID, Generation: config.Generation, Origin: config.Origin, ProcessID: 777}
	fixture.verifier = LocalRelayIdentityVerifier{Platform: fixture.platform}
	return fixture
}

func TestLocalRelayIdentityUsesOnlyProtectedCAOwnerAndExactOrigin(t *testing.T) {
	fixture := newIdentityFixture(t, "127.0.0.1")
	// Ambient proxies/secret overrides are neither discovery nor authority.
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("EXCEL_LIVE_MCP_PAIRING_SECRET", "DO-NOT-ECHO")
	identity, err := fixture.verifier.Verify(context.Background(), fixture.snapshot.Runtime)
	if err != nil || identity.ProcessID != 777 || identity.InstallationID != fixture.status.InstallationID || identity.Generation != fixture.status.Generation || identity.Origin != fixture.status.Origin || fixture.requests.Load() != 1 {
		t.Fatal("normal TLS/owner verification failed", err)
	}
	if err := VerifyEndpointStartup(context.Background(), fixture.snapshot.Runtime, false, nil, fixture.verifier); err != nil {
		t.Fatal(err)
	}
	if fixture.requests.Load() != 2 {
		t.Fatal("verifier registered a client or touched books")
	}
}

func TestLocalRelayIdentityRejectsForeignMalformedAndUnavailableResponses(t *testing.T) {
	fixture := newIdentityFixture(t, "127.0.0.1")
	for mode := int32(1); mode <= 10; mode++ {
		if mode == 6 {
			continue
		}
		fixture.mode.Store(mode)
		identity, err := fixture.verifier.Verify(context.Background(), fixture.snapshot.Runtime)
		if err == nil || identity != (RelayIdentity{}) || !errors.Is(err, ErrEndpointIdentity) || strings.Contains(err.Error(), "DO-NOT-ECHO") {
			t.Fatal("invalid evidence accepted/leaked", mode, err)
		}
	}
	fixture.mode.Store(6)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := fixture.verifier.Verify(ctx, fixture.snapshot.Runtime); err == nil || time.Since(start) > time.Second {
		t.Fatal("HTTP check unbounded")
	}
}

func TestLocalRelayIdentityRejectsUnsafeMissingCredentialsCAAndWrongTLS(t *testing.T) {
	for _, name := range []string{"wrong IP", "wrong CA", "non-CA", "symlink CA", "insecure CA", "missing CA", "missing owner", "stale local model", "locked state"} {
		t.Run(name, func(t *testing.T) {
			ip := "127.0.0.1"
			if name == "wrong IP" {
				ip = "127.0.0.2"
			}
			fixture := newIdentityFixture(t, ip)
			config := fixture.snapshot.Runtime
			switch name {
			case "wrong CA":
				ca, _ := identityTLSFixture(t, "127.0.0.1")
				writeFixture(t, config.TLS.CA, ca)
			case "non-CA":
				writeFixture(t, config.TLS.CA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.server.Certificate().Raw}))
			case "symlink CA":
				os.Rename(config.TLS.CA, config.TLS.CA+".kept")
				os.Symlink(config.TLS.CA+".kept", config.TLS.CA)
			case "insecure CA":
				os.Chmod(config.TLS.CA, 0o644)
			case "missing CA":
				os.Rename(config.TLS.CA, config.TLS.CA+".kept")
			case "missing owner":
				os.Rename(filepath.Join(config.StateDir, "auth/pairing.json"), filepath.Join(config.StateDir, "auth/retained-pairing.json"))
			case "stale local model":
				config.Generation++
			case "locked state":
				state, err := OpenPrivateState(fixture.platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Close()
			}
			identity, err := fixture.verifier.Verify(context.Background(), config)
			if err == nil || identity != (RelayIdentity{}) {
				t.Fatal("unsafe TLS/state accepted")
			}
			if fixture.requests.Load() != 0 {
				t.Fatal("invalid TLS/private state sent owner credential")
			}
			if name == "missing owner" {
				if _, err := os.Lstat(filepath.Join(config.StateDir, "auth/pairing.json")); !os.IsNotExist(err) {
					t.Fatal("missing owner regenerated")
				}
			}
		})
	}
}

func TestManagedIdentitySourceReloadsGenerationButRefusesChangedRuntime(t *testing.T) {
	started := testRuntime()
	current := started
	source := ManagedIdentitySource{Started: started, Load: func() (RuntimeConfig, error) { return current, nil }}
	value, err := source.InstallationStatus(context.Background())
	if err != nil || value.ProcessID != os.Getpid() || value.Generation != started.Generation {
		t.Fatal(err)
	}
	current.Generation++
	value, err = source.InstallationStatus(context.Background())
	if err != nil || value.Generation != current.Generation {
		t.Fatal("client add forced stale/restart identity", err)
	}
	for _, name := range []string{"older generation", "origin", "installation", "bundle", "load error", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			current = started
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			other := source
			switch name {
			case "older generation":
				other.Started.Generation++
			case "origin":
				current.Listen = "127.0.0.1:3001"
				current.Origin = "https://" + current.Listen
			case "installation":
				current.InstallationID = "install-v1." + strings.Repeat("b", 32)
			case "bundle":
				current.AppBundle = "/Applications/Excel MCP.app"
				current.Executable = current.AppBundle + "/Contents/MacOS/excel-live-mcp"
				if current == started {
					current.AppBundle = "/Users/test/Applications/Excel MCP.app"
					current.Executable = current.AppBundle + "/Contents/MacOS/excel-live-mcp"
				}
			case "load error":
				other.Load = func() (RuntimeConfig, error) { return RuntimeConfig{}, errors.New("DO-NOT-ECHO") }
			case "cancelled":
				cancel()
			}
			if _, err := other.InstallationStatus(ctx); err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("changed/unavailable identity accepted")
			}
		})
	}
}

func TestManagedIdentityReadsOnlyCommittedMetadataWithoutHoldingWriteLock(t *testing.T) {
	platform, state, snapshot := newState(t)
	state.Close()
	filename := filepath.Join(snapshot.Runtime.StateDir, runtimeFile)
	source := ManagedIdentitySource{Started: snapshot.Runtime, Load: func() (RuntimeConfig, error) {
		value, err := LoadManagedRuntime(filename, platform, nil, RuntimeIdentity)
		return value.Config, err
	}}
	if value, err := source.InstallationStatus(context.Background()); err != nil || value.Generation != 1 {
		t.Fatal("identity needed missing keys", err)
	}
	locked, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.InstallationStatus(context.Background()); err == nil {
		t.Fatal("held setup lock gave stale identity")
	}
	current := snapshot.Runtime
	current.Generation++
	raw, _ := json.Marshal(current)
	install := snapshot.Installation
	install.Generation++
	install.RuntimeSHA256 = contentDigest(raw)
	if _, err := locked.Publish(snapshot, current, install); err != nil {
		t.Fatal(err)
	}
	locked.Close()
	value, err := source.InstallationStatus(context.Background())
	if err != nil || value.Generation != 2 {
		t.Fatal("committed metadata not reloaded", err)
	}
}
