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
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/setup"
)

func setupApplyCLIFixture(t *testing.T) (dependencies, setup.DiscoveryRequest, setup.Snapshot, map[string][]byte) {
	t.Helper()
	deps, request, base := setupCLIFixture(t)
	environment, err := deps.setupEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(base, "Applications/Codex.app")
	if err := os.MkdirAll(filepath.Join(codex, "Contents"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codex, "Contents/Info.plist"), []byte("fixture metadata"), 0o600); err != nil {
		t.Fatal(err)
	}
	request.Clients, request.CodexBundle = []setup.Client{setup.ClientCodex}, codex
	config := managedCLIConfig().Config
	config.StateDir = filepath.Join(base, "excel-live-mcp")
	config.AppBundle = filepath.Join(base, "Applications/Excel MCP.app")
	config.Executable = filepath.Join(config.AppBundle, "Contents/MacOS/excel-live-mcp")
	config.TLS = setup.TLSPaths{CA: filepath.Join(config.StateDir, "tls/ca.pem"), Certificate: filepath.Join(config.StateDir, "tls/server-chain.pem"), PrivateKey: filepath.Join(config.StateDir, "tls/server-key.pem")}
	state, err := setup.OpenPrivateState(environment.Platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	now := time.Now().UTC()
	before, err := state.InitializeJournalled(config, now)
	if err != nil {
		t.Fatal(err)
	}
	config.Generation++
	installation := before.Installation
	installation.Generation, installation.UpdatedAt = config.Generation, now
	raw, _ := json.Marshal(config)
	hash := sha256.Sum256(raw)
	installation.RuntimeSHA256 = hex.EncodeToString(hash[:])
	agent, _ := setup.ManagedLaunchAgent(config, environment.Platform)
	manifest, _ := setup.ManagedManifest(config, environment.Platform)
	// Configuration-only prerequisite metadata, no real launchd/trust/Excel
	// capability or health claim. Auth/recovery below use actual private stores.
	installation.Resources = []setup.OwnedResource{
		{Kind: setup.ResourceService, Stamp: setup.ResourceStamp{Path: agent.Path, Identity: "fixture:service", SHA256: strings.Repeat("a", 64)}},
		{Kind: setup.ResourceTrust, Stamp: setup.ResourceStamp{Path: config.TLS.CA, Identity: "fixture:trust", SHA256: strings.Repeat("b", 64)}},
		{Kind: setup.ResourceManifest, Stamp: setup.ResourceStamp{Path: manifest.Path, Identity: "fixture:manifest", SHA256: strings.Repeat("c", 64)}},
	}
	before, err = state.PublishJournalled(before, config, installation, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.OpenPairing(auth.PairingConfig{Directory: filepath.Join(config.StateDir, "auth"), Random: bytes.NewReader(bytes.Repeat([]byte{0x3f}, 32))}); err != nil {
		t.Fatal(err)
	}
	keyring, err := auth.InitializeKeyring(auth.KeyringConfig{Directory: filepath.Join(config.StateDir, "recovery")})
	if err != nil {
		t.Fatal(err)
	}
	keyring.Close()
	retained := map[string][]byte{}
	for _, folder := range []string{"auth", "recovery"} {
		directory := filepath.Join(config.StateDir, folder)
		entries, err := os.ReadDir(directory)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				t.Fatal("unexpected fixture nested key directory")
			}
			name := filepath.Join(directory, entry.Name())
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			retained[name] = data
		}
	}
	entropy := make([]byte, 128)
	for i := range entropy {
		entropy[i] = byte(i + 1)
	}
	environment.Random = bytes.NewReader(entropy)
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) { return environment, nil }
	return deps, request, before, retained
}

func TestSetupApplyCLIRealSubprocessKeepsApprovalBoundToChildAndRetainsKeys(t *testing.T) {
	deps, request, before, retained := setupApplyCLIFixture(t)
	environment, _ := deps.setupEnvironment()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestSetupApplySubprocessHelper$")
	// Public fixture location only, no secret/plan/auth data in argv or env.
	child.Env = append(os.Environ(), "EXCEL_MCP_SETUP_APPLY_FIXTURE=child", "EXCEL_MCP_SETUP_APPLY_FIXTURE_ROOT="+environment.Platform.HomeDir)
	var stderr bytes.Buffer
	child.Stderr = &stderr
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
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
		t.Fatal("subprocess preview", err)
	}
	var preview setup.SetupApplyResponse
	if err := json.Unmarshal(line, &preview); err != nil || preview.Stage != "preview" {
		t.Fatal("subprocess native preview", err)
	}
	choice := setup.SetupApplyChoice{Version: 1, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256, ApproveEffects: true}
	if err := json.NewEncoder(input).Encode(choice); err != nil {
		t.Fatal(err)
	}
	_ = input.Close()
	line, err = reader.ReadBytes('\n')
	if err != nil {
		t.Fatal("subprocess result", err)
	}
	var response setup.SetupApplyResponse
	if err := json.Unmarshal(line, &response); err != nil || response.Stage != "clients-configured" || response.Report == nil {
		t.Fatal("subprocess result invalid", err)
	}
	if err := child.Wait(); err != nil || stderr.Len() != 0 {
		t.Fatal("subprocess failed", err)
	}
	for name, data := range retained {
		actual, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(actual, data) {
			t.Fatal("subprocess rotated protected keys")
		}
	}
	state, err := setup.OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := state.Load()
	_ = state.Close()
	if after.Runtime.TLS != before.Runtime.TLS || !reflect.DeepEqual(after.Installation.Resources[:3], before.Installation.Resources) || after.Runtime.Generation != before.Runtime.Generation+1 {
		t.Fatal("subprocess changed prerequisite authority")
	}
}

func TestSetupApplySubprocessHelper(t *testing.T) {
	if os.Getenv("EXCEL_MCP_SETUP_APPLY_FIXTURE") != "child" {
		return
	}
	base := os.Getenv("EXCEL_MCP_SETUP_APPLY_FIXTURE_ROOT")
	canonical, err := filepath.EvalSymlinks(base)
	if err != nil || canonical != base || base == "" || base == "/" {
		t.Fatal("invalid fixture root")
	}
	deps := defaultDependencies()
	deps.executable = func() (string, error) {
		return filepath.Join(base, "Applications/Excel MCP.app/Contents/MacOS/excel-live-mcp"), nil
	}
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) {
		return setup.DiscoveryEnvironment{Environment: setup.Environment{Platform: setup.Platform{OS: "darwin", Arch: "arm64", HomeDir: base, ConfigDir: base, UserID: os.Getuid()}, Files: setup.LocalReadOnlyFS{}, Clock: func() time.Time { return time.Now().UTC() }}}, nil
	}
	code := run(context.Background(), []string{"setup", "apply"}, os.Stdout, os.Stderr, deps)
	os.Exit(code)
}

func TestSetupApplyCLIInvalidFirstFramesAndPreviewOutputFailureDoNotWrite(t *testing.T) {
	for _, failure := range []string{"unknown-field", "case-alias", "duplicate-key", "over-limit", "no-newline", "writer-failed"} {
		t.Run(failure, func(t *testing.T) {
			deps, request, before, _ := setupApplyCLIFixture(t)
			raw, _ := json.Marshal(setup.SetupReadRequest{Version: 1, Discovery: request})
			switch failure {
			case "unknown-field":
				raw = bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"secret":"DO-NOT-ECHO"`), 1)
			case "case-alias":
				raw = bytes.Replace(raw, []byte(`"version":`), []byte(`"Version":`), 1)
			case "duplicate-key":
				raw = bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1)
			case "over-limit":
				raw = bytes.Repeat([]byte{'x'}, setup.MaxDocumentBytes+1)
			}
			if failure != "no-newline" {
				raw = append(raw, '\n')
			}
			deps.setupInput = io.NopCloser(bytes.NewReader(raw))
			var stdout, stderr bytes.Buffer
			var writer io.Writer = &stdout
			if failure == "writer-failed" {
				writer = setupFailingOutput{}
			}
			code := run(context.Background(), []string{"setup", "apply"}, writer, &stderr, deps)
			if code == 0 || strings.Contains(stderr.String(), "DO-NOT-ECHO") || bytes.Contains(stdout.Bytes(), []byte("DO-NOT-ECHO")) {
				t.Fatal("bad first frame/output accepted or echoed", code)
			}
			environment, _ := deps.setupEnvironment()
			state, err := setup.OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			after, _ := state.Load()
			_ = state.Close()
			if !reflect.DeepEqual(before, after) {
				t.Fatal("first frame/output failure mutated installation")
			}
			if _, err := os.Lstat(filepath.Join(environment.Platform.HomeDir, ".codex")); !os.IsNotExist(err) {
				t.Fatal("preview output failure created profile directory")
			}
		})
	}
}

type setupFailingOutput struct{}

func (setupFailingOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestSetupApplyCLITwoPhaseOwnerChoiceConfiguresOnlyApprovedProfile(t *testing.T) {
	for _, choiceMode := range []string{"approve", "cancel", "decline", "bad-id", "bad-digest", "unknown-field", "extra-frame", "changed-before-image", "cancel-input"} {
		t.Run(choiceMode, func(t *testing.T) {
			deps, request, before, retained := setupApplyCLIFixture(t)
			input, producer := io.Pipe()
			output, consumer := io.Pipe()
			defer input.Close()
			defer producer.Close()
			defer output.Close()
			defer consumer.Close()
			deps.setupInput = input
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var stderr bytes.Buffer
			done := make(chan int, 1)
			go func() {
				code := run(ctx, []string{"setup", "apply"}, consumer, &stderr, deps)
				_ = consumer.Close()
				done <- code
			}()
			if err := json.NewEncoder(producer).Encode(setup.SetupReadRequest{Version: 1, Discovery: request}); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(output)
			line, err := reader.ReadBytes('\n')
			if err != nil {
				t.Fatal("preview missing", err)
			}
			var preview setup.SetupApplyResponse
			if err := json.Unmarshal(line, &preview); err != nil || preview.Stage != "preview" || preview.Preview == nil || len(preview.Preview.Discovery.Clients) != 1 || !preview.Preview.Discovery.Clients[0].NeedsDirectory {
				t.Fatal("bad native preview", err)
			}
			target := filepath.Join(filepath.Dir(before.Runtime.StateDir), ".codex/config.toml")
			if _, err := os.Lstat(filepath.Dir(target)); !os.IsNotExist(err) {
				t.Fatal("preview mkdir before consent")
			}
			choice := setup.SetupApplyChoice{Version: 1, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256, ApproveEffects: true}
			switch choiceMode {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "decline":
				choice.ApproveEffects = false
			case "bad-id":
				choice.PlanID = "install-v1." + strings.Repeat("f", 32)
			case "bad-digest":
				choice.PreviewSHA256 = strings.Repeat("f", 64)
			case "changed-before-image":
				if err := os.Mkdir(filepath.Dir(target), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte("# external preserved\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "cancel-input":
				cancel()
			}
			if choiceMode != "cancel-input" {
				raw, _ := json.Marshal(choice)
				if choiceMode == "unknown-field" {
					raw = bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"secret":"DO-NOT-ECHO"`), 1)
				}
				if choiceMode == "extra-frame" {
					raw = append(append(raw, '\n'), raw...)
				}
				if _, err := producer.Write(append(raw, '\n')); err != nil {
					t.Fatal(err)
				}
				_ = producer.Close()
			}
			line, err = reader.ReadBytes('\n')
			if err != nil {
				t.Fatal("terminal response missing", err)
			}
			var final setup.SetupApplyResponse
			if err := json.Unmarshal(line, &final); err != nil || bytes.Contains(line, []byte("DO-NOT-ECHO")) {
				t.Fatal("terminal JSON", err)
			}
			code := <-done
			if choiceMode == "approve" {
				if code != 0 || final.Stage != "clients-configured" || final.Report == nil || final.PreparedDirectories != 1 || len(final.Changed) != 1 || stderr.Len() != 0 {
					t.Fatal("approved phase failed", code, stderr.String())
				}
				for _, check := range final.Report.Checks {
					if check.State == setup.StateVerified || check.Evidence != setup.EvidenceNone && check.Evidence != setup.EvidenceConfiguration {
						t.Fatal("CLI fabricated live evidence")
					}
				}
				data, err := os.ReadFile(target)
				if err != nil || !bytes.Contains(data, []byte("mcp_servers.excel-live-mcp")) {
					t.Fatal("managed config absent", err)
				}
			} else {
				if choiceMode == "cancel" || choiceMode == "decline" {
					if code != 0 || final.Stage != "cancelled" || stderr.Len() != 0 {
						t.Fatal("cancel not clean", code)
					}
				} else if code != 1 || final.Stage != "failed" || strings.Contains(stderr.String(), "DO-NOT-ECHO") {
					t.Fatal("invalid approval accepted/echoed", code)
				}
				if choiceMode == "changed-before-image" {
					data, _ := os.ReadFile(target)
					if string(data) != "# external preserved\n" {
						t.Fatal("foreign config clobbered")
					}
				} else if _, err := os.Lstat(filepath.Dir(target)); !os.IsNotExist(err) {
					t.Fatal("unapproved directory created")
				}
			}
			for name, data := range retained {
				actual, err := os.ReadFile(name)
				if err != nil || !bytes.Equal(actual, data) {
					t.Fatal("apply reset pairing/recovery")
				}
				if bytes.Contains(line, data) && len(data) > 0 {
					t.Fatal("private store leaked in terminal response")
				}
			}
			environment, _ := deps.setupEnvironment()
			state, err := setup.OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			after, _ := state.Load()
			_ = state.Close()
			if choiceMode == "approve" {
				if after.Runtime.TLS != before.Runtime.TLS || !reflect.DeepEqual(after.Installation.Resources[:3], before.Installation.Resources) {
					t.Fatal("unrelated prerequisite changed")
				}
			} else if !reflect.DeepEqual(after, before) {
				t.Fatal("refusal changed private installation")
			}
		})
	}
}
