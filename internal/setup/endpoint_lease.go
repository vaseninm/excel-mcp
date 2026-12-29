package setup

import (
	"context"
	"net"
	"sync"
	"time"
)

// EndpointLease retains the actual first-install TCP socket, not a probe.
// It is an internal capability; neither a descriptor nor an arbitrary listener
// can be supplied in a JSON plan. Closing/rebinding before service handoff
// would reintroduce the probe/start race.
type EndpointLease struct {
	mu       sync.Mutex
	listener net.Listener
	endpoint EndpointCandidate
}

func (lease *EndpointLease) Endpoint() EndpointCandidate {
	if lease == nil {
		return EndpointCandidate{}
	}
	lease.mu.Lock()
	defer lease.mu.Unlock()
	return lease.endpoint
}

func (lease *EndpointLease) Close() error {
	if lease == nil {
		return nil
	}
	lease.mu.Lock()
	defer lease.mu.Unlock()
	if lease.listener == nil {
		return nil
	}
	err := lease.listener.Close()
	lease.listener = nil
	if err != nil {
		return ErrEndpointProbe
	}
	return nil
}

// ReserveFirstInstallEndpoint must run before any runtime/endpoint-dependent
// publication. Only EADDRINUSE permits a high-port fallback. The caller must
// rederive the whole unpublished plan if the actual endpoint differs, and keep
// this lease through the trusted service handoff. Installed origins never use
// this path. Cancellation after return remains the caller's Close obligation.
func ReserveFirstInstallEndpoint(ctx context.Context, candidate EndpointCandidate) (*EndpointLease, error) {
	return reserveFirstInstallEndpoint(ctx, candidate, func(ctx context.Context, address string) (net.Listener, error) {
		var config net.ListenConfig
		return config.Listen(ctx, "tcp4", address)
	})
}

func reserveFirstInstallEndpoint(ctx context.Context, candidate EndpointCandidate, bind func(context.Context, string) (net.Listener, error)) (*EndpointLease, error) {
	if ctx == nil || ctx.Err() != nil || candidate.Validate() != nil || bind == nil {
		return nil, ErrInvalidModel
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	listener, err := bind(ctx, candidate.Listen)
	if listener != nil && err != nil {
		_ = listener.Close()
		return nil, ErrEndpointProbe
	}
	fallback := addressInUse(err)
	if fallback {
		listener, err = bind(ctx, "127.0.0.1:0")
	}
	failed := true
	defer func() {
		if failed && listener != nil {
			_ = listener.Close()
		}
	}()
	if err != nil || listener == nil || ctx.Err() != nil {
		return nil, ErrEndpointProbe
	}
	address := listener.Addr()
	if address == nil || address.Network() != "tcp" {
		return nil, ErrEndpointProbe
	}
	actual := EndpointCandidate{Listen: address.String(), Origin: "https://" + address.String()}
	if actual.Validate() != nil || (!fallback && actual != candidate) {
		return nil, ErrEndpointProbe
	}
	failed = false
	return &EndpointLease{listener: listener, endpoint: actual}, nil
}

// RebindUnpublishedPreview preserves the approved installation identity and
// client selection but rederives every client entry from the retained endpoint.
// It grants no effect consent and refuses installed/partially published plans.
func RebindUnpublishedPreview(preview SetupPreview, lease *EndpointLease, now time.Time) (SetupPreview, error) {
	if !preview.locallyDerived || preview.previewDigest != setupPreviewDigest(preview) || preview.Plan.Validate(now) != nil || preview.Plan.BasedOnGeneration != 0 || preview.Plan.Runtime.Generation != 1 ||
		preview.Discovery.snapshot != nil || !preview.Discovery.ReadyToPlan() || lease == nil {
		return SetupPreview{}, ErrStateConflict
	}
	lease.mu.Lock()
	defer lease.mu.Unlock()
	if lease.listener == nil || lease.endpoint.Validate() != nil || lease.listener.Addr() == nil || lease.listener.Addr().String() != lease.endpoint.Listen {
		return SetupPreview{}, ErrEndpointProbe
	}
	result := preview
	result.Plan.Runtime.Listen, result.Plan.Runtime.Origin = lease.endpoint.Listen, lease.endpoint.Origin
	result.Plan.Effects = append([]PlannedEffect(nil), preview.Plan.Effects...)
	result.edits = make(map[Client]ClientEdit, len(preview.Discovery.Clients))
	for _, client := range preview.Discovery.Clients {
		edit, err := discoveryClientEdit(client, result.Plan.Runtime)
		if err != nil {
			return SetupPreview{}, err
		}
		result.edits[client.Client] = edit
	}
	if result.Plan.Validate(now) != nil {
		return SetupPreview{}, ErrInvalidModel
	}
	result.previewDigest = setupPreviewDigest(result)
	return result, nil
}
