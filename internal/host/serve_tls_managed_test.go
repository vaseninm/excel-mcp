//go:build darwin || linux

package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/setup"
)

func TestManagedTLSPeriodicReloadPreservesScopedSSEAndDispatchedMutation(t *testing.T) {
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
	listener.Close()
	root := filepath.Join(base, "excel-live-mcp")
	bundle := filepath.Join(base, "Applications/Excel MCP.app")
	runtime := setup.RuntimeConfig{Version: setup.ModelVersion, InstallationID: "install-v1." + strings.Repeat("a", 32), Generation: 1,
		Listen: address, Origin: "https://" + address, StateDir: root, AppBundle: bundle, Executable: filepath.Join(bundle, "Contents/MacOS/excel-live-mcp"),
		TLS: setup.TLSPaths{CA: filepath.Join(root, "tls/ca.pem"), Certificate: filepath.Join(root, "tls/server-chain.pem"), PrivateKey: filepath.Join(root, "tls/server-key.pem")}}
	var nanos atomic.Int64
	nanos.Store(time.Now().UTC().UnixNano())
	clock := func() time.Time { return time.Unix(0, nanos.Load()).UTC() }
	state, err := setup.OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if _, err := state.InitializeJournalled(runtime, clock()); err != nil {
		t.Fatal(err)
	}
	initial, err := setup.NewPrivateTLSMaterial(state)
	if err != nil {
		t.Fatal(err)
	}
	info, err := initial.Initialize(clock(), nil)
	if err != nil {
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
	managed, err := setup.LoadManagedRuntime(filepath.Join(root, "runtime.json"), platform, nil, setup.RuntimeServe)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := setup.NewEnrollmentRegistry(managed.Enrollment, runtime, clock, nil)
	if err != nil || registry.Initialize(context.Background()) != nil {
		t.Fatal("native enrollment initialization", err)
	}
	controller, err := setup.NewManagedTLSController(context.Background(), platform, nil, runtime, clock)
	if err != nil {
		t.Fatal(err)
	}
	var requested atomic.Bool
	finished := make(chan error, 1)
	config := ServeConfig{Address: address, StateDirectory: root, TLSConfig: controller.TLSConfig(), Assets: hostTestAssets(),
		RequireExistingPairing: true, ProductionOrigin: runtime.Origin, Enrollment: registry, CertificateCheckInterval: time.Millisecond,
		Installation: setup.ManagedIdentitySource{Started: runtime, Load: func() (setup.RuntimeConfig, error) {
			current, err := setup.LoadManagedRuntime(filepath.Join(root, "runtime.json"), platform, nil, setup.RuntimeIdentity)
			return current.Config, err
		}},
		CertificateRefresh: func(ctx context.Context) error {
			if requested.CompareAndSwap(true, false) {
				err := controller.Refresh(ctx)
				finished <- err
				return err
			}
			return nil
		}}
	instance := hostStartBootstrap(t, config)
	ca, err := os.ReadFile(runtime.TLS.CA)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("fixture CA")
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, Time: clock}}}
	defer client.CloseIdleConnections()
	key := hostAnotherScopedKey(t, client, runtime.Origin, 0x45)
	book := hostScopedBook(t, client, runtime.Origin, key, "addin-renewal")
	correlation, handle := hostScopedMutation(t, instance, book, "tls-renewal-held")
	if _, err := instance.registry.Next(context.Background(), book.Session, "addin-renewal"); err != nil {
		t.Fatal(err)
	}
	beforeOperation, err := instance.registry.OperationStatus(correlation.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	streamDone, streamContext := hostScopedStream(t, client, runtime.Origin, key, book, "addin-renewal")
	retained := map[string][]byte{}
	for _, name := range []string{"tls/ca.pem", "tls/ca-key.pem", "tls/server-chain.pem", "tls/server-key.pem", "tls-initial.json", "auth/pairing.json", "auth/bootstrap/enrollments.json", "auth/bootstrap/enrollment-publication.json", "recovery/signing-keyring.json", "sessions/sessions.json"} {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		retained[name] = raw
	}
	nanos.Store(info.LeafNotAfter.Add(-setup.TLSLeafRenewBefore).UnixNano())
	requested.Store(true)
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal("periodic renewal", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("periodic renewal did not finish")
	}
	registry.CheckTransport(context.Background())
	select {
	case <-streamDone:
		t.Fatal("renewal closed active scoped SSE")
	default:
	}
	if streamContext.Err() != nil {
		t.Fatal("renewal cancelled stream context")
	}
	afterOperation, err := instance.registry.OperationStatus(correlation.OperationID)
	if err != nil || !reflect.DeepEqual(beforeOperation, afterOperation) {
		t.Fatal("renewal replayed/lost/terminated dispatched mutation", err)
	}
	response, err := client.Get(runtime.Origin + "/taskpane.html")
	if err != nil {
		t.Fatal(err)
	}
	_, readErr := io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if readErr != nil || response.TLS == nil || len(response.TLS.PeerCertificates) == 0 {
		t.Fatal("new handshake failed", readErr)
	}
	digest := sha256.Sum256(response.TLS.PeerCertificates[0].Raw)
	if hex.EncodeToString(digest[:]) != controller.Info().LeafFingerprint || controller.Info().LeafFingerprint == info.LeafFingerprint {
		t.Fatal("new handshake retained stale leaf")
	}
	// Identity is deliberately unavailable while any protected read/write owns
	// the nonblocking installation lock. Retry only this read-only observation;
	// never retry the held mutation or treat a 503 as stale identity success.
	identityContext, identityCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer identityCancel()
	for {
		request, _ := http.NewRequestWithContext(identityContext, http.MethodGet, runtime.Origin+relay.InstallationStatusPath, nil)
		request.Header.Set("Authorization", "Bearer "+hostTestPairingSecret(0x33))
		response, err := client.Do(request)
		if err != nil {
			t.Fatal("owner identity remained unavailable", err)
		}
		raw, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode == http.StatusOK {
			status, err := relay.ParseInstallationStatus(raw)
			if err != nil || status.Generation != 2 {
				t.Fatal("owner identity did not advance without restart", err)
			}
			break
		}
		if response.StatusCode != http.StatusServiceUnavailable {
			t.Fatal("unexpected owner identity denial", response.StatusCode)
		}
		select {
		case <-identityContext.Done():
			t.Fatal("owner identity remained locked")
		case <-time.After(10 * time.Millisecond):
		}
	}
	for name, before := range retained {
		after, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("renewal changed non-leaf state", name, err)
		}
	}
	hostAuthorityCall(t, client, runtime.Origin, relay.ResultsPath, http.MethodPost, key, hostScopedResult(correlation), http.StatusNoContent)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := handle.Wait(ctx); err != nil {
		t.Fatal("original active mutation could not finish after renewal", err)
	}
	if len(instance.registry.Sessions()) != 1 {
		t.Fatal("renewal created competing/replayed workbook sessions")
	}
}
