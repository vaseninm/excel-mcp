package setup

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// Map known virtual Mac paths to isolated real files, retaining real inode
// metadata for the discovery read-vs-Lstat identity check. This boundary has no
// write methods and never touches real client configuration.
type policyFixtureFS struct {
	files map[string]string
	reads []string
	swap  bool
}

func (files *policyFixtureFS) Lstat(name string) (fs.FileInfo, error) {
	if filename, present := files.files[name]; present {
		return os.Lstat(filename)
	}
	return nil, fs.ErrNotExist
}

func (files *policyFixtureFS) Open(name string) (fs.File, error) {
	files.reads = append(files.reads, name)
	filename, present := files.files[name]
	if !present {
		return nil, fs.ErrNotExist
	}
	if files.swap {
		filename = files.files["replacement"]
	}
	return os.Open(filename)
}

func policyFixture(t *testing.T, contents map[string]string) *policyFixtureFS {
	t.Helper()
	result := &policyFixtureFS{files: make(map[string]string)}
	for name, data := range contents {
		file := filepath.Join(t.TempDir(), "fixture.json")
		if err := os.WriteFile(file, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		result.files[name] = file
	}
	return result
}

func claudePlatform() Platform {
	return Platform{OS: "darwin", Arch: "arm64", UserID: 501, HomeDir: "/Users/Тест User", ConfigDir: "/Users/Тест User/Library/Application Support"}
}

func defaultClaudeProfile() ClaudeCodeProfile {
	home := claudePlatform().HomeDir
	return ClaudeCodeProfile{UserHome: home, ConfigHome: path.Join(home, ".claude"), ConfigFile: path.Join(home, ".claude.json")}
}

func TestClaudeCodeDefaultAndConfirmedProfileDiscovery(t *testing.T) {
	platform := claudePlatform()
	files := policyFixture(t, map[string]string{path.Join(platform.HomeDir, ".claude.json"): `{"opaqueCredential":"fixture-only"}`})
	profile, err := DiscoverClaudeCodeProfile(platform, files, ClaudeCodeProfileRequest{})
	if err != nil || profile != defaultClaudeProfile() || len(files.reads) != 0 {
		t.Fatal("default discovery read credentials or guessed wrong profile", err)
	}
	override := "/Users/Тест User/Client Profiles/Работа"
	for _, request := range []ClaudeCodeProfileRequest{
		{OverrideHome: override, ConfirmedConfigFile: override + "/.claude.json"},
		{ObservedOtherHomes: []string{override}, ConfirmedConfigFile: override + "/.claude.json"},
	} {
		profile, err := DiscoverClaudeCodeProfile(platform, files, request)
		if err != nil || profile.ConfigHome != override || profile.ConfigFile != override+"/.claude.json" || !profile.Confirmed || len(files.reads) != 0 {
			t.Fatal("confirmed profile not honored", err)
		}
	}
	profile, err = DiscoverClaudeCodeProfile(platform, files, ClaudeCodeProfileRequest{ObservedOtherHomes: []string{override}, ConfirmedConfigFile: platform.HomeDir + "/.claude.json"})
	if err != nil || profile.ConfigFile != defaultClaudeProfile().ConfigFile || !profile.Confirmed {
		t.Fatal("explicit default selection in ambiguous inventory failed", err)
	}
}

func TestClaudeCodeAmbiguityAndUnsafeProfilesNeverReadOrWrite(t *testing.T) {
	platform := claudePlatform()
	override := "/Users/Тест User/.claude-work"
	for _, request := range []ClaudeCodeProfileRequest{
		{OverrideHome: override}, {ObservedOtherHomes: []string{override}},
		{OverrideHome: override, ConfirmedConfigFile: platform.HomeDir + "/.claude.json"},
		{OverrideHome: override, ConfirmedConfigFile: "/Unknown/.claude.json"},
		{ObservedOtherHomes: []string{override}, ConfirmedConfigFile: "/Unknown/.claude.json"},
	} {
		files := policyFixture(t, nil)
		if _, err := DiscoverClaudeCodeProfile(platform, files, request); !errors.Is(err, ErrClientProfileAmbiguous) || len(files.reads) != 0 {
			t.Fatal("ambiguous profile guessed", err)
		}
	}
	for _, request := range []ClaudeCodeProfileRequest{
		{OverrideHome: "~/.claude-work"}, {OverrideHome: "relative"}, {OverrideHome: "/Users/user/../other"},
		{ObservedOtherHomes: []string{"relative"}}, {ObservedOtherHomes: make([]string, 9)},
		{ConfirmedConfigFile: "/Project/.mcp.json"}, {ConfirmedConfigFile: "/Project/settings.json"},
		{ConfirmedConfigFile: "relative/.claude.json"},
	} {
		files := policyFixture(t, nil)
		if _, err := DiscoverClaudeCodeProfile(platform, files, request); !errors.Is(err, ErrClientProfile) || len(files.reads) != 0 {
			t.Fatal("unsafe profile accepted", err)
		}
	}
}

func TestClaudeCodePoliciesAreObservedNotChangedOrPermissionGrants(t *testing.T) {
	platform := claudePlatform()
	for _, filename := range []string{
		"/Library/Application Support/ClaudeCode/managed-settings.json",
		platform.HomeDir + "/.claude/settings.json", platform.HomeDir + "/.claude/remote-settings.json",
	} {
		for _, key := range []string{"allowedMcpServers", "deniedMcpServers", "managedMcpServers", "strictPluginOnlyCustomization", "allowManagedMcpServersOnly"} {
			files := policyFixture(t, map[string]string{filename: `{"` + key + `":[],"permissions":{"defaultMode":"dontAsk"},"unknown":true}`})
			before, _ := os.ReadFile(files.files[filename])
			profile, err := DiscoverClaudeCodeProfile(platform, files, ClaudeCodeProfileRequest{})
			if err != nil || !profile.PolicyObserved || profile.ExclusiveManagedMCP {
				t.Fatal("policy observation is not permission or exclusive control", err)
			}
			after, _ := os.ReadFile(files.files[filename])
			if !bytes.Equal(before, after) {
				t.Fatal("changed a policy file")
			}
		}
	}
	files := policyFixture(t, map[string]string{"/Library/Application Support/ClaudeCode/managed-mcp.json": `{"mcpServers":{}}`})
	profile, err := DiscoverClaudeCodeProfile(platform, files, ClaudeCodeProfileRequest{})
	if err != nil || !profile.ExclusiveManagedMCP || len(files.reads) != 0 {
		t.Fatal("exclusive policy discovery failed", err)
	}
	if _, err := EditClaudeCode(nil, testRuntime(), profile, nil, false); !errors.Is(err, ErrClientRestricted) {
		t.Fatal("bypassed exclusive managed MCP")
	}
}

func TestClaudeCodeUnsafePolicyOrIdentityRaceFailsClosed(t *testing.T) {
	platform := claudePlatform()
	name := platform.HomeDir + "/.claude/settings.json"
	for _, data := range []string{`null`, `[]`, `{`, `{"x":1,"x":2}`, `{"x":"\ud800"}`, strings.Repeat(" ", MaxClientConfigBytes+1)} {
		files := policyFixture(t, map[string]string{name: data})
		if _, err := DiscoverClaudeCodeProfile(platform, files, ClaudeCodeProfileRequest{}); !errors.Is(err, ErrClientProfile) {
			t.Fatal("ignored malformed policy", err)
		}
	}
	files := policyFixture(t, map[string]string{name: `{}`, "replacement": `{}`})
	files.swap = true
	if _, err := DiscoverClaudeCodeProfile(platform, files, ClaudeCodeProfileRequest{}); !errors.Is(err, ErrClientProfile) {
		t.Fatal("accepted same-size replacement policy")
	}
	files = policyFixture(t, map[string]string{name: `{}`})
	link := filepath.Join(t.TempDir(), "symlink.json")
	if err := os.Symlink(files.files[name], link); err != nil {
		t.Fatal(err)
	}
	files.files[name] = link
	if _, err := DiscoverClaudeCodeProfile(platform, files, ClaudeCodeProfileRequest{}); !errors.Is(err, ErrClientProfile) || len(files.reads) != 0 {
		t.Fatal("followed symlink policy")
	}
}

func TestClaudeCodePreservesProjectsDisabledChoicesAndApprovals(t *testing.T) {
	before := []byte(`{
 "opaqueAuthState":"fixture-only",
 "unknown":{"nested":[90071992547409931234567890,true,null]},
 "projects":{
  "/Project A":{"mcpServers":{"excel-live-mcp":{"command":"project-owned"}},"hasTrustDialogAccepted":false,"disabledMcpServers":["excel-live-mcp"],"disabledMcpjsonServers":["other"],"enabledMcpjsonServers":[],"allowedTools":["Read"]},
  "/Project B":{"enabledMcpServers":["computer-use"],"unknown":{"keep":true}}
 },
 "mcpServers":{"other":{"type":"http","url":"https://example.invalid","headers":{"X-Test":"fixture-only"}}}
}`)
	config, profile := testRuntime(), defaultClaudeProfile()
	edit, err := EditClaudeCode(before, config, profile, nil, false)
	if err != nil || !edit.Changed {
		t.Fatal(err)
	}
	oldRoot, _ := jsonObject(before)
	newRoot, _ := jsonObject(edit.After)
	for _, key := range []string{"opaqueAuthState", "unknown", "projects"} {
		if !sameJSON(oldRoot[key], newRoot[key]) {
			t.Fatal("changed non-user-MCP settings", key)
		}
	}
	entry := jsonClientEntry(t, edit.After)
	if len(entry) != 3 || string(entry["type"]) != `"stdio"` || !strings.Contains(string(entry["args"]), "claude-code") {
		t.Fatal("incorrect Claude Code user command")
	}
	owned := ownedJSONEntry(config, ClientClaudeCode, edit)
	rerun, err := EditClaudeCode(edit.After, config, profile, owned, false)
	if err != nil || rerun.Changed || !bytes.Equal(rerun.After, edit.After) {
		t.Fatal("rerun changed native settings", err)
	}
	profile.ExclusiveManagedMCP = true
	removed, err := EditClaudeCode(edit.After, config, profile, owned, true)
	if err != nil || !removed.Changed {
		t.Fatal("owned user-entry removal under exclusive policy failed", err)
	}
	removedRoot, _ := jsonObject(removed.After)
	if !sameJSON(oldRoot["projects"], removedRoot["projects"]) {
		t.Fatal("uninstall reset project restrictions")
	}
}

func TestClaudeCodeRejectsMalformedProjectTypesAndForeignUserEntry(t *testing.T) {
	for _, data := range []string{
		`{"projects":null}`, `{"projects":[]}`, `{"projects":{"p":null}}`,
		`{"projects":{"p":{"mcpServers":[]}}}`, `{"projects":{"p":{"mcpServers":{"a":null}}}}`,
		`{"projects":{"p":{"disabledMcpServers":null}}}`, `{"projects":{"p":{"allowedTools":[false]}}}`,
		`{"projects":{"p":{"hasTrustDialogAccepted":"yes"}}}`,
		`{"projects":{"p":{"disabledMcpServers":[],"disabledMcpServers":[]}}}`,
	} {
		if _, err := EditClaudeCode([]byte(data), testRuntime(), defaultClaudeProfile(), nil, false); !errors.Is(err, ErrClientConfig) {
			t.Fatal("malformed project settings accepted", err)
		}
	}
	if _, err := EditClaudeCode([]byte(`{"mcpServers":{"excel-live-mcp":{"command":"foreign"}}}`), testRuntime(), defaultClaudeProfile(), nil, false); !errors.Is(err, ErrClientCollision) {
		t.Fatal("overwrote foreign user entry")
	}
	profile := defaultClaudeProfile()
	profile.ConfigFile = "/Project/.mcp.json"
	if _, err := EditClaudeCode(nil, testRuntime(), profile, nil, false); !errors.Is(err, ErrClientProfile) {
		t.Fatal("project scope accepted")
	}
}
