//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"os"
	"path"
	"reflect"
	"testing"
)

func addGoogleDiscoveryFixture(t *testing.T, env *DiscoveryEnvironment, request *DiscoveryRequest) {
	t.Helper()
	catalog := env.Files.(*discoveryCatalog)
	request.Clients = append(request.Clients, ClientGeminiCLI, ClientAntigravity)
	request.GeminiExecutable = path.Join(env.Platform.HomeDir, ".local/bin/gemini")
	catalog.file(request.GeminiExecutable, []byte("fixture-only"), 0o700)
	catalog.app("/Applications/Antigravity.app", "")
	for _, directory := range []string{path.Join(env.Platform.HomeDir, ".gemini"), path.Join(env.Platform.HomeDir, ".gemini/config")} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		catalog.files[directory] = directory
	}
}

func TestGoogleProfilesDefaultsOverridesAndAntigravityAmbiguity(t *testing.T) {
	env, _, catalog := discoveryFixture(t)
	profile, err := DiscoverGoogleClientProfile(env.Platform, catalog, ClientGeminiCLI, GoogleProfileRequest{})
	if err != nil || profile.ConfigFile != path.Join(env.Platform.HomeDir, ".gemini/settings.json") {
		t.Fatal(profile, err)
	}
	override := path.Join(env.Platform.HomeDir, "Other Google")
	request := GoogleProfileRequest{OverrideHome: override}
	if _, err := DiscoverGoogleClientProfile(env.Platform, catalog, ClientGeminiCLI, request); !errors.Is(err, ErrClientProfileAmbiguous) {
		t.Fatal("override guessed", err)
	}
	request.ConfirmedConfigFile = path.Join(override, ".gemini/settings.json")
	if _, err := DiscoverGoogleClientProfile(env.Platform, catalog, ClientGeminiCLI, request); err != nil {
		t.Fatal(err)
	}
	request.ConfirmedConfigFile = path.Join(env.Platform.HomeDir, ".gemini/settings.json")
	if _, err := DiscoverGoogleClientProfile(env.Platform, catalog, ClientGeminiCLI, request); !errors.Is(err, ErrClientProfileAmbiguous) {
		t.Fatal("active override redirected", err)
	}
	current := path.Join(env.Platform.HomeDir, ".gemini/config/mcp_config.json")
	legacy := path.Join(env.Platform.HomeDir, ".gemini/antigravity/mcp_config.json")
	profile, err = DiscoverGoogleClientProfile(env.Platform, catalog, ClientAntigravity, GoogleProfileRequest{})
	if err != nil || profile.ConfigFile != current {
		t.Fatal("default Antigravity", err)
	}
	catalog.file(legacy, []byte(`{}`), 0o600)
	profile, err = DiscoverGoogleClientProfile(env.Platform, catalog, ClientAntigravity, GoogleProfileRequest{})
	if err != nil || profile.ConfigFile != legacy {
		t.Fatal("legacy Antigravity", err)
	}
	catalog.file(current, []byte(`{}`), 0o600)
	if _, err := DiscoverGoogleClientProfile(env.Platform, catalog, ClientAntigravity, GoogleProfileRequest{}); !errors.Is(err, ErrClientProfileAmbiguous) {
		t.Fatal("two profiles guessed", err)
	}
	profile, err = DiscoverGoogleClientProfile(env.Platform, catalog, ClientAntigravity, GoogleProfileRequest{ConfirmedConfigFile: current})
	if err != nil || profile.ConfigFile != current {
		t.Fatal("confirmed profile", err)
	}
	if _, err := DiscoverGoogleClientProfile(env.Platform, catalog, ClientAntigravity, GoogleProfileRequest{ConfirmedConfigFile: path.Join(env.Platform.HomeDir, "foreign/mcp_config.json")}); err == nil {
		t.Fatal("foreign profile accepted")
	}
}

func TestGoogleProfilePolicyChangesInvalidateApproval(t *testing.T) {
	env, _, catalog := discoveryFixture(t)
	policy := "/Library/Application Support/GeminiCli/settings.json"
	before, err := DiscoverGoogleClientProfile(env.Platform, catalog, ClientGeminiCLI, GoogleProfileRequest{})
	if err != nil {
		t.Fatal(err)
	}
	catalog.file(policy, []byte(`{"unknown":"keep"}`), 0o600)
	after, err := DiscoverGoogleClientProfile(env.Platform, catalog, ClientGeminiCLI, GoogleProfileRequest{})
	if err != nil || before == after {
		t.Fatal("policy change not bound", err)
	}
	for _, source := range []string{`{"mcp":{"excluded":["excel-live-mcp"]}}`, `{"mcpServers":{"excel-live-mcp":{"command":"foreign"}}}`} {
		catalog.file(policy, []byte(source), 0o600)
		if _, err := DiscoverGoogleClientProfile(env.Platform, catalog, ClientGeminiCLI, GoogleProfileRequest{}); !errors.Is(err, ErrClientRestricted) {
			t.Fatal("system policy bypass", err)
		}
	}
	for _, source := range []string{`{"x":1,"x":2}`, `{broken`, `null`} {
		catalog.file(policy, []byte(source), 0o600)
		if _, err := DiscoverGoogleClientProfile(env.Platform, catalog, ClientGeminiCLI, GoogleProfileRequest{}); err == nil {
			t.Fatal("bad policy treated as absent")
		}
	}
}

func TestFiveClientReadOnlyPreviewAllCombinations(t *testing.T) {
	all := []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode, ClientGeminiCLI, ClientAntigravity}
	for mask := 0; mask < 1<<len(all); mask++ {
		env, request, catalog := discoveryFixture(t)
		request.Clients = nil
		for i, client := range all {
			if mask&(1<<i) != 0 {
				request.Clients = append(request.Clients, client)
			}
		}
		request.GeminiExecutable = path.Join(env.Platform.HomeDir, ".local/bin/gemini")
		catalog.file(request.GeminiExecutable, []byte("fixture-only"), 0o700)
		catalog.app("/Applications/Antigravity.app", "")
		preview, err := PreviewSetup(context.Background(), env, request, &endpointBinderFixture{steps: []endpointBindStep{{listener: &endpointListenerFixture{address: PreferredManagedListen}}}})
		if err != nil || len(preview.Plan.Clients) != len(request.Clients) || len(preview.Plan.Effects) != 5+len(request.Clients) {
			t.Fatal("selection", mask, err)
		}
		if (SetupReadRequest{Version: ModelVersion, Discovery: request}).Validate() != nil {
			t.Fatal("boundary rejected selection", mask)
		}
		for _, client := range request.Clients {
			if _, ok := preview.edits[client]; !ok {
				t.Fatal("missing edit", client)
			}
		}
	}
}

func TestGoogleFirstClientsCreateSharedProfileDirectories(t *testing.T) {
	selected := []Client{ClientGeminiCLI, ClientAntigravity}
	approval, boundary, _, protected := firstClientFixture(t, selected, false, false)
	result, err := prepareApprovedFirstClients(context.Background(), approval, boundary)
	if err != nil || !result.Configured || len(result.Changed) != 2 || result.DirectoryPending || result.OwnershipPending {
		t.Fatal("shared Google directories", err)
	}
	checkPairProtected(t, protected)
	for _, client := range selected {
		data, err := os.ReadFile(firstClientPaths(approval.state.environment.Platform)[client])
		if err != nil {
			t.Fatal(err)
		}
		if _, present, err := discoveryEntry(client, data); err != nil || !present {
			t.Fatal("missing configured entry", client, err)
		}
	}
}

func TestGoogleAdditionalClientsRejectNewPolicyOrAmbiguityBeforeWriting(t *testing.T) {
	for _, client := range []Client{ClientGeminiCLI, ClientAntigravity} {
		env, request, _, before, clock := additionFixture(t)
		addGoogleDiscoveryFixture(t, &env, &request)
		request.Clients = []Client{client}
		approval := approvalForAddition(t, env, request, clock)
		catalog := env.Files.(*discoveryCatalog)
		if client == ClientGeminiCLI {
			catalog.file("/Library/Application Support/GeminiCli/settings.json", []byte(`{"mcp":{"excluded":["excel-live-mcp"]}}`), 0o600)
		} else {
			catalog.file(path.Join(env.Platform.HomeDir, ".gemini/antigravity/mcp_config.json"), []byte(`{}`), 0o600)
		}
		state, err := OpenPrivateState(env.Platform, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		result, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, distinctAdditionRandom())
		if err == nil || len(result.Changed) != 0 {
			t.Fatal("changed profile/policy applied", client, err)
		}
		after, loadErr := state.Load()
		if loadErr != nil || !reflect.DeepEqual(before, after) {
			t.Fatal("preflight changed private state", loadErr)
		}
		_ = state.Close()
	}
}

func TestGoogleExecutablePresenceFollowsOnlyBoundedFinalLinks(t *testing.T) {
	platform := statePlatform(t)
	bin := path.Join(platform.HomeDir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	target := path.Join(bin, "index.js")
	if err := os.WriteFile(target, []byte("fixture-only: never executed"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := path.Join(bin, "gemini")
	if err := os.Symlink("index.js", link); err != nil {
		t.Fatal(err)
	}
	if found := discoverGoogleExecutable(LocalReadOnlyFS{}, link, platform.UserID); !found.Present || found.Path != link {
		t.Fatal("normal npm executable link", found)
	}
	if err := os.Chmod(target, 0o600); err != nil {
		t.Fatal(err)
	}
	if found := discoverGoogleExecutable(LocalReadOnlyFS{}, link, platform.UserID); found.Present {
		t.Fatal("non-executable target accepted")
	}
	cycle := path.Join(bin, "cycle")
	if err := os.Symlink("cycle", cycle); err != nil {
		t.Fatal(err)
	}
	if found := discoverGoogleExecutable(LocalReadOnlyFS{}, cycle, platform.UserID); found.Present {
		t.Fatal("cycle accepted")
	}
	parentLink := path.Join(platform.HomeDir, "redirect")
	if err := os.Symlink(bin, parentLink); err != nil {
		t.Fatal(err)
	}
	if found := discoverGoogleExecutable(LocalReadOnlyFS{}, path.Join(parentLink, "gemini"), platform.UserID); found.Present {
		t.Fatal("parent redirect accepted")
	}
}
