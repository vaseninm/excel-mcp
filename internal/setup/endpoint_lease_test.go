package setup

import (
	"context"
	"errors"
	"net"
	"reflect"
	"syscall"
	"testing"
)

func TestFirstEndpointLeaseRetainsExactBindAndFallsBackOnlyOnConflict(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		candidate := EndpointCandidate{Listen: PreferredManagedListen, Origin: "https://" + PreferredManagedListen}
		listener := &endpointListenerFixture{address: candidate.Listen}
		fixture := &endpointBinderFixture{}
		if fallback {
			listener.address = "127.0.0.1:41027"
			fixture.steps = append(fixture.steps, endpointBindStep{err: syscall.EADDRINUSE})
		}
		fixture.steps = append(fixture.steps, endpointBindStep{listener: listener})
		lease, err := reserveFirstInstallEndpoint(context.Background(), candidate, fixture.Bind)
		if err != nil || listener.closed || lease.Endpoint().Listen != listener.address {
			t.Fatal("actual socket was not retained", err)
		}
		if err := lease.Close(); err != nil || !listener.closed || lease.Close() != nil {
			t.Fatal("lease close failed", err)
		}
	}
	for _, failure := range []error{syscall.EPERM, syscall.EACCES, context.Canceled, errors.New("do-not-echo")} {
		fixture := &endpointBinderFixture{steps: []endpointBindStep{{err: failure}}}
		if lease, err := reserveFirstInstallEndpoint(context.Background(), EndpointCandidate{Listen: PreferredManagedListen, Origin: "https://" + PreferredManagedListen}, fixture.Bind); lease != nil || !errors.Is(err, ErrEndpointProbe) || len(fixture.requests) != 1 {
			t.Fatal("generic error caused fallback")
		}
	}
	for _, address := range []string{"0.0.0.0:3000", "[::1]:3000", "127.0.0.1:80", "localhost:3000", "127.0.0.1:3001"} {
		listener := &endpointListenerFixture{address: address}
		fixture := &endpointBinderFixture{steps: []endpointBindStep{{listener: listener}}}
		if lease, err := reserveFirstInstallEndpoint(context.Background(), EndpointCandidate{Listen: PreferredManagedListen, Origin: "https://" + PreferredManagedListen}, fixture.Bind); lease != nil || err == nil || !listener.closed {
			t.Fatal("substituted retained endpoint accepted")
		}
	}
}

func TestFirstEndpointLeaseHandlesActualProbeRaceWithoutStoppingForeignListener(t *testing.T) {
	foreign, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer foreign.Close()
	candidate := EndpointCandidate{Listen: foreign.Addr().String(), Origin: "https://" + foreign.Addr().String()}
	lease, err := ReserveFirstInstallEndpoint(context.Background(), candidate)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	if lease.Endpoint() == candidate {
		t.Fatal("conflict did not rebuild endpoint")
	}
	if conflicting, err := net.Listen("tcp4", lease.Endpoint().Listen); err == nil {
		_ = conflicting.Close()
		t.Fatal("retained socket could be stolen")
	}
	connection, err := net.Dial("tcp4", foreign.Addr().String())
	if err != nil {
		t.Fatal("foreign socket stopped", err)
	}
	_ = connection.Close()
}

func TestFirstEndpointLeaseRederivesUnpublishedPlanAndRejectsInstalledOrClosedLease(t *testing.T) {
	candidate := EndpointCandidate{Listen: PreferredManagedListen, Origin: "https://" + PreferredManagedListen}
	listener := &endpointListenerFixture{address: "127.0.0.1:41027"}
	fixture := &endpointBinderFixture{steps: []endpointBindStep{{err: syscall.EADDRINUSE}, {listener: listener}}}
	lease, err := reserveFirstInstallEndpoint(context.Background(), candidate, fixture.Bind)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	// Native discovery fixtures live in the Unix-only test file.
	preview := SetupPreview{Plan: Plan{Version: ModelVersion, PlanID: "install-v1.11111111111111111111111111111111", Runtime: testRuntime(),
		CreatedAt: testNow(), ExpiresAt: testNow().Add(MaxInvitationLifetime), Clients: []Client{}, Effects: []PlannedEffect{{Kind: EffectPrivateState}}},
		Discovery: Discovery{App: PackageDiscovery{Present: true}, Excel: PackageDiscovery{Present: true}, Clients: []ClientDiscovery{}}}
	preview.Plan.Runtime.Generation = 1
	// Explicit internal fixture seal; an externally decoded preview cannot set it.
	preview.locallyDerived, preview.previewDigest = true, setupPreviewDigest(preview)
	after, err := RebindUnpublishedPreview(preview, lease, testNow())
	if err != nil || after.Plan.Runtime.Listen != listener.address || after.Plan.Runtime.Origin != lease.Endpoint().Origin || after.Plan.Runtime.InstallationID != preview.Plan.Runtime.InstallationID || preview.Plan.Runtime.Listen == listener.address || !reflect.DeepEqual(after.Plan.Clients, preview.Plan.Clients) {
		t.Fatal("unpublished plan did not retain its scope", err)
	}
	preview.Discovery.snapshot = &Snapshot{}
	if _, err := RebindUnpublishedPreview(preview, lease, testNow()); err == nil {
		t.Fatal("installed preview rebound")
	}
	preview.Discovery.snapshot = nil
	_ = lease.Close()
	if _, err := RebindUnpublishedPreview(preview, lease, testNow()); err == nil {
		t.Fatal("closed lease used")
	}
}
