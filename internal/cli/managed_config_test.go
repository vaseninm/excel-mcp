package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"strings"
	"testing"

	"excel-mcp/internal/setup"
)

func managedCLIConfig() setup.ManagedRuntime {
	root := "/Users/setup-test/Library/Application Support/excel-live-mcp"
	return setup.ManagedRuntime{Config: setup.RuntimeConfig{
		Version: setup.ModelVersion, InstallationID: "install-v1." + strings.Repeat("a", 32), Generation: 1,
		AppBundle: "/Applications/Excel MCP.app", Executable: "/Applications/Excel MCP.app/Contents/MacOS/excel-live-mcp",
		StateDir: root, Listen: "127.0.0.1:33017", Origin: "https://127.0.0.1:33017",
		TLS: setup.TLSPaths{CA: root + "/tls/ca.pem", Certificate: root + "/tls/server-chain.pem", PrivateKey: root + "/tls/server-key.pem"},
	}, ManifestPath: "/Users/setup-test/Library/Containers/com.microsoft.Excel/Data/Documents/wef/owned.xml"}
}

func TestAllManagedCommandsParseOneRuntimeWithoutCredentialEnvironment(t *testing.T) {
	config := managedCLIConfig()
	filename := config.Config.StateDir + "/runtime.json"
	deps := dependencies{userConfigDir: func() (string, error) { return "/Users/setup-test/Library/Application Support", nil },
		getenv: func(string) string { t.Fatal("managed command read a legacy secret environment override"); return "" },
		loadManagedRuntime: func(path string, use setup.RuntimeUse) (setup.ManagedRuntime, error) {
			if path != filename {
				t.Fatal("wrong config path")
			}
			return config, nil
		},
	}
	serve, help, err := parseServeOptions([]string{"--config", filename}, &bytes.Buffer{}, deps)
	if err != nil || help || serve.address != config.Config.Listen || serve.productionOrigin != config.Config.Origin || serve.stateDirectory != config.Config.StateDir || serve.certificatePath != config.Config.TLS.Certificate || serve.privateKeyPath != config.Config.TLS.PrivateKey || serve.assetsDirectory != "" {
		t.Fatalf("serve options: %v %+v", err, serve)
	}
	mcp, help, err := parseMCPOptions([]string{"--config", filename}, &bytes.Buffer{}, deps)
	if err != nil || help || mcp.relayEndpoint != config.Config.Origin || mcp.stateDirectory != config.Config.StateDir || mcp.certificateAuthorityPath != config.Config.TLS.CA {
		t.Fatalf("mcp options: %v %+v", err, mcp)
	}
	doctor, help, err := parseDoctorOptions([]string{"--config", filename}, &bytes.Buffer{}, deps)
	if err != nil || help || doctor.relayEndpoint != config.Config.Origin || doctor.stateDirectory != config.Config.StateDir || doctor.certificateAuthorityPath != config.Config.TLS.CA || doctor.manifestPath != config.ManifestPath {
		t.Fatalf("doctor options: %v %+v", err, doctor)
	}
	if configuredPairingSecret(filename, deps) != "" {
		t.Fatal("managed mode used a configured secret")
	}
	if serve.installation == nil {
		t.Fatal("managed serve lacks owner installation identity")
	}
	status, err := serve.installation.InstallationStatus(context.Background())
	if err != nil || status.InstallationID != config.Config.InstallationID || status.Generation != config.Config.Generation || status.Origin != config.Config.Origin {
		t.Fatal("managed identity source", err)
	}
}

func TestManagedConfigRejectsConflictingFlagsBeforeAnyLoad(t *testing.T) {
	deps := dependencies{userConfigDir: func() (string, error) { return "/Users/setup-test/Library/Application Support", nil },
		loadManagedRuntime: func(string, setup.RuntimeUse) (setup.ManagedRuntime, error) {
			t.Fatal("conflict loaded configuration")
			return setup.ManagedRuntime{}, nil
		},
		getenv: func(string) string { t.Fatal("conflict loaded secret"); return "" },
		loadKeyPair: func(string, string) (tls.Certificate, error) {
			t.Fatal("conflict loaded TLS key")
			return tls.Certificate{}, nil
		},
	}
	config := managedCLIConfig().Config.StateDir + "/runtime.json"
	cases := map[string][][]string{
		"serve":  {{"--listen", "127.0.0.1:33017"}, {"--state-dir", "/tmp/state"}, {"--tls-cert", "cert.pem"}, {"--tls-key", "key.pem"}, {"--origin", "https://127.0.0.1:33017"}, {"--dev-origin", "http://localhost:5173"}, {"--unsafe-external-bind=false"}, {"--assets-dir", "/tmp/assets"}},
		"mcp":    {{"--relay", "https://127.0.0.1:33017"}, {"--state-dir", "/tmp/state"}, {"--tls-ca", "CA.pem"}},
		"doctor": {{"--relay", "https://127.0.0.1:33017"}, {"--state-dir", "/tmp/state"}, {"--tls-ca", "CA.pem"}, {"--manifest", "manifest.xml"}},
	}
	for command, overrides := range cases {
		for _, override := range overrides {
			t.Run(command+"/"+override[0], func(t *testing.T) {
				arguments := append([]string{command, "--config", config}, override...)
				var stdout, stderr bytes.Buffer
				if code := run(context.Background(), arguments, &stdout, &stderr, deps); code != 2 || stdout.Len() != 0 {
					t.Fatalf("invalid config run: %d %s", code, stderr.String())
				}
			})
		}
	}
}

func TestManagedConfigHelpAndInvalidOrCorruptConfigFailClosed(t *testing.T) {
	deps := dependencies{userConfigDir: func() (string, error) { return "/Users/setup-test/Library/Application Support", nil },
		loadManagedRuntime: func(string, setup.RuntimeUse) (setup.ManagedRuntime, error) {
			return setup.ManagedRuntime{}, setup.ErrStateCorrupt
		},
	}
	for _, command := range []string{"serve", "mcp", "doctor"} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), []string{command, "--help"}, &stdout, &stderr, deps); code != 0 || !strings.Contains(stderr.String(), "-config") {
			t.Fatal("managed flag missing from help")
		}
		for _, filename := range []string{"", "runtime.json", "/tmp/../runtime.json", "/Users/setup-test/Library/Application Support/excel-live-mcp/runtime.json"} {
			stderr.Reset()
			if code := run(context.Background(), []string{command, "--config", filename}, &stdout, &stderr, deps); code != 2 {
				t.Fatalf("invalid config accepted: %d", code)
			}
		}
	}
	deps.loadManagedRuntime = func(string, setup.RuntimeUse) (setup.ManagedRuntime, error) {
		value := managedCLIConfig()
		value.Config.Origin = "http://127.0.0.1:33017"
		return value, nil
	}
	if _, _, err := parseMCPOptions([]string{"--config", "/tmp/runtime.json"}, &bytes.Buffer{}, deps); !errors.Is(err, setup.ErrInvalidModel) {
		t.Fatal("injected invalid runtime bypassed common validation", err)
	}
}

func TestManagedGeneratedStdioCommandIsAcceptedAndLabelCannotBypassValidation(t *testing.T) {
	managed := managedCLIConfig()
	deps := dependencies{userConfigDir: func() (string, error) { return "/Users/setup-test/Library/Application Support", nil },
		loadManagedRuntime: func(string, setup.RuntimeUse) (setup.ManagedRuntime, error) { return managed, nil },
	}
	for _, client := range []setup.Client{setup.ClientCodex, setup.ClientClaudeDesktop, setup.ClientClaudeCode} {
		command, err := setup.ManagedStdioCommand(managed.Config, client)
		if err != nil {
			t.Fatal(err)
		}
		options, help, err := parseMCPOptions(command.Args[1:], &bytes.Buffer{}, deps)
		if err != nil || help || options.clientName != string(client) {
			t.Fatalf("generated command rejected: %v", err)
		}
	}
	for _, label := range []string{"unknown", "codex --secret", "pair-v1.do-not-echo"} {
		_, _, err := parseMCPOptions([]string{"--config", managed.Config.StateDir + "/runtime.json", "--client-name", label}, &bytes.Buffer{}, deps)
		if !errors.Is(err, setup.ErrInvalidModel) || strings.Contains(err.Error(), label) {
			t.Fatal("untrusted client label accepted or echoed", err)
		}
	}
	_, _, err := parseMCPOptions([]string{"--config", managed.Config.StateDir + "/runtime.json", "--client-name", "codex", "--relay", managed.Config.Origin}, &bytes.Buffer{}, deps)
	if err == nil {
		t.Fatal("informational label bypassed config conflict")
	}
}
