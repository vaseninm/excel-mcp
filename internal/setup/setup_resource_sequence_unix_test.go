//go:build darwin || linux

package setup

import (
	"context"
	"os"
	"path"
	"strings"
	"testing"
	"time"
)

func TestResourceRepairSequenceFreshOwnershipAfterRecordedClassification(t *testing.T) {
	for _, mode := range []string{"approve", "cancel-first", "cancel-second", "stale-second", "expire-parent"} {
		t.Run(mode, func(t *testing.T) {
			state, before, id, now := recordedFileOutcomeFixture(t, "service", true)
			if os.Mkdir(path.Join(before.Runtime.StateDir, "auth"), 0700) != nil {
				t.Fatal("auth fixture")
			}
			writeFixture(t, path.Join(before.Runtime.StateDir, "auth/retained-owner"), []byte("opaque retained fixture"))
			platform := state.platform
			if state.Close() != nil {
				t.Fatal("unlock")
			}
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return *now }}}
			steps := []SetupResourceRepairRequest{{Operation: "classify-file", EffectID: id}, {Operation: "complete-early-service-file", EffectID: id}}
			session, preview, err := BeginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, RepairSequence: &SetupResourceRepairSequence{Steps: steps}}, "repair")
			if err != nil || preview.ResourceSequence == nil || preview.ResourceSequence.Step != 1 {
				t.Fatal("sequence preview", err)
			}
			defer session.Close()
			assertMaintenanceResponseWire(t, preview)
			// Caller-owned selectors and displays are not future native authority.
			steps[1] = SetupResourceRepairRequest{Operation: "missing-manifest"}
			parentExpiry := session.ExpiresAt()
			first := resourceEffectChoice(preview)
			if mode == "cancel-first" {
				first.Action, first.ApproveEffects = "cancel", false
			}
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			next, err := session.ApplyResource(context.Background(), first)
			assertMaintenanceResponseWire(t, next)
			if mode == "cancel-first" {
				if err != nil || next.Stage != "cancelled" || next.ResourcePreview != nil {
					t.Fatal("cancel continued", err)
				}
				assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
				return
			}
			if err != nil || next.ResourcePreview == nil || next.ResourcePreview.Operation != "complete-early-service-file" || next.ResourceSequence.Step != 2 || len(next.ResourceSequence.Outcomes) != 1 || next.ResourceSequence.Outcomes[0].Outcome != EffectCommitted || session.ExpiresAt() != parentExpiry {
				t.Fatal("fresh second scope", err)
			}
			second := resourceEffectChoice(next)
			if mode == "cancel-second" {
				second.Action, second.ApproveEffects = "cancel", false
			}
			if mode == "stale-second" {
				second = first
			}
			if mode == "expire-parent" {
				*now = parentExpiry
			}
			prior = maintenanceFixtureTree(t, platform.HomeDir)
			final, err := session.ApplyResource(context.Background(), second)
			assertMaintenanceResponseWire(t, final)
			if mode == "approve" {
				if err != nil || final.Complete || !final.ResourceSequence.SequenceComplete || len(final.ResourceSequence.Outcomes) != 2 || !final.ResourceSequence.Outcomes[1].FileCommitted {
					t.Fatal("sequence completion", err)
				}
			} else if mode == "cancel-second" {
				if err != nil || final.Stage != "cancelled" || final.ResourceSequence.SequenceComplete {
					t.Fatal("second cancel", err)
				}
				assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
			} else {
				if err == nil {
					t.Fatal("stale/expired sequence accepted")
				}
				assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
			}
			if _, err := session.ApplyResource(context.Background(), second); err == nil {
				t.Fatal("sequence replay")
			}
			if _, err := os.Stat(path.Join(before.Runtime.StateDir, "auth/bootstrap")); !os.IsNotExist(err) {
				t.Fatal("bootstrap created")
			}
		})
	}
}

func TestResourceRepairSequenceRejectsUnboundedDuplicatesAndReversedDependencies(t *testing.T) {
	for _, steps := range [][]SetupResourceRepairRequest{
		{}, {{Operation: "missing-plist"}, {Operation: "missing-plist"}},
		{{Operation: "start-owned-anchor"}, {Operation: "select-anchor"}},
		{{Operation: "missing-plist"}, {Operation: "missing-launchagents-directory"}},
		{{Operation: "execute"}}, make([]SetupResourceRepairRequest, MaxResourceRepairSteps+1),
	} {
		if (SetupResourceRepairSequence{Steps: steps}).Validate() == nil {
			t.Fatal("unsafe sequence accepted")
		}
	}
	for _, raw := range []string{
		`{"version":1,"discovery":{},"resource_sequence":{"steps":[{"operation":"missing-plist","path":"/foreign"}]}}`,
		`{"version":1,"discovery":{},"resource_repair":{"operation":"missing-plist"},"resource_sequence":{"steps":[{"operation":"missing-plist"}]}}`,
		`{"version":1,"discovery":{},"recovery_policy":"request-erase","resource_sequence":{"steps":[{"operation":"missing-plist"}]}}`,
	} {
		if _, err := ReadSetupMaintenanceRequest(strings.NewReader(raw)); err == nil {
			t.Fatal("sequence extra authority accepted")
		}
	}
}
