//go:build darwin || linux

package setup

import (
	"context"
	"os"
	"path"
	"strings"
	"testing"
)

func aliasPlist(identity string) []byte {
	return []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + identity + `</string><key>Other</key><array><string>keep</string></array></dict></plist>`)
}

func TestDesktopAliasesUseExistingProfiles(t *testing.T) {
	env, request, catalog := discoveryFixture(t)
	addGoogleDiscoveryFixture(t, &env, &request)
	request.Clients = []Client{ClientCodex, ClientAntigravity}
	delete(catalog.files, "/Applications/Codex.app")
	delete(catalog.files, "/Applications/Antigravity.app")
	for _, tc := range []struct{ bundle, id string }{{"ChatGPT.app", "com.openai.codex"}, {"Gemini.app", "com.google.GeminiMacOS"}} {
		catalog.app("/Applications/"+tc.bundle, "")
		catalog.file("/Applications/"+tc.bundle+"/Contents/Info.plist", aliasPlist(tc.id), 0o600)
	}
	result, err := DiscoverSetup(context.Background(), env, request)
	if err != nil || !result.ReadyToPlan() || len(result.Clients) != 2 {
		t.Fatal(result, err)
	}
	if result.Clients[0].Application.Path != "/Applications/ChatGPT.app" || result.Clients[0].ConfigPath != path.Join(env.Platform.HomeDir, ".codex/config.toml") || result.Clients[1].Application.Path != "/Applications/Gemini.app" || result.Clients[1].ConfigPath != path.Join(env.Platform.HomeDir, ".gemini/config/mcp_config.json") {
		t.Fatal("aliases changed logical profiles", result.Clients)
	}
	for _, tc := range []struct {
		client Client
		bundle string
	}{{ClientCodex, "ChatGPT.app"}, {ClientAntigravity, "Gemini.app"}} {
		catalog.file("/Applications/"+tc.bundle+"/Contents/Info.plist", aliasPlist("foreign.bundle"), 0o600)
		if got := discoverDesktopClient(catalog, env.Platform, tc.client, ""); got.Present || got.Issue != "invalid-package" {
			t.Fatal("foreign alias", got)
		}
	}
}

func TestDesktopAliasMetadataAndAmbiguityRefusals(t *testing.T) {
	env, _, catalog := discoveryFixture(t)
	name := "/Applications/ChatGPT.app"
	catalog.app(name, "")
	catalog.file(name+"/Contents/Info.plist", aliasPlist("com.openai.codex"), 0o600)
	if got := discoverDesktopClient(catalog, env.Platform, ClientCodex, ""); got.Present || got.Issue != "ambiguous-location" {
		t.Fatal("two bundles guessed", got)
	}
	if got := discoverDesktopClient(catalog, env.Platform, ClientCodex, name); !got.Present {
		t.Fatal("confirmed alias", got)
	}
	good := string(aliasPlist("com.openai.codex"))
	for _, bad := range []string{"bplist00", `<dict><key>CFBundleIdentifier</key><string>com.openai.codex</string></dict>`, good + good,
		strings.Replace(good, "</dict>", `<key>CFBundleIdentifier</key><string>foreign</string></dict>`, 1),
		strings.Replace(good, "<string>com.openai.codex</string>", "<integer>123</integer>", 1),
		strings.Replace(good, "<string>com.openai.codex</string>", "<string><string>com.openai.codex</string></string>", 1),
		strings.Replace(good, "</dict>", strings.Repeat("<array>", 33)+strings.Repeat("</array>", 33)+"</dict>", 1),
		strings.Replace(good, "</dict>", `<key>CFBundleIdentifi&#101;r</key><string>foreign</string></dict>`, 1)} {
		catalog.file(name+"/Contents/Info.plist", []byte(bad), 0o600)
		if got := discoverDesktopClient(catalog, env.Platform, ClientCodex, name); got.Present {
			t.Fatal("malformed metadata accepted")
		}
	}
	for _, mode := range []os.FileMode{0o622, 0o666} {
		catalog.file(name+"/Contents/Info.plist", aliasPlist("com.openai.codex"), mode)
		if err := os.Chmod(catalog.files[name+"/Contents/Info.plist"], mode); err != nil {
			t.Fatal(err)
		}
		if got := discoverDesktopClient(catalog, env.Platform, ClientCodex, name); got.Present {
			t.Fatal("writable metadata", mode)
		}
	}
}

func TestClaudeNativeInstallerLinkDiscovery(t *testing.T) {
	for _, mode := range []string{"absolute", "relative", "dangling", "foreign-target", "non-version", "non-executable", "writable-target", "directory-link", "changed-link"} {
		t.Run(mode, func(t *testing.T) {
			platform := statePlatform(t)
			link := path.Join(platform.HomeDir, ".local/bin/claude")
			target := path.Join(platform.HomeDir, ".local/share/claude/versions/2.1.261")
			if mode == "foreign-target" {
				target = path.Join(platform.HomeDir, "foreign/2.1.261")
			}
			if mode == "non-version" {
				target = path.Join(path.Dir(target), "unconfirmed")
			}
			for _, dir := range []string{path.Dir(link), path.Dir(target)} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "directory-link" {
				if err := os.Rename(path.Dir(target), path.Dir(target)+"-real"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(path.Dir(target)+"-real", path.Dir(target)); err != nil {
					t.Fatal(err)
				}
			}
			permissions := os.FileMode(0o700)
			if mode == "non-executable" {
				permissions = 0o600
			}
			if mode == "writable-target" {
				permissions = 0o777
			}
			if mode != "dangling" {
				if err := os.WriteFile(target, []byte("fixture presence only; must never execute"), permissions); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(target, permissions); err != nil {
					t.Fatal(err)
				}
			}
			value := target
			if mode == "relative" {
				value = "../share/claude/versions/2.1.261"
			}
			if err := os.Symlink(value, link); err != nil {
				t.Fatal(err)
			}
			var files ReadOnlyFS = LocalReadOnlyFS{}
			if mode == "changed-link" {
				files = &changingClaudeLink{link: link, target: target}
			}
			got := discoverClaudeExecutable(files, link, platform)
			want := mode == "absolute" || mode == "relative"
			if got.Present != want || want && (got.Path != link || got.Issue != "") {
				t.Fatal(got)
			}
		})
	}
}

type changingClaudeLink struct {
	LocalReadOnlyFS
	link, target string
	reads        int
}

func (f *changingClaudeLink) Readlink(name string) (string, error) {
	f.reads++
	if f.reads == 2 {
		return f.target + "-changed", nil
	}
	return os.Readlink(name)
}
