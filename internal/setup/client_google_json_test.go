package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestGoogleClientJSONCEntryLifecycle(t *testing.T) {
	inputs := []string{`{}`, `{/*keep*/}`, `{"unknown":9007199254740993123456789}`, "{\r\n // keep top\r\n \"unknown\": [true]\r\n}",
		`{"mcpServers":{/* keep foreign */"other":{"command":"keep","args":["https://example.com/*path*/"]}},"approval":"keep"}`,
		`{"mcpServers":{},"settings":{"note":"a\\\"//b"}}`}
	for _, client := range []Client{ClientGeminiCLI, ClientAntigravity} {
		for _, source := range inputs {
			t.Run(string(client)+source, func(t *testing.T) {
				before := []byte(source)
				edit, err := editGoogleJSON(before, testRuntime(), client, nil, false)
				if err != nil || !edit.Changed || edit.BeforeSHA256 != clientDigest(before) || !edit.BeforeExists {
					t.Fatal("create", err)
				}
				if strings.Contains(source, "keep top") && !bytes.Contains(edit.After, []byte("// keep top")) {
					t.Fatal("comment lost")
				}
				if strings.Contains(source, "keep foreign") && !bytes.Contains(edit.After, []byte(`/* keep foreign */"other":{"command":"keep","args":["https://example.com/*path*/"]}`)) {
					t.Fatal("foreign source rewritten")
				}
				owned := &OwnedClientEntry{InstallationID: testRuntime().InstallationID, Client: client, EntrySHA256: edit.EntrySHA256}
				rerun, err := editGoogleJSON(edit.After, testRuntime(), client, owned, false)
				if err != nil || rerun.Changed || !bytes.Equal(edit.After, rerun.After) {
					t.Fatal("no-op", err)
				}
				sha, present, err := discoveryEntry(client, edit.After)
				if err != nil || !present || sha != edit.EntrySHA256 {
					t.Fatal("ownership reader", err)
				}
				removed, err := editGoogleJSON(edit.After, testRuntime(), client, owned, true)
				if err != nil || !removed.Changed {
					t.Fatal("remove", err)
				}
				a, _ := googleJSON(before)
				b, err := googleJSON(removed.After)
				if err != nil {
					t.Fatal("removed source invalid", err)
				}
				left, _ := jsonObject(a)
				right, _ := jsonObject(b)
				for key, value := range left {
					if key != "mcpServers" && string(value) != string(right[key]) {
						t.Fatal("foreign root changed", key)
					}
				}
				_, present, err = discoveryEntry(client, removed.After)
				if err != nil || present {
					t.Fatal("managed entry retained", err)
				}
			})
		}
		edit, err := editGoogleJSON(nil, testRuntime(), client, nil, false)
		if err != nil || edit.BeforeExists || !edit.Changed {
			t.Fatal("missing file", err)
		}
	}
}

func TestGoogleClientRemovalPositionsAndUpdate(t *testing.T) {
	for _, template := range []string{`{"mcpServers":{ENTRY,"other":{"command":"keep"}}}`, `{"mcpServers":{"other":{"command":"keep"},ENTRY}}`, `{"mcpServers":{ENTRY/*keep*/}}`} {
		created, err := EditAntigravity(nil, testRuntime(), nil, false)
		if err != nil {
			t.Fatal(err)
		}
		root, _ := jsonObject(created.After)
		entries, _ := jsonObject(root["mcpServers"])
		data := []byte(strings.ReplaceAll(template, "ENTRY", `"excel-live-mcp":`+string(entries[ManagedServerName])))
		owned := &OwnedClientEntry{InstallationID: testRuntime().InstallationID, Client: ClientAntigravity, EntrySHA256: created.EntrySHA256}
		remove, err := EditAntigravity(data, testRuntime(), owned, true)
		if err != nil || validateClientConfiguration(ClientAntigravity, remove.After) != nil {
			t.Fatal("remove position", err)
		}
		updated := testRuntime()
		updated.AppBundle = "/Applications/Excel MCP.app"
		updated.Executable = updated.AppBundle + "/Contents/MacOS/excel-live-mcp"
		change, err := EditAntigravity(data, updated, owned, false)
		if err != nil || !change.Changed || change.EntrySHA256 == created.EntrySHA256 {
			t.Fatal("update", err)
		}
		if _, err := EditAntigravity(change.After, updated, owned, true); !errors.Is(err, ErrClientOwnership) {
			t.Fatal("stale ownership accepted", err)
		}
	}
}

func TestGoogleClientMalformedAndPolicyRefusals(t *testing.T) {
	for _, value := range []string{"", "null", "[]", "{", `{"x":1,}`, `{"x":[1,]}`, `{"x":1,"x":2}`, `{"x":1,"\u0078":2}`, `{"mcpServers":null}`, `{"mcpServers":{"other":{"args":[null]}}}`, `{"x":"\ud800"}`, "{/*unfinished}", "{\xff:1}"} {
		for _, client := range []Client{ClientGeminiCLI, ClientAntigravity} {
			if _, err := editGoogleJSON([]byte(value), testRuntime(), client, nil, false); err == nil {
				t.Fatal("unsafe source accepted", client, value)
			}
		}
	}
	for _, value := range []string{`{"mcp":{"excluded":["excel-live-mcp"]}}`, `{"mcp":{"allowed":["other"]}}`, `{"mcp":{"serverCommand":"keep"}}`} {
		if _, err := EditGeminiCLI([]byte(value), testRuntime(), nil, false); !errors.Is(err, ErrClientRestricted) {
			t.Fatal("restriction bypass", err)
		}
	}
	_, err := EditGeminiCLI([]byte(`{"mcp":{"allowed":["excel-live-mcp"]},"approvalMode":"keep"}`), testRuntime(), nil, false)
	if err != nil {
		t.Fatal("allowed server rejected", err)
	}
	created, _ := EditGeminiCLI(nil, testRuntime(), nil, false)
	if _, err := EditGeminiCLI(created.After, testRuntime(), nil, false); !errors.Is(err, ErrClientCollision) {
		t.Fatal("manual entry adopted")
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(created.After, &root) != nil {
		t.Fatal("new file not strict JSON")
	}
}
