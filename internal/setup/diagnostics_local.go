package setup

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

// LocalDiagnosticRelay accepts only a freshly reloaded exact private runtime.
// Its diagnostic boundary is GET-only (approving a panel is the owner's own
// command, see setup_connect.go), loopback-only, CA-verified, owner-authorized,
// without redirects/proxies or environment credentials. No /v1/clients POST or
// tool invocation is possible. Workbook names are parsed then discarded locally.
type LocalDiagnosticRelay struct {
	Platform Platform
	Backend  StateBackend
}

type LocalDiagnosticManifest struct {
	Platform Platform
}

// An exact unchanged owned WEF file is configuration evidence only. It proves
// neither Excel loading/caching nor enrollment. Never read other manifests or
// Office cache, and never repair a missing or edited owned file during status.
func (probe LocalDiagnosticManifest) ObserveManifest(ctx context.Context, runtime RuntimeConfig, resource OwnedResource) error {
	wef := path.Join(probe.Platform.HomeDir, "Library/Containers/com.microsoft.Excel/Data/Documents/wef")
	if ctx == nil || ctx.Err() != nil || runtime.ValidatePlatform(probe.Platform) != nil || resource.Validate() != nil ||
		resource.Kind != ResourceManifest || path.Dir(resource.Stamp.Path) != wef || path.Ext(resource.Stamp.Path) != ".xml" {
		return ErrDiagnostic
	}
	target := ClientTarget{Path: resource.Stamp.Path}
	files := &LocalClientFiles{userID: probe.Platform.UserID, targets: map[ClientTarget]bool{target: true}}
	file, err := files.Read(target)
	if err == nil && !file.Exists && ctx.Err() == nil {
		return ErrDiagnosticManifestMissing
	}
	if err != nil || !file.Exists || file.Mode != 0o600 || len(file.Data) > MaxDocumentBytes ||
		!matchesRecordedResource(resource.Stamp, ResourceStamp{Path: target.Path, Identity: file.Stamp.Identity, SHA256: file.Stamp.SHA256}) || ctx.Err() != nil {
		return ErrDiagnostic
	}
	if managed, err := ManagedManifest(runtime, probe.Platform); err == nil && managed.Path == target.Path {
		if format, _, _, err := parseManifestFormat(managed, ManifestXML{data: file.Data}); err == nil && format != manifestCurrent {
			return ErrDiagnosticManifestOutdated
		}
	}
	return nil
}

func (probe LocalDiagnosticRelay) certificate(ctx context.Context, expected RuntimeConfig) (*x509.Certificate, error) {
	if ctx == nil || ctx.Err() != nil || expected.ValidatePlatform(probe.Platform) != nil {
		return nil, ErrDiagnostic
	}
	managed, err := LoadManagedRuntime(path.Join(expected.StateDir, runtimeFile), probe.Platform, probe.Backend, RuntimeMCP)
	if err != nil || managed.Config != expected {
		return nil, ErrDiagnostic
	}
	raw, err := managedCA(probe.Platform, probe.Backend, expected.TLS.CA)
	if err != nil {
		return nil, ErrDiagnostic
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, ErrDiagnostic
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !cert.IsCA || !cert.BasicConstraintsValid || ctx.Err() != nil {
		return nil, ErrDiagnostic
	}
	return cert, nil
}

func (probe LocalDiagnosticRelay) TLS(ctx context.Context, expected RuntimeConfig) (string, error) {
	cert, err := probe.certificate(ctx, expected)
	if err != nil {
		return "", err
	}
	fingerprint := contentDigest(cert.Raw)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: time.Second}, Config: &tls.Config{RootCAs: roots, ServerName: "127.0.0.1", MinVersion: tls.VersionTLS12}}
	connection, err := dialer.DialContext(ctx, "tcp", expected.Listen)
	if err != nil {
		return fingerprint, ErrDiagnostic
	}
	if err := connection.Close(); err != nil || ctx.Err() != nil {
		return fingerprint, ErrDiagnostic
	}
	return fingerprint, nil
}

func (probe LocalDiagnosticRelay) Identity(ctx context.Context, expected RuntimeConfig) (RelayIdentity, error) {
	return (LocalRelayIdentityVerifier{Platform: probe.Platform, Backend: probe.Backend}).Verify(ctx, expected)
}

func (probe LocalDiagnosticRelay) read(ctx context.Context, expected RuntimeConfig, endpoint string) ([]byte, error) {
	asset := endpoint == "/taskpane.html" || strings.HasPrefix(endpoint, "/assets/") && fs.ValidPath(strings.TrimPrefix(endpoint, "/")) && !strings.ContainsAny(endpoint, "?#%")
	if endpoint != relay.WorkbooksPath && endpoint != relay.EnrollmentAdminStatusPath && endpoint != relay.SessionsPath && endpoint != relay.ClientStatusPath && !asset {
		return nil, ErrDiagnostic
	}
	limit := MaxDocumentBytes
	if asset {
		limit = 2 << 20
	}
	status, raw, err := probe.exchange(ctx, expected, http.MethodGet, endpoint, nil, limit)
	if err != nil {
		return nil, err
	}
	if asset && status == http.StatusNotFound {
		return nil, ErrDiagnosticAssetsOutdated
	}
	if endpoint == relay.WorkbooksPath && status == http.StatusNotFound {
		return nil, errDiagnosticNoOverview
	}
	if status != http.StatusOK {
		return nil, ErrDiagnostic
	}
	return raw, nil
}

// exchange is the one owner-authorized request: a body is read only from a
// successful answer, and nothing from a refusal is ever returned.
func (probe LocalDiagnosticRelay) exchange(ctx context.Context, expected RuntimeConfig, method, endpoint string, body []byte, limit int) (int, []byte, error) {
	cert, err := probe.certificate(ctx, expected)
	if err != nil {
		return 0, nil, err
	}
	credential, err := auth.LoadPairingCredential(auth.PairingConfig{Directory: path.Join(expected.StateDir, "auth")})
	if err != nil {
		return 0, nil, ErrDiagnostic
	}
	defer credential.Close()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: time.Second}).DialContext,
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, TLSHandshakeTimeout: time.Second,
		ResponseHeaderTimeout: time.Second, MaxResponseHeaderBytes: 8192, DisableKeepAlives: true, DisableCompression: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, method, expected.Origin+endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, ErrDiagnostic
	}
	credential.Authorize(request)
	if len(body) != 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, ErrDiagnostic
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return response.StatusCode, nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err != nil || len(raw) > limit || ctx.Err() != nil {
		return 0, nil, ErrDiagnostic
	}
	return response.StatusCode, raw, nil
}

// The service from before an update has no overview; its session list still
// names the connected books until the service is restarted.
var errDiagnosticNoOverview = errors.New("the running service has no workbook overview")

func (probe LocalDiagnosticRelay) Workbooks(ctx context.Context, expected RuntimeConfig) ([]relay.ControlWorkbook, error) {
	raw, err := probe.read(ctx, expected, relay.WorkbooksPath)
	if errors.Is(err, errDiagnosticNoOverview) {
		return probe.connectedWorkbooks(ctx, expected)
	}
	if err != nil {
		return nil, err
	}
	var overview struct {
		Version   string                  `json:"version"`
		Workbooks []relay.ControlWorkbook `json:"workbooks"`
	}
	if decode(bytes.NewReader(raw), &overview) != nil || overview.Version != protocol.CurrentVersion || overview.Workbooks == nil || len(overview.Workbooks) > 1024 {
		return nil, ErrDiagnostic
	}
	for _, book := range overview.Workbooks {
		if strings.TrimSpace(book.Name) == "" || strings.TrimSpace(book.ActiveSheet) == "" {
			return nil, ErrDiagnostic
		}
	}
	return overview.Workbooks, nil
}

func (probe LocalDiagnosticRelay) Panel(ctx context.Context, expected RuntimeConfig) (DiagnosticPanelState, error) {
	raw, err := probe.read(ctx, expected, relay.EnrollmentAdminStatusPath)
	if err != nil {
		return DiagnosticPanelState{}, err
	}
	var status enrollmentHTTPOwnerStatus
	if decode(bytes.NewReader(raw), &status) != nil || status.Version != ModelVersion {
		return DiagnosticPanelState{}, ErrDiagnostic
	}
	return DiagnosticPanelState{Refused: status.PanelRefused, Pending: status.Pending, Request: status.PanelRequest}, nil
}

func (probe LocalDiagnosticRelay) connectedWorkbooks(ctx context.Context, expected RuntimeConfig) ([]relay.ControlWorkbook, error) {
	raw, err := probe.read(ctx, expected, relay.SessionsPath)
	if err != nil {
		return nil, err
	}
	var listing struct {
		Version  string                 `json:"version"`
		Sessions []relay.ControlSession `json:"sessions"`
	}
	if decode(bytes.NewReader(raw), &listing) != nil || listing.Version != protocol.CurrentVersion || listing.Sessions == nil || len(listing.Sessions) > 1024 {
		return nil, ErrDiagnostic
	}
	seen := map[relay.SessionID]bool{}
	result := make([]relay.ControlWorkbook, 0, len(listing.Sessions))
	for _, session := range listing.Sessions {
		if !diagnosticSessionID(string(session.Session)) || strings.TrimSpace(session.Name) == "" || strings.TrimSpace(session.ActiveSheet) == "" || seen[session.Session] {
			return nil, ErrDiagnostic
		}
		seen[session.Session] = true
		result = append(result, relay.ControlWorkbook{Name: session.Name, ActiveSheet: session.ActiveSheet, Connected: true})
	}
	return result, nil
}

func diagnosticSessionID(id string) bool {
	if len(id) == 0 || len(id) > 256 {
		return false
	}
	for index, character := range []byte(id) {
		if (character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') || (character >= '0' && character <= '9') || index > 0 && (character == '-' || character == '_' || character == '.' || character == ':') {
			continue
		} else {
			return false
		}
	}
	return true
}

func (probe LocalDiagnosticRelay) Clients(ctx context.Context, expected RuntimeConfig) (relay.ClientStatus, error) {
	raw, err := probe.read(ctx, expected, relay.ClientStatusPath)
	if err != nil {
		return relay.ClientStatus{}, err
	}
	observed, err := relay.ParseClientStatus(raw, time.Now().UTC())
	if err != nil {
		return relay.ClientStatus{}, errors.Join(ErrDiagnostic, ErrDiagnosticClientStatus)
	}
	return observed, nil
}
