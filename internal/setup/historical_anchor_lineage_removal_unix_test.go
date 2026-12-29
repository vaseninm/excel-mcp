//go:build darwin || linux

package setup

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestHistoricalRemovalAfterSecondReplacementAndRenewalTargetsEachProtectedEdge(t *testing.T) {
	platform, selected, startBoundary := ownedLaterServiceFixture(t, true)
	launchd := startBoundary.launchd.(*firstStartLaunchdFixture)
	var requests atomic.Int32
	launchd.start = anchorStartLocalRelay(t, platform, selected.Runtime, &requests)
	start, public, sha, err := beginOwnedSelectedAnchorService(context.Background(), platform, func() time.Time { return time.Now().UTC() }, nil, startBoundary)
	if err != nil {
		t.Fatal(err)
	}
	result, err := StartApprovedSelectedAnchorService(context.Background(), start, anchorStartChoice(public, sha))
	if err != nil || !result.ServiceReady {
		t.Fatal("replacement owner HTTPS", err)
	}
	start.Close()
	current, err := captureHistoricalAnchorTrust(context.Background(), platform, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	firstEdge := current.bundle.Source.Runtime.TLS.AnchorGeneration
	if firstEdge == 0 || firstEdge >= current.bundle.Generation {
		t.Fatal("second-root fixture")
	}
	for index, edge := range []uint64{firstEdge, current.bundle.Generation} {
		facts, err := captureHistoricalAnchorTrustAt(context.Background(), platform, time.Now().UTC(), edge)
		if err != nil || facts.edgeBundle.Generation != edge || facts.newTarget.Fingerprint != current.newTarget.Fingerprint || facts.oldTarget == facts.newTarget {
			t.Fatal("exact old edge derivation", err)
		}
		helper := &historicalRemovalFixtureHelper{review: historicalAnchorReviewHelperFor(t, facts)}
		boundary := maintenanceBoundary{resource: resourceRepairFixtureBoundary{launchd: launchd, run: helper.run}}
		env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return time.Now().UTC() }}}
		request := SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "remove-historical-trust", HistoricalGeneration: edge}}
		session, preview, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary)
		if err != nil {
			t.Fatal("public old edge preview", err)
		}
		removed, err := session.ApplyResource(context.Background(), resourceTypedChoice(t, preview))
		session.Close()
		if err != nil || removed.Complete || !removed.ResourceOutcome.TrustCommitted || helper.calls != 1 || launchd.bootstraps != 1 {
			t.Fatal("old edge removal", err)
		}
		if _, _, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary); err == nil {
			t.Fatal("edge replay offered")
		}
		request.Repair.Operation = "classify-historical-trust"
		fresh, review, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary)
		if err != nil {
			t.Fatal("old edge fresh classification", err)
		}
		classified, err := fresh.ApplyResource(context.Background(), resourceTypedChoice(t, review))
		fresh.Close()
		if err != nil || !classified.ResourceOutcome.TrustCommitted || helper.calls != 1 {
			t.Fatal("old edge classifier replayed", err)
		}
		reportState, err := OpenPrivateState(platform, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		report, err := uninstallHistoricalTrustReview(reportState)
		reportState.Close()
		if err != nil || len(report) != 1-index {
			t.Fatal("native historical ACK was not reflected in uninstall report", err)
		}
	}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	pair, _, err := readInitialPublication(state.directory, platform)
	if err != nil {
		t.Fatal(err)
	}
	names, err := ownedTLSRecoveryNames(state, pair)
	if err != nil || !names[historicalAnchorTrustRemovalName(firstEdge)] || !names[historicalAnchorTrustRemovalName(current.bundle.Generation)] {
		t.Fatal("all historical removal recovery receipts", err)
	}
	before := maintenanceFixtureTree(t, platform.HomeDir)
	if _, _, _, err := nativeHistoricalAnchorEdge(state, pair, pair.Runtime.Generation+100); err == nil {
		t.Fatal("unknown selector adopted")
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, before)
}
