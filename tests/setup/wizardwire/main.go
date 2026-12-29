//go:build darwin || linux

// Developer-only public-wire fixture generator. It constructs no private
// capabilities, reads no real profiles and performs no native setup effects.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"excel-mcp/internal/setup"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "wizard wire fixture validation failed")
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "--operations" {
		return operations()
	}
	now := time.Date(2026, 10, 7, 0, 0, 0, 0, time.UTC)
	id := "install-v1." + strings.Repeat("a", 32)
	state := "/Users/Fixture/Library/Application Support/excel-live-mcp"
	app := "/Users/Fixture/Applications/Excel MCP.app"
	discovery := func() setup.Discovery {
		return setup.Discovery{App: setup.PackageDiscovery{Path: app, Present: true}, Excel: setup.PackageDiscovery{Path: "/Applications/Microsoft Excel.app", Present: true},
			Clients: []setup.ClientDiscovery{
				{Client: setup.ClientCodex, Application: setup.PackageDiscovery{Path: "/Applications/Codex.app", Present: true}, ConfigPath: "/Users/Fixture/.codex/config.toml", NeedsDirectory: true, Directories: []string{"/Users/Fixture/.codex"}},
				{Client: setup.ClientClaudeDesktop, Application: setup.PackageDiscovery{Path: "/Applications/Claude.app", Present: true}, ConfigPath: "/Users/Fixture/Library/Application Support/Claude/claude_desktop_config.json", ConfigPresent: true},
				{Client: setup.ClientClaudeCode, Application: setup.PackageDiscovery{Path: "/Users/Fixture/.local/bin/claude", Present: true}, ConfigPath: "/Users/Fixture/.claude.json", ConfigPresent: true},
				{Client: setup.ClientGeminiCLI, Application: setup.PackageDiscovery{Path: "/Users/Fixture/.local/bin/gemini", Present: true}, ConfigPath: "/Users/Fixture/.gemini/settings.json", ConfigPresent: true},
				{Client: setup.ClientAntigravity, Application: setup.PackageDiscovery{Path: "/Applications/Antigravity.app", Present: true}, ConfigPath: "/Users/Fixture/.gemini/config/mcp_config.json", ConfigPresent: true},
			}}
	}
	report := setup.Report{Version: 1, GeneratedAt: now, Checks: []setup.Check{{Component: "private-state", State: setup.StateNotConfigured, Evidence: setup.EvidenceNone, NextAction: "approve-setup"}}}
	for _, scenario := range []string{"normal", "missing-client", "missing-excel", "profile-review", "private-review", "app-review"} {
		d := discovery()
		switch scenario {
		case "missing-client":
			d.Clients[2].Application = setup.PackageDiscovery{Issue: "confirm-executable"}
		case "missing-excel":
			d.Excel = setup.PackageDiscovery{Issue: "not-installed"}
		case "profile-review":
			d.Clients[0].ConfigPath, d.Clients[0].Issue = "", "profile-review"
		case "private-review":
			d.PrivateIssue = "reconcile-effects"
		case "app-review":
			d.App = setup.PackageDiscovery{Issue: "move-application"}
		}
		if err := setup.WriteSetupReadResponse(os.Stdout, setup.SetupReadResponse{Version: 1, Action: "status", Ready: d.ReadyToPlan(), Discovery: &d, Report: &report}); err != nil {
			return err
		}
	}
	for _, scenario := range []string{"first", "resume", "clients", "renewed", "replacement", "empty-clients", "noop", "existing-config"} {
		d := discovery()
		based := uint64(0)
		if scenario != "first" && scenario != "empty-clients" {
			based = 3
		}
		runtime := setup.RuntimeConfig{Version: 1, InstallationID: id, Generation: based + 1, AppBundle: app, Executable: app + "/Contents/MacOS/excel-live-mcp", StateDir: state,
			Listen: "127.0.0.1:33017", Origin: "https://127.0.0.1:33017", TLS: setup.TLSPaths{CA: state + "/tls/ca.pem", Certificate: state + "/tls/server-chain.pem", PrivateKey: state + "/tls/server-key.pem"}}
		if scenario == "renewed" || scenario == "replacement" {
			runtime.TLS.LeafGeneration = 3
			runtime.TLS.Certificate, runtime.TLS.PrivateKey = state+"/tls-leaf-3/server-chain.pem", state+"/tls-leaf-3/server-key.pem"
		}
		if scenario == "replacement" {
			runtime.TLS.AnchorGeneration, runtime.TLS.CA = 2, state+"/tls-anchor-2/ca.pem"
		}
		selected := []setup.Client{setup.ClientCodex, setup.ClientClaudeDesktop, setup.ClientClaudeCode, setup.ClientGeminiCLI, setup.ClientAntigravity}
		if scenario == "empty-clients" {
			selected, d.Clients = nil, nil
		}
		plan := setup.Plan{Version: 1, PlanID: id, BasedOnGeneration: based, CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute), Runtime: runtime, Clients: selected, Effects: []setup.PlannedEffect{{Kind: setup.EffectPrivateState}}}
		if based == 0 || scenario == "resume" {
			for _, kind := range []setup.EffectKind{setup.EffectTLS, setup.EffectTrust, setup.EffectService, setup.EffectManifest} {
				plan.Effects = append(plan.Effects, setup.PlannedEffect{Kind: kind})
			}
		}
		for _, client := range selected {
			if scenario == "noop" {
				continue
			}
			effect := setup.PlannedEffect{Kind: setup.EffectClient, Client: client}
			if scenario == "existing-config" {
				for _, target := range d.Clients {
					if target.Client == client {
						effect.Before = &setup.ResourceStamp{Path: target.ConfigPath, Identity: "fixture-identity", SHA256: strings.Repeat("b", 64)}
					}
				}
			}
			plan.Effects = append(plan.Effects, effect)
		}
		preview := setup.SetupPreview{Plan: plan, Discovery: d, ResumePrepared: scenario == "resume", Noop: scenario == "noop"}
		raw, err := json.Marshal(preview)
		if err != nil {
			return err
		}
		hash := sha256.Sum256(raw)
		if err := setup.WriteSetupApplyResponse(os.Stdout, setup.SetupApplyResponse{Version: 1, Action: "apply", Stage: "preview", PlanID: id,
			FirstInstall: based == 0 || scenario == "resume", ResumePrepared: scenario == "resume", Preview: &preview, PreviewSHA256: hex.EncodeToString(hash[:])}); err != nil {
			return err
		}
	}
	return nil
}
