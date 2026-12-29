//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRecordedServiceOutcomeLostStopReceiptClassifiesWithoutReplay(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "classify", true: "cancel"}[cancel], func(t *testing.T) {
			platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
			fault := &faultServiceJournal{ServiceEffectJournalAccess: journal, fail: 2}
			if _, err := StopJournalledLaunchAgent(context.Background(), snapshot, platform, files, adapter, verifier, fault, serviceEffectID("3"), clock); !errors.Is(err, ErrServiceOutcome) {
				t.Fatal("fixture interruption", err)
			}
			now := clock().Add(time.Minute)
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			session, preview, sha, err := beginRecordedServiceOutcome(context.Background(), platform, serviceEffectID("3"), func() time.Time { return now }, nil, adapter, verifier)
			if err != nil || preview.Outcome != EffectCommitted || adapter.stops != 1 || adapter.bootstraps != 0 {
				t.Fatal("read-only classification preview", err)
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
			choice := maintenanceChildChoice(preview.PlanID, sha)
			if cancel {
				choice.Action, choice.ApproveEffects = "cancel", false
			}
			decision, err := ClassifyApprovedRecordedServiceOutcome(context.Background(), session, choice)
			if err != nil || decision.Phase != EffectCommitted || adapter.stops != 1 || adapter.bootstraps != 0 {
				t.Fatal("classification replayed service", err)
			}
			if cancel {
				assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
			} else {
				loaded, err := journal.Load()
				if err != nil || loaded.Journal.Services[len(loaded.Journal.Services)-1].Phase != EffectCommitted {
					t.Fatal("durable classification", err)
				}
			}
			if _, err := ClassifyApprovedRecordedServiceOutcome(context.Background(), session, choice); err == nil {
				t.Fatal("copied/reused consent")
			}
		})
	}
}

func TestRecordedServiceOutcomeChangedObservationCannotChangeApprovedOutcome(t *testing.T) {
	platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
	fault := &faultServiceJournal{ServiceEffectJournalAccess: journal, fail: 2}
	if _, err := StopJournalledLaunchAgent(context.Background(), snapshot, platform, files, adapter, verifier, fault, serviceEffectID("3"), clock); err == nil {
		t.Fatal("fixture interruption")
	}
	now := clock().Add(time.Minute)
	session, preview, sha, err := beginRecordedServiceOutcome(context.Background(), platform, serviceEffectID("3"), func() time.Time { return now }, nil, adapter, verifier)
	if err != nil {
		t.Fatal(err)
	}
	adapter.observation = ServiceObservation{Loaded: true, ProcessID: 777}
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	if _, err := ClassifyApprovedRecordedServiceOutcome(context.Background(), session, maintenanceChildChoice(preview.PlanID, sha)); err == nil {
		t.Fatal("changed outcome accepted stale consent")
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	if adapter.stops != 1 || adapter.bootstraps != 0 {
		t.Fatal("classification mutated service")
	}
}
