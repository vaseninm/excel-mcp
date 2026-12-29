//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"sync/atomic"
	"testing"
	"time"
)

func ownedInitialServiceFixture(t *testing.T, renew bool) (Platform, Snapshot, anchorServiceBoundary) {
	t.Helper()
	initial := time.Now().UTC()
	if renew {
		initial = initial.Add(-26 * 24 * time.Hour)
	}
	platform, state, before, _, trust, _ := uninstallTrustFixtureAt(t, initial, true)
	agent, err := ManagedLaunchAgent(before.Runtime, platform)
	if err != nil || os.MkdirAll(path.Dir(agent.Path), 0700) != nil {
		t.Fatal("fixture plist", err)
	}
	plist, _ := LaunchAgentPlist(agent)
	writeFixture(t, agent.Path, plist)
	files, _ := NewLocalLaunchAgentFiles(before.Runtime, platform)
	file, err := files.Read(agent)
	if err != nil {
		t.Fatal(err)
	}
	config, installation := before.Runtime, before.Installation
	config.Generation++
	installation.Generation, installation.UpdatedAt = config.Generation, initial
	installation.Resources = append(append([]OwnedResource(nil), installation.Resources...), OwnedResource{Kind: ResourceService, Stamp: ResourceStamp{Path: agent.Path, Identity: file.Proof.Identity, SHA256: file.Proof.SHA256}})
	raw, _ := json.Marshal(config)
	installation.RuntimeSHA256 = contentDigest(raw)
	before, err = state.PublishJournalled(before, config, installation, initial)
	if err != nil {
		t.Fatal(err)
	}
	helper := path.Join(before.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName)
	if os.MkdirAll(path.Dir(helper), 0700) != nil || os.WriteFile(helper, []byte("fixture trust helper, never executed"), 0700) != nil {
		t.Fatal("helper fixture")
	}
	if renew {
		store, err := NewPrivateTLSLeafStore(state)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Renew(time.Now().UTC(), nil); err != nil {
			t.Fatal(err)
		}
		before, err = state.Load()
		if err != nil {
			t.Fatal(err)
		}
	}
	boundary := anchorServiceBoundary{launchd: &firstStartLaunchdFixture{}, run: func(ctx context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
		var request macTrustRequest
		if json.Unmarshal(raw, &request) != nil || applying || request.Action != "observe" || request.Target.Certificate.Path != before.Runtime.TLS.CA || request.Before != nil || request.Consent != nil || request.RemovalConsent != nil {
			t.Fatal("initial owned start expanded authority")
		}
		return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &trust.current})
	}}
	if state.Close() != nil {
		t.Fatal("unlock")
	}
	return platform, before, boundary
}

func TestOwnedInitialRootServiceStartsBeforeBootstrapWithoutNewFirstApproval(t *testing.T) {
	for _, renew := range []bool{false, true} {
		t.Run(map[bool]string{false: "original-leaf", true: "renewed-leaf"}[renew], func(t *testing.T) {
			platform, before, native := ownedInitialServiceFixture(t, renew)
			launchd := native.launchd.(*firstStartLaunchdFixture)
			var requests atomic.Int32
			launchd.start = anchorStartLocalRelay(t, platform, before.Runtime, &requests)
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return time.Now().UTC() }}}
			boundary := maintenanceBoundary{resource: resourceRepairFixtureBoundary{launchd: launchd, run: native.run}}
			request := SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "start-owned-anchor"}}
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			session, preview, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary)
			if err != nil || preview.ResourcePreview.Scope != "owned-initial-root-service-cold-start-only" {
				t.Fatal("early owned start preview", err)
			}
			defer session.Close()
			assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
			result, err := session.ApplyResource(context.Background(), resourceTypedChoice(t, preview))
			if err != nil || result.Complete || !result.ResourceOutcome.ServiceCommitted || !result.ResourceOutcome.ServiceReady || !result.ResourceOutcome.ListenerConsumed || launchd.bootstraps != 1 || requests.Load() == 0 {
				t.Fatal("early owned start", err)
			}
			if _, err := os.Stat(path.Join(before.Runtime.StateDir, "auth/bootstrap")); !os.IsNotExist(err) {
				t.Fatal("service initialized bootstrap")
			}
			state, err := OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			pair, _, err := readInitialPublication(state.directory, platform)
			if err != nil {
				t.Fatal(err)
			}
			names, err := ownedTLSRecoveryNames(state, pair)
			if err != nil || !names[ownedAnchorListenerName(before.Runtime)] {
				t.Fatal("early listener recovery proof", err)
			}
			state.Close()
			if listener, err := ReceiveManagedListener(context.Background(), platform, nil, before.Runtime); listener != nil || err != nil {
				t.Fatal("consumed early FD replay", err)
			}
			if _, _, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary); err == nil || launchd.bootstraps != 1 {
				t.Fatal("early start replay offered")
			}
		})
	}
}
