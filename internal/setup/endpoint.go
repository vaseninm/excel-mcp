package setup

import (
	"context"
	"errors"
	"net"
	"strconv"
	"time"
)

const PreferredManagedListen = "127.0.0.1:3000"

var (
	ErrEndpointProbe    = errors.New("managed loopback endpoint could not be checked")
	ErrEndpointReplan   = errors.New("first-install listener conflict; rebuild the complete unpublished plan")
	ErrEndpointRepair   = errors.New("installed endpoint requires repair; origin was not changed")
	ErrEndpointIdentity = errors.New("managed relay identity could not be verified")
)

// EndpointCandidate is a port probe, never evidence that the service is ready.
// No listener, arbitrary hostname, credential or process identifier is exposed
// to setup IPC. Actual startup must be checked after this reservation closes.
type EndpointCandidate struct {
	Listen string `json:"listen"`
	Origin string `json:"origin"`
}

func (candidate EndpointCandidate) Validate() error {
	host, rawPort, err := net.SplitHostPort(candidate.Listen)
	port, portErr := strconv.Atoi(rawPort)
	if err != nil || portErr != nil || host != "127.0.0.1" || port < 1024 || port > 65535 ||
		strconv.Itoa(port) != rawPort || candidate.Origin != "https://"+candidate.Listen {
		return ErrInvalidModel
	}
	return nil
}

// EndpointBinder can only bind IPv4 loopback; it has no process stop/kill,
// system trust or file-publication capabilities.
type EndpointBinder interface {
	Bind(context.Context, string) (net.Listener, error)
}

type LocalEndpointBinder struct{}

func (LocalEndpointBinder) Bind(ctx context.Context, address string) (net.Listener, error) {
	if address != PreferredManagedListen && address != "127.0.0.1:0" {
		return nil, ErrInvalidModel
	}
	var config net.ListenConfig
	return config.Listen(ctx, "tcp4", address)
}

// SelectEndpoint preserves a validated installed endpoint without probing it
// as though it were a new free port (the owned service may already occupy it).
// First install really binds preferred port, falling back to an OS-assigned
// high loopback port ONLY for EADDRINUSE, not permissions or generic failures.
// The temporary listener is closed before return, so the candidate remains
// provisional until the service's actual bind and identity pass.
func SelectEndpoint(ctx context.Context, existing *RuntimeConfig, binder EndpointBinder) (EndpointCandidate, error) {
	if ctx == nil || ctx.Err() != nil {
		return EndpointCandidate{}, ErrEndpointProbe
	}
	if existing != nil {
		if err := existing.Validate(); err != nil {
			return EndpointCandidate{}, err
		}
		return EndpointCandidate{Listen: existing.Listen, Origin: existing.Origin}, nil
	}
	if binder == nil {
		binder = LocalEndpointBinder{}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	listener, err := binder.Bind(ctx, PreferredManagedListen)
	if listener != nil && err != nil {
		_ = listener.Close()
		return EndpointCandidate{}, ErrEndpointProbe
	}
	fallback := false
	if addressInUse(err) {
		fallback = true
		listener, err = binder.Bind(ctx, "127.0.0.1:0")
	}
	if err != nil || listener == nil {
		if listener != nil {
			_ = listener.Close()
		}
		return EndpointCandidate{}, ErrEndpointProbe
	}
	address := listener.Addr()
	if address == nil || address.Network() != "tcp" {
		_ = listener.Close()
		return EndpointCandidate{}, ErrEndpointProbe
	}
	boundAddress := address.String()
	candidate := EndpointCandidate{Listen: boundAddress, Origin: "https://" + boundAddress}
	closeErr := listener.Close()
	if closeErr != nil || ctx.Err() != nil || candidate.Validate() != nil ||
		(!fallback && candidate.Listen != PreferredManagedListen) {
		return EndpointCandidate{}, ErrEndpointProbe
	}
	return candidate, nil
}

// RelayIdentityVerifier is a trusted effect boundary, not an IPC-provided
// assertion. Implementations must check normal TLS against this installation's
// CA AND an owner-authenticated installation-status response at exact Origin.
// A TCP listener, /health, client-label observation or self-signed response is
// insufficient. The service adapter (task 3.4) must supply that implementation.
type RelayIdentityVerifier interface {
	Verify(context.Context, RuntimeConfig) (RelayIdentity, error)
}

type RelayIdentity struct {
	ProcessID      int
	InstallationID string
	Generation     uint64
	Origin         string
}

// VerifyEndpointStartup never starts/stops a process or picks a new endpoint.
// On first-install bind race, workflow must discard/rederive the WHOLE still
// unpublished plan before publishing endpoint-dependent effects. An installed
// conflict always needs repair, never an automatic origin/key/profile change.
func VerifyEndpointStartup(ctx context.Context, expected RuntimeConfig, firstInstall bool, startErr error, verifier RelayIdentityVerifier) error {
	if err := expected.Validate(); err != nil {
		return err
	}
	if ctx == nil || ctx.Err() != nil {
		return ErrEndpointIdentity
	}
	if startErr != nil {
		if addressInUse(startErr) {
			if firstInstall {
				return ErrEndpointReplan
			}
			return ErrEndpointRepair
		}
		return ErrEndpointProbe
	}
	if verifier == nil {
		return ErrEndpointIdentity
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	identity, err := verifier.Verify(ctx, expected)
	if err != nil || ctx.Err() != nil || identity.InstallationID != expected.InstallationID ||
		identity.Generation != expected.Generation || identity.Origin != expected.Origin {
		return ErrEndpointIdentity
	}
	return nil
}
