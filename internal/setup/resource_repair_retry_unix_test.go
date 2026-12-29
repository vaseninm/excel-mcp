//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestResourceRepairFreshAttemptAfterNotAppliedPreservesOriginalReceipts(t *testing.T) {
	for _, kind := range []ResourceKind{ResourceManifest, ResourceService} {
		t.Run(string(kind), func(t *testing.T) {
			ctx := context.Background()
			var state *PrivateState
			var environment DiscoveryEnvironment
			var now *time.Time
			var service *uninstallFilesServiceFixture
			var oldID string
			switch kind {
			case ResourceManifest:
				environment, _, _, _, now = missingManifestRepairFixture(t)
				session, preview, digest := beginMissingManifest(t, environment)
				session.native.checkpoint = func(point string) error {
					if point == "prepared" {
						return errors.New("fixture stop")
					}
					return nil
				}
				if _, err := session.Apply(ctx, maintenanceChildChoice(preview.PlanID, digest)); err == nil {
					t.Fatal("fixture did not stop")
				}
				oldID = session.native.effectID
				var err error
				state, err = OpenPrivateState(environment.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
			case ResourceService:
				state, _, _, service, now, _ = missingAgentRepairFixture(t)
				session, preview, digest := beginMissingAgent(t, state, service, now)
				session.native.checkpoint = func(point string) error {
					if point == "prepared" {
						return errors.New("fixture stop")
					}
					return nil
				}
				if _, err := RepairApprovedMissingLaunchAgent(ctx, state, session, maintenanceChildChoice(preview.PlanID, digest)); err == nil {
					t.Fatal("fixture did not stop")
				}
				oldID = session.native.effectID
			}
			defer state.Close()
			clock := func() time.Time { return *now }
			outcome, preview, digest, err := BeginResourceRepairOutcome(ctx, state, oldID, clock, nil)
			if err != nil || preview.Outcome != EffectNotApplied {
				t.Fatal("not-applied outcome not proven", err)
			}
			if _, err := ClassifyApprovedResourceRepairOutcome(ctx, state, outcome, maintenanceChildChoice(preview.PlanID, digest)); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case ResourceManifest:
				if state.Close() != nil {
					t.Fatal("release manifest fixture")
				}
				fresh, public, hash := beginMissingManifest(t, environment)
				if public.Revision != 2 || fresh.native.effectID == oldID {
					t.Fatal("not-applied attempt advanced revision/reused receipt")
				}
				if result, err := fresh.Apply(ctx, maintenanceChildChoice(public.PlanID, hash)); err != nil || !result.FileCommitted || result.OwnershipPending {
					t.Fatal("fresh manifest attempt failed", err)
				}
				state, err = OpenPrivateState(environment.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Close()
			case ResourceService:
				fresh, public, hash := beginMissingAgent(t, state, service, now)
				if fresh.native.effectID == oldID {
					t.Fatal("not-applied receipt reused")
				}
				if result, err := RepairApprovedMissingLaunchAgent(ctx, state, fresh, maintenanceChildChoice(public.PlanID, hash)); err != nil || !result.FileCommitted || result.OwnershipPending {
					t.Fatal("fresh plist attempt failed", err)
				}
			}
			store, _ := NewPrivateFileEffectJournal(state)
			journal, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, effect := range journal.Journal.Effects {
				if effect.ID == oldID {
					found = effect.Phase == EffectNotApplied && effect.After == nil && effect.Prepared != nil && effect.Repair != nil
				}
			}
			for _, effect := range journal.Journal.Services {
				if effect.ID == oldID {
					found = effect.Phase == EffectNotApplied && effect.AfterFile == nil && effect.Prepared != nil && effect.Repair != nil
				}
			}
			if !found {
				t.Fatal("terminal original native evidence lost")
			}
		})
	}
}
