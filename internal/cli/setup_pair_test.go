//go:build darwin || linux

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/setup"
)

func setupPairCLIFixture(t *testing.T) (dependencies, setup.DiscoveryRequest, setup.Snapshot, map[string][]byte) {
	t.Helper()
	deps, request, _ := setupCLIFixture(t)
	environment, _ := deps.setupEnvironment()
	request.AppBundle = strings.TrimSuffix(mustSetupExecutable(t, deps), "/Contents/MacOS/excel-live-mcp")
	preview, err := setup.PreviewSetup(context.Background(), environment, request, nil)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := setup.ReserveFirstInstallEndpoint(context.Background(), setup.EndpointCandidate{Listen: preview.Plan.Runtime.Listen, Origin: preview.Plan.Runtime.Origin})
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	preview, err = setup.RebindUnpublishedPreview(preview, lease, environment.Clock())
	if err != nil {
		t.Fatal(err)
	}
	approval, err := setup.ApproveSetupPreview(preview, environment.Platform, environment.Clock())
	if err != nil {
		t.Fatal(err)
	}
	environment.Random = nil
	first, err := setup.PrepareApprovedFirstInstallation(context.Background(), environment, approval, lease)
	if err != nil {
		t.Fatal(err)
	}
	retained := map[string][]byte{}
	for _, folder := range []string{"auth", "recovery", "tls"} {
		entries, err := os.ReadDir(filepath.Join(first.Snapshot.Runtime.StateDir, folder))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := filepath.Join(first.Snapshot.Runtime.StateDir, folder, entry.Name())
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			retained[name] = data
		}
	}
	registry, err := setup.NewEnrollmentRegistry(setup.PrivateEnrollmentStore{Platform: environment.Platform, Expected: first.Snapshot.Runtime}, first.Snapshot.Runtime, environment.Clock, nil)
	if err != nil || registry.Initialize(context.Background()) != nil {
		t.Fatal("fixture enrollment", err)
	}
	invitation, err := registry.Issue(context.Background(), setup.MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	state, _ := setup.OpenPrivateState(environment.Platform, nil, false)
	defer state.Close()
	files, _ := setup.NewLocalManifestFiles(first.Snapshot.Runtime, environment.Platform)
	if err := os.MkdirAll(filepath.Dir(files.Target().Path), 0o700); err != nil {
		t.Fatal(err)
	}
	id := "effect-v1.123456789abcdef0123456789abcde82"
	checkpoints, err := setup.NewJournalledManifestCheckpoints(state, files.Target(), id, environment.Clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Install(context.Background(), first.Snapshot, invitation, environment.Clock, checkpoints); err != nil {
		t.Fatal(err)
	}
	before, err := setup.PublishCommittedFileResources(context.Background(), state, first.Snapshot, []string{id}, setup.ResourceFileEvidence{Manifest: files}, environment.Clock())
	if err != nil || state.Close() != nil {
		t.Fatal(err)
	}
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) { return environment, nil }
	return deps, request, before, retained
}

func mustSetupExecutable(t *testing.T, deps dependencies) string {
	t.Helper()
	filename, err := deps.executable()
	if err != nil {
		t.Fatal(err)
	}
	return filename
}

func TestSetupPairCLIRealSubprocessRequiresItsOwnPreviewAndRetainsKeys(t *testing.T) {
	deps, request, before, retained := setupPairCLIFixture(t)
	environment, _ := deps.setupEnvironment()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestSetupPairSubprocessHelper$")
	child.Env = append(os.Environ(), "EXCEL_MCP_SETUP_PAIR_FIXTURE=child", "EXCEL_MCP_SETUP_PAIR_FIXTURE_ROOT="+environment.Platform.HomeDir)
	var stderr bytes.Buffer
	child.Stderr = &stderr
	input, _ := child.StdinPipe()
	output, _ := child.StdoutPipe()
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = child.Process.Kill() })
	if err := json.NewEncoder(input).Encode(setup.SetupReadRequest{Version: 1, Discovery: request}); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(output)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		t.Fatal("pair preview missing", err)
	}
	var preview setup.SetupPairResponse
	if json.Unmarshal(line, &preview) != nil || preview.Stage != "preview" {
		t.Fatal("invalid pair preview")
	}
	choice := setup.SetupApplyChoice{Version: 1, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256, ApproveEffects: true}
	if json.NewEncoder(input).Encode(choice) != nil || input.Close() != nil {
		t.Fatal("pair approval input failed")
	}
	line, err = reader.ReadBytes('\n')
	if err != nil {
		t.Fatal("pair response missing", err)
	}
	var result setup.SetupPairResponse
	if json.Unmarshal(line, &result) != nil || result.Stage != "invitation-configured" || !result.InvitationIssued || result.InvitationExpiry == nil || strings.Contains(string(line), "bootstrap=") || strings.Contains(string(line), "invitation-v1.") {
		t.Fatal("pair response unsafe/invalid")
	}
	if err := child.Wait(); err != nil || stderr.Len() != 0 {
		t.Fatal("pair child failed", err, stderr.String())
	}
	state, _ := setup.OpenPrivateState(environment.Platform, nil, false)
	after, err := state.Load()
	_ = state.Close()
	if err != nil || after.Runtime.Generation != before.Runtime.Generation+1 || after.Runtime.TLS != before.Runtime.TLS || after.Runtime.Origin != before.Runtime.Origin {
		t.Fatal("pair changed protected runtime", err)
	}
	for name, data := range retained {
		actual, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(actual, data) {
			t.Fatal("pair child rotated keys or certificate", err)
		}
	}
}

func TestSetupPairSubprocessHelper(t *testing.T) {
	if os.Getenv("EXCEL_MCP_SETUP_PAIR_FIXTURE") != "child" {
		return
	}
	base := os.Getenv("EXCEL_MCP_SETUP_PAIR_FIXTURE_ROOT")
	canonical, err := filepath.EvalSymlinks(base)
	if err != nil || canonical != base || base == "" || base == "/" {
		t.Fatal("invalid fixture root")
	}
	deps := defaultDependencies()
	deps.executable = func() (string, error) {
		return filepath.Join(base, "Applications/Excel MCP.app/Contents/MacOS/excel-live-mcp"), nil
	}
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) {
		return setup.DiscoveryEnvironment{Environment: setup.Environment{Platform: setup.Platform{OS: "darwin", Arch: "arm64", HomeDir: base, ConfigDir: base, UserID: os.Getuid()}, Files: setup.LocalReadOnlyFS{}}}, nil
	}
	os.Exit(run(context.Background(), []string{"setup", "pair"}, os.Stdout, os.Stderr, deps))
}

func TestSetupPairCLITwoPhaseCancellationTamperingAndForeignManifest(t *testing.T) {
	for _, mode := range []string{"cancel", "decline", "bad-id", "bad-digest", "unknown-field", "third-frame", "edited-manifest", "cancel-input"} {
		t.Run(mode, func(t *testing.T) {
			deps, request, before, retained := setupPairCLIFixture(t)
			environment, _ := deps.setupEnvironment()
			store := setup.PrivateEnrollmentStore{Platform: environment.Platform, Expected: before.Runtime}
			ledger, _ := store.Load(context.Background())
			input, producer := io.Pipe()
			consumer, output := io.Pipe()
			defer input.Close()
			defer producer.Close()
			defer consumer.Close()
			defer output.Close()
			deps.setupInput = input
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var stderr bytes.Buffer
			done := make(chan int, 1)
			go func() { done <- run(ctx, []string{"setup", "pair"}, output, &stderr, deps); _ = output.Close() }()
			if json.NewEncoder(producer).Encode(setup.SetupReadRequest{Version: 1, Discovery: request}) != nil {
				t.Fatal("request failed")
			}
			reader := bufio.NewReader(consumer)
			line, err := reader.ReadBytes('\n')
			if err != nil {
				t.Fatal("preview missing", err)
			}
			var preview setup.SetupPairResponse
			if json.Unmarshal(line, &preview) != nil || preview.Stage != "preview" {
				t.Fatal("preview invalid")
			}
			choice := setup.SetupApplyChoice{Version: 1, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256, ApproveEffects: true}
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "decline":
				choice.ApproveEffects = false
			case "bad-id":
				choice.PlanID = "install-v1." + strings.Repeat("f", 32)
			case "bad-digest":
				choice.PreviewSHA256 = strings.Repeat("f", 64)
			case "edited-manifest":
				files, _ := setup.NewLocalManifestFiles(before.Runtime, environment.Platform)
				if os.WriteFile(files.Target().Path, []byte("foreign change preserved"), 0o600) != nil {
					t.Fatal("fixture edit")
				}
			case "cancel-input":
				cancel()
			}
			if mode != "cancel-input" {
				raw, _ := json.Marshal(choice)
				if mode == "unknown-field" {
					raw = bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"secret":"DO-NOT-ECHO"`), 1)
				}
				if mode == "third-frame" {
					raw = append(raw, []byte("\n{}")...)
				}
				if _, err := producer.Write(raw); err != nil {
					t.Fatal(err)
				}
			}
			_ = producer.Close()
			line, err = reader.ReadBytes('\n')
			if err != nil {
				t.Fatal("final response missing", err)
			}
			var result setup.SetupPairResponse
			if json.Unmarshal(line, &result) != nil || strings.Contains(string(line), "DO-NOT-ECHO") || result.InvitationIssued {
				t.Fatal("unsafe input issued invitation or leaked")
			}
			code := <-done
			if (mode == "cancel" || mode == "decline") != (code == 0 && result.Stage == "cancelled") || strings.Contains(stderr.String(), "DO-NOT-ECHO") {
				t.Fatal("incorrect approval result", code, result.Stage)
			}
			after, _ := store.Load(context.Background())
			if !reflect.DeepEqual(ledger, after) {
				t.Fatal("invalid input mutated ledger")
			}
			for name, data := range retained {
				actual, err := os.ReadFile(name)
				if err != nil || !bytes.Equal(actual, data) {
					t.Fatal("failed pairing changed protected keys", err)
				}
			}
		})
	}
}
