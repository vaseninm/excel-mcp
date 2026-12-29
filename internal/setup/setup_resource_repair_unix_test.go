//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

func resourceEffectChoice(response SetupMaintenanceResponse) SetupResourceRepairChoice {
	return SetupResourceRepairChoice{Version: ModelVersion, Kind: "effects", Action: "approve-effects", PlanID: response.PlanID, PreviewSHA256: response.PreviewSHA256, ApproveEffects: true}
}

func TestSetupResourceRepairPublicPlistScopePreservesCredentialsAndRequiresFreshDecision(t *testing.T) {
	for _, mode := range []string{"approve", "cancel", "wrong-digest", "wrong-kind", "stale-target", "expired"} {
		t.Run(mode, func(t *testing.T) {
			state, before, files, observer, now, _ := missingAgentRepairFixture(t)
			platform := state.platform
			if state.Close() != nil {
				t.Fatal("unlock")
			}
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return *now }}}
			boundary := maintenanceBoundary{service: func(Platform, Snapshot) (LaunchdStopAdapter, error) { return maintenanceStoppedService{observer}, nil }}
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			request := SetupMaintenanceRequest{Version: ModelVersion, Discovery: DiscoveryRequest{AppBundle: before.Runtime.AppBundle}, Repair: &SetupResourceRepairRequest{Operation: "missing-plist"}}
			session, preview, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary)
			if err != nil || preview.ResourcePreview == nil || preview.ResourcePreview.Scope != "missing-owned-plist-only" || preview.Preview != nil {
				t.Fatal("public resource preview", err)
			}
			defer session.Close()
			assertMaintenanceResponseWire(t, preview)
			assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
			raw, _ := json.Marshal(session)
			if bytes.Contains(raw, []byte("native")) || bytes.Contains(raw, []byte("PRIVATE KEY")) {
				t.Fatal("capability leaked")
			}
			choice := resourceEffectChoice(preview)
			// Mutating the display cannot change native scope/path/deadline.
			preview.ResourcePreview.Operation = "remove-historical-trust"
			preview.ResourcePreview.ExpiresAt = preview.ResourcePreview.ExpiresAt.Add(time.Hour)
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "wrong-digest":
				choice.PreviewSHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			case "wrong-kind":
				choice.Kind = "ssl-removal"
				choice.Action = "approve-ssl-removal"
				choice.ApproveEffects = false
				choice.ApproveRemoval = true
				choice.NoConcurrentTrustEdits = true
			case "stale-target":
				writeFixture(t, files.Agent().Path, []byte("preserve external plist"))
			case "expired":
				*now = session.ExpiresAt()
			}
			unchanged := maintenanceFixtureTree(t, platform.HomeDir)
			result, err := session.ApplyResource(context.Background(), choice)
			assertMaintenanceResponseWire(t, result)
			if mode == "approve" {
				if err != nil || result.Complete || result.ResourceOutcome == nil || !result.ResourceOutcome.StepComplete || !result.ResourceOutcome.FileCommitted || result.ResourceOutcome.OwnershipPending || result.ResourceOutcome.ServiceReady {
					t.Fatal("resource result overstated/incomplete", err)
				}
				if observer.value.Loaded {
					t.Fatal("plist repair started job")
				}
			} else if mode == "cancel" {
				if err != nil || result.Stage != "cancelled" {
					t.Fatal(err)
				}
				assertMaintenanceFixtureTree(t, platform.HomeDir, unchanged)
			} else {
				if err == nil {
					t.Fatal("stale/uncorrelated decision accepted")
				}
				assertMaintenanceFixtureTree(t, platform.HomeDir, unchanged)
			}
			if _, err := session.ApplyResource(context.Background(), choice); err == nil {
				t.Fatal("resource child replayed")
			}
		})
	}
}

func TestSetupResourceRepairAllClientAdaptersPreserveUnrelatedSettings(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		t.Run(string(client), func(t *testing.T) {
			state, before, _, target, now, _ := missingClientRepairFixture(t, client, false)
			platform := state.platform
			data, err := os.ReadFile(target.Path)
			if err != nil {
				t.Fatal(err)
			}
			if state.Close() != nil {
				t.Fatal("unlock")
			}
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return *now }}}
			session, preview, err := BeginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "missing-client-entry", Client: client}}, "repair")
			if err != nil {
				t.Fatal("client resource scope", err)
			}
			defer session.Close()
			assertMaintenanceResponseWire(t, preview)
			result, err := session.ApplyResource(context.Background(), resourceEffectChoice(preview))
			assertMaintenanceResponseWire(t, result)
			if err != nil || result.Complete || result.ResourceOutcome == nil || !result.ResourceOutcome.FileCommitted || result.ResourceOutcome.OwnershipPending {
				t.Fatal("client repair", err)
			}
			current, err := os.ReadFile(target.Path)
			if err != nil || bytes.Equal(data, current) {
				t.Fatal("entry not restored", err)
			}
			sha, present, err := discoveryEntry(client, current)
			if err != nil || !present || sha == "" {
				t.Fatal("missing repaired entry", err)
			}
			if client == ClientCodex {
				if !bytes.Contains(data, []byte("new_global = 'DO-NOT-DISPLAY'")) || !bytes.Contains(current, []byte("new_global = 'DO-NOT-DISPLAY'")) {
					t.Fatal("current unrelated TOML lost")
				}
			} else {
				var oldSettings, newSettings map[string]json.RawMessage
				if json.Unmarshal(data, &oldSettings) != nil || json.Unmarshal(current, &newSettings) != nil {
					t.Fatal("invalid fixture JSON")
				}
				delete(oldSettings, "mcpServers")
				delete(newSettings, "mcpServers")
				if !reflect.DeepEqual(oldSettings, newSettings) {
					t.Fatal("current unrelated JSON lost")
				}
			}
			if result.ResourceOutcome.ServiceReady || before.Runtime.Origin == "" {
				t.Fatal("client readiness invented")
			}
		})
	}
}

func TestSetupResourceRepairManifestIssuesFreshInviteWithoutRevokingCredential(t *testing.T) {
	env, before, _, credential, _ := missingManifestRepairFixture(t)
	prior := maintenanceFixtureTree(t, env.Platform.HomeDir)
	session, preview, err := BeginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "missing-manifest"}}, "repair")
	if err != nil {
		t.Fatal("manifest scope", err)
	}
	defer session.Close()
	assertMaintenanceResponseWire(t, preview)
	assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
	result, err := session.ApplyResource(context.Background(), resourceEffectChoice(preview))
	assertMaintenanceResponseWire(t, result)
	if err != nil || result.Complete || result.ResourceOutcome == nil || !result.ResourceOutcome.FileCommitted || !result.ResourceOutcome.InvitationIssued || result.ResourceOutcome.OwnershipPending {
		t.Fatal("manifest repair", err)
	}
	state, err := OpenPrivateState(env.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	current, err := state.Load()
	state.Close()
	if err != nil || current.Runtime.Origin != before.Runtime.Origin {
		t.Fatal("endpoint changed", err)
	}
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: env.Platform, Expected: current.Runtime}, current.Runtime, env.Clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if status, err := registry.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
		t.Fatal("healthy Add-in revoked", status, err)
	}
}

func TestSetupResourceRepairEarlyServiceOwnershipAndInvalidSelectors(t *testing.T) {
	state, before, id, now := earlyRecordedServiceFixture(t)
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("unlock")
	}
	env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return *now }}}
	for _, request := range []SetupResourceRepairRequest{{Operation: "execute", EffectID: id}, {Operation: "missing-plist", Client: ClientCodex}, {Operation: "classify-file"}, {Operation: "missing-client-entry", Client: "foreign"}} {
		prior := maintenanceFixtureTree(t, platform.HomeDir)
		if s, _, err := BeginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, Repair: &request}, "repair"); err == nil || s != nil {
			t.Fatal("arbitrary repair selector accepted")
		}
		assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	}
	session, preview, err := BeginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "complete-early-service-file", EffectID: id}}, "repair")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	assertMaintenanceResponseWire(t, preview)
	result, err := session.ApplyResource(context.Background(), resourceEffectChoice(preview))
	assertMaintenanceResponseWire(t, result)
	if err != nil || result.Complete || result.ResourceOutcome.OwnershipPending {
		t.Fatal("early public metadata scope", err)
	}
	if _, err := os.Stat(path.Join(before.Runtime.StateDir, "auth/bootstrap")); !os.IsNotExist(err) {
		t.Fatal("bootstrap reopened", err)
	}
}
