//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeLaunchd struct {
	observation   ServiceObservation
	inspected     int
	bootstraps    int
	inspectHook   func(int)
	bootstrapHook func()
	failInspect   bool
	failBootstrap bool
}

func (fake *fakeLaunchd) Inspect(context.Context, LaunchAgent) (ServiceObservation, error) {
	fake.inspected++
	if fake.inspectHook != nil {
		fake.inspectHook(fake.inspected)
	}
	if fake.failInspect {
		return ServiceObservation{}, errors.New("DO-NOT-ECHO")
	}
	return fake.observation, nil
}
func (fake *fakeLaunchd) Bootstrap(context.Context, LaunchAgent) error {
	fake.bootstraps++
	fake.observation = ServiceObservation{Loaded: true, ProcessID: 777}
	if fake.bootstrapHook != nil {
		fake.bootstrapHook()
	}
	if fake.failBootstrap {
		return errors.New("DO-NOT-ECHO")
	}
	return nil
}

type fakeServiceIdentity struct {
	value RelayIdentity
	calls int
	err   error
	hook  func()
}

func (fake *fakeServiceIdentity) Verify(context.Context, RuntimeConfig) (RelayIdentity, error) {
	fake.calls++
	if fake.hook != nil {
		fake.hook()
	}
	return fake.value, fake.err
}
func serviceCheckpoints() ServiceStartCheckpoints {
	return ServiceStartCheckpoints{Intent: func(LaunchAgentStatus) error { return nil }, Commit: func(LaunchAgentStatus) error { return nil }}
}
func fileCheckpoints() AgentFileCheckpoints {
	return AgentFileCheckpoints{Intent: func(LaunchAgent, FileProof) error { return nil }, Prepared: func(LaunchAgent, ClientPreparedFile) error { return nil }, Commit: func(LaunchAgentFile) error { return nil }}
}

func installedAgent(t *testing.T) (Platform, Snapshot, *LocalLaunchAgentFiles, LaunchAgentFile, *fakeLaunchd, *fakeServiceIdentity) {
	t.Helper()
	platform := statePlatform(t)
	config := stateRuntime(platform)
	raw, _ := json.Marshal(config)
	snapshot := Snapshot{Runtime: config, Installation: Installation{Version: ModelVersion, InstallationID: config.InstallationID, Generation: config.Generation, RuntimeSHA256: contentDigest(raw), State: StateConfigured, CreatedAt: testNow(), UpdatedAt: testNow(), Resources: []OwnedResource{}}}
	if err := os.Mkdir(filepath.Join(platform.HomeDir, "Library"), 0o700); err != nil {
		t.Fatal(err)
	}
	files, err := NewLocalLaunchAgentFiles(config, platform)
	if err != nil {
		t.Fatal(err)
	}
	if err := files.PrepareDirectory(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	file, err := files.Install(context.Background(), snapshot, fileCheckpoints())
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Installation.Resources = []OwnedResource{{Kind: ResourceService, Stamp: ResourceStamp{Path: file.Agent.Path, Identity: file.Proof.Identity, SHA256: file.Proof.SHA256}}}
	return platform, snapshot, files, file, &fakeLaunchd{}, &fakeServiceIdentity{value: RelayIdentity{InstallationID: config.InstallationID, Generation: config.Generation, Origin: config.Origin, ProcessID: 777}}
}

func TestLaunchAgentIsSharedEscapedAbsoluteAndCrashOnlyRateBounded(t *testing.T) {
	platform := statePlatform(t)
	platform.HomeDir = filepath.Join(platform.HomeDir, "Профиль & <Mac>")
	platform.ConfigDir = platform.HomeDir
	config := stateRuntime(platform)
	agent, err := ManagedLaunchAgent(config, platform)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := LaunchAgentPlist(agent)
	if err != nil {
		t.Fatal(err)
	}
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	for {
		_, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal("bad plist XML", err)
		}
	}
	for _, expected := range []string{"&amp;", "&lt;Mac&gt;", "<string>serve</string>", "<string>--config</string>", "<key>RunAtLoad</key><true/>", "<key>Crashed</key><true/>", "<integer>30</integer>", "<integer>63</integer>"} {
		if !bytes.Contains(raw, []byte(expected)) {
			t.Fatal("missing policy", expected)
		}
	}
	for _, bad := range []string{"SuccessfulExit", "StartInterval", "PathState", "/bin/sh", "pair-v1.", "--client-name"} {
		if bytes.Contains(raw, []byte(bad)) {
			t.Fatal("unsafe service policy", bad)
		}
	}
	if !bytes.Contains(raw, []byte("<key>GOTRACEBACK</key><string>crash</string>")) || !bytes.Contains(raw, []byte("<key>Core</key><integer>0</integer>")) {
		t.Fatal("Go panic recovery/core suppression missing")
	}
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		command, err := ManagedStdioCommand(config, client)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.Join(command.Args, " "), "serve") {
			t.Fatal("client starts relay")
		}
		second, err := ManagedLaunchAgent(config, platform)
		if err != nil || second != agent {
			t.Fatal("per-client duplicate service")
		}
	}
	advanced := config
	advanced.Generation++
	other, _ := ManagedLaunchAgent(advanced, platform)
	if other != agent {
		t.Fatal("metadata generation duplicated service")
	}
}

func TestStartLaunchAgentCheckpointsAndHealthyMultiClientRerunsAreNoop(t *testing.T) {
	platform, snapshot, files, file, launchd, identity := installedAgent(t)
	var stages []string
	checkpoints := ServiceStartCheckpoints{Intent: func(status LaunchAgentStatus) error {
		if status.Service.Loaded {
			t.Fatal("not absent")
		}
		stages = append(stages, "intent")
		return nil
	}, Commit: func(status LaunchAgentStatus) error {
		if !status.Ready || launchd.bootstraps != 1 {
			t.Fatal("unverified commit")
		}
		stages = append(stages, "commit")
		return nil
	}}
	status, err := StartLaunchAgent(context.Background(), snapshot, platform, files, launchd, identity, checkpoints)
	if err != nil || !status.Ready || launchd.bootstraps != 1 || strings.Join(stages, ",") != "intent,commit" {
		t.Fatal("start", err)
	}
	for range 3 {
		status, err = StartLaunchAgent(context.Background(), snapshot, platform, files, launchd, identity, checkpoints)
		if err != nil || !status.Ready {
			t.Fatal(err)
		}
	}
	after, err := files.Read(file.Agent)
	if err != nil || after.Proof != file.Proof || launchd.bootstraps != 1 || len(stages) != 2 {
		t.Fatal("healthy reinstallation mutated service")
	}
}

func TestLaunchAgentStartWaitsForTLSWithoutRepeatingBootstrap(t *testing.T) {
	platform, snapshot, files, _, launchd, identity := installedAgent(t)
	identity.err = ErrEndpointIdentity
	identity.hook = func() {
		if identity.calls >= 3 {
			identity.err = nil
		}
	}
	status, err := StartLaunchAgent(context.Background(), snapshot, platform, files, launchd, identity, serviceCheckpoints())
	if err != nil || !status.Ready || launchd.bootstraps != 1 || identity.calls < 3 {
		t.Fatal("startup did not wait for TLS or duplicated bootstrap", err)
	}
}

func TestLaunchAgentFailedStartupAndPermanentForeignListenerNeverReplay(t *testing.T) {
	for _, name := range []string{"normal startup error", "never TLS", "never started"} {
		t.Run(name, func(t *testing.T) {
			platform, snapshot, files, _, launchd, identity := installedAgent(t)
			switch name {
			case "normal startup error":
				launchd.bootstrapHook = func() { launchd.observation = ServiceObservation{Loaded: true, LastExitStatus: 2} }
			case "never TLS":
				identity.value.ProcessID++
			case "never started":
				launchd.bootstrapHook = func() { launchd.observation = ServiceObservation{Loaded: true} }
			}
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			start := time.Now()
			status, err := StartLaunchAgent(ctx, snapshot, platform, files, launchd, identity, serviceCheckpoints())
			if err == nil || status.Ready || launchd.bootstraps != 1 || time.Since(start) > time.Second {
				t.Fatal("failed service replayed or claimed ready", err)
			}
			if name == "normal startup error" && !errors.Is(err, ErrServiceRepair) {
				t.Fatal("normal init failure not repair-required", err)
			}
		})
	}
}

func FuzzLaunchdMetadata(f *testing.F) {
	label := "local.excel-live-mcp." + strings.Repeat("a", 32)
	f.Add([]byte("PID\tStatus\tLabel\n123\t0\t" + label + "\n"))
	f.Add([]byte("PID Status Label\n"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		value, err := parseLaunchdList(raw, label)
		if err == nil && !value.valid() {
			t.Fatal("invalid native metadata accepted")
		}
	})
}

func TestLaunchAgentStatusNeverStartsAndRejectsStaleForeignOrUnownedEvidence(t *testing.T) {
	for _, name := range []string{"absent", "stopped", "failed", "foreign pid", "foreign installation", "stale generation", "foreign origin", "TLS failure", "unowned plist", "edited plist", "same bytes replacement", "deleted plist", "PID race", "plist race", "manager failure", "invalid metadata"} {
		t.Run(name, func(t *testing.T) {
			platform, snapshot, files, file, launchd, identity := installedAgent(t)
			launchd.observation = ServiceObservation{Loaded: true, ProcessID: 777}
			switch name {
			case "absent":
				launchd.observation = ServiceObservation{}
			case "stopped":
				launchd.observation.ProcessID = 0
			case "failed":
				launchd.observation.ProcessID = 0
				launchd.observation.LastExitStatus = 2
			case "foreign pid":
				identity.value.ProcessID = 888
			case "foreign installation":
				identity.value.InstallationID = "install-v1." + strings.Repeat("b", 32)
			case "stale generation":
				identity.value.Generation++
			case "foreign origin":
				identity.value.Origin = "https://127.0.0.1:33018"
			case "TLS failure":
				identity.err = errors.New("DO-NOT-ECHO")
			case "unowned plist":
				snapshot.Installation.Resources = nil
			case "edited plist":
				writeFixture(t, file.Agent.Path, append(file.Data, []byte("<!--user-->\n")...))
			case "same bytes replacement":
				if err := os.Rename(file.Agent.Path, file.Agent.Path+".kept"); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, file.Agent.Path, file.Data)
			case "deleted plist":
				if err := os.Rename(file.Agent.Path, file.Agent.Path+".kept"); err != nil {
					t.Fatal(err)
				}
			case "PID race":
				launchd.inspectHook = func(n int) {
					if n == 2 {
						launchd.observation.ProcessID++
					}
				}
			case "plist race":
				identity.hook = func() { writeFixture(t, file.Agent.Path, append(file.Data, []byte("<!--race-->")...)) }
			case "manager failure":
				launchd.failInspect = true
			case "invalid metadata":
				launchd.observation.ProcessID = -1
			}
			status, err := ObserveLaunchAgent(context.Background(), snapshot, platform, files, launchd, identity)
			if status.Ready || launchd.bootstraps != 0 {
				t.Fatal("status claimed readiness or started")
			}
			if name == "absent" || name == "stopped" || name == "failed" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("foreign/error accepted or leaked", err)
			}
			if name != "absent" {
				_, err = StartLaunchAgent(context.Background(), snapshot, platform, files, launchd, identity, serviceCheckpoints())
				if err == nil || launchd.bootstraps != 0 {
					t.Fatal("stale/foreign service changed")
				}
			}
		})
	}
}

func TestLaunchAgentStartLostReceiptsRefusalRacesAndCancellation(t *testing.T) {
	for _, name := range []string{"intent refusal", "job race", "plist race", "bootstrap lost receipt", "commit lost receipt", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			platform, snapshot, files, file, launchd, identity := installedAgent(t)
			checkpoints := serviceCheckpoints()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch name {
			case "intent refusal":
				checkpoints.Intent = func(LaunchAgentStatus) error { return ErrStateDurability }
			case "job race":
				checkpoints.Intent = func(LaunchAgentStatus) error {
					launchd.observation = ServiceObservation{Loaded: true, ProcessID: 888}
					return nil
				}
			case "plist race":
				checkpoints.Intent = func(LaunchAgentStatus) error { writeFixture(t, file.Agent.Path, []byte("DO-NOT-ECHO")); return nil }
			case "bootstrap lost receipt":
				launchd.failBootstrap = true
			case "commit lost receipt":
				checkpoints.Commit = func(LaunchAgentStatus) error { return errors.New("DO-NOT-ECHO") }
			case "cancelled":
				cancel()
			}
			_, err := StartLaunchAgent(ctx, snapshot, platform, files, launchd, identity, checkpoints)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("failure hidden/leaked")
			}
			expected := 0
			if name == "bootstrap lost receipt" || name == "commit lost receipt" {
				expected = 1
				if !errors.Is(err, ErrServiceOutcome) {
					t.Fatal("lost receipt must be unknown", err)
				}
			}
			if launchd.bootstraps != expected {
				t.Fatal("unsafe start replay")
			}
			if expected == 1 {
				status, err := ObserveLaunchAgent(context.Background(), snapshot, platform, files, launchd, identity)
				if err != nil || !status.Ready || launchd.bootstraps != 1 {
					t.Fatal("lost receipt read-only observation failed", err)
				}
			}
		})
	}
}

func TestLaunchAgentFilesRefuseCollisionsUnsafeDirectoriesAndStagingSubstitution(t *testing.T) {
	for _, name := range []string{"identical unowned", "missing owned", "symlink file", "hardlink file", "mode", "symlink parent", "changed prepared", "commit lost receipt", "healthy unchanged"} {
		t.Run(name, func(t *testing.T) {
			_, snapshot, files, file, _, _ := installedAgent(t)
			checkpoints := fileCheckpoints()
			writes := 0
			checkpoints.Intent = func(LaunchAgent, FileProof) error { writes++; return nil }
			switch name {
			case "identical unowned":
				snapshot.Installation.Resources = nil
			case "missing owned":
				os.Rename(file.Agent.Path, file.Agent.Path+".kept")
			case "symlink file":
				os.Rename(file.Agent.Path, file.Agent.Path+".kept")
				if err := os.Symlink(file.Agent.Path+".kept", file.Agent.Path); err != nil {
					t.Fatal(err)
				}
			case "hardlink file":
				if err := os.Link(file.Agent.Path, file.Agent.Path+".kept"); err != nil {
					t.Fatal(err)
				}
			case "mode":
				os.Chmod(file.Agent.Path, 0o644)
			case "symlink parent":
				parent := filepath.Dir(file.Agent.Path)
				os.Rename(parent, parent+".kept")
				if err := os.Symlink(parent+".kept", parent); err != nil {
					t.Fatal(err)
				}
			case "changed prepared", "commit lost receipt":
				os.Rename(file.Agent.Path, file.Agent.Path+".kept")
				snapshot.Installation.Resources = nil
				if name == "changed prepared" {
					checkpoints.Prepared = func(_ LaunchAgent, prepared ClientPreparedFile) error {
						writeFixture(t, filepath.Join(filepath.Dir(file.Agent.Path), prepared.Name), []byte("DO-NOT-ECHO"))
						return nil
					}
				} else {
					checkpoints.Commit = func(LaunchAgentFile) error { return ErrStateDurability }
				}
			}
			after, err := files.Install(context.Background(), snapshot, checkpoints)
			if name == "healthy unchanged" {
				if err != nil || after.Proof != file.Proof || writes != 0 {
					t.Fatal("healthy file rewritten", err)
				}
				return
			}
			if err == nil {
				t.Fatal("unsafe publication accepted")
			}
			if name == "changed prepared" {
				if _, err := os.Lstat(file.Agent.Path); !os.IsNotExist(err) {
					t.Fatal("changed preparation published")
				}
				entries, _ := os.ReadDir(filepath.Dir(file.Agent.Path))
				kept := false
				for _, entry := range entries {
					if strings.HasPrefix(entry.Name(), ".excel-mcp-client-") {
						kept = true
					}
				}
				if !kept {
					t.Fatal("changed staging was deleted")
				}
			}
			if name == "commit lost receipt" && !after.Proof.Exists {
				t.Fatal("lost receipt concealed publication evidence")
			}
		})
	}
}

func TestLaunchAgentDirectoryCreationIsExplicitAndPreservesSharedPermissions(t *testing.T) {
	platform := statePlatform(t)
	os.Mkdir(filepath.Join(platform.HomeDir, "Library"), 0o700)
	files, _ := NewLocalLaunchAgentFiles(stateRuntime(platform), platform)
	if _, err := files.Read(files.agent); err == nil {
		t.Fatal("missing directory silently created")
	}
	if err := files.PrepareDirectory(func() error { return ErrStateDurability }); !errors.Is(err, ErrStateDurability) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Dir(files.agent.Path)); !os.IsNotExist(err) {
		t.Fatal("refusal created directory")
	}
	if err := files.PrepareDirectory(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	os.Chmod(filepath.Dir(files.agent.Path), 0o755)
	if err := files.PrepareDirectory(func() error { t.Fatal("existing directory needs no write"); return nil }); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(filepath.Dir(files.agent.Path))
	if info.Mode().Perm() != 0o755 {
		t.Fatal("changed shared directory")
	}
}

func TestLaunchdLegacyListMetadataIsBoundedAndNotAuthority(t *testing.T) {
	label := "local.excel-live-mcp." + strings.Repeat("a", 32)
	for _, test := range []struct {
		raw  string
		want ServiceObservation
	}{{"PID\tStatus\tLabel\n", ServiceObservation{}}, {"PID\tStatus\tLabel\n123\t0\t" + label + "\n", ServiceObservation{Loaded: true, ProcessID: 123}}, {"PID Status Label\n- 2 " + label + "\n999 -9 unrelated\n", ServiceObservation{Loaded: true, LastExitStatus: 2}}} {
		value, err := parseLaunchdList([]byte(test.raw), label)
		if err != nil || value != test.want {
			t.Fatal("metadata parsing", err)
		}
	}
	for _, raw := range []string{"gui/501/job = {}", "PID Status Label\n0 0 " + label, "PID Status Label\n+1 0 " + label, "PID Status Label\n1 zero " + label, "PID Status Label\n1 0 " + label + "\n2 0 " + label, "PID Status Label\n1 0 label extra", strings.Repeat("x", launchdOutputLimit+1)} {
		if _, err := parseLaunchdList([]byte(raw), label); err == nil {
			t.Fatal("unsupported evidence accepted")
		}
	}
}

func TestLaunchdOwnedChildHelper(t *testing.T) {
	mode := os.Getenv("EXCEL_MCP_LAUNCHD_FIXTURE")
	if mode == "" {
		return
	}
	switch mode {
	case "success":
		os.Stdout.WriteString("PID\tStatus\tLabel\n")
	case "stderr":
		os.Stderr.WriteString("DO-NOT-ECHO")
		os.Exit(9)
	case "overflow":
		os.Stdout.Write(bytes.Repeat([]byte("x"), launchdOutputLimit+1))
	case "stderr-overflow":
		os.Stderr.Write(bytes.Repeat([]byte("x"), 64*1024+1))
	case "hang":
		time.Sleep(5 * time.Second)
	}
	os.Exit(0)
}

func TestLaunchdChildTimeoutOverflowAndErrorsAreBoundedAndRedacted(t *testing.T) {
	for _, mode := range []string{"success", "stderr", "overflow", "stderr-overflow", "hang"} {
		t.Run(mode, func(t *testing.T) {
			command := exec.Command(os.Args[0], "-test.run=^TestLaunchdOwnedChildHelper$")
			command.Env = []string{"EXCEL_MCP_LAUNCHD_FIXTURE=" + mode, "GORACE=atexit_sleep_ms=0"}
			start := time.Now()
			raw, err := runLaunchdCommand(context.Background(), command, 500*time.Millisecond)
			if mode == "success" {
				if err != nil || !bytes.Contains(raw, []byte("PID")) {
					t.Fatal(err)
				}
			} else if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || len(raw) != 0 {
				t.Fatal("failure accepted/leaked", err)
			}
			if time.Since(start) > 2*time.Second || command.ProcessState == nil {
				t.Fatal("child not bounded/reaped")
			}
		})
	}
}
