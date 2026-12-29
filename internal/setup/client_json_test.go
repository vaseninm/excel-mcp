package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func jsonClientEntry(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()
	root, err := jsonObject(data)
	if err != nil {
		t.Fatal(err)
	}
	servers, err := jsonObject(root["mcpServers"])
	if err != nil {
		t.Fatal(err)
	}
	entry, err := jsonObject(servers[ManagedServerName])
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func ownedJSONEntry(config RuntimeConfig, client Client, edit ClientEdit) *OwnedClientEntry {
	return &OwnedClientEntry{InstallationID: config.InstallationID, Client: client, EntrySHA256: edit.EntrySHA256}
}

func TestClaudeDesktopMissingAndExistingConfig(t *testing.T) {
	config := testRuntime()
	for _, data := range [][]byte{nil, []byte(`{}`), []byte(`{"mcpServers":{}}`)} {
		edit, err := EditClaudeDesktop(data, config, nil, false)
		if err != nil || !edit.Changed || edit.BeforeExists != (data != nil) || edit.BeforeSHA256 != clientDigest(data) || !digest(edit.EntrySHA256) {
			t.Fatalf("invalid preview: %+v %v", edit, err)
		}
		fields := jsonClientEntry(t, edit.After)
		var executable string
		var args []string
		if len(fields) != 2 || json.Unmarshal(fields["command"], &executable) != nil || json.Unmarshal(fields["args"], &args) != nil {
			t.Fatal("unexpected managed entry")
		}
		if err := (StdioCommand{Command: executable, Args: args}).Validate(config, ClientClaudeDesktop); err != nil {
			t.Fatal(err)
		}
		rerun, err := EditClaudeDesktop(edit.After, config, ownedJSONEntry(config, ClientClaudeDesktop, edit), false)
		if err != nil || rerun.Changed || !bytes.Equal(rerun.After, edit.After) || rerun.EntrySHA256 != edit.EntrySHA256 {
			t.Fatal("healthy rerun changed settings", err)
		}
	}
}

func TestClaudeDesktopPreservesUnknownSettingsAndOtherServers(t *testing.T) {
	before := []byte(`{
  "unknown": {"precise":90071992547409931234567890,"unbounded":1e999,"emoji":"\ud83d\ude00"},
  "preferences":{"disableAutoUpdates":true,"approvals":["keep","all"]},
  "mcpServers": {
    "remote": {"type":"http","url":"https://example.invalid","headers":{"Authorization":"fixture-only"},"unknown":[1,true,null]},
    "local": {"command":"other","args":["a b","русский"],"env":{"KEY":"fixture-only"},"disabled":true}
  }
}`)
	original := bytes.Clone(before)
	edit, err := EditClaudeDesktop(before, testRuntime(), nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, original) {
		t.Fatal("mutated input buffer")
	}
	oldRoot, _ := jsonObject(before)
	newRoot, _ := jsonObject(edit.After)
	for _, key := range []string{"unknown", "preferences"} {
		if !sameJSON(oldRoot[key], newRoot[key]) {
			t.Fatalf("changed unrelated settings %s", key)
		}
	}
	oldServers, _ := jsonObject(oldRoot["mcpServers"])
	newServers, _ := jsonObject(newRoot["mcpServers"])
	for _, name := range []string{"remote", "local"} {
		if !sameJSON(oldServers[name], newServers[name]) {
			t.Fatalf("changed another server %s", name)
		}
	}
	if !strings.Contains(string(edit.After), "90071992547409931234567890") || !strings.Contains(string(edit.After), "1e999") {
		t.Fatal("lossy numeric round trip")
	}
}

func sameJSON(left, right []byte) bool {
	var a, b bytes.Buffer
	return json.Compact(&a, left) == nil && json.Compact(&b, right) == nil && bytes.Equal(a.Bytes(), b.Bytes())
}

func TestClaudeDesktopRejectsMalformedAndAmbiguousConfig(t *testing.T) {
	for _, data := range []string{
		``, `null`, `[]`, `true`, `"text"`, `{`, `{}`, // {} is handled separately below
		`{"mcpServers":null}`, `{"mcpServers":[]}`, `{"mcpServers":{"a":null}}`,
		`{"mcpServers":{"a":{"command":5}}}`, `{"mcpServers":{"a":{"args":"bad"}}}`,
		`{"mcpServers":{"a":{"args":[null]}}}`, `{"mcpServers":{"a":{"args":[1]}}}`,
		`{"mcpServers":{"a":{"args":null}}}`, `{"mcpServers":{"a":{"env":[]}}}`,
		`{"mcpServers":{"a":{"env":{"X":false}}}}`, `{"mcpServers":{"a":{"headers":null}}}`,
		`{"mcpServers":{"a":{"command": null }}}`,
		`{"mcpServers":{},"mcpServers":{}}`, `{"mcpServers":{},"mcp\u0053ervers":{}}`,
		`{"unknown":{"duplicate":1,"duplicate":2}}`, `{"mcpServers":{"a":{"env":{"X":"a","X":"b"}}}}`,
		`{"x":"\ud800"}`, `{"x":"\udc00"}`, `{"x":"\ud800\u0041"}`, `{"x":"\ud800x"}`,
		`{"x":"\ud800\ud800"}`, `{"x":"\uXXXX"}`, `{"x":"\u123"}`, `{} {}`,
		`{"trailing":true,}`, `{"comment"://no\n true}`,
	} {
		if data == `{}` {
			continue
		}
		t.Run(data, func(t *testing.T) {
			if edit, err := EditClaudeDesktop([]byte(data), testRuntime(), nil, false); !errors.Is(err, ErrClientConfig) || edit.After != nil {
				t.Fatalf("accepted malformed input: %v", err)
			}
		})
	}
	for _, data := range [][]byte{bytes.Repeat([]byte(" "), MaxClientConfigBytes+1), {0xff}, []byte(`{"x":` + strings.Repeat(`[`, 40) + `0` + strings.Repeat(`]`, 40) + `}`)} {
		if _, err := EditClaudeDesktop(data, testRuntime(), nil, false); !errors.Is(err, ErrClientConfig) {
			t.Fatal("accepted unbounded/deep/invalid UTF-8 config")
		}
	}
}

func TestClaudeDesktopNeverAdoptsSameNameEvenWhenCommandMatches(t *testing.T) {
	config := testRuntime()
	edit, err := EditClaudeDesktop(nil, config, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, remove := range []bool{false, true} {
		if _, err := EditClaudeDesktop(edit.After, config, nil, remove); !errors.Is(err, ErrClientCollision) {
			t.Fatal("adopted or removed unowned matching entry")
		}
	}
	if _, err := EditClaudeDesktop([]byte(`{"mcpServers":{"excel-live-mcp":{"command":"foreign"}}}`), config, nil, false); !errors.Is(err, ErrClientCollision) {
		t.Fatal("overwrote foreign same-name entry")
	}
}

func TestClaudeDesktopOwnershipBindsInstallationClientAndEntireEntry(t *testing.T) {
	config := testRuntime()
	edit, _ := EditClaudeDesktop(nil, config, nil, false)
	for _, owned := range []*OwnedClientEntry{
		{InstallationID: "install-v1." + strings.Repeat("f", 32), Client: ClientClaudeDesktop, EntrySHA256: edit.EntrySHA256},
		{InstallationID: config.InstallationID, Client: ClientClaudeCode, EntrySHA256: edit.EntrySHA256},
		{InstallationID: config.InstallationID, Client: ClientClaudeDesktop, EntrySHA256: strings.Repeat("f", 64)},
		{InstallationID: config.InstallationID, Client: ClientClaudeDesktop, EntrySHA256: "malformed"},
	} {
		if _, err := EditClaudeDesktop(edit.After, config, owned, false); !errors.Is(err, ErrClientOwnership) {
			t.Fatal("invalid ownership accepted")
		}
	}
	owned := ownedJSONEntry(config, ClientClaudeDesktop, edit)
	for _, before := range [][]byte{nil, []byte(`{}`), bytes.Replace(edit.After, []byte(`"command":`), []byte(`"disabled":true,"command":`), 1)} {
		if _, err := EditClaudeDesktop(before, config, owned, false); !errors.Is(err, ErrClientOwnership) {
			t.Fatal("missing/changed owned entry was overwritten")
		}
	}
}

func TestClaudeDesktopUpdatesOwnedEntryAndRemovesOnlyOwnSubtree(t *testing.T) {
	config := testRuntime()
	first, _ := EditClaudeDesktop([]byte(`{"mcpServers":{"other":{"command":"keep"}},"disabledMcpServers":["excel-live-mcp"],"approvals":{"keep":true}}`), config, nil, false)
	owned := ownedJSONEntry(config, ClientClaudeDesktop, first)
	updatedConfig := config
	updatedConfig.AppBundle = "/Applications/Excel MCP.app"
	updatedConfig.Executable = updatedConfig.AppBundle + "/Contents/MacOS/excel-live-mcp"
	updated, err := EditClaudeDesktop(first.After, updatedConfig, owned, false)
	if err != nil || !updated.Changed || updated.EntrySHA256 == first.EntrySHA256 {
		t.Fatal("owned update failed", err)
	}
	removed, err := EditClaudeDesktop(updated.After, updatedConfig, ownedJSONEntry(config, ClientClaudeDesktop, updated), true)
	if err != nil || !removed.Changed || removed.EntrySHA256 != "" {
		t.Fatal("owned removal failed", err)
	}
	root, _ := jsonObject(removed.After)
	servers, _ := jsonObject(root["mcpServers"])
	if len(servers) != 1 || servers["other"] == nil || root["disabledMcpServers"] == nil || root["approvals"] == nil {
		t.Fatal("removal changed unrelated settings or restrictions")
	}
	for _, before := range [][]byte{nil, []byte("{ \"unchanged\": true }\n")} {
		absent, err := EditClaudeDesktop(before, config, nil, true)
		if err != nil || absent.Changed || !bytes.Equal(absent.After, before) {
			t.Fatal("absent removal changed config", err)
		}
	}
}

func TestClaudeDesktopNoopDoesNotAliasCallerBuffer(t *testing.T) {
	config := testRuntime()
	first, _ := EditClaudeDesktop(nil, config, nil, false)
	before := append([]byte(" \n"), first.After...)
	edit, err := EditClaudeDesktop(before, config, ownedJSONEntry(config, ClientClaudeDesktop, first), false)
	if err != nil || edit.Changed || !bytes.Equal(edit.After, before) {
		t.Fatal("formatting changed for no-op", err)
	}
	edit.After[0] = 'x'
	if before[0] != ' ' {
		t.Fatal("returned buffer aliases caller input")
	}
}

func TestStrictJSONAllowsEscapedBackslashesAndPairedSurrogates(t *testing.T) {
	for _, data := range []string{`{"x":"\\ud800"}`, `{"x":"\ud83d\ude00"}`, `{"x":"😀"}`, `{"x":"\u0041"}`} {
		if _, err := EditClaudeDesktop([]byte(data), testRuntime(), nil, false); err != nil {
			t.Fatal("rejected valid string", err)
		}
	}
}

func FuzzClaudeDesktopJSON(f *testing.F) {
	for _, seed := range []string{`{}`, `{"mcpServers":{}}`, `{"unknown":[1,true,null]}`, `{"x":"\ud800"}`, `{"x":"\\ud800"}`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		original := bytes.Clone(data)
		edit, err := EditClaudeDesktop(data, testRuntime(), nil, false)
		if !bytes.Equal(data, original) {
			t.Fatal("input mutated")
		}
		if err != nil {
			if edit.After != nil || strings.Contains(err.Error(), "fixture-secret") {
				t.Fatal("failed edit returned settings")
			}
			return
		}
		if validateClientJSON(edit.After) != nil {
			t.Fatal("published invalid JSON preview")
		}
		rerun, err := EditClaudeDesktop(edit.After, testRuntime(), ownedJSONEntry(testRuntime(), ClientClaudeDesktop, edit), false)
		if err != nil || rerun.Changed || !bytes.Equal(rerun.After, edit.After) {
			t.Fatal("preview is not idempotent", err)
		}
	})
}
