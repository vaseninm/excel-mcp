//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestFirstEndpointLeaseRederivesAllThreeClientSelectionsBeforePublication(t *testing.T) {
	environment, request, _ := discoveryFixture(t)
	preview, err := PreviewSetup(context.Background(), environment, request, &endpointBinderFixture{steps: []endpointBindStep{{listener: &endpointListenerFixture{address: PreferredManagedListen}}}})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(preview.Plan)
	lease := &EndpointLease{listener: &endpointListenerFixture{address: "127.0.0.1:41028"}, endpoint: EndpointCandidate{Listen: "127.0.0.1:41028", Origin: "https://127.0.0.1:41028"}}
	defer lease.Close()
	replanned, err := RebindUnpublishedPreview(preview, lease, testNow())
	if err != nil || replanned.Plan.Runtime.InstallationID != preview.Plan.Runtime.InstallationID || replanned.Plan.Runtime.Origin != lease.Endpoint().Origin || !reflect.DeepEqual(replanned.Plan.Clients, preview.Plan.Clients) || !reflect.DeepEqual(replanned.Plan.Effects, preview.Plan.Effects) || len(replanned.edits) != 3 {
		t.Fatal("whole unpublished preview drifted", err)
	}
	for _, client := range replanned.Discovery.Clients {
		want, err := discoveryClientEdit(client, replanned.Plan.Runtime)
		if err != nil || !reflect.DeepEqual(want, replanned.edits[client.Client]) {
			t.Fatal("client not rederived", client.Client, err)
		}
	}
	target, err := ManagedManifest(replanned.Plan.Runtime, environment.Platform)
	if err != nil || target.Origin != lease.Endpoint().Origin {
		t.Fatal("dependent manifest uses stale origin", err)
	}
	after, _ := json.Marshal(preview.Plan)
	if string(before) != string(after) {
		t.Fatal("original read-only preview modified")
	}
}
