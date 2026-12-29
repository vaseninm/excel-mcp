//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"
)

func resourceTypedChoice(t *testing.T, response SetupMaintenanceResponse) SetupResourceRepairChoice {
	t.Helper()
	assertMaintenanceResponseWire(t, response)
	choice := resourceEffectChoice(response)
	choice.Kind = response.ResourcePreview.ChoiceKind
	var details struct {
		Fingerprint         string `json:"fingerprint"`
		SelectedFingerprint string `json:"selected_fingerprint"`
		SSL                 struct {
			Fingerprint string `json:"fingerprint"`
		} `json:"ssl"`
	}
	if json.Unmarshal(response.ResourcePreview.Details, &details) != nil {
		t.Fatal("preview projection")
	}
	choice.ApproveEffects = false
	switch choice.Kind {
	case "effects":
		choice.ApproveEffects = true
	case "anchor-selection":
		choice.Action, choice.Fingerprint, choice.ApproveSelection = "select-anchor", details.SelectedFingerprint, true
	case "service":
		choice.Action, choice.Fingerprint, choice.ApproveStart = "start-service", details.Fingerprint, true
	case "ssl":
		choice.Action, choice.Fingerprint, choice.ApproveSSL, choice.NoConcurrentTrustEdits = "approve-ssl", details.SSL.Fingerprint, true, true
	case "ssl-removal":
		choice.Action, choice.ApproveRemoval, choice.NoConcurrentTrustEdits = "approve-ssl-removal", true, true
	default:
		t.Fatal("unknown choice")
	}
	if choice.Validate() != nil {
		t.Fatal("invalid projected choice", choice.Kind)
	}
	return choice
}

func TestPublicResourceSequenceSelectsAnchorThenSeparatelyStartsActualOwnerRelay(t *testing.T) {
	state, _, oldSession, _, _, _, _, _ := anchorSelectionFixtureAt(t, time.Now().UTC().Add(-365*24*time.Hour-2*time.Minute), true)
	platform := state.platform
	run := oldSession.native.observer.run
	if oldSession.Close() != nil || state.Close() != nil {
		t.Fatal("unlock")
	}
	launchd := &firstStartLaunchdFixture{}
	boundary := maintenanceBoundary{resource: resourceRepairFixtureBoundary{launchd: launchd, run: run}}
	env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return time.Now().UTC() }}}
	request := SetupMaintenanceRequest{Version: ModelVersion, RepairSequence: &SetupResourceRepairSequence{Steps: []SetupResourceRepairRequest{{Operation: "select-anchor"}, {Operation: "start-owned-anchor"}}}}
	session, first, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary)
	if err != nil {
		t.Fatal("public TLS sequence", err)
	}
	defer session.Close()
	next, err := session.ApplyResource(context.Background(), resourceTypedChoice(t, first))
	if err != nil || next.ResourcePreview == nil || next.ResourcePreview.Operation != "start-owned-anchor" || next.Complete {
		t.Fatal("separate fresh start", err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	selected, err := state.Load()
	if err != nil || state.Close() != nil {
		t.Fatal("selected config", err)
	}
	var requests atomic.Int32
	launchd.start = anchorStartLocalRelay(t, platform, selected.Runtime, &requests)
	final, err := session.ApplyResource(context.Background(), resourceTypedChoice(t, next))
	assertMaintenanceResponseWire(t, final)
	if err != nil || final.Complete || !final.ResourceSequence.SequenceComplete || len(final.ResourceSequence.Outcomes) != 2 || !final.ResourceOutcome.ServiceReady || !final.ResourceOutcome.ServiceCommitted || !final.ResourceOutcome.ListenerConsumed || launchd.bootstraps != 1 || requests.Load() == 0 {
		t.Fatal("public owner relay start", err)
	}
}

func TestPublicHistoricalResourceRequiresSeparateRemovalAndLostReplyNeverReplays(t *testing.T) {
	platform, helper, nativeBoundary := historicalRemovalFixture(t)
	helper.lost = true
	boundary := maintenanceBoundary{resource: resourceRepairFixtureBoundary{launchd: nativeBoundary.service.(*firstStartLaunchdFixture), verifier: nativeBoundary.verifier, run: nativeBoundary.run}}
	env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return time.Now().UTC() }}}
	request := SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "remove-historical-trust"}}
	session, preview, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	result, err := session.ApplyResource(context.Background(), resourceTypedChoice(t, preview))
	assertMaintenanceResponseWire(t, result)
	if err == nil || result.Complete || result.ResourceOutcome.TrustCommitted || helper.calls != 1 {
		t.Fatal("lost reply reported complete", err)
	}
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	if _, _, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary); err == nil {
		t.Fatal("recorded removal replay offered")
	}
	request.Repair = &SetupResourceRepairRequest{Operation: "classify-historical-trust"}
	fresh, observed, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary)
	if err != nil {
		t.Fatal("fresh classification", err)
	}
	defer fresh.Close()
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	classified, err := fresh.ApplyResource(context.Background(), resourceTypedChoice(t, observed))
	assertMaintenanceResponseWire(t, classified)
	if err != nil || classified.ResourceOutcome.Outcome != EffectUnknown || classified.ResourceOutcome.TrustCommitted || classified.Complete || helper.calls != 1 {
		t.Fatal("absence invented native ACK/replayed", err)
	}
}
