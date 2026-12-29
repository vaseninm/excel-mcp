package setup

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

// ManagedIdentitySource reloads only nonsecret, committed installation metadata.
// Updates to client resources advance generation without restarting the relay.
// A locked/uncommitted/corrupt publication is unavailable, never stale success.
type ManagedIdentitySource struct {
	Started RuntimeConfig
	Load    func() (RuntimeConfig, error)
}

func (source ManagedIdentitySource) InstallationStatus(ctx context.Context) (relay.InstallationStatus, error) {
	if ctx == nil || ctx.Err() != nil || source.Started.Validate() != nil || source.Load == nil {
		return relay.InstallationStatus{}, ErrEndpointIdentity
	}
	current, err := source.Load()
	if err != nil || !sameManagedRuntimeScope(source.Started, current) {
		return relay.InstallationStatus{}, ErrEndpointIdentity
	}
	if ctx.Err() != nil {
		return relay.InstallationStatus{}, ErrEndpointIdentity
	}
	return relay.InstallationStatus{Version: protocol.CurrentVersion, InstallationID: current.InstallationID,
		Generation: current.Generation, Origin: current.Origin, ProcessID: os.Getpid()}, nil
}

// LocalRelayIdentityVerifier has no caller-supplied HTTP transport, TLS bypass,
// ambient proxy, redirect or credential override. Protected metadata/CA/owner
// credential are loaded read-only, then the installation lock is released BEFORE
// HTTP: the managed relay itself takes that lock to report current generation.
type LocalRelayIdentityVerifier struct {
	Platform Platform
	Backend  StateBackend
}

func (verifier LocalRelayIdentityVerifier) Verify(ctx context.Context, expected RuntimeConfig) (RelayIdentity, error) {
	if ctx == nil || ctx.Err() != nil || expected.ValidatePlatform(verifier.Platform) != nil {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	managed, err := LoadManagedRuntime(path.Join(expected.StateDir, runtimeFile), verifier.Platform, verifier.Backend, RuntimeMCP)
	if err != nil || managed.Config != expected {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	ca, err := managedCA(verifier.Platform, verifier.Backend, expected.TLS.CA)
	if err != nil {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	block, rest := pem.Decode(ca)
	if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	for len(rest) > 0 && (rest[0] == '\n' || rest[0] == '\r' || rest[0] == ' ' || rest[0] == '\t') {
		rest = rest[1:]
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || len(rest) != 0 || !cert.IsCA || !cert.BasicConstraintsValid {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	credential, err := auth.LoadPairingCredential(auth.PairingConfig{Directory: path.Join(expected.StateDir, "auth")})
	if err != nil {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	defer credential.Close()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: time.Second}).DialContext,
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: time.Second,
		ResponseHeaderTimeout: time.Second, MaxResponseHeaderBytes: 8192, DisableKeepAlives: true, DisableCompression: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, expected.Origin+relay.InstallationStatusPath, nil)
	if err != nil {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	credential.Authorize(request)
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, relay.MaxInstallationStatusBytes+1))
	if err != nil {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	status, err := relay.ParseInstallationStatus(raw)
	if err != nil || status.InstallationID != expected.InstallationID || status.Generation != expected.Generation || status.Origin != expected.Origin || ctx.Err() != nil {
		return RelayIdentity{}, ErrEndpointIdentity
	}
	return RelayIdentity{InstallationID: status.InstallationID, Generation: status.Generation, Origin: status.Origin, ProcessID: status.ProcessID}, nil
}
