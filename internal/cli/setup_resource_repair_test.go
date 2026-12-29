//go:build darwin || linux

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"excel-mcp/internal/setup"
)

type repairCLIInterruptedJournal struct {
	setup.ServiceEffectJournalAccess
	calls int
}

func (j *repairCLIInterruptedJournal) Publish(before *setup.FileEffectJournalSnapshot, next setup.FileEffectJournal) (setup.FileEffectJournalSnapshot, error) {
	j.calls++
	if j.calls == 3 {
		return setup.FileEffectJournalSnapshot{}, setup.ErrStateDurability
	}
	return j.ServiceEffectJournalAccess.Publish(before, next)
}

func repairCLIFileFixture(t *testing.T) (dependencies, setup.Snapshot, string) {
	t.Helper()
	deps, before := maintenanceCLIFixture(t)
	env, _ := deps.setupEnvironment()
	if err := os.Mkdir(filepath.Join(env.Platform.HomeDir, "Library"), 0700); err != nil && !os.IsExist(err) {
		t.Fatal("fixture Library", err)
	}
	files, err := setup.NewLocalLaunchAgentFiles(before.Runtime, env.Platform)
	if err != nil || files.PrepareDirectory(func() error { return nil }) != nil {
		t.Fatal("fixture plist directory", err)
	}
	journal, err := setup.NewPrivateServiceEffectJournal(env.Platform, nil, before)
	if err != nil {
		t.Fatal(err)
	}
	id := "effect-v1.123456789abcdef0123456789abcdef1"
	clock := func() time.Time { return time.Now().UTC() }
	if _, err := setup.InstallJournalledLaunchAgent(context.Background(), before, env.Platform, files, &repairCLIInterruptedJournal{ServiceEffectJournalAccess: journal}, id, clock); err == nil {
		t.Fatal("fixture did not interrupt")
	}
	if os.Mkdir(filepath.Join(before.Runtime.StateDir, "auth"), 0700) != nil {
		t.Fatal("fixture auth")
	}
	// This early metadata-only path must not load, change or regenerate keys.
	if os.WriteFile(filepath.Join(before.Runtime.StateDir, "auth/retained-owner"), []byte("opaque existing fixture"), 0600) != nil {
		t.Fatal("fixture retained owner")
	}
	env.Clock = clock
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) { return env, nil }
	return deps, before, id
}

func TestSetupRepairCLIResourceFramesAndFreshSequence(t *testing.T) {
	for _, mode := range []string{"approve", "cancel", "wrong-kind", "wrong-digest", "extra-frame", "sequence"} {
		t.Run(mode, func(t *testing.T) {
			deps, before, id := repairCLIFileFixture(t)
			request := setup.SetupMaintenanceRequest{Version: setup.ModelVersion, Repair: &setup.SetupResourceRepairRequest{Operation: "classify-file", EffectID: id}}
			count := 1
			if mode == "sequence" {
				request.Repair = nil
				request.RepairSequence = &setup.SetupResourceRepairSequence{Steps: []setup.SetupResourceRepairRequest{{Operation: "classify-file", EffectID: id}, {Operation: "complete-early-service-file", EffectID: id}}}
				count = 2
			}
			input, inputWriter := io.Pipe()
			outputReader, output := io.Pipe()
			deps.setupInput = input
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var stderr bytes.Buffer
			complete := make(chan int, 1)
			go func() { complete <- run(ctx, []string{"setup", "repair"}, output, &stderr, deps); output.Close() }()
			if json.NewEncoder(inputWriter).Encode(request) != nil {
				t.Fatal("request frame")
			}
			reader := bufio.NewReader(outputReader)
			var final setup.SetupMaintenanceResponse
			for index := 0; index < count; index++ {
				line, err := reader.ReadBytes('\n')
				var preview setup.SetupMaintenanceResponse
				if err != nil || json.Unmarshal(line, &preview) != nil || preview.ResourcePreview == nil {
					t.Fatal("public CLI resource preview", err, stderr.String())
				}
				choice := setup.SetupResourceRepairChoice{Version: setup.ModelVersion, Kind: "effects", Action: "approve-effects", ApproveEffects: true, PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256}
				switch mode {
				case "cancel":
					choice.Action, choice.ApproveEffects = "cancel", false
				case "wrong-kind":
					choice.Kind, choice.Action, choice.ApproveEffects, choice.ApproveRemoval, choice.NoConcurrentTrustEdits = "ssl-removal", "approve-ssl-removal", false, true, true
				case "wrong-digest":
					choice.PreviewSHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
				}
				if json.NewEncoder(inputWriter).Encode(choice) != nil {
					t.Fatal("choice frame")
				}
				if index == count-1 {
					if mode == "extra-frame" {
						_, _ = io.WriteString(inputWriter, "{\"command\":\"DO-NOT-ECHO\"}\n")
					}
					inputWriter.Close()
				}
			}
			tail, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			if len(tail) != 0 {
				_ = json.Unmarshal(bytes.TrimSpace(tail), &final)
			}
			code := <-complete
			valid := mode == "approve" || mode == "cancel" || mode == "sequence"
			if valid && code != 0 || !valid && code != 1 || bytes.Contains(stderr.Bytes(), []byte("DO-NOT-ECHO")) {
				t.Fatal("CLI decision result", code, stderr.String())
			}
			if mode == "sequence" && (final.ResourceSequence == nil || !final.ResourceSequence.SequenceComplete || final.Complete || len(final.ResourceSequence.Outcomes) != 2) {
				t.Fatal("CLI sequence not completed")
			}
			env, _ := deps.setupEnvironment()
			state, err := setup.OpenPrivateState(env.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			after, err := state.Load()
			state.Close()
			if err != nil || after.Runtime.Listen != before.Runtime.Listen || after.Runtime.TLS != before.Runtime.TLS {
				t.Fatal("repair changed runtime identity", err)
			}
			if _, err := os.Stat(filepath.Join(before.Runtime.StateDir, "auth/bootstrap")); !os.IsNotExist(err) {
				t.Fatal("CLI initialized bootstrap")
			}
		})
	}
}
