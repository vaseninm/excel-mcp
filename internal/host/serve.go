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
)

const (
	DefaultServeAddress            = "127.0.0.1:3000"
	defaultRegistryCleanupInterval = time.Second
	defaultShutdownTimeout         = 5 * time.Second
)

type ServeConfig struct {
	Address                 string
	StateDirectory          string
	TLSConfig               *tls.Config
	Assets                  fs.FS
	PairingSecret           string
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
	mu                      sync.Mutex
	shutdownMu              sync.Mutex
	server                  *relay.HTTPServer
	registry                *sessions.Registry
	journal                 *operations.Journal
	confirmationTokens      *confirmation.Registry
	cursors                 *pagination.Store
	keyring                 *auth.Keyring
	lock                    *serveLock
	pairingSource           auth.PairingSource
	registryCleanupInterval time.Duration
	journalCleanupInterval  time.Duration
	cancelMaintenance       context.CancelFunc
	maintenanceDone         chan struct{}
	maintenanceErr          error
	serverDone              chan error
	started                 bool
	stopped                 bool
}

func NewServeRuntime(config ServeConfig) (_ *ServeRuntime, returnErr error) {
	if config.Address == "" {
		config.Address = DefaultServeAddress
	}
	if config.RegistryCleanupInterval < 0 || config.JournalCleanupInterval < 0 || config.CommandTimeout < 0 || config.ConfirmationTTL < 0 || config.CursorTTL < 0 || config.RangeMaxCells < 0 || config.RangeMaxBytes < 0 {
		return nil, errors.New("serve intervals and timeout cannot be negative")
	}
	if config.RegistryCleanupInterval == 0 {
		config.RegistryCleanupInterval = defaultRegistryCleanupInterval
	}
	if config.JournalCleanupInterval == 0 {
		config.JournalCleanupInterval = operations.DefaultCleanupInterval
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

	pairing, err := auth.OpenPairing(auth.PairingConfig{
		Directory:        filepath.Join(config.StateDirectory, "auth"),
		ConfiguredSecret: config.PairingSecret,
	})
	if err != nil {
		return nil, fmt.Errorf("open pairing: %w", err)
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

	transport, err := relay.NewTransportHTTPHandler(relay.TransportHTTPConfig{
		Backend:              sessions.TransportBackend{Registry: registry},
		BearerValidator:      pairing,
		RestoreTokenIssuer:   restoreTokenIssuer{issuer: issuer},
		RestoreTokenVerifier: restoreTokenVerifier{issuer: issuer},
	})
	if err != nil {
		return nil, fmt.Errorf("create Add-in transport: %w", err)
	}
	control, err := relay.NewControlHTTPHandler(relay.ControlHTTPConfig{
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
	router.Handle(relay.EventsPath, transport)
	router.Handle(relay.AcknowledgementsPath, transport)
	router.Handle(relay.ResultsPath, transport)
	router.Handle(relay.RegistrationsPath, transport)
	router.Handle(relay.RecoverySnapshotsPath, transport)
	router.Handle(relay.RecoveryBaselinesPath, transport)
	router.Handle(relay.RecoveryRestoreAuthorizationsPath, transport)
	router.Handle(relay.RecoveryRestoredPath, transport)
	router.Handle(relay.SessionsPath, control)
	router.Handle(relay.SessionsPath+"/", control)
	router.Handle(relay.OperationsPath+"/", control)
	router.Handle(relay.ClientsPath, control)
	router.Handle(relay.CommandsPath, control)
	router.Handle(relay.CursorsPath, rangeCursors)
	router.Handle(relay.CursorsPath+"/", rangeCursors)
	router.Handle("/", assets)
	server, err := relay.NewHTTPServer(relay.HTTPServerConfig{
		Address:                 config.Address,
		TLSConfig:               config.TLSConfig,
		Handler:                 router,
		ProductionOrigin:        config.ProductionOrigin,
		DevelopmentOrigins:      config.DevelopmentOrigins,
		AllowUnsafeExternalBind: config.AllowUnsafeExternalBind,
	})
	if err != nil {
		return nil, fmt.Errorf("create HTTPS relay: %w", err)
	}
	return &ServeRuntime{
		server:                  server,
		registry:                registry,
		journal:                 journal,
		confirmationTokens:      confirmationTokens,
		cursors:                 cursorStore,
		keyring:                 keyring,
		lock:                    lock,
		pairingSource:           pairing.Source(),
		registryCleanupInterval: config.RegistryCleanupInterval,
		journalCleanupInterval:  config.JournalCleanupInterval,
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
	if err := runtime.server.Start(); err != nil {
		_ = runtime.registry.Close()
		runtime.keyring.Close()
		_ = runtime.lock.Close()
		runtime.stopped = true
		return err
	}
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

// Wait blocks until cancellation, an HTTP server failure, or a maintenance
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
	runtime.shutdownMu.Lock()
	defer runtime.shutdownMu.Unlock()
	runtime.mu.Lock()
	if runtime.stopped {
		runtime.mu.Unlock()
		return nil
	}
	if !runtime.started {
		runtime.stopped = true
		registry := runtime.registry
		keyring := runtime.keyring
		lock := runtime.lock
		runtime.mu.Unlock()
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
	registryErr := runtime.registry.Close()
	runtime.keyring.Close()
	serverErr := runtime.server.Shutdown(ctx)
	if serverErr != nil {
		serverErr = errors.Join(serverErr, runtime.server.Close())
	}
	runtime.mu.Lock()
	runtime.stopped = true
	runtime.mu.Unlock()
	return errors.Join(serverErr, maintenanceErr, registryErr, runtime.lock.Close())
}

func (runtime *ServeRuntime) runMaintenance(ctx context.Context) error {
	registryTicker := time.NewTicker(runtime.registryCleanupInterval)
	defer registryTicker.Stop()
	journalTicker := time.NewTicker(runtime.journalCleanupInterval)
	defer journalTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-registryTicker.C:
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
