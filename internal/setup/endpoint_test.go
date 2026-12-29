package setup

import (
	"context"
	"errors"
	"net"
	"reflect"
	"syscall"
	"testing"
)

type endpointBindStep struct {
	listener net.Listener
	err      error
}
type endpointBinderFixture struct {
	steps    []endpointBindStep
	requests []string
}

func (fixture *endpointBinderFixture) Bind(_ context.Context, address string) (net.Listener, error) {
	fixture.requests = append(fixture.requests, address)
	if len(fixture.steps) == 0 {
		return nil, errors.New("unexpected bind")
	}
	step := fixture.steps[0]
	fixture.steps = fixture.steps[1:]
	return step.listener, step.err
}

type endpointListenerFixture struct {
	address  string
	closed   bool
	closeErr error
}

func (*endpointListenerFixture) Accept() (net.Conn, error) {
	return nil, errors.New("probe must not accept")
}
func (fixture *endpointListenerFixture) Close() error   { fixture.closed = true; return fixture.closeErr }
func (fixture *endpointListenerFixture) Addr() net.Addr { return endpointAddress(fixture.address) }

type endpointAddress string

func (endpointAddress) Network() string        { return "tcp" }
func (address endpointAddress) String() string { return string(address) }

func TestEndpointSelectionActualBindFallbackAndUnchangedInstalledOrigin(t *testing.T) {
	preferred := &endpointListenerFixture{address: PreferredManagedListen}
	binder := &endpointBinderFixture{steps: []endpointBindStep{{listener: preferred}}}
	candidate, err := SelectEndpoint(context.Background(), nil, binder)
	if err != nil || candidate.Listen != PreferredManagedListen || candidate.Validate() != nil || !preferred.closed {
		t.Fatal("preferred probe failed", err)
	}
	fallback := &endpointListenerFixture{address: "127.0.0.1:42017"}
	binder = &endpointBinderFixture{steps: []endpointBindStep{{err: &net.OpError{Err: syscall.EADDRINUSE}}, {listener: fallback}}}
	candidate, err = SelectEndpoint(context.Background(), nil, binder)
	if err != nil || candidate.Listen != fallback.address || !fallback.closed || !reflect.DeepEqual(binder.requests, []string{PreferredManagedListen, "127.0.0.1:0"}) {
		t.Fatal("fallback failed", err)
	}
	existing := testRuntime()
	binder = &endpointBinderFixture{}
	candidate, err = SelectEndpoint(context.Background(), &existing, binder)
	if err != nil || candidate.Listen != existing.Listen || candidate.Origin != existing.Origin || len(binder.requests) != 0 {
		t.Fatal("installed origin probed/changed")
	}
}

func TestEndpointProbeFailsClosedWithoutGenericFallback(t *testing.T) {
	for _, err := range []error{syscall.EACCES, syscall.EPERM, errors.New("private exception"), context.Canceled} {
		binder := &endpointBinderFixture{steps: []endpointBindStep{{err: err}}}
		if _, err := SelectEndpoint(context.Background(), nil, binder); err != ErrEndpointProbe || len(binder.requests) != 1 {
			t.Fatal("generic failure caused fallback")
		}
	}
	for _, address := range []string{"0.0.0.0:3000", "[::1]:3000", "127.0.0.1:80", "127.0.0.1:0", "127.0.0.1:03000", "localhost:3000", "127.0.0.1:4000"} {
		listener := &endpointListenerFixture{address: address}
		binder := &endpointBinderFixture{steps: []endpointBindStep{{listener: listener}}}
		if _, err := SelectEndpoint(context.Background(), nil, binder); err != ErrEndpointProbe || !listener.closed {
			t.Fatal("unsafe/substituted bound listener accepted")
		}
	}
	listener := &endpointListenerFixture{address: PreferredManagedListen, closeErr: errors.New("private")}
	if _, err := SelectEndpoint(context.Background(), nil, &endpointBinderFixture{steps: []endpointBindStep{{listener: listener}}}); err != ErrEndpointProbe {
		t.Fatal("failed close claimed candidate")
	}
	if _, err := (LocalEndpointBinder{}).Bind(context.Background(), "0.0.0.0:3000"); err == nil {
		t.Fatal("external binding allowed")
	}
}

type endpointIdentityFixture struct {
	value RelayIdentity
	err   error
	calls int
}

func (fixture *endpointIdentityFixture) Verify(_ context.Context, expected RuntimeConfig) (RelayIdentity, error) {
	fixture.calls++
	return fixture.value, fixture.err
}

func TestEndpointStartupRaceRequiresWholePlanRebuildAndExistingConflictRepair(t *testing.T) {
	expected := testRuntime()
	verifier := &endpointIdentityFixture{value: RelayIdentity{InstallationID: expected.InstallationID, Generation: expected.Generation, Origin: expected.Origin}}
	if VerifyEndpointStartup(context.Background(), expected, true, syscall.EADDRINUSE, verifier) != ErrEndpointReplan {
		t.Fatal("first race ignored")
	}
	if VerifyEndpointStartup(context.Background(), expected, false, syscall.EADDRINUSE, verifier) != ErrEndpointRepair {
		t.Fatal("installed conflict changed origin")
	}
	if verifier.calls != 0 {
		t.Fatal("start failure replaced with listener health")
	}
	if err := VerifyEndpointStartup(context.Background(), expected, true, nil, verifier); err != nil {
		t.Fatal(err)
	}
	for _, value := range []RelayIdentity{{}, {InstallationID: "foreign", Generation: expected.Generation, Origin: expected.Origin},
		{InstallationID: expected.InstallationID, Generation: expected.Generation + 1, Origin: expected.Origin},
		{InstallationID: expected.InstallationID, Generation: expected.Generation, Origin: "https://localhost:3000"}} {
		verifier.value = value
		if VerifyEndpointStartup(context.Background(), expected, false, nil, verifier) != ErrEndpointIdentity {
			t.Fatal("foreign/stale identity accepted")
		}
	}
	verifier.err = errors.New("TLS/owner authentication failed: private")
	if VerifyEndpointStartup(context.Background(), expected, true, nil, verifier) != ErrEndpointIdentity {
		t.Fatal("identity failure accepted")
	}
	if VerifyEndpointStartup(context.Background(), expected, true, nil, nil) != ErrEndpointIdentity {
		t.Fatal("bind alone accepted")
	}
}

func TestLocalEndpointProbeDoesNotStopOccupiedForeignListener(t *testing.T) {
	foreign, err := net.Listen("tcp4", PreferredManagedListen)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			t.Skip("preferred port already owned; fixture must not touch it")
		}
		t.Fatal(err)
	}
	defer foreign.Close()
	candidate, err := SelectEndpoint(context.Background(), nil, LocalEndpointBinder{})
	if err != nil || candidate.Listen == PreferredManagedListen {
		t.Fatal("occupied port did not fall back", err)
	}
	connection, err := net.Dial("tcp4", foreign.Addr().String())
	if err != nil {
		t.Fatal("foreign listener stopped")
	}
	_ = connection.Close()
	// The provisional candidate was really bound and closed, not just generated.
	bound, err := net.Listen("tcp4", candidate.Listen)
	if err != nil {
		t.Fatal("probe reservation retained", err)
	}
	_ = bound.Close()
}
