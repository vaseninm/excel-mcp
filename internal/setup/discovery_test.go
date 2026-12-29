//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Explicit virtual application inventory; native client/state reads below still
// use private temporary files. No developer application/profile is inspected.
type discoveryCatalog struct {
	t     *testing.T
	dir   string
	files map[string]string
	reads []string
}

func (catalog *discoveryCatalog) Lstat(name string) (fs.FileInfo, error) {
	catalog.reads = append(catalog.reads, name)
	if local, ok := catalog.files[name]; ok {
		return os.Lstat(local)
	}
	return nil, fs.ErrNotExist
}

func (catalog *discoveryCatalog) Open(name string) (fs.File, error) {
	catalog.reads = append(catalog.reads, name)
	if local, ok := catalog.files[name]; ok {
		return os.Open(local)
	}
	return nil, fs.ErrNotExist
}

func (catalog *discoveryCatalog) directory(name string) {
	for name != "/" {
		if _, ok := catalog.files[name]; !ok {
			catalog.files[name] = catalog.dir
		}
		name = path.Dir(name)
	}
}

func (catalog *discoveryCatalog) file(name string, data []byte, mode fs.FileMode) {
	catalog.t.Helper()
	local := filepath.Join(catalog.t.TempDir(), "fixture")
	if err := os.WriteFile(local, data, mode); err != nil {
		catalog.t.Fatal(err)
	}
	catalog.files[name] = local
	catalog.directory(path.Dir(name))
}

func (catalog *discoveryCatalog) app(name, executable string) {
	catalog.directory(name)
	catalog.file(path.Join(name, "Contents/Info.plist"), []byte("fixture metadata"), 0o600)
	if executable != "" {
		catalog.file(path.Join(name, executable), []byte("not executable code"), 0o700)
	}
}

func discoveryFixture(t *testing.T) (DiscoveryEnvironment, DiscoveryRequest, *discoveryCatalog) {
	t.Helper()
	platform := statePlatform(t)
	catalog := &discoveryCatalog{t: t, dir: t.TempDir(), files: map[string]string{}}
	catalog.app(path.Join(platform.HomeDir, "Applications/Excel MCP.app"), "Contents/MacOS/excel-live-mcp")
	catalog.app("/Applications/Microsoft Excel.app", "Contents/MacOS/Microsoft Excel")
	catalog.app("/Applications/Codex.app", "")
	catalog.app("/Applications/Claude.app", "")
	executable := path.Join(platform.HomeDir, ".local/bin/claude")
	catalog.file(executable, []byte("fixture-only"), 0o700)
	environment := DiscoveryEnvironment{Environment: Environment{Platform: platform, Files: catalog, Clock: testNow, Random: bytes.NewReader(bytes.Repeat([]byte{0x3a}, 64))}}
	request := DiscoveryRequest{Clients: []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode}, ClaudeCodeExecutable: executable}
	return environment, request, catalog
}

func TestDiscoveryPreviewStatusAreReadOnlyAndHaveNoToolchainOrSecretPrerequisites(t *testing.T) {
	environment, request, catalog := discoveryFixture(t)
	before, err := os.ReadDir(environment.Platform.HomeDir)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := PreviewSetup(context.Background(), environment, request, &endpointBinderFixture{steps: []endpointBindStep{{listener: &endpointListenerFixture{address: PreferredManagedListen}}}})
	if err != nil || !preview.Discovery.ReadyToPlan() || preview.Plan.Validate(testNow()) != nil || len(preview.Plan.Effects) != 8 {
		t.Fatal("first-install preview", err)
	}
	after, err := os.ReadDir(environment.Platform.HomeDir)
	if err != nil || len(before) != len(after) {
		t.Fatal("preview created user state/configs", err)
	}
	for _, entry := range preview.Discovery.Clients {
		if entry.Client != ClientClaudeCode && !entry.NeedsDirectory {
			t.Fatal("missing client parent was not an explicit diagnostic")
		}
	}
	report, err := DiscoveryStatus(preview.Discovery, testNow())
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range report.Checks {
		if check.State == StateVerified || check.Evidence != EvidenceNone {
			t.Fatal("first-install files/apps fabricated readiness evidence", check)
		}
	}
	raw, err := json.Marshal(preview)
	if err != nil || strings.Contains(string(raw), "EntrySHA256") || strings.Contains(string(raw), "After") || strings.Contains(string(raw), "owned") {
		t.Fatal("internal edit/ownership exposed", err)
	}
	for _, name := range catalog.reads {
		if strings.Contains(name, "auth.json") || strings.Contains(name, "node") || strings.Contains(name, "python") || strings.Contains(name, "openssl") {
			t.Fatal("toolchain or credential prerequisite", name)
		}
	}
}

func TestDiscoverySelectedConfigValidationRedactionAndUntouchedUnselectedProfiles(t *testing.T) {
	for _, contents := range []string{`broken = "unterminated`, `[mcp_servers.excel-live-mcp]
command = "/manual/server"
args = []
`, `model = "fixture"
opaque_credential = "DO-NOT-ECHO"
`} {
		t.Run(contents[:6], func(t *testing.T) {
			environment, request, catalog := discoveryFixture(t)
			request.Clients = []Client{ClientCodex}
			parent := path.Join(environment.Platform.HomeDir, ".codex")
			if err := os.Mkdir(parent, 0o700); err != nil {
				t.Fatal(err)
			}
			catalog.directory(parent)
			name := filepath.Join(parent, "config.toml")
			writeFixture(t, name, []byte(contents))
			before, err := os.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			result, err := DiscoverSetup(context.Background(), environment, request)
			if err != nil {
				t.Fatal(err)
			}
			wantReview := !strings.Contains(contents, "opaque_credential")
			if (result.Clients[0].Issue != "") != wantReview || result.Clients[0].ConfigPath != name {
				t.Fatal("malformed/manual collision discovery", result.Clients[0].Issue)
			}
			raw, _ := json.Marshal(result)
			if strings.Contains(string(raw), "DO-NOT-ECHO") || strings.Contains(string(raw), "/manual/server") {
				t.Fatal("raw client data entered diagnostics")
			}
			after, _ := os.Stat(name)
			data, _ := os.ReadFile(name)
			if !os.SameFile(before, after) || string(data) != contents {
				t.Fatal("discovery modified selected config")
			}
			for _, read := range catalog.reads {
				if strings.Contains(read, "Claude.app") || strings.Contains(read, "claude_desktop_config") || strings.Contains(read, ".claude") {
					t.Fatal("unselected client inspected", read)
				}
			}
		})
	}
}

func TestDiscoveryInstalledOwnedClientStatusAndStableEndpointPreservePrivateFiles(t *testing.T) {
	environment, request, catalog := discoveryFixture(t)
	request.Clients = []Client{ClientCodex}
	state, err := OpenPrivateState(environment.Platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	snapshot, err := state.InitializeJournalled(stateRuntime(environment.Platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	parent := path.Join(environment.Platform.HomeDir, ".codex")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	catalog.directory(parent)
	edit, err := EditCodex(nil, snapshot.Runtime, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	target := ClientTarget{Client: ClientCodex, Path: path.Join(parent, "config.toml")}
	writeFixture(t, target.Path, edit.After)
	reader, _ := NewLocalClientFiles(environment.Platform.UserID, []ClientTarget{target})
	file, err := reader.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	runtime, installation := nextPrivatePair(t, snapshot, testNow().Add(time.Second))
	installation.Resources = append(installation.Resources, OwnedResource{Kind: ResourceClient, Client: ClientCodex, Stamp: ResourceStamp{Path: target.Path, Identity: file.Stamp.Identity, SHA256: file.Stamp.SHA256}})
	snapshot, err = state.PublishJournalled(snapshot, runtime, installation, testNow().Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	environment.Clock = func() time.Time { return testNow().Add(2 * time.Second) }
	binder := &endpointBinderFixture{}
	preview, err := PreviewSetup(context.Background(), environment, request, binder)
	if err != nil || len(binder.requests) != 0 || preview.Plan.Runtime.InstallationID != snapshot.Runtime.InstallationID || preview.Plan.Runtime.Origin != snapshot.Runtime.Origin {
		t.Fatal("installed endpoint/identity replaced or probed", err)
	}
	for _, effect := range preview.Plan.Effects {
		if effect.Kind == EffectClient {
			t.Fatal("unchanged owned client reconfigured")
		}
	}
	report, err := DiscoveryStatus(preview.Discovery, environment.Clock())
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range report.Checks {
		if check.State == StateVerified || check.Component == "client-config" && (check.State != StateConfigured || check.Evidence != EvidenceConfiguration) {
			t.Fatal("configuration/probe/actual connection conflated", check)
		}
	}
	opened, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	current, err := opened.Load()
	_ = opened.Close()
	if err != nil || !reflect.DeepEqual(current, snapshot) {
		t.Fatal("plan/status published generation or changed owned files", err)
	}
	writeFixture(t, target.Path, append(edit.After, []byte("\n# externally edited\n")...))
	changed, err := DiscoverSetup(context.Background(), environment, request)
	if err != nil || changed.Clients[0].Issue != "client-config-review" || changed.ReadyToPlan() {
		t.Fatal("changed owned client silently adopted", err)
	}
	report, err = DiscoveryStatus(changed, environment.Clock())
	if err != nil || diagnosticCheck(t, report, "client-config", ClientCodex).State != StateConfigured {
		t.Fatal("comment edit incorrectly became a readiness conflict", err)
	}
}

func TestDiscoverySymlinkAncestorDoesNotBecomeMissingDirectoryConsent(t *testing.T) {
	environment, request, catalog := discoveryFixture(t)
	request.Clients = []Client{ClientCodex}
	name := path.Join(environment.Platform.HomeDir, "profiles/link")
	link := path.Join(t.TempDir(), "link")
	if err := os.Symlink(catalog.dir, link); err != nil {
		t.Fatal(err)
	}
	catalog.directory(path.Dir(name))
	catalog.files[name] = link
	request.Codex.OverrideHome = path.Join(name, "missing")
	request.Codex.ConfirmedConfigFile = path.Join(request.Codex.OverrideHome, "config.toml")
	result, err := DiscoverSetup(context.Background(), environment, request)
	if err != nil || result.Clients[0].Issue != "client-config-review" || result.Clients[0].NeedsDirectory || result.ReadyToPlan() {
		t.Fatal("symlink ancestor treated as harmless absent parent", err)
	}
}

func TestDiscoveryCancelUnsupportedAndUnstableBundleHaveNoEffects(t *testing.T) {
	environment, request, catalog := discoveryFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DiscoverSetup(ctx, environment, request); err == nil || len(catalog.reads) != 0 {
		t.Fatal("cancelled discovery read resources", err)
	}
	request.AppBundle = path.Join(environment.Platform.HomeDir, "Downloads/Excel MCP.app")
	result, err := DiscoverSetup(context.Background(), environment, request)
	if err != nil || result.App.Issue != "move-application" || result.ReadyToPlan() {
		t.Fatal("unstable bundle accepted", err)
	}
	environment.Platform.OS = "windows"
	if _, err := DiscoverSetup(context.Background(), environment, request); err == nil {
		t.Fatal("unsupported platform accepted")
	}
	if _, err := os.Lstat(path.Join(environment.Platform.ConfigDir, "excel-live-mcp")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("cancel/status created protected state", err)
	}
}

func TestDiscoveryAmbiguousBundlesAndProfilesRequireExactConfirmation(t *testing.T) {
	environment, request, catalog := discoveryFixture(t)
	catalog.app("/Applications/Excel MCP.app", "Contents/MacOS/excel-live-mcp")
	result, err := DiscoverSetup(context.Background(), environment, request)
	if err != nil || result.App.Issue != "ambiguous-location" || result.ReadyToPlan() {
		t.Fatal("ambiguous app guessed", err)
	}
	request.AppBundle = path.Join(environment.Platform.HomeDir, "Applications/Excel MCP.app")
	request.Clients = []Client{ClientCodex}
	other := path.Join(environment.Platform.HomeDir, "profiles/work-codex")
	request.Codex.OverrideHome = other
	result, err = DiscoverSetup(context.Background(), environment, request)
	if err != nil || result.Clients[0].Issue != "profile-review" {
		t.Fatal("unconfirmed override guessed", err)
	}
	request.Codex.ConfirmedConfigFile = path.Join(other, "config.toml")
	result, err = DiscoverSetup(context.Background(), environment, request)
	if err != nil || !result.ReadyToPlan() || result.Clients[0].ConfigPath != request.Codex.ConfirmedConfigFile {
		t.Fatal("confirmed override rejected", err)
	}
	request.Codex.ConfirmedConfigFile = path.Join(environment.Platform.HomeDir, ".codex/config.toml")
	result, _ = DiscoverSetup(context.Background(), environment, request)
	if result.Clients[0].Issue != "profile-review" {
		t.Fatal("active override silently redirected to default")
	}
	request.Codex = CodexProfileRequest{}
	catalog.app(path.Join(environment.Platform.HomeDir, "Applications/Codex.app"), "")
	result, _ = DiscoverSetup(context.Background(), environment, request)
	if result.Clients[0].Application.Issue != "ambiguous-location" || result.ReadyToPlan() {
		t.Fatal("ambiguous client application guessed")
	}
	request.CodexBundle = "/Applications/Codex.app"
	result, err = DiscoverSetup(context.Background(), environment, request)
	if err != nil || !result.ReadyToPlan() {
		t.Fatal("confirmed client application rejected", err)
	}
}

func TestDiscoveryClientPolicyMissingAppsAndUnsafeParentsAreDiagnostics(t *testing.T) {
	for _, mode := range []string{"exclusive policy", "missing Excel", "missing client", "unsafe parent", "missing CLI"} {
		t.Run(mode, func(t *testing.T) {
			environment, request, catalog := discoveryFixture(t)
			switch mode {
			case "exclusive policy":
				request.Clients = []Client{ClientClaudeCode}
				catalog.file("/Library/Application Support/ClaudeCode/managed-mcp.json", []byte(`{}`), 0o600)
			case "missing Excel":
				delete(catalog.files, "/Applications/Microsoft Excel.app")
			case "missing client":
				request.Clients = []Client{ClientClaudeDesktop}
				delete(catalog.files, "/Applications/Claude.app")
			case "unsafe parent":
				request.Clients = []Client{ClientCodex}
				parent := path.Join(environment.Platform.HomeDir, ".codex")
				local := t.TempDir()
				if err := os.Chmod(local, 0o777); err != nil {
					t.Fatal(err)
				}
				catalog.files[parent] = local
			case "missing CLI":
				request.Clients = []Client{ClientClaudeCode}
				request.ClaudeCodeExecutable = ""
			}
			result, err := DiscoverSetup(context.Background(), environment, request)
			if err != nil || result.ReadyToPlan() {
				t.Fatal("unsupported prerequisite silently accepted", mode, err)
			}
			binder := &endpointBinderFixture{}
			if _, err := PreviewSetup(context.Background(), environment, request, binder); !errors.Is(err, ErrDiscovery) || len(binder.requests) != 0 {
				t.Fatal("bad prerequisites reached endpoint/apply", err)
			}
		})
	}
}

type cancellingDiscoveryRandom struct{ cancel context.CancelFunc }

func (random cancellingDiscoveryRandom) Read(data []byte) (int, error) {
	random.cancel()
	for index := range data {
		data[index] = 0x2b
	}
	return len(data), nil
}

func TestDiscoveryPlanCancellationDuringIdentityGenerationStillDoesNotPublish(t *testing.T) {
	environment, request, _ := discoveryFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	environment.Random = cancellingDiscoveryRandom{cancel}
	binder := &endpointBinderFixture{steps: []endpointBindStep{{listener: &endpointListenerFixture{address: PreferredManagedListen}}}}
	if _, err := PreviewSetup(ctx, environment, request, binder); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled preview accepted", err)
	}
	if _, err := os.Lstat(path.Join(environment.Platform.ConfigDir, "excel-live-mcp")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("cancelled preview published state", err)
	}
}

func TestDiscoveryManualCorruptAndPendingPrivateStateNeverAdoptsOrRepairs(t *testing.T) {
	for _, mode := range []string{"manual", "corrupt", "pending"} {
		t.Run(mode, func(t *testing.T) {
			environment, request, _ := discoveryFixture(t)
			root := path.Join(environment.Platform.ConfigDir, "excel-live-mcp")
			if mode == "manual" {
				if err := os.Mkdir(root, 0o700); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, filepath.Join(root, "manual-settings.json"), []byte(`{"secret":"DO-NOT-ECHO"}`))
			} else {
				state, err := OpenPrivateState(environment.Platform, nil, true)
				if err != nil {
					t.Fatal(err)
				}
				snapshot, err := state.InitializeJournalled(stateRuntime(environment.Platform), testNow())
				if err != nil {
					t.Fatal(err)
				}
				if mode == "pending" {
					journal, _ := NewPrivateFileEffectJournal(state)
					agent, _ := ManagedLaunchAgent(snapshot.Runtime, environment.Platform)
					effect := testServiceEffect(ServiceDirectory)
					effect.Agent, effect.Origin, effect.RuntimeSHA256 = agent, snapshot.Runtime.Origin, snapshot.Installation.RuntimeSHA256
					value := serviceTestJournal(effect)
					if _, err := journal.Publish(nil, value); err != nil {
						t.Fatal(err)
					}
				}
				_ = state.Close()
				if mode == "corrupt" {
					writeFixture(t, filepath.Join(root, runtimeFile), []byte(`{"raw":"DO-NOT-ECHO"}`))
				}
			}
			before, _ := os.ReadDir(root)
			result, err := DiscoverSetup(context.Background(), environment, request)
			after, _ := os.ReadDir(root)
			if err != nil || result.PrivateIssue == "" || result.ReadyToPlan() || !reflect.DeepEqual(before, after) {
				t.Fatal("manual/corrupt/pending state adopted or modified", err)
			}
			report, err := DiscoveryStatus(result, testNow())
			if err != nil || report.Checks[0].State != StateRepairRequired {
				t.Fatal("status hid conflict", err)
			}
			raw, _ := json.Marshal(report)
			if strings.Contains(string(raw), "DO-NOT-ECHO") {
				t.Fatal("status exposed malformed/manual data")
			}
		})
	}
}
