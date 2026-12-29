//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"testing"
	"time"
)

func pendingEnrollmentOutcomeFixture(t *testing.T, point string) DiscoveryEnvironment {
	t.Helper()
	env, _, _, _ := earlyManifestFixture(t, true)
	state, err := OpenPrivateState(env.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := state.Load()
	state.Close()
	if err != nil {
		t.Fatal(err)
	}
	backend := &enrollmentFaultBackend{stage: point}
	store := PrivateEnrollmentStore{Platform: env.Platform, Backend: backend, Expected: before.Runtime}
	registry, err := NewEnrollmentRegistry(store, before.Runtime, env.Clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(context.Background()); err == nil || !backend.fired {
		t.Fatal("publication fault not reached", err)
	}
	return env
}

func TestRecordedEnrollmentOutcomeOnlyAcknowledgesExactPublishedNativeProof(t *testing.T) {
	for _, point := range []string{"intent-after", "prepared-after", "authority-after", "commit-before", "commit-after"} {
		t.Run(point, func(t *testing.T) {
			env := pendingEnrollmentOutcomeFixture(t, point)
			prior := maintenanceFixtureTree(t, env.Platform.HomeDir)
			request := SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "classify-enrollment"}}
			session, preview, err := BeginSetupMaintenance(context.Background(), env, request, "repair")
			if err != nil {
				t.Fatal("public enrollment classifier", err)
			}
			assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
			result, err := session.ApplyResource(context.Background(), resourceEffectChoice(preview))
			session.Close()
			ack := point == "authority-after" || point == "commit-before" || point == "commit-after"
			if ack {
				if err != nil || result.Complete || result.ResourceOutcome.EffectPending || result.ResourceOutcome.Outcome != EffectCommitted || !result.ResourceOutcome.StepComplete {
					t.Fatal("exact native publication not acknowledged", err)
				}
			} else {
				if err == nil || !result.ResourceOutcome.EffectPending || result.ResourceOutcome.Outcome != EffectNotApplied {
					t.Fatal("unpublished authority adopted", err)
				}
				assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
			}
			if result.ResourceOutcome.InvitationIssued || result.ResourceOutcome.ServiceReady || result.ResourceOutcome.FileCommitted {
				t.Fatal("classification expanded scope")
			}
		})
	}
}

func TestRecordedEnrollmentOutcomeCancelExpiryAndInodeSubstitutionNeverReplay(t *testing.T) {
	for _, mode := range []string{"cancel", "expired", "publication-inode", "authority-inode", "digest-only"} {
		t.Run(mode, func(t *testing.T) {
			env := pendingEnrollmentOutcomeFixture(t, "authority-after")
			now := env.Clock()
			env.Clock = func() time.Time { return now }
			session, p, sha, err := beginRecordedEnrollmentOutcome(context.Background(), env)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			choice := maintenanceChildChoice(p.PlanID, sha)
			root := path.Join(env.Platform.ConfigDir, "excel-live-mcp/auth/bootstrap")
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "expired":
				now = p.ExpiresAt
			case "publication-inode":
				repairReplaceFixture(t, path.Join(root, enrollmentPublicationFile))
			case "authority-inode", "digest-only":
				repairReplaceFixture(t, path.Join(root, enrollmentFile))
				if mode == "digest-only" {
					if err := os.Remove(path.Join(root, enrollmentFile) + "-retained-fixture"); err != nil {
						t.Fatal(err)
					}
				}
			}
			prior := maintenanceFixtureTree(t, env.Platform.HomeDir)
			cancelled, _, err := session.Apply(context.Background(), choice)
			if mode == "cancel" {
				if err != nil || !cancelled {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("stale enrollment proof accepted")
			}
			assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
			if mode == "digest-only" {
				fresh, p, sha, err := beginRecordedEnrollmentOutcome(context.Background(), env)
				if err != nil {
					t.Fatal(err)
				}
				_, result, err := fresh.Apply(context.Background(), maintenanceChildChoice(p.PlanID, sha))
				fresh.Close()
				if err == nil || result.Outcome != EffectUnknown || !result.EffectPending {
					t.Fatal("hash-only target manufactured ACK", err)
				}
				assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
			}
		})
	}
}

func TestRecordedEnrollmentActualExitHelper(t *testing.T) {
	if os.Getenv("EXCEL_MCP_ENROLLMENT_CLASSIFY_HELPER") != "1" {
		return
	}
	var platform Platform
	if json.Unmarshal([]byte(os.Getenv("EXCEL_MCP_ENROLLMENT_CLASSIFY_PLATFORM")), &platform) != nil {
		t.Fatal("helper platform")
	}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := state.Load()
	state.Close()
	if err != nil {
		t.Fatal(err)
	}
	point := os.Getenv("EXCEL_MCP_ENROLLMENT_CLASSIFY_EXIT_POINT")
	if point == "" {
		point = "authority-after"
	}
	backend := &enrollmentFaultBackend{stage: point, crash: true}
	store := PrivateEnrollmentStore{Platform: platform, Backend: backend, Expected: before.Runtime}
	registry, err := NewEnrollmentRegistry(store, before.Runtime, func() time.Time { return time.Now().UTC() }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Fatal("child did not exit at native checkpoint")
}

func TestRecordedEnrollmentActualExitFreshProcessMetadataContinuation(t *testing.T) {
	env, _, _, _ := earlyManifestFixture(t, true)
	raw, _ := json.Marshal(env.Platform)
	cmd := exec.Command(os.Args[0], "-test.run=^TestRecordedEnrollmentActualExitHelper$")
	cmd.Env = append(os.Environ(), "EXCEL_MCP_ENROLLMENT_CLASSIFY_HELPER=1", "EXCEL_MCP_ENROLLMENT_CLASSIFY_PLATFORM="+string(raw))
	output, err := cmd.CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 93 {
		t.Fatalf("fixture native exit: %v %s", err, output)
	}
	prior := maintenanceFixtureTree(t, env.Platform.HomeDir)
	session, p, sha, err := beginRecordedEnrollmentOutcome(context.Background(), env)
	if err != nil {
		t.Fatal("fresh process receipt", err)
	}
	assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
	_, result, err := session.Apply(context.Background(), maintenanceChildChoice(p.PlanID, sha))
	session.Close()
	if err != nil || result.Outcome != EffectCommitted || result.EffectPending {
		t.Fatal("fresh native receipt classification", err)
	}
}
