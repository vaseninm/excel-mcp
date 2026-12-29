//go:build darwin || linux

package setup

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestResourceRepairDiscoveryReportsRecordedIDsWithoutAuthorityOrEffects(t *testing.T) {
	env, before, _, _ := maintenanceFixture(t)
	platform := env.Platform
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := store.Load()
	state.Close()
	if err != nil || len(journal.Journal.Effects) == 0 {
		t.Fatal("discovery fixture journal", err)
	}
	id := journal.Journal.Effects[0].ID
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	session, response, err := BeginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "repair")
	if err != nil || response.Preview.Scope != "recorded-uninstall-metadata-only" || response.ResourceReview == nil || !response.ResourceReview.PreserveRecordedState {
		t.Fatal("resource discovery changed legacy scope", err)
	}
	found := false
	for _, selector := range response.ResourceReview.Suggestions {
		if selector.Validate() != nil {
			t.Fatal("invalid suggestion")
		}
		found = found || selector.Operation == "classify-file" && selector.EffectID == id
	}
	if !found || !strings.Contains(response.ResourceReview.NextAction, "Cancel") {
		t.Fatal("no concrete read-only next action")
	}
	response.ResourceReview.Suggestions[0] = SetupResourceRepairRequest{Operation: "remove-historical-trust", HistoricalGeneration: 300}
	result, err := session.Apply(context.Background(), SetupApplyChoice{Version: ModelVersion, Action: "cancel", PlanID: response.PlanID, PreviewSHA256: response.PreviewSHA256}, nil)
	session.Close()
	if err != nil || result.Stage != "cancelled" || before.Runtime.InstallationID == "" {
		t.Fatal("informational selectors became a plan", err)
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
}

func TestResourceRepairMissingOrSubstitutedCALineageHasConcretePreservingReview(t *testing.T) {
	platform, before, _ := ownedLaterServiceFixture(t, true, true)
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	pair, _, err := readInitialPublication(state.directory, platform)
	if err != nil {
		t.Fatal(err)
	}
	review, err := maintenanceResourceReview(state, pair)
	state.Close()
	if err != nil {
		t.Fatal(err)
	}
	edges := map[uint64]bool{}
	for _, selector := range review.Suggestions {
		if selector.Validate() != nil {
			t.Fatal("invalid selector")
		}
		if selector.Operation == "remove-historical-trust" {
			edges[selector.HistoricalGeneration] = true
		}
	}
	if len(edges) != 2 {
		t.Fatal("history discovery omitted an old CA", edges)
	}
	target := before.Runtime.StateDir + "/" + tlsAnchorSelectionFile
	original, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	for _, damage := range []string{"copied-receipt", "missing-receipt"} {
		t.Run(damage, func(t *testing.T) {
			retained := t.TempDir() + "/original-selector"
			if err := os.Rename(target, retained); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if damage == "copied-receipt" {
					if err := os.Remove(target); err != nil {
						t.Error(err)
					}
				}
				if err := os.Rename(retained, target); err != nil {
					t.Error(err)
				}
			}()
			if damage == "copied-receipt" {
				writeFixture(t, target, original)
			}
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform}}
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			s, reviewResponse, err := BeginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "select-anchor"}}, "repair")
			if err == nil || s != nil || reviewResponse.ResourceReview == nil || !strings.Contains(reviewResponse.ResourceReview.NextAction, "predecessor lineage") || !reviewResponse.ResourceReview.PreserveRecordedState {
				t.Fatal("corrupt CA lineage lacks preserving next action", err)
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
		})
	}
}
