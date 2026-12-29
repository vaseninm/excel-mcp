//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestResourceRepairSequenceCrashHelper(t *testing.T) {
	mode := os.Getenv("EXCEL_RESOURCE_SEQUENCE_FIXTURE_MODE")
	if mode == "" {
		return
	}
	if mode != "exit-between-steps" && mode != "fresh-ownership" {
		t.Fatal("unknown fixture mode")
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_RESOURCE_SEQUENCE_FIXTURE_UID"))
	if err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339Nano, os.Getenv("EXCEL_RESOURCE_SEQUENCE_FIXTURE_NOW"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, UserID: uid,
		HomeDir: os.Getenv("EXCEL_RESOURCE_SEQUENCE_FIXTURE_HOME"), ConfigDir: os.Getenv("EXCEL_RESOURCE_SEQUENCE_FIXTURE_CONFIG")}
	steps := []SetupResourceRepairRequest{{Operation: "complete-early-service-file", EffectID: serviceFixtureID}}
	if mode == "exit-between-steps" {
		steps = append([]SetupResourceRepairRequest{{Operation: "classify-file", EffectID: serviceFixtureID}}, steps...)
	}
	env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return now }}}
	session, preview, err := BeginSetupMaintenance(context.Background(), env,
		SetupMaintenanceRequest{Version: ModelVersion, RepairSequence: &SetupResourceRepairSequence{Steps: steps}}, "repair")
	if err != nil {
		t.Fatal("fresh public sequence preview", err)
	}
	defer session.Close()
	result, err := session.ApplyResource(context.Background(), resourceEffectChoice(preview))
	if err != nil || result.Complete || result.ResourceSequence == nil {
		t.Fatal("fresh public sequence outcome", err)
	}
	if mode == "exit-between-steps" {
		if result.ResourcePreview == nil || result.ResourcePreview.Operation != "complete-early-service-file" ||
			result.ResourceSequence.Step != 2 || result.ResourceSequence.SequenceComplete ||
			len(result.ResourceSequence.Outcomes) != 1 || result.ResourceSequence.Outcomes[0].Outcome != EffectCommitted {
			t.Fatal("dependent ownership proceeded without its fresh consent")
		}
		// The second opaque child and its OS lock die with this process. No
		// serialized approval is passed to the independently approved next child.
		os.Exit(152)
	}
	if !result.ResourceSequence.SequenceComplete || result.ResourceOutcome == nil || !result.ResourceOutcome.FileCommitted || result.ResourceOutcome.OwnershipPending {
		t.Fatal("fresh ownership did not finish")
	}
}

func TestResourceRepairSequenceProcessExitRequiresFreshOwnershipWithoutNativeReplay(t *testing.T) {
	state, before, _, now := recordedFileOutcomeFixture(t, "service", true)
	if os.Mkdir(path.Join(before.Runtime.StateDir, "auth"), 0700) != nil {
		t.Fatal("fixture auth parent")
	}
	writeFixture(t, path.Join(before.Runtime.StateDir, "auth/retained-owner"), []byte("retained opaque fixture, no key regeneration"))
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("unlock fixture")
	}
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	agent, _ := ManagedLaunchAgent(before.Runtime, platform)
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"exit-between-steps", "fresh-ownership"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		command := exec.CommandContext(ctx, binary, "-test.run=^TestResourceRepairSequenceCrashHelper$")
		command.Env = []string{"EXCEL_RESOURCE_SEQUENCE_FIXTURE_MODE=" + mode,
			"EXCEL_RESOURCE_SEQUENCE_FIXTURE_UID=" + strconv.Itoa(platform.UserID),
			"EXCEL_RESOURCE_SEQUENCE_FIXTURE_HOME=" + platform.HomeDir,
			"EXCEL_RESOURCE_SEQUENCE_FIXTURE_CONFIG=" + platform.ConfigDir,
			"EXCEL_RESOURCE_SEQUENCE_FIXTURE_NOW=" + now.Format(time.RFC3339Nano), "GORACE=atexit_sleep_ms=0"}
		output, err := command.CombinedOutput()
		cancel()
		if mode == "exit-between-steps" {
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != 152 {
				t.Fatalf("fixture exit: %v %s", err, output)
			}
		} else if err != nil {
			t.Fatalf("fresh fixture ownership: %v %s", err, output)
		}
		loaded, err := OpenPrivateState(platform, nil, false)
		if err != nil {
			t.Fatal("child retained lock", err)
		}
		current, err := loaded.Load()
		if err != nil {
			t.Fatal(err)
		}
		wantGeneration := before.Runtime.Generation
		if mode == "fresh-ownership" {
			wantGeneration++
		}
		if current.Runtime.Generation != wantGeneration || current.Runtime.Listen != before.Runtime.Listen || current.Runtime.TLS != before.Runtime.TLS {
			t.Fatal("partial result changed installation scope")
		}
		serviceOwned := false
		for _, resource := range current.Installation.Resources {
			serviceOwned = serviceOwned || resource.Kind == ResourceService
		}
		if serviceOwned != (mode == "fresh-ownership") {
			t.Fatal("classification/approval confused with ownership")
		}
		if loaded.Close() != nil {
			t.Fatal("parent unlock")
		}
		after := maintenanceFixtureTree(t, platform.HomeDir)
		if len(after) != len(prior) {
			t.Fatal("child initialized bootstrap/keys or added external resources")
		}
		for name, node := range prior {
			if name == path.Join(before.Runtime.StateDir, "setup", journalFile) || mode == "fresh-ownership" &&
				(name == path.Join(before.Runtime.StateDir, runtimeFile) || name == path.Join(before.Runtime.StateDir, installationFile) || name == path.Join(before.Runtime.StateDir, initialPublicationFile)) {
				continue
			}
			got := after[name]
			if got.info == nil || !os.SameFile(node.info, got.info) || got.info.Mode() != node.info.Mode() || !bytes.Equal(node.data, got.data) {
				t.Fatal("child replayed native resource or changed authority", name)
			}
		}
		if !os.SameFile(prior[agent.Path].info, after[agent.Path].info) {
			t.Fatal("service file was rewritten")
		}
	}
}
