// Package host composes the durable state, HTTP transports, and static Add-in
// assets owned by one long-lived serve process.
package host

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/confirmation"
	"excel-mcp/internal/operations"
	"excel-mcp/internal/pagination"
	"excel-mcp/internal/recovery"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/sessions"
	"excel-mcp/internal/setup"
)

const (
	DefaultServeAddress            = "127.0.0.1:3000"
	defaultRegistryCleanupInterval = time.Second
	defaultShutdownTimeout         = 5 * time.Second
)

type ServeConfig struct {
	Installation relay.InstallationStatusSource
	Enrollment   *setup.EnrollmentRegistry
	Address      string
	// RetainedListener is an internal setup capability, never an HTTP/CLI
	// descriptor number. Successful runtime creation takes its ownership.
	RetainedListener         net.Listener
	StateDirectory           string
	TLSConfig                *tls.Config
	CertificateRefresh       func(context.Context) error
	CertificateCheckInterval time.Duration
	Assets                   fs.FS
	PairingSecret            string
	RequireExistingPairing   bool
	// AllowStop lets the owner end this process with a request, for a system
	// that has no polite signal to a background program.
	AllowStop               bool
	ProductionOrigin        string
	DevelopmentOrigins      []string
	AllowUnsafeExternalBind bool
	RegistryCleanupInterval time.Duration
	JournalCleanupInterval  time.Duration
	CommandTimeout          time.Duration
	ConfirmationTTL         time.Duration
	CursorTTL               time.Duration
	RangeMaxCells           int
	RangeMaxBytes           int
}

type ServeRuntime struct {
	mu                       sync.Mutex
	shutdownMu               sync.Mutex
	server                   *relay.HTTPServer
	retainedListener         net.Listener
	registry                 *sessions.Registry
	journal                  *operations.Journal
	confirmationTokens       *confirmation.Registry
	cursors                  *pagination.Store
	keyring                  *auth.Keyring
	lock                     *serveLock
	pairingSource            auth.PairingSource
	enrollment               *setup.EnrollmentRegistry
	registryCleanupInterval  time.Duration
	journalCleanupInterval   time.Duration
	certificateRefresh       func(context.Context) error
	certificateCheckInterval time.Duration
	certificateRefreshErr    error
	cancelMaintenance        context.CancelFunc
	maintenanceDone          chan struct{}
	maintenanceErr           error
	serverDone               chan error
	stopRequested            <-chan struct{}
	started                  bool
	stopped                  bool
}

func NewServeRuntime(config ServeConfig) (_ *ServeRuntime, returnErr error) {
	if config.Enrollment != nil && !config.RequireExistingPairing {
		return nil, errors.New("bootstrap endpoints require managed persisted owner pairing state")
	}
	if config.RequireExistingPairing && config.PairingSecret != "" {
		return nil, errors.New("managed serve requires persisted owner pairing state")
	}
	if config.Address == "" {
		config.Address = DefaultServeAddress
	}
	if config.RegistryCleanupInterval < 0 || config.JournalCleanupInterval < 0 || config.CertificateCheckInterval < 0 || config.CommandTimeout < 0 || config.ConfirmationTTL < 0 || config.CursorTTL < 0 || config.RangeMaxCells < 0 || config.RangeMaxBytes < 0 {
		return nil, errors.New("serve intervals and timeout cannot be negative")
	}
	if config.RegistryCleanupInterval == 0 {
		config.RegistryCleanupInterval = defaultRegistryCleanupInterval
	}
	if config.JournalCleanupInterval == 0 {
		config.JournalCleanupInterval = operations.DefaultCleanupInterval
	}
	if config.CertificateCheckInterval == 0 {
		config.CertificateCheckInterval = setup.TLSLeafCheckInterval
	}
	assets, err := newAssetHandler(config.Assets)
	if err != nil {
		return nil, err
	}
	if config.TLSConfig == nil || (len(config.TLSConfig.Certificates) == 0 && config.TLSConfig.GetCertificate == nil && config.TLSConfig.GetConfigForClient == nil) {
		return nil, relay.ErrTLSRequired
	}
	lock, err := acquireServeLock(config.StateDirectory)
	if err != nil {
		return nil, err
	}
	defer func() {
		if returnErr != nil {
			_ = lock.Close()
		}
	}()

	openPairing := auth.OpenPairing
	if config.RequireExistingPairing {
		openPairing = auth.OpenExistingPairing
	}
	pairing, err := openPairing(auth.PairingConfig{
		Directory:        filepath.Join(config.StateDirectory, "auth"),
		ConfiguredSecret: config.PairingSecret,
	})
	if err != nil {
		return nil, fmt.Errorf("open pairing: %w", err)
	}
	var bootstrap http.Handler
	if config.Enrollment != nil {
		bootstrap, err = setup.NewEnrollmentHTTPHandler(setup.EnrollmentHTTPConfig{
			Registry: config.Enrollment, OwnerValidator: pairing,
			Listen: config.Address, Origin: config.ProductionOrigin,
		})
		if err != nil {
			return nil, fmt.Errorf("create bootstrap endpoints: %w", err)
		}
	}
	journal, err := operations.Open(operations.Config{Directory: filepath.Join(config.StateDirectory, "operations")})
	if err != nil {
		return nil, fmt.Errorf("open operation journal: %w", err)
	}
	continuity, err := sessions.OpenResumeStore(sessions.ResumeStoreConfig{Directory: filepath.Join(config.StateDirectory, "sessions")})
	if err != nil {
		return nil, fmt.Errorf("open session continuity: %w", err)
	}
	registry, err := sessions.NewRegistry(sessions.Config{OperationStore: journal, ContinuityStore: continuity})
	if err != nil {
		return nil, fmt.Errorf("create session registry: %w", err)
	}
	defer func() {
		if returnErr != nil {
			_ = registry.Close()
		}
	}()
	keyring, err := auth.OpenKeyring(auth.KeyringConfig{
		Directory: filepath.Join(config.StateDirectory, "recovery"),
	})
	if err != nil {
		return nil, fmt.Errorf("open restore signing keyring: %w", err)
	}
	defer func() {
		if returnErr != nil {
			keyring.Close()
		}
	}()
	issuer, err := recovery.NewIssuer(keyring)
	if err != nil {
		return nil, fmt.Errorf("create restore token issuer: %w", err)
	}
	confirmationTokens, err := confirmation.NewRegistry(confirmation.Config{TTL: config.ConfirmationTTL})
	if err != nil {
		return nil, fmt.Errorf("create confirmation token registry: %w", err)
	}

	transportConfig := relay.TransportHTTPConfig{
		Backend:              sessions.TransportBackend{Registry: registry},
		BearerValidator:      addinTransportValidator{owner: pairing, enrollment: config.Enrollment},
		RestoreTokenIssuer:   restoreTokenIssuer{issuer: issuer},
		RestoreTokenVerifier: restoreTokenVerifier{issuer: issuer},
	}
	transport, err := relay.NewTransportHTTPHandler(transportConfig)
	if err != nil {
		return nil, fmt.Errorf("create Add-in transport: %w", err)
	}
	var transportHandler http.Handler = transport
	if config.Enrollment != nil {
		if err := config.Enrollment.AttachTransportDisconnect(func(sessionID string) error { return registry.RevokeSession(relay.SessionID(sessionID)) }); err != nil {
			return nil, fmt.Errorf("attach scoped transport: %w", err)
		}
		transportHandler = scopedTransportHandler{legacy: transport, config: transportConfig, enrollment: config.Enrollment, registry: registry}
	}
	control, err := relay.NewControlHTTPHandler(relay.ControlHTTPConfig{
		Installation: config.Installation,
		Backend: sessions.ControlBackend{
			Registry: registry, CommandTimeout: config.CommandTimeout,
			ConfirmationTokens: confirmationTokens,
		},
		BearerValidator: pairing,
	})
	if err != nil {
		return nil, fmt.Errorf("create MCP control transport: %w", err)
	}
	cursorStore, err := pagination.NewStore(pagination.Config{TTL: config.CursorTTL})
	if err != nil {
		return nil, fmt.Errorf("create cursor store: %w", err)
	}
	rangeCursors, err := relay.NewRangeCursorHTTPHandler(relay.RangeCursorHTTPConfig{
		Backend: cursorStore, BearerValidator: pairing,
		MaxCells: config.RangeMaxCells, MaxBytes: config.RangeMaxBytes,
	})
	if err != nil {
		return nil, fmt.Errorf("create range cursor transport: %w", err)
	}
	router := http.NewServeMux()
	router.Handle(relay.EventsPath, transportHandler)
	router.Handle(relay.AcknowledgementsPath, transportHandler)
	router.Handle(relay.ResultsPath, transportHandler)
	router.Handle(relay.RegistrationsPath, transportHandler)
	router.Handle(relay.RecoverySnapshotsPath, transportHandler)
	router.Handle(relay.RecoveryBaselinesPath, transportHandler)
	router.Handle(relay.RecoveryRestoreAuthorizationsPath, transportHandler)
	router.Handle(relay.RecoveryRestoredPath, transportHandler)
	router.Handle(relay.WorkbooksPath, control)
	router.Handle(relay.SessionsPath, control)
	router.Handle(relay.SessionsPath+"/", control)
	router.Handle(relay.OperationsPath+"/", control)
	router.Handle(relay.ClientsPath, control)
	router.Handle(relay.ClientHeartbeatPath, control)
	router.Handle(relay.ClientStatusPath, control)
	router.Handle(relay.InstallationStatusPath, control)
	router.Handle(relay.CommandsPath, control)
	router.Handle(relay.CursorsPath, rangeCursors)
	router.Handle(relay.CursorsPath+"/", rangeCursors)
	if config.Enrollment != nil {
		addinCursors := scopedCursorHandler{enrollment: config.Enrollment, registry: registry, store: cursorStore, maxCells: config.RangeMaxCells, maxBytes: config.RangeMaxBytes}
		router.Handle(relay.AddinCursorsPath, addinCursors)
		router.Handle(relay.AddinCursorsPath+"/", addinCursors)
	}
	var stopRequested <-chan struct{}
	if config.AllowStop {
		stop, err := relay.NewServiceStopHandler(pairing)
		if err != nil {
			return nil, fmt.Errorf("create stop request: %w", err)
		}
		router.Handle(relay.ServiceStopPath, stop)
		stopRequested = stop.Requested()
	}
	router.Handle("/", assets)
	server, err := relay.NewHTTPServer(relay.HTTPServerConfig{
		Address:                 config.Address,
		TLSConfig:               config.TLSConfig,
		Handler:                 router,
		BootstrapHandler:        bootstrap,
		ProductionOrigin:        config.ProductionOrigin,
		DevelopmentOrigins:      config.DevelopmentOrigins,
		AllowUnsafeExternalBind: config.AllowUnsafeExternalBind,
	})
	if err != nil {
		return nil, fmt.Errorf("create HTTPS relay: %w", err)
	}
	return &ServeRuntime{
		server:                   server,
		retainedListener:         config.RetainedListener,
		registry:                 registry,
		journal:                  journal,
		confirmationTokens:       confirmationTokens,
		cursors:                  cursorStore,
		keyring:                  keyring,
		lock:                     lock,
		pairingSource:            pairing.Source(),
		enrollment:               config.Enrollment,
		stopRequested:            stopRequested,
		registryCleanupInterval:  config.RegistryCleanupInterval,
		journalCleanupInterval:   config.JournalCleanupInterval,
		certificateRefresh:       config.CertificateRefresh,
		certificateCheckInterval: config.CertificateCheckInterval,
	}, nil
}

type restoreTokenIssuer struct {
	issuer *recovery.Issuer
}

type restoreTokenVerifier struct {
	issuer *recovery.Issuer
}

func (adapter restoreTokenVerifier) VerifyRestoreToken(token string) (relay.RestoreTokenClaims, error) {
	claims, err := adapter.issuer.Verify(recovery.Token(token))
	if err != nil {
		if errors.Is(err, auth.ErrSigningKeyUnavailable) {
			return relay.RestoreTokenClaims{}, fmt.Errorf("%w: %v", relay.ErrRestoreKeyUnavailable, err)
		}
		return relay.RestoreTokenClaims{}, fmt.Errorf("%w: %v", relay.ErrRestoreTokenInvalid, err)
	}
	return relay.RestoreTokenClaims{
		SessionID:         claims.SessionID,
		SourceOperationID: claims.SourceOperationID,
		OperationKind:     claims.OperationKind,
		SnapshotID:        claims.SnapshotID,
		SnapshotDigest:    claims.SnapshotDigest,
	}, nil
}

func (adapter restoreTokenVerifier) VerifyBaselineAttestation(attestation string) (relay.BaselineAttestationClaims, error) {
	claims, err := adapter.issuer.VerifyBaselineAttestation(recovery.BaselineAttestation(attestation))
	if err != nil {
		if errors.Is(err, auth.ErrSigningKeyUnavailable) {
			return relay.BaselineAttestationClaims{}, fmt.Errorf("%w: %v", relay.ErrRestoreKeyUnavailable, err)
		}
		return relay.BaselineAttestationClaims{}, fmt.Errorf("%w: %v", relay.ErrRestoreTokenInvalid, err)
	}
	return relay.BaselineAttestationClaims{
		SessionID: claims.SessionID, SourceOperationID: claims.SourceOperationID,
		OperationKind: claims.OperationKind, SnapshotID: claims.SnapshotID,
		SnapshotDigest: claims.SnapshotDigest, FootprintDigest: claims.FootprintDigest,
		BaselineDigest: claims.BaselineDigest,
	}, nil
}

func (adapter restoreTokenIssuer) IssueSnapshot(binding relay.SnapshotTokenBinding) (string, error) {
	token, _, err := adapter.issuer.IssueSnapshot(recovery.SnapshotBinding{
		SessionID:         binding.SessionID,
		SourceOperationID: binding.SourceOperationID,
		OperationKind:     binding.OperationKind,
		SnapshotID:        binding.SnapshotID,
		SnapshotDigest:    binding.SnapshotDigest,
	})
	return string(token), err
}

func (adapter restoreTokenIssuer) IssueBaselineAttestation(binding relay.BaselineAttestationBinding) (string, error) {
	attestation, _, err := adapter.issuer.IssueBaselineAttestation(recovery.BaselineAttestationBinding{
		SessionID: binding.SessionID, SourceOperationID: binding.SourceOperationID,
		OperationKind: binding.OperationKind, SnapshotID: binding.SnapshotID,
		SnapshotDigest: binding.SnapshotDigest, FootprintDigest: binding.FootprintDigest,
		BaselineDigest: binding.BaselineDigest,
	})
	return string(attestation), err
}

func (runtime *ServeRuntime) Start() error {
	if runtime == nil {
		return errors.New("start serve: nil runtime")
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.started || runtime.stopped {
		return relay.ErrHTTPServerStarted
	}
	var startErr error
	if runtime.retainedListener != nil {
		startErr = runtime.server.StartWithListener(runtime.retainedListener)
	} else {
		startErr = runtime.server.Start()
	}
	if startErr != nil {
		if runtime.retainedListener != nil {
			_ = runtime.retainedListener.Close()
			runtime.retainedListener = nil
		}
		_ = runtime.registry.Close()
		runtime.keyring.Close()
		_ = runtime.lock.Close()
		runtime.stopped = true
		return startErr
	}
	runtime.retainedListener = nil // The HTTPS server now owns the socket.
	maintenanceContext, cancel := context.WithCancel(context.Background())
	runtime.cancelMaintenance = cancel
	runtime.maintenanceDone = make(chan struct{})
	runtime.serverDone = make(chan error, 1)
	runtime.started = true
	go func() {
		err := runtime.runMaintenance(maintenanceContext)
		runtime.mu.Lock()
		runtime.maintenanceErr = err
		close(runtime.maintenanceDone)
		runtime.mu.Unlock()
	}()
	go func() { runtime.serverDone <- runtime.server.Wait() }()
	return nil
}

func (runtime *ServeRuntime) Addr() net.Addr {
	if runtime == nil || runtime.server == nil {
		return nil
	}
	return runtime.server.Addr()
}

func (runtime *ServeRuntime) PairingSource() auth.PairingSource {
	if runtime == nil {
		return ""
	}
	return runtime.pairingSource
}

func (runtime *ServeRuntime) Run(ctx context.Context) error {
	if ctx == nil {
		return errors.New("run serve: context is required")
	}
	if err := runtime.Start(); err != nil {
		return err
	}
	return runtime.Wait(ctx)
}

// Wait blocks until cancellation, an allowed stop request, an HTTP server failure, or a maintenance
// failure, then performs bounded graceful shutdown.
func (runtime *ServeRuntime) Wait(ctx context.Context) error {
	if runtime == nil || ctx == nil {
		return errors.New("wait serve: runtime and context are required")
	}
	runtime.mu.Lock()
	if !runtime.started || runtime.stopped {
		runtime.mu.Unlock()
		return relay.ErrHTTPServerStopped
	}
	maintenanceDone := runtime.maintenanceDone
	serverDone := runtime.serverDone
	runtime.mu.Unlock()
	var runErr error
	select {
	case <-ctx.Done():
	case <-runtime.stopRequested: // Never ready unless requests are allowed.
	case <-maintenanceDone:
		runtime.mu.Lock()
		runErr = runtime.maintenanceErr
		runtime.mu.Unlock()
	case runErr = <-serverDone:
	}
	shutdownContext, cancel := context.WithTimeout(context.Background(), defaultShutdownTimeout)
	defer cancel()
	return errors.Join(runErr, runtime.Shutdown(shutdownContext))
}

func (runtime *ServeRuntime) Shutdown(ctx context.Context) error {
	if runtime == nil {
		return nil
	}
	if ctx == nil {
		return errors.New("shutdown serve: context is required")
	}
	ctx, shutdownCancel := context.WithTimeout(ctx, defaultShutdownTimeout)
	defer shutdownCancel()
	runtime.shutdownMu.Lock()
	defer runtime.shutdownMu.Unlock()
	runtime.mu.Lock()
	if runtime.stopped {
		runtime.mu.Unlock()
		return nil
	}
	if !runtime.started {
		runtime.stopped = true
		retained := runtime.retainedListener
		runtime.retainedListener = nil
		registry := runtime.registry
		keyring := runtime.keyring
		lock := runtime.lock
		runtime.mu.Unlock()
		if retained != nil {
			_ = retained.Close()
		}
		keyring.Close()
		return errors.Join(registry.Close(), lock.Close())
	}
	cancel := runtime.cancelMaintenance
	maintenanceDone := runtime.maintenanceDone
	runtime.mu.Unlock()

	cancel()
	<-maintenanceDone
	runtime.mu.Lock()
	maintenanceErr := runtime.maintenanceErr
	runtime.mu.Unlock()
	// Keep HTTP/SSE and the recovery keyring available while dispatched work
	// finishes. HTTP Shutdown first would refuse the POST carrying its result.
	drainContext, drainCancel := context.WithTimeout(ctx, 3*time.Second)
	drainErr := runtime.registry.Drain(drainContext)
	drainCancel()
	registryErr := runtime.registry.Close()
	runtime.keyring.Close()
	serverErr := runtime.server.Shutdown(ctx)
	if serverErr != nil {
		serverErr = errors.Join(serverErr, runtime.server.Close())
	}
	runtime.mu.Lock()
	runtime.stopped = true
	runtime.mu.Unlock()
	return errors.Join(serverErr, maintenanceErr, drainErr, registryErr, runtime.lock.Close())
}

func (runtime *ServeRuntime) runMaintenance(ctx context.Context) error {
	certificateContext, cancelCertificate := context.WithCancel(ctx)
	certificateDone := make(chan struct{})
	go func() {
		defer close(certificateDone)
		runtime.runCertificateMaintenance(certificateContext)
	}()
	defer func() {
		cancelCertificate()
		<-certificateDone
	}()
	registryTicker := time.NewTicker(runtime.registryCleanupInterval)
	defer registryTicker.Stop()
	journalTicker := time.NewTicker(runtime.journalCleanupInterval)
	defer journalTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-registryTicker.C:
			if runtime.enrollment != nil {
				runtime.enrollment.CheckTransport(ctx)
			}
			if _, err := runtime.registry.CleanupExpired(now); err != nil {
				return fmt.Errorf("session cleanup: %w", err)
			}
			runtime.cursors.Cleanup(now)
		case now := <-journalTicker.C:
			if _, err := runtime.journal.Cleanup(now); err != nil {
				return fmt.Errorf("operation cleanup: %w", err)
			}
		}
	}
}

// Certificate failures are repair diagnostics, not a reason to stop live
// workbook traffic. The managed provider rejects expired full and resumed
// handshakes without interrupting requests on existing connections.
// Cancellation joins this worker before the host releases its state.
func (runtime *ServeRuntime) runCertificateMaintenance(ctx context.Context) {
	if runtime.certificateRefresh == nil {
		return
	}
	ticker := time.NewTicker(runtime.certificateCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			var err error
			if runtime.enrollment == nil {
				err = runtime.certificateRefresh(ctx)
			} else {
				err = runtime.enrollment.WithTLSMaintenance(ctx, runtime.certificateRefresh)
			}
			if ctx.Err() != nil {
				return
			}
			runtime.mu.Lock()
			if err != nil {
				runtime.certificateRefreshErr = setup.ErrTLSCertificateReload
			} else {
				runtime.certificateRefreshErr = nil
			}
			runtime.mu.Unlock()
		}
	}
}

func (runtime *ServeRuntime) CertificateMaintenanceError() error {
	if runtime == nil {
		return setup.ErrTLSCertificateReload
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	return runtime.certificateRefreshErr
}
