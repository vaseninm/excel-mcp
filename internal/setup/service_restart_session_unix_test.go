//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func TestServiceRestartChoiceIsDistinctFromOtherApprovals(t *testing.T) {
	choice := SetupResourceRepairChoice{Version: 1, Kind: "service-restart", Action: "restart-service", PlanID: "install-v1.aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", PreviewSHA256: strings.Repeat("b", 64), ApproveRestart: true}
	if choice.Validate() != nil {
		t.Fatal("restart rejected")
	}
	for _, kind := range []string{"effects", "service", "ssl", "anchor-selection"} {
		bad := choice
		bad.Kind = kind
		if bad.Validate() == nil {
			t.Fatal("cross-scope approval", kind)
		}
	}
	choice.ApproveEffects = true
	if choice.Validate() == nil {
		t.Fatal("mixed approval")
	}
}

func TestServiceRestartPreviewRejectsChangedProcessExpiryAndRepeatedChoice(t *testing.T) {
	for _, mode := range []string{"restart", "cancel", "changed process", "expired", "lost stop"} {
		t.Run(mode, func(t *testing.T) {
			platform, _, _, _, clock, adapter, verifier := runningServiceStopFixture(t)
			now := clock()
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return now }, Random: rand.Reader}}
			boundary := maintenanceBoundary{resource: resourceRepairFixtureBoundary{launchd: adapter, verifier: verifier}}
			request := SetupMaintenanceRequest{Version: 1, Discovery: DiscoveryRequest{Clients: []Client{}}, Repair: &SetupResourceRepairRequest{Operation: "restart-service"}}
			session, response, err := beginSetupMaintenance(context.Background(), env, request, "repair", boundary)
			if err != nil {
				t.Fatal("preview", err)
			}
			defer session.Close()
			if adapter.stops != 0 || adapter.bootstraps != 0 {
				t.Fatal("preview mutated service")
			}
			if err := WriteSetupMaintenanceResponse(&bytes.Buffer{}, response); err != nil {
				t.Fatal("preview cannot cross IPC", err)
			}
			choice := SetupResourceRepairChoice{Version: 1, Kind: "service-restart", Action: "restart-service", ApproveRestart: true, PlanID: response.PlanID, PreviewSHA256: response.PreviewSHA256}
			switch mode {
			case "cancel":
				choice.Action = "cancel"
				choice.ApproveRestart = false
			case "changed process":
				adapter.observation.ProcessID++
			case "expired":
				now = now.Add(16 * time.Minute)
			case "lost stop":
				adapter.stopErr = ErrServiceOutcome
			}
			result, err := session.ApplyResource(context.Background(), choice)
			if writeErr := WriteSetupMaintenanceResponse(&bytes.Buffer{}, result); writeErr != nil {
				t.Fatal("outcome cannot cross IPC", mode, writeErr)
			}
			if mode == "restart" {
				if err != nil || result.ResourceOutcome == nil || !result.ResourceOutcome.ServiceReady || adapter.stops != 1 || adapter.bootstraps != 1 {
					t.Fatal("restart", result, err)
				}
			} else if mode == "cancel" {
				if err != nil || result.Stage != "cancelled" || adapter.stops != 0 {
					t.Fatal("cancel", err)
				}
			} else if err == nil || adapter.bootstraps != 0 || mode != "lost stop" && adapter.stops != 0 {
				t.Fatal("unsafe effect", mode, err)
			}
			if _, err = session.ApplyResource(context.Background(), choice); err == nil {
				t.Fatal("choice replay")
			}
		})
	}
}
