package setup

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"path"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/relay"
)

// NewWindowsInstallation fills an empty private folder with everything the
// service needs. It changes nothing outside that folder; the record comes last,
// so a folder without one was never put to use.
func NewWindowsInstallation(ctx context.Context, platform Platform, backend StateBackend, endpoint EndpointCandidate, now time.Time, random io.Reader) (RuntimeConfig, error) {
	if ctx == nil || platform.OS != "windows" || platform.Validate() != nil || endpoint.Validate() != nil {
		return RuntimeConfig{}, ErrInvalidModel
	}
	identity, err := NewIdentity(random)
	if err != nil {
		return RuntimeConfig{}, err
	}
	application, directory := WindowsApplicationDirectory(platform), path.Join(platform.ConfigDir, "excel-live-mcp")
	runtime := RuntimeConfig{Version: ModelVersion, InstallationID: identity, Generation: 1,
		AppBundle: application, Executable: path.Join(application, WindowsProgram), StateDir: directory,
		Listen: endpoint.Listen, Origin: endpoint.Origin,
		TLS: TLSPaths{CA: path.Join(directory, "tls/ca.pem"), Certificate: path.Join(directory, "tls/server-chain.pem"), PrivateKey: path.Join(directory, "tls/server-key.pem")}}
	if err := createWindowsState(platform, backend, runtime, now, random); err != nil {
		return RuntimeConfig{}, err
	}
	if _, err := auth.InitializeFreshPairing(auth.PairingConfig{Directory: path.Join(directory, "auth")}); err != nil {
		return RuntimeConfig{}, ErrStateIO
	}
	keyring, err := auth.InitializeFreshKeyring(auth.KeyringConfig{Directory: path.Join(directory, "recovery")})
	if err != nil {
		return RuntimeConfig{}, ErrStateIO
	}
	keyring.Close()
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Backend: backend, Expected: runtime}, runtime, func() time.Time { return now }, random)
	if err != nil {
		return RuntimeConfig{}, err
	}
	if err := registry.Initialize(ctx); err != nil {
		return RuntimeConfig{}, err
	}
	return runtime, WindowsRecords{platform, backend}.Update(func(record *WindowsRecord) error {
		record.Runtime = runtime
		return nil
	})
}

func createWindowsState(platform Platform, backend StateBackend, runtime RuntimeConfig, now time.Time, random io.Reader) error {
	state, err := OpenPrivateState(platform, backend, true)
	if err != nil {
		return err
	}
	defer state.Close()
	if _, err := state.InitializeJournalled(runtime, now); err != nil {
		return err
	}
	material, err := NewPrivateTLSMaterial(state)
	if err != nil {
		return err
	}
	_, err = material.Initialize(now, random)
	return err
}

// ErrCertificateExpired: the local authority has reached its end, and only a new
// installation can create another one.
var ErrCertificateExpired = errors.New("the certificate authority of this installation has expired")

// LoadInstallation returns the installed runtime and its public certificate.
func LoadInstallation(platform Platform, backend StateBackend, now time.Time) (RuntimeConfig, TrustTarget, []byte, error) {
	state, err := OpenPrivateState(platform, backend, false)
	if err != nil {
		return RuntimeConfig{}, TrustTarget{}, nil, err
	}
	snapshot, err := state.Load()
	if err = errors.Join(err, state.Close()); err != nil {
		return RuntimeConfig{}, TrustTarget{}, nil, err
	}
	raw, err := managedCA(platform, backend, snapshot.Runtime.TLS.CA)
	if err != nil {
		return snapshot.Runtime, TrustTarget{}, nil, err
	}
	if block, _ := pem.Decode(raw); block != nil {
		if certificate, err := x509.ParseCertificate(block.Bytes); err == nil && !now.Before(certificate.NotAfter) {
			return snapshot.Runtime, TrustTarget{}, nil, ErrCertificateExpired
		}
	}
	target, err := LoadManagedTrustTarget(platform, backend, snapshot, now)
	if err != nil {
		return snapshot.Runtime, TrustTarget{}, nil, err
	}
	if contentDigest(raw) != target.Certificate.SHA256 {
		return snapshot.Runtime, TrustTarget{}, nil, ErrStateConflict
	}
	return snapshot.Runtime, target, raw, nil
}

// WindowsManifestXML renders the Excel manifest which carries an invitation.
func WindowsManifestXML(target ManifestTarget, revision uint16, invitation EnrollmentSecret) ([]byte, error) {
	material, err := generateManifest(target, revision, invitation)
	return material.data, err
}

// OwnManifest tells whether the bytes are this installation's current manifest.
func OwnManifest(target ManifestTarget, raw []byte) (revision uint16, ok bool) {
	format, revision, _, err := parseManifestFormat(target, ManifestXML{data: raw})
	return revision, err == nil && format == manifestCurrent
}

// EditClient previews a change of the one entry that belongs to this product.
func EditClient(client Client, before []byte, runtime RuntimeConfig, platform Platform, filename string, owned *OwnedClientEntry, remove bool) (ClientEdit, error) {
	return uninstallClientEdit(before, runtime, platform, ClientTarget{Client: client, Path: filename}, owned, remove)
}

// Approve connects the waiting panel whose code the owner compared.
func (probe LocalDiagnosticRelay) Approve(ctx context.Context, expected RuntimeConfig, request PanelRequest) error {
	if request.Validate() != nil {
		return ErrInvalidModel
	}
	err := probe.approvePanel(ctx, expected, request)
	if errors.Is(err, errPanelChanged) {
		return ErrPanelChanged
	}
	return err
}

var ErrPanelChanged = errors.New("the waiting panel changed; compare its code again")

// IssueInvitation asks the running service: a second writer would conflict
// with the enrollment it holds.
func (probe LocalDiagnosticRelay) IssueInvitation(ctx context.Context, expected RuntimeConfig) (EnrollmentSecret, error) {
	if _, err := probe.Identity(ctx, expected); err != nil {
		return EnrollmentSecret{}, ErrDiagnostic
	}
	status, raw, err := probe.exchange(ctx, expected, http.MethodPost, relay.InvitationIssuePath, []byte(`{"version":1}`), MaxEnrollmentBodyBytes)
	if err != nil || status != http.StatusOK {
		return EnrollmentSecret{}, errors.Join(ErrDiagnostic, err)
	}
	var reply struct {
		Version    int    `json:"version"`
		Invitation string `json:"invitation"`
	}
	if decode(bytes.NewReader(raw), &reply) != nil || reply.Version != ModelVersion {
		return EnrollmentSecret{}, ErrDiagnostic
	}
	return ParseInvitation(reply.Invitation)
}

// Stop asks this installation's service to finish its commands and exit.
func (probe LocalDiagnosticRelay) Stop(ctx context.Context, expected RuntimeConfig) error {
	if _, err := probe.Identity(ctx, expected); err != nil {
		return ErrDiagnostic
	}
	status, _, err := probe.exchange(ctx, expected, http.MethodPost, relay.ServiceStopPath, nil, 0)
	if err == nil && status != http.StatusNoContent {
		err = ErrDiagnostic
	}
	return err
}
