package setup

import (
	"context"
	"crypto/tls"
	"sync"
	"time"
)

const TLSLeafCheckInterval = time.Hour

// ManagedTLSController renews only the protected installation selected at
// startup. It never retains the installation lock while serving HTTPS and
// never automatically reconciles an interrupted disk publication.
type ManagedTLSController struct{ state *managedTLSControllerState }

type managedTLSControllerState struct {
	mu         sync.Mutex
	platform   Platform
	backend    StateBackend
	started    RuntimeConfig
	clock      func() time.Time
	provider   *TLSCertificateProvider
	checkpoint func(string) error // package-private isolated fault boundary
}

func (ManagedTLSController) String() string { return "managed TLS controller [PRIVATE KEYS REDACTED]" }
func (ManagedTLSController) GoString() string {
	return "managed TLS controller [PRIVATE KEYS REDACTED]"
}
func (ManagedTLSController) MarshalJSON() ([]byte, error) {
	return []byte(`"managed TLS controller [PRIVATE KEYS REDACTED]"`), nil
}

func NewManagedTLSController(ctx context.Context, platform Platform, backend StateBackend, expected RuntimeConfig, clock func() time.Time) (*ManagedTLSController, error) {
	if ctx == nil || ctx.Err() != nil || expected.ValidatePlatform(platform) != nil {
		return nil, ErrTLSMaterial
	}
	if clock == nil {
		clock = time.Now
	}
	controller := &ManagedTLSController{state: &managedTLSControllerState{platform: platform, backend: backend, started: expected, clock: func() time.Time { return clock().UTC() }}}
	material, err := controller.material(ctx)
	if err != nil {
		return nil, ErrTLSMaterial
	}
	controller.state.provider, err = NewTLSCertificateProvider(material, controller.state.clock)
	if err != nil {
		return nil, ErrTLSMaterial
	}
	return controller, nil
}

func (controller *ManagedTLSController) material(ctx context.Context) (*TLSMaterial, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, ErrTLSMaterial
	}
	state, err := OpenPrivateState(controller.state.platform, controller.state.backend, false)
	if err != nil {
		return nil, err
	}
	defer state.Close()
	snapshot, err := state.Load()
	if err != nil || !sameManagedRuntimeScope(controller.state.started, snapshot.Runtime) {
		return nil, ErrStateConflict
	}
	if err := validateManagedTLSSelection(state, snapshot); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ErrTLSMaterial
	}
	store, err := NewPrivateTLSLeafStore(state)
	if err != nil {
		return nil, err
	}
	store.checkpoint = controller.state.checkpoint
	return store.Renew(controller.state.clock(), nil)
}

func (controller *ManagedTLSController) TLSConfig() *tls.Config {
	if controller == nil || controller.state == nil || controller.state.provider == nil {
		return nil
	}
	return controller.state.provider.TLSConfig()
}

func (controller *ManagedTLSController) Info() TLSMaterialInfo {
	if controller == nil || controller.state == nil || controller.state.provider == nil {
		return TLSMaterialInfo{}
	}
	return controller.state.provider.Info()
}

// A failed refresh leaves the immutable old pair in memory. Full and resumed
// handshakes reject expiry. Disk failure never causes service restart or replay.
func (controller *ManagedTLSController) Refresh(ctx context.Context) error {
	if controller == nil || controller.state == nil || controller.state.provider == nil || ctx == nil || ctx.Err() != nil {
		return ErrTLSCertificateReload
	}
	controller.state.mu.Lock()
	defer controller.state.mu.Unlock()
	material, err := controller.material(ctx)
	if err != nil || ctx.Err() != nil {
		return ErrTLSCertificateReload
	}
	return controller.state.provider.Reload(material)
}
