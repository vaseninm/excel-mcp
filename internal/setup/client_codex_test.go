package setup

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func codexOwned(t *testing.T, data []byte, config RuntimeConfig) *OwnedClientEntry {
	t.Helper()
	root, err := readCodexTOML(data)
	if err != nil {
		t.Fatal(err)
	}
	servers := root["mcp_servers"].(map[string]any)
	return &OwnedClientEntry{InstallationID: config.InstallationID, Client: ClientCodex, EntrySHA256: tomlEntryDigest(servers[ManagedServerName].(map[string]any))}
}

func movedRuntime() RuntimeConfig {
	config := testRuntime()
	config.AppBundle = "/Applications/Excel MCP.app"
	config.Executable = config.AppBundle + "/Contents/MacOS/excel-live-mcp"
	return config
}

func TestCodexAddsOnlyNamedTableAndPreservesAllOriginalBytes(t *testing.T) {
	for _, before := range [][]byte{
		nil, {}, []byte("# header\nmodel = 'keep'"), []byte("# header\r\nmodel = 'keep'\r\n"),
		[]byte(`# lookalike header is a comment: [mcp_servers.excel-live-mcp]
model = "keep"
text = """
[mcp_servers.excel-live-mcp]
command = "not real syntax"
"""
literal = '''
even more "[mcp_servers.excel-live-mcp]"
'''
[mcp_servers."other.server"] # quoted server
command = 'keep'
args = [ "space arg", "русский" ]
[unknown.nested]
value = 1979-05-27T07:32:00Z
float = nan
`),
	} {
		original := bytes.Clone(before)
		edit, err := EditCodex(before, testRuntime(), nil, false)
		if err != nil || !edit.Changed || !digest(edit.EntrySHA256) || edit.BeforeExists != (before != nil) {
			t.Fatal("add failed", err)
		}
		if !bytes.HasPrefix(edit.After, before) || !bytes.Equal(before, original) {
			t.Fatal("changed unrelated bytes or input buffer")
		}
		root, err := readCodexTOML(edit.After)
		if err != nil {
			t.Fatal(err)
		}
		servers := root["mcp_servers"].(map[string]any)
		entry := servers[ManagedServerName].(map[string]any)
		command, _ := ManagedStdioCommand(testRuntime(), ClientCodex)
		if len(entry) != 2 || entry["command"] != command.Command || !strings.Contains(string(edit.After), "codex") {
			t.Fatal("unexpected managed command")
		}
		rerun, err := EditCodex(edit.After, testRuntime(), ownedJSONEntry(testRuntime(), ClientCodex, edit), false)
		if err != nil || rerun.Changed || !bytes.Equal(rerun.After, edit.After) {
			t.Fatal("healthy rerun changed bytes", err)
		}
	}
}

func TestCodexQuotedDottedNestedAndMultilineOwnedRegions(t *testing.T) {
	config := testRuntime()
	for _, before := range []string{
		`# untouched head
["mcp_servers".'excel-live-mcp'] # table comment
command   = '''old binary''' # keep trailing command comment
args = [ # owned old args
 'old',
]
enabled = false # native user restriction
[mcp_servers.excel-live-mcp.env]
PATH = '/keep this exactly' # nested unknown
[mcp_servers.other]
command = 'unchanged' # unrelated comment
`,
		`# untouched root
mcp_servers."excel-live-mcp"."command" = """old
binary""" # trailing comment
mcp_servers.'excel-live-mcp'.args = ['old'] # args comment
mcp_servers.excel-live-mcp.enabled = false
unrelated = { key = "[mcp_servers.excel-live-mcp]" }
`,
		`[mcp_servers]
"excel-live-mcp".command = 'old' # command note
"excel-live-mcp".args = ['old'] # args note
"excel-live-mcp".enabled = false
[tail]
key = '''unchanged
string'''
`,
	} {
		data := []byte(before)
		regions, err := codexRegions(data)
		if err != nil || regions.unsupported || !regions.command.present || !regions.args.present {
			t.Fatal("supported shape not recognized", err)
		}
		owned := codexOwned(t, data, config)
		edit, err := EditCodex(data, config, owned, false)
		if err != nil || !edit.Changed {
			t.Fatal("owned update failed", err)
		}
		// Delete exactly the two old/new value ranges from both documents. The
		// remaining bytes must match, including table spelling and comments.
		oldRest, _ := patchTOML(data, []tomlPatch{{start: regions.command.start, end: regions.command.end}, {start: regions.args.start, end: regions.args.end}})
		newRegions, _ := codexRegions(edit.After)
		newRest, _ := patchTOML(edit.After, []tomlPatch{{start: newRegions.command.start, end: newRegions.command.end}, {start: newRegions.args.start, end: newRegions.args.end}})
		if !bytes.Equal(oldRest, newRest) {
			t.Fatal("edit changed bytes outside own values")
		}
		root, _ := readCodexTOML(edit.After)
		entry := root["mcp_servers"].(map[string]any)[ManagedServerName].(map[string]any)
		if entry["enabled"] != false {
			t.Fatal("reset native disabled choice")
		}
	}
}

func TestCodexUnchangedArgsKeepOwnedArrayCommentsOnCommandMove(t *testing.T) {
	config := testRuntime()
	first, _ := EditCodex(nil, config, nil, false)
	regions, _ := codexRegions(first.After)
	root, _ := readCodexTOML(first.After)
	args := root["mcp_servers"].(map[string]any)[ManagedServerName].(map[string]any)["args"].([]any)
	var value strings.Builder
	value.WriteString("[ # keep this owned args comment\n")
	for _, arg := range args {
		encoded, _ := toml.Marshal(map[string]any{"arg": arg})
		value.WriteString("  " + strings.TrimSpace(strings.SplitN(string(encoded), "=", 2)[1]) + ",\n")
	}
	value.WriteString("]")
	before, _ := patchTOML(first.After, []tomlPatch{{start: regions.args.start, end: regions.args.end, data: []byte(value.String())}})
	edit, err := EditCodex(before, movedRuntime(), codexOwned(t, before, config), false)
	if err != nil || !edit.Changed || !bytes.Contains(edit.After, []byte(value.String())) {
		t.Fatal("rewrote unchanged args/comments", err)
	}
}

func TestCodexRemovalPreservesCommentsAndOtherEntries(t *testing.T) {
	before := []byte(`# keep head
model = 'keep'
[mcp_servers.excel-live-mcp] # keep table note
command = 'old' # keep command note
args = ['old'] # keep args note
enabled = false
[mcp_servers.excel-live-mcp.env] # keep env note
KEY = 'fixture-only'
# keep other entry note
[mcp_servers.other]
command = 'keep other'
[tail]
unchanged = true
`)
	edit, err := EditCodex(before, testRuntime(), codexOwned(t, before, testRuntime()), true)
	if err != nil || !edit.Changed || edit.EntrySHA256 != "" {
		t.Fatal("owned removal failed", err)
	}
	for _, text := range []string{"# keep head", "# keep table note", "# keep command note", "# keep args note", "# keep env note", "# keep other entry note", "[mcp_servers.other]\ncommand = 'keep other'\n[tail]\nunchanged = true\n"} {
		if !bytes.Contains(edit.After, []byte(text)) {
			t.Fatal("removed unrelated comment/entry", text)
		}
	}
	root, _ := readCodexTOML(edit.After)
	if _, present := root["mcp_servers"].(map[string]any)[ManagedServerName]; present {
		t.Fatal("owned entry remains after removal")
	}
	for _, before := range [][]byte{nil, []byte("# unchanged\nmodel = 'keep'\n")} {
		absent, err := EditCodex(before, testRuntime(), nil, true)
		if err != nil || absent.Changed || !bytes.Equal(before, absent.After) {
			t.Fatal("absent removal changed settings", err)
		}
	}
}

func TestCodexCompleteValidationRejectsDuplicatesAndKnownWrongTypes(t *testing.T) {
	for _, data := range []string{
		`broken =`, `x = 'unclosed`, "x = 1\nx = 2", "x = 1\n\"x\" = 2",
		"[a]\nx = 1\n[a]\ny = 2", "a.b = 1\na.b = 2", "a = {}\n[a]\nx = 1",
		"mcp_servers = 'wrong'", "[mcp_servers]\nother = 'wrong'",
		"[mcp_servers.other]\ncommand = 1", "[mcp_servers.other]\nargs = ['good',2]",
		"[mcp_servers.other]\nargs = 'wrong'", "[mcp_servers.other]\nenv = 'wrong'",
		"[mcp_servers.other.env]\nKEY = true", "[mcp_servers.other]\nenabled = 'false'",
		"[mcp_servers.'excel-live-mcp']\ncommand = 'one'\n[\"mcp_servers\".excel-live-mcp]\nargs = []",
		"mcp_servers.excel-live-mcp.command='first'\nmcp_servers.excel-live-mcp.command='second'",
	} {
		if edit, err := EditCodex([]byte(data), testRuntime(), nil, false); !errors.Is(err, ErrClientConfig) || edit.After != nil {
			t.Fatalf("malformed config accepted: %v", err)
		}
	}
	for _, data := range [][]byte{{0xff}, bytes.Repeat([]byte(" "), MaxClientConfigBytes+1)} {
		if _, err := EditCodex(data, testRuntime(), nil, false); !errors.Is(err, ErrClientConfig) {
			t.Fatal("unbounded/invalid UTF-8 accepted")
		}
	}
}

func TestCodexUnmanagedMatchingEntryAndChangedOwnedEntryBlock(t *testing.T) {
	config := testRuntime()
	first, _ := EditCodex(nil, config, nil, false)
	for _, remove := range []bool{false, true} {
		if _, err := EditCodex(first.After, config, nil, remove); !errors.Is(err, ErrClientCollision) {
			t.Fatal("adopted matching unowned entry")
		}
	}
	owned := ownedJSONEntry(config, ClientCodex, first)
	for _, change := range []func(*OwnedClientEntry){
		func(o *OwnedClientEntry) { o.InstallationID = "install-v1." + strings.Repeat("f", 32) },
		func(o *OwnedClientEntry) { o.Client = ClientClaudeDesktop },
		func(o *OwnedClientEntry) { o.EntrySHA256 = strings.Repeat("f", 64) },
	} {
		copy := *owned
		change(&copy)
		if _, err := EditCodex(first.After, config, &copy, false); !errors.Is(err, ErrClientOwnership) {
			t.Fatal("invalid ownership accepted")
		}
	}
	for _, before := range [][]byte{nil, []byte("# removed"), append(bytes.Clone(first.After), []byte("enabled = false\n")...)} {
		if _, err := EditCodex(before, config, owned, false); !errors.Is(err, ErrClientOwnership) {
			t.Fatal("missing/changed owned entry overwritten", err)
		}
	}
}

func TestCodexUnsupportedInlineShapesFailWithoutPreviewWrite(t *testing.T) {
	for _, before := range []string{
		`mcp_servers = { other = {command="keep"} }`,
		`mcp_servers = {}`, // valid TOML, closed inline table cannot be extended
	} {
		if edit, err := EditCodex([]byte(before), testRuntime(), nil, false); !errors.Is(err, ErrClientEditShape) || edit.After != nil {
			t.Fatal("extended inline container unsafely", err)
		}
	}
	for _, before := range []string{
		`mcp_servers.excel-live-mcp = {command="old",args=[]}`,
		`[mcp_servers]
excel-live-mcp = {command="old",args=[]}`,
		`mcp_servers = {excel-live-mcp={command="old",args=[]},other={command="keep"}}`,
	} {
		data := []byte(before)
		owned := codexOwned(t, data, testRuntime())
		for _, remove := range []bool{false, true} {
			if edit, err := EditCodex(data, testRuntime(), owned, remove); !errors.Is(err, ErrClientEditShape) || edit.After != nil {
				t.Fatal("unsupported shape edited", err)
			}
		}
	}
}

func FuzzCodexRegionPreservation(f *testing.F) {
	for _, seed := range []string{"", "# comment\n", "model = 'keep'", "[unknown]\nx = '''multiline\ntext'''", "mcp_servers={}", "x=1\nx=2"} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, before []byte) {
		original := bytes.Clone(before)
		config := testRuntime()
		first, err := EditCodex(before, config, nil, false)
		if !bytes.Equal(before, original) {
			t.Fatal("input mutated")
		}
		if err != nil {
			if first.After != nil {
				t.Fatal("failed edit returned settings")
			}
			return
		}
		if !bytes.HasPrefix(first.After, before) {
			t.Fatal("creation modified unrelated bytes")
		}
		owned := ownedJSONEntry(config, ClientCodex, first)
		rerun, err := EditCodex(first.After, config, owned, false)
		if err != nil || rerun.Changed || !bytes.Equal(first.After, rerun.After) {
			t.Fatal("creation not idempotent", err)
		}
		moved, err := EditCodex(first.After, movedRuntime(), owned, false)
		if err != nil || !moved.Changed {
			t.Fatal("managed command move failed", err)
		}
		removed, err := EditCodex(moved.After, movedRuntime(), ownedJSONEntry(config, ClientCodex, moved), true)
		if err != nil || !bytes.HasPrefix(removed.After, before) {
			t.Fatal("removal changed original unrelated bytes", err)
		}
	})
}
