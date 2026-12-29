//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
)

func TestClientConfigurationReadinessDoesNotGrantOwnership(t *testing.T) {
	env, request, catalog := discoveryFixture(t)
	request.Clients = []Client{ClientCodex}
	state, err := OpenPrivateState(env.Platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := state.InitializeJournalled(stateRuntime(env.Platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	parent := path.Join(env.Platform.HomeDir, ".codex")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	catalog.directory(parent)
	edit, err := EditCodex(nil, snapshot.Runtime, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	filename := path.Join(parent, "config.toml")
	writeFixture(t, filename, edit.After)
	var previous Report
	for run := 0; run < 2; run++ {
		discovery, err := DiscoverSetup(context.Background(), env, request)
		if err != nil {
			t.Fatal(err)
		}
		report, err := DiscoveryStatus(discovery, testNow())
		if err != nil {
			t.Fatal(err)
		}
		config := diagnosticCheck(t, report, "client-config", ClientCodex)
		connection := diagnosticCheck(t, report, "client-connection", ClientCodex)
		if config.State != StateConfigured || connection.State != StateNotTested || connection.Evidence != EvidenceNone {
			t.Fatal("readiness or connection evidence conflated", config, connection)
		}
		if discovery.Clients[0].owned != nil || discovery.ReadyToPlan() {
			t.Fatal("readiness granted write authority")
		}
		if _, err := PreviewSetup(context.Background(), env, request, nil); !errors.Is(err, ErrDiscovery) {
			t.Fatal("unowned entry became editable", err)
		}
		for _, check := range report.Checks {
			if check.Client == ClientClaudeDesktop {
				t.Fatal("unselected Claude entered status")
			}
		}
		if run > 0 && !reflect.DeepEqual(previous, report) {
			t.Fatal("repeat status changed")
		}
		previous = report
	}
	if after, _ := os.ReadFile(filename); !bytes.Equal(after, edit.After) {
		t.Fatal("status changed config")
	}
	opened, err := OpenPrivateState(env.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := opened.Load()
	_ = opened.Close()
	if err != nil || !reflect.DeepEqual(snapshot, after) {
		t.Fatal("status changed private state", err)
	}
}

func TestClientConfigurationSemanticVariantsAndSpecificFailures(t *testing.T) {
	env, _, catalog := discoveryFixture(t)
	runtime := stateRuntime(env.Platform)
	snapshot := &Snapshot{Runtime: runtime}
	command, _ := ManagedStdioCommand(runtime, ClientCodex)
	args, _ := json.Marshal(command.Args)
	double := "[mcp_servers.excel-live-mcp]\ncommand = " + `"` + command.Command + `"` + "\nargs = " + string(args) + "\n"
	single := "[mcp_servers.'excel-live-mcp']\nargs = ['" + strings.Join(command.Args, "', '") + "']\ncommand = '" + command.Command + "'\n"
	for _, scenario := range []struct {
		name, data, code string
		state            State
	}{
		{"double-quotes", double, "", StateConfigured},
		{"single-quotes-reordered", single, "", StateConfigured},
		{"unrelated-edits", "model = 'fixture'\n# new comment\n" + single + "\n[mcp_servers.other]\ncommand = '/other'\n", "", StateConfigured},
		{"command", strings.Replace(double, command.Command, "/different-command", 1), "COMMAND_CONFLICT", StateConflict},
		{"args", strings.Replace(double, "--client-name", "--different-arg", 1), "ARGS_CONFLICT", StateConflict},
		{"disabled", double + "enabled = false\n", "CLIENT_DISABLED", StateConflict},
		{"transport", double + "url = 'https://example.invalid'\n", "TRANSPORT_CONFLICT", StateConflict},
		{"malformed", "broken = [", "CONFIG_INVALID", StateFailed},
		{"absent", "model = 'fixture'\n", "", StateNotConfigured},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			client := ClientDiscovery{Client: ClientCodex, file: ClientFileSnapshot{Data: []byte(scenario.data)}}
			check := clientConfigurationStatus(client, snapshot, catalog)
			if check.State != scenario.state || check.Code != scenario.code {
				t.Fatal(check)
			}
			if check.State == StateConfigured && check.Evidence != EvidenceConfiguration {
				t.Fatal(check)
			}
			raw, _ := json.Marshal(check)
			if bytes.Contains(raw, []byte("different-command")) {
				t.Fatal("untrusted config entered diagnostic")
			}
		})
	}
	client := ClientDiscovery{Client: ClientCodex, file: ClientFileSnapshot{Data: []byte(double)}}
	if check := clientConfigurationStatus(client, nil, catalog); check.State != StateNotTested || check.Code != "RUNTIME_UNAVAILABLE" {
		t.Fatal(check)
	}
	delete(catalog.files, runtime.Executable)
	if check := clientConfigurationStatus(client, snapshot, catalog); check.State != StateFailed || check.Code != "BINARY_UNAVAILABLE" {
		t.Fatal(check)
	}
}

func TestRuntimeDiagnosticMissingAndMalformed(t *testing.T) {
	for _, scenario := range []string{"missing", "malformed"} {
		t.Run(scenario, func(t *testing.T) {
			env, request, _ := discoveryFixture(t)
			request.Clients = []Client{ClientCodex}
			state, err := OpenPrivateState(env.Platform, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			_, err = state.InitializeJournalled(stateRuntime(env.Platform), testNow())
			if err != nil {
				t.Fatal(err)
			}
			_ = state.Close()
			filename := path.Join(env.Platform.ConfigDir, "excel-live-mcp", runtimeFile)
			code := "RUNTIME_INVALID"
			if scenario == "missing" {
				if err := os.Remove(filename); err != nil {
					t.Fatal(err)
				}
				code = "RUNTIME_MISSING"
			} else {
				writeFixture(t, filename, []byte(`{"secret":"DO-NOT-ECHO"}`))
			}
			discovery, err := DiscoverSetup(context.Background(), env, request)
			if err != nil {
				t.Fatal(err)
			}
			report, err := DiscoveryStatus(discovery, testNow())
			if err != nil {
				t.Fatal(err)
			}
			check := diagnosticCheck(t, report, "private-state", "")
			if check.Code != code {
				t.Fatal(check)
			}
			raw, _ := json.Marshal(report)
			if bytes.Contains(raw, []byte("DO-NOT-ECHO")) {
				t.Fatal("secret entered report")
			}
		})
	}
}

func TestJSONClientReadinessUsesIndependentClientArguments(t *testing.T) {
	env, _, catalog := discoveryFixture(t)
	runtime := stateRuntime(env.Platform)
	for _, client := range []Client{ClientClaudeDesktop, ClientClaudeCode, ClientGeminiCLI, ClientAntigravity} {
		command, _ := ManagedStdioCommand(runtime, client)
		raw, _ := json.Marshal(map[string]any{"unrelated": "DO-NOT-ECHO", "mcpServers": map[string]any{ManagedServerName: command}})
		found := ClientDiscovery{Client: client, file: ClientFileSnapshot{Data: raw}}
		check := clientConfigurationStatus(found, &Snapshot{Runtime: runtime}, catalog)
		if check.State != StateConfigured {
			t.Fatal(client, check)
		}
		raw = bytes.ReplaceAll(raw, []byte(`"--client-name"`), []byte(`"--other-flag"`))
		found.file.Data = raw
		if check := clientConfigurationStatus(found, &Snapshot{Runtime: runtime}, catalog); check.State != StateConflict || check.Code != "ARGS_CONFLICT" {
			t.Fatal(client, check)
		}
	}
}
