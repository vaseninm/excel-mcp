//go:build darwin || linux

package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/setup"
)

func maintenanceCLIFixture(t *testing.T) (dependencies, setup.Snapshot) {
	t.Helper()
	deps, _, root := setupCLIFixture(t)
	env, _ := deps.setupEnvironment()
	env.Random = nil
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) { return env, nil }
	config := managedCLIConfig().Config
	config.StateDir = filepath.Join(root, "excel-live-mcp")
	config.AppBundle = filepath.Join(root, "Applications/Excel MCP.app")
	config.Executable = filepath.Join(config.AppBundle, "Contents/MacOS/excel-live-mcp")
	config.TLS = setup.TLSPaths{CA: filepath.Join(config.StateDir, "tls/ca.pem"), Certificate: filepath.Join(config.StateDir, "tls/server-chain.pem"), PrivateKey: filepath.Join(config.StateDir, "tls/server-key.pem")}
	state, err := setup.OpenPrivateState(env.Platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	now := time.Now().UTC()
	before, err := state.InitializeJournalled(config, now)
	if err != nil {
		t.Fatal(err)
	}
	// A managed installed generation has an authenticated before/history pair.
	// The initial-only recovery gate intentionally rejects later setup folders.
	config.Generation++
	installation := before.Installation
	installation.Generation = config.Generation
	raw, _ := json.Marshal(config)
	hash := sha256.Sum256(raw)
	installation.RuntimeSHA256 = hex.EncodeToString(hash[:])
	before, err = state.PublishJournalled(before, config, installation, now)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := setup.NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Publish(nil, setup.FileEffectJournal{Version: setup.ModelVersion, InstallationID: config.InstallationID, Generation: config.Generation, Sequence: 1, UpdatedAt: now, Effects: []setup.FileEffect{}}); err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	probe, _, err := setup.BeginSetupMaintenance(context.Background(), env, setup.SetupMaintenanceRequest{Version: setup.ModelVersion, Discovery: setup.DiscoveryRequest{AppBundle: config.AppBundle}}, "repair")
	if err != nil {
		t.Fatal("fixture maintenance prerequisite", err)
	}
	probe.Close()
	return deps, before
}

func TestSetupMaintenanceCLIApprovalBoundaryRetainsPrivateState(t *testing.T) {
	for _, action := range []string{"repair", "uninstall"} {
		for _, issue := range []string{"cancel", "wrong-digest", "extra-frame"} {
			t.Run(action+"/"+issue, func(t *testing.T) {
				deps, before := maintenanceCLIFixture(t)
				input, inputWriter := io.Pipe()
				outputReader, output := io.Pipe()
				deps.setupInput = input
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				var stderr bytes.Buffer
				complete := make(chan int, 1)
				go func() {
					code := run(ctx, []string{"setup", action}, output, &stderr, deps)
					output.Close()
					complete <- code
				}()
				if err := json.NewEncoder(inputWriter).Encode(setup.SetupMaintenanceRequest{Version: setup.ModelVersion}); err != nil {
					t.Fatal(err)
				}
				reader := bufio.NewReader(outputReader)
				line, err := reader.ReadBytes('\n')
				var preview setup.SetupMaintenanceResponse
				if err != nil || json.Unmarshal(line, &preview) != nil || preview.Stage != "preview" || preview.Preview.RecoveryPolicy != "retain" {
					t.Fatal("CLI preview", preview.Stage, preview.ErrorCode, err)
				}
				choice := setup.SetupApplyChoice{Version: setup.ModelVersion, Action: "cancel", PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256}
				if issue == "wrong-digest" {
					choice.Action, choice.ApproveEffects, choice.PreviewSHA256 = "approve-effects", true, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
				}
				if err := json.NewEncoder(inputWriter).Encode(choice); err != nil {
					t.Fatal(err)
				}
				if issue == "extra-frame" {
					if _, err := io.WriteString(inputWriter, "{\"action\":\"DO-NOT-ECHO\"}\n"); err != nil {
						t.Fatal(err)
					}
				}
				inputWriter.Close()
				io.ReadAll(reader)
				code := <-complete
				if issue == "cancel" && code != 0 || issue != "cancel" && code != 1 {
					t.Fatal("CLI approval result", code, stderr.String())
				}
				env, _ := deps.setupEnvironment()
				state, err := setup.OpenPrivateState(env.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				after, err := state.Load()
				state.Close()
				if err != nil || !reflect.DeepEqual(after, before) {
					t.Fatal("invalid approval mutated metadata")
				}
				if _, err := os.Stat(filepath.Join(before.Runtime.StateDir, "auth")); !os.IsNotExist(err) {
					t.Fatal("approval created auth/keys")
				}
			})
		}
	}
}

func TestSetupMaintenanceCLIBoundedRequestRejectsExtraAuthority(t *testing.T) {
	deps, _ := maintenanceCLIFixture(t)
	environment := deps.setupEnvironment
	observations := 0
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) {
		observations++
		return environment()
	}
	for _, raw := range []string{
		`{"version":1,"discovery":{},"argv":["DO-NOT-ECHO"]}` + "\n",
		`{"version":1,"discovery":{},"recovery_policy":"erase-everything"}` + "\n",
		`{"version":1,"version":1,"discovery":{}}` + "\n",
		`{"Version":1,"discovery":{}}` + "\n",
		`{"version":2,"discovery":{}}` + "\n",
		`{"version":1,"discovery":{}}`, // A partial frame is not an approval request.
		strings.Repeat(" ", setup.MaxDocumentBytes+1) + "\n",
		"\xff\n",
	} {
		deps.setupInput = io.NopCloser(bytes.NewBufferString(raw))
		var output, stderr bytes.Buffer
		if code := run(context.Background(), []string{"setup", "uninstall"}, &output, &stderr, deps); code != 2 || output.Len() != 0 || bytes.Contains(stderr.Bytes(), []byte("DO-NOT-ECHO")) || observations != 0 {
			t.Fatal("unsafe request", code)
		}
	}
}

type maintenanceShortOutput struct{ calls int }

func (w *maintenanceShortOutput) Write(raw []byte) (int, error) {
	w.calls++
	return len(raw) - 1, nil
}

func TestSetupMaintenanceCLIPreviewShortWriteDoesNotDispatchEffects(t *testing.T) {
	for _, action := range []string{"repair", "uninstall"} {
		t.Run(action, func(t *testing.T) {
			deps, before := maintenanceCLIFixture(t)
			deps.setupInput = io.NopCloser(strings.NewReader(`{"version":1,"discovery":{}}` + "\n"))
			var output maintenanceShortOutput
			var stderr bytes.Buffer
			if code := run(context.Background(), []string{"setup", action}, &output, &stderr, deps); code != 1 || output.calls != 1 {
				t.Fatal("short preview output was accepted", code, output.calls)
			}
			env, _ := deps.setupEnvironment()
			state, err := setup.OpenPrivateState(env.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			after, err := state.Load()
			state.Close()
			if err != nil || !reflect.DeepEqual(after, before) {
				t.Fatal("output failure changed installation")
			}
			if _, err := os.Stat(filepath.Join(before.Runtime.StateDir, "auth")); !os.IsNotExist(err) {
				t.Fatal("output failure initialized auth")
			}
		})
	}
}
