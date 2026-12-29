package relay

import (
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
	"io"
	"math/big"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestHTTPServerRejectsUnsafeConfiguration(t *testing.T) {
	tlsConfig, _ := testTLSConfigs(t)
	unsafeAddresses := []string{
		":0",
		"localhost:0",
		"0.0.0.0:0",
		"127.0.0.2:0",
		"192.0.2.1:0",
		"[::]:0",
		"[::ffff:127.0.0.1]:0",
	}
	for _, address := range unsafeAddresses {
		t.Run(address, func(t *testing.T) {
			_, err := NewHTTPServer(HTTPServerConfig{Address: address, TLSConfig: tlsConfig})
			if !errors.Is(err, ErrNonLoopbackAddress) {
				t.Fatalf("NewHTTPServer(%q) error = %v, want non-loopback address", address, err)
			}
		})
	}
	for _, address := range []string{"0.0.0.0:0", "192.0.2.1:0", "[::]:0"} {
		t.Run("explicit unsafe "+address, func(t *testing.T) {
			if _, err := NewHTTPServer(HTTPServerConfig{
				Address:                 address,
				TLSConfig:               tlsConfig,
				AllowUnsafeExternalBind: true,
			}); err != nil {
				t.Fatalf("explicit unsafe NewHTTPServer(%q): %v", address, err)
			}
		})
	}
	for _, address := range []string{"localhost:0", ":0"} {
		t.Run("unsafe still requires numeric IP "+address, func(t *testing.T) {
			_, err := NewHTTPServer(HTTPServerConfig{
				Address:                 address,
				TLSConfig:               tlsConfig,
				AllowUnsafeExternalBind: true,
			})
			if !errors.Is(err, ErrNonLoopbackAddress) {
				t.Fatalf("NewHTTPServer(%q) error = %v, want numeric IP error", address, err)
			}
		})
	}

	if _, err := NewHTTPServer(HTTPServerConfig{}); !errors.Is(err, ErrTLSRequired) {
		t.Fatalf("missing TLS error = %v, want TLS required", err)
	}
	for name, config := range map[string]HTTPServerConfig{
		"minimum TLS too old": {TLSConfig: &tls.Config{Certificates: tlsConfig.Certificates, MinVersion: tls.VersionTLS11}},
		"maximum TLS too old": {TLSConfig: &tls.Config{Certificates: tlsConfig.Certificates, MaxVersion: tls.VersionTLS11}},
		"negative timeout":    {TLSConfig: tlsConfig, ReadHeaderTimeout: -time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewHTTPServer(config); !errors.Is(err, ErrInvalidHTTPConfig) {
				t.Fatalf("configuration error = %v, want invalid HTTP config", err)
			}
		})
	}
}

func TestHTTPServerRejectsInvalidOriginConfiguration(t *testing.T) {
	tlsConfig, _ := testTLSConfigs(t)
	for name, config := range map[string]HTTPServerConfig{
		"production HTTP": {
			TLSConfig:        tlsConfig,
			ProductionOrigin: "http://localhost:3000",
		},
		"wildcard": {
			TLSConfig:        tlsConfig,
			ProductionOrigin: "https://*.example.test",
		},
		"path": {
			TLSConfig:        tlsConfig,
			ProductionOrigin: "https://localhost:3000/taskpane.html",
		},
		"credentials": {
			TLSConfig:        tlsConfig,
			ProductionOrigin: "https://user@localhost:3000",
		},
		"non HTTP dev": {
			TLSConfig:          tlsConfig,
			DevelopmentOrigins: []string{"file://addin"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewHTTPServer(config); !errors.Is(err, ErrInvalidOrigin) {
				t.Fatalf("origin error = %v, want ErrInvalidOrigin", err)
			}
		})
	}
}

func TestHTTPServerServesHTTPSHealthAndApplication(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	applicationCalls := make(chan string, 1)
	server, err := NewHTTPServer(HTTPServerConfig{
		TLSConfig: serverTLS,
		Handler: http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			applicationCalls <- request.URL.Path
			response.WriteHeader(http.StatusAccepted)
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if server.Addr() != nil {
		t.Fatalf("address before Start = %v, want nil", server.Addr())
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); !errors.Is(err, ErrHTTPServerStarted) {
		t.Fatalf("second Start error = %v, want already started", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	})

	bound, ok := server.Addr().(*net.TCPAddr)
	if !ok || !bound.IP.Equal(net.IPv4(127, 0, 0, 1)) {
		t.Fatalf("bound address = %v, want exact IPv4 loopback", server.Addr())
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}
	baseURL := "https://" + server.Addr().String()

	response, err := client.Get(baseURL + "/health")
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("GET /health status = %d, want 200", response.StatusCode)
	}
	if response.Header.Get("Cache-Control") != "no-store" || response.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("GET /health safety headers = %v", response.Header)
	}
	var health map[string]string
	if err := json.NewDecoder(response.Body).Decode(&health); err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if health["status"] != "ok" {
		t.Fatalf("GET /health body = %v, want status ok", health)
	}

	request, err := http.NewRequest(http.MethodHead, baseURL+"/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	headBody, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil || response.StatusCode != http.StatusOK || len(headBody) != 0 {
		t.Fatalf("HEAD /health = status %d body %q error %v", response.StatusCode, headBody, err)
	}

	request, err = http.NewRequest(http.MethodPost, baseURL+"/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed || response.Header.Get("Allow") != "GET, HEAD" {
		t.Fatalf("POST /health = status %d Allow %q", response.StatusCode, response.Header.Get("Allow"))
	}

	response, err = client.Get(baseURL + "/relay-test")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("application status = %d, want 202", response.StatusCode)
	}
	select {
	case path := <-applicationCalls:
		if path != "/relay-test" {
			t.Fatalf("application path = %q", path)
		}
	default:
		t.Fatal("application handler was not called")
	}
	select {
	case path := <-applicationCalls:
		t.Fatalf("health endpoint leaked to application handler as %q", path)
	default:
	}

	request, err = http.NewRequest(http.MethodGet, baseURL+"/relay-origin", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", DefaultProductionOrigin)
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusAccepted || response.Header.Get("Access-Control-Allow-Origin") != DefaultProductionOrigin {
		t.Fatalf("allowed browser origin = status %d headers %v", response.StatusCode, response.Header)
	}
	if path := <-applicationCalls; path != "/relay-origin" {
		t.Fatalf("allowed browser request path = %q", path)
	}

	request, err = http.NewRequest(http.MethodGet, baseURL+"/relay-forbidden", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", "https://evil.example")
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden || response.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("forbidden browser origin = status %d headers %v", response.StatusCode, response.Header)
	}
	select {
	case path := <-applicationCalls:
		t.Fatalf("forbidden origin reached application as %q", path)
	default:
	}

	plainClient := &http.Client{Timeout: time.Second}
	plainResponse, plainErr := plainClient.Get("http://" + server.Addr().String() + "/relay-test")
	if plainResponse != nil {
		_ = plainResponse.Body.Close()
		if plainResponse.StatusCode < http.StatusBadRequest {
			t.Fatalf("plain HTTP status = %d, want rejection", plainResponse.StatusCode)
		}
	} else if plainErr == nil {
		t.Fatal("plain HTTP unexpectedly succeeded")
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := server.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("repeated Shutdown error = %v", err)
	}
}

func TestHTTPServerGracefulShutdownWaitsForActiveHandler(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	server, err := NewHTTPServer(HTTPServerConfig{
		TLSConfig: serverTLS,
		Handler: http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
			close(entered)
			<-release
			response.WriteHeader(http.StatusNoContent)
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}
	requestDone := make(chan error, 1)
	go func() {
		response, err := client.Get("https://" + server.Addr().String() + "/work")
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode != http.StatusNoContent {
				err = errors.New("active handler returned unexpected status")
			}
		}
		requestDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}

	shutdownDone := make(chan error, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	go func() { shutdownDone <- server.Shutdown(ctx) }()
	select {
	case err := <-shutdownDone:
		t.Fatalf("Shutdown returned before active handler completed: %v", err)
	case <-time.After(25 * time.Millisecond):
	}
	close(release)
	if err := <-requestDone; err != nil {
		t.Fatal(err)
	}
	if err := <-shutdownDone; err != nil {
		t.Fatal(err)
	}
	if err := server.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestHTTPServerShutdownDoesNotWaitForUnusedConnections(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	server, err := NewHTTPServer(HTTPServerConfig{Address: "127.0.0.1:0", TLSConfig: serverTLS})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	// A spare client connection: the handshake is done, no request ever follows.
	connection, err := tls.Dial("tcp", server.Addr().String(), clientTLS)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := server.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown waited for an unused connection: %v", err)
	}
}

func TestHTTPServerCloseForcesActiveConnection(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	server, err := NewHTTPServer(HTTPServerConfig{
		TLSConfig: serverTLS,
		Handler: http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
			close(entered)
			<-release
			response.WriteHeader(http.StatusNoContent)
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}
	requestDone := make(chan error, 1)
	go func() {
		response, err := client.Get("https://" + server.Addr().String() + "/blocked")
		if response != nil {
			_ = response.Body.Close()
		}
		requestDone <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	close(release)
	select {
	case <-requestDone:
	case <-time.After(time.Second):
		t.Fatal("forced close did not release client")
	}
}

func TestHTTPServerSupportsExactIPv6Loopback(t *testing.T) {
	probe, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skipf("IPv6 loopback unavailable: %v", err)
	}
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}

	serverTLS, clientTLS := testTLSConfigs(t)
	server, err := NewHTTPServer(HTTPServerConfig{Address: "[::1]:0", TLSConfig: serverTLS})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatalf("Start after successful IPv6 loopback probe: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	t.Cleanup(func() { _ = server.Shutdown(ctx) })
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}
	response, err := client.Get("https://" + server.Addr().String() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("IPv6 health status = %d, want 200", response.StatusCode)
	}
}

func TestHTTPServerLifecycleRequiresStart(t *testing.T) {
	serverTLS, _ := testTLSConfigs(t)
	server, err := NewHTTPServer(HTTPServerConfig{TLSConfig: serverTLS})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Wait(); !errors.Is(err, ErrHTTPServerStopped) {
		t.Fatalf("Wait before Start error = %v, want stopped", err)
	}
	if err := server.Shutdown(context.Background()); !errors.Is(err, ErrHTTPServerStopped) {
		t.Fatalf("Shutdown before Start error = %v, want stopped", err)
	}
}

func testTLSConfigs(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "Excel Live MCP test relay"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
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
	parsedCertificate, err := x509.ParseCertificate(certificateDER)
	if err != nil {
		t.Fatal(err)
	}
	roots.AddCert(parsedCertificate)
	return &tls.Config{Certificates: []tls.Certificate{certificate}}, &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
}
