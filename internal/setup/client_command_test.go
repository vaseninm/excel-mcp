package setup

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestManagedClientCommandsUseAbsoluteDirectArgsAndNoInitialBook(t *testing.T) {
	config := testRuntime()
	commands := make(map[Client]StdioCommand)
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode, ClientGeminiCLI, ClientAntigravity} {
		command, err := ManagedStdioCommand(config, client)
		if err != nil || command.Validate(config, client) != nil {
			t.Fatal(err)
		}
		if command.Command != config.Executable || len(command.Args) != 5 || command.Args[0] != "mcp" || command.Args[2] != config.StateDir+"/runtime.json" || command.Args[4] != string(client) {
			t.Fatal("managed command drifted")
		}
		data, err := json.Marshal(command)
		if err != nil {
			t.Fatal(err)
		}
		for _, forbidden := range []string{"pair-v1.", "bootstrap=", "selected_workbook", "--session", "--relay", "--tls-key", "serve", "/bin/sh", "/bin/bash"} {
			if strings.Contains(string(data), forbidden) {
				t.Fatal("managed command includes secret/shell/selection/relay bootstrap")
			}
		}
		commands[client] = command
	}
	// Separate argv backing arrays prevent one target adapter from accidentally
	// changing another client's command/label. Processes retain independent state.
	commands[ClientCodex].Args[4] = "changed"
	if commands[ClientClaudeDesktop].Args[4] != string(ClientClaudeDesktop) || commands[ClientClaudeCode].Args[4] != string(ClientClaudeCode) {
		t.Fatal("clients share mutable command args")
	}
}

func TestManagedCommandRefusesArbitraryExecutionOrCredentialArgs(t *testing.T) {
	config := testRuntime()
	for _, change := range []func(*StdioCommand){
		func(c *StdioCommand) { c.Command = "/bin/sh" }, func(c *StdioCommand) { c.Command = "relative" },
		func(c *StdioCommand) { c.Args[0] = "serve" }, func(c *StdioCommand) { c.Args[2] = "/tmp/other/runtime.json" },
		func(c *StdioCommand) { c.Args = append(c.Args, "--secret", "pair-v1.not-a-real-key") },
		func(c *StdioCommand) { c.Args = append(c.Args, "--session", "book-name") },
	} {
		command, err := ManagedStdioCommand(config, ClientCodex)
		if err != nil {
			t.Fatal(err)
		}
		change(&command)
		if command.Validate(config, ClientCodex) == nil {
			t.Fatal("arbitrary command accepted")
		}
	}
	if _, err := ManagedStdioCommand(config, "setup-probe"); err == nil {
		t.Fatal("wizard probe selected as a client")
	}
	for _, label := range []string{"codex", "claude-desktop", "claude-code", "gemini-cli", "antigravity", "setup-probe", ""} {
		if !ValidClientLabel(label) {
			t.Fatal("known informational label rejected")
		}
	}
	for _, label := range []string{"astra", "codex --anything", "pair-v1.not-a-real-key"} {
		if ValidClientLabel(label) {
			t.Fatal("arbitrary label accepted")
		}
	}
}
