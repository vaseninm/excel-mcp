package setup

import (
	"bytes"
	"errors"
	"slices"
	"sort"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

var ErrClientEditShape = errors.New("client configuration is valid but cannot be safely edited in this shape; existing settings were not changed")

// EditCodex validates the complete TOML document, then patches only syntax
// ranges belonging to our entry. The pinned unstable parser is isolated here;
// no regular expression, whole-document marshal or comment-stripping editor is
// used. Inline container shapes that cannot be edited safely are refused.
func EditCodex(before []byte, config RuntimeConfig, owned *OwnedClientEntry, remove bool) (ClientEdit, error) {
	command, err := ManagedStdioCommand(config, ClientCodex)
	if err != nil {
		return ClientEdit{}, err
	}
	root, err := readCodexTOML(before)
	if err != nil {
		return ClientEdit{}, err
	}
	servers, _ := root["mcp_servers"].(map[string]any)
	entry, present := servers[ManagedServerName].(map[string]any)
	if owned != nil {
		if owned.InstallationID != config.InstallationID || owned.Client != ClientCodex || !digest(owned.EntrySHA256) || !present || tomlEntryDigest(entry) != owned.EntrySHA256 {
			return ClientEdit{}, ErrClientOwnership
		}
	} else if present {
		return ClientEdit{}, ErrClientCollision
	}
	result := ClientEdit{BeforeExists: before != nil, BeforeSHA256: clientDigest(before)}
	if !present {
		if remove {
			result.After = bytes.Clone(before)
			return result, nil
		}
		body, err := toml.Marshal(map[string]any{"command": command.Command, "args": command.Args})
		if err != nil {
			return ClientEdit{}, ErrClientConfig
		}
		newline := tomlNewline(before)
		body = bytes.ReplaceAll(body, []byte("\n"), newline)
		result.After = bytes.Clone(before)
		if len(before) != 0 && !bytes.HasSuffix(before, []byte("\n")) {
			result.After = append(result.After, newline...)
		}
		if len(before) != 0 {
			result.After = append(result.After, newline...)
		}
		result.After = append(result.After, []byte("[mcp_servers.excel-live-mcp]")...)
		result.After = append(result.After, newline...)
		result.After = append(result.After, body...)
	} else {
		updated := make(map[string]any, len(entry))
		for name, value := range entry {
			updated[name] = value
		}
		updated["command"], updated["args"] = command.Command, command.Args
		result.EntrySHA256 = tomlEntryDigest(updated)
		if !remove && result.EntrySHA256 == owned.EntrySHA256 {
			result.After = bytes.Clone(before)
			return result, nil
		}
		regions, err := codexRegions(before)
		if err != nil {
			return ClientEdit{}, err
		}
		var patches []tomlPatch
		if remove {
			for _, region := range regions.owned {
				patches = append(patches, tomlPatch{start: region.start, end: region.end})
			}
			if len(patches) == 0 || regions.unsupported {
				return ClientEdit{}, ErrClientEditShape
			}
			result.EntrySHA256 = ""
		} else {
			if regions.unsupported || !regions.command.present || !regions.args.present {
				return ClientEdit{}, ErrClientEditShape
			}
			for _, field := range []struct {
				region tomlRegion
				name   string
				value  any
			}{{regions.command, "command", command.Command}, {regions.args, "args", command.Args}} {
				old, oldErr := toml.Marshal(map[string]any{field.name: entry[field.name]})
				encoded, err := toml.Marshal(map[string]any{field.name: field.value})
				if err != nil {
					return ClientEdit{}, ErrClientConfig
				}
				if oldErr == nil && bytes.Equal(old, encoded) {
					continue
				}
				// Marshal just this known value. The parsed existing key, spacing,
				// trailing comment and all unrelated bytes remain unchanged.
				equal := bytes.IndexByte(encoded, '=')
				if equal < 0 {
					return ClientEdit{}, ErrClientConfig
				}
				value := bytes.TrimSpace(encoded[equal+1:])
				value = bytes.ReplaceAll(value, []byte("\n"), tomlNewline(before))
				patches = append(patches, tomlPatch{start: field.region.start, end: field.region.end, data: value})
			}
		}
		result.After, err = patchTOML(before, patches)
		if err != nil {
			return ClientEdit{}, err
		}
	}
	if len(result.After) > MaxClientConfigBytes {
		return ClientEdit{}, ErrClientConfig
	}
	// Revalidate the entire result. In particular, appending under an inline
	// mcp_servers container must fail, not redefine it or replace other entries.
	after, err := readCodexTOML(result.After)
	if err != nil {
		return ClientEdit{}, ErrClientEditShape
	}
	afterServers, _ := after["mcp_servers"].(map[string]any)
	afterEntry, afterPresent := afterServers[ManagedServerName].(map[string]any)
	if remove {
		if afterPresent {
			return ClientEdit{}, ErrClientEditShape
		}
	} else {
		if !afterPresent || tomlEntryDigest(afterEntry) == "" {
			return ClientEdit{}, ErrClientEditShape
		}
		if present && tomlEntryDigest(afterEntry) != result.EntrySHA256 {
			return ClientEdit{}, ErrClientEditShape
		}
		result.EntrySHA256 = tomlEntryDigest(afterEntry)
	}
	result.Changed = true
	return result, nil
}

func readCodexTOML(data []byte) (map[string]any, error) {
	if len(data) > MaxClientConfigBytes || !utf8.Valid(data) {
		return nil, ErrClientConfig
	}
	var root map[string]any
	if err := toml.Unmarshal(data, &root); err != nil {
		return nil, ErrClientConfig // never expose DecodeError input/context
	}
	if raw, present := root["mcp_servers"]; present {
		servers, ok := raw.(map[string]any)
		if !ok {
			return nil, ErrClientConfig
		}
		for _, raw := range servers {
			entry, ok := raw.(map[string]any)
			if !ok || validateCodexServer(entry) != nil {
				return nil, ErrClientConfig
			}
		}
	}
	return root, nil
}

func validateCodexServer(entry map[string]any) error {
	for _, name := range []string{"command", "url"} {
		if value, present := entry[name]; present {
			if _, ok := value.(string); !ok {
				return ErrClientConfig
			}
		}
	}
	if value, present := entry["args"]; present {
		args, ok := value.([]any)
		if !ok {
			return ErrClientConfig
		}
		for _, arg := range args {
			if _, ok := arg.(string); !ok {
				return ErrClientConfig
			}
		}
	}
	if value, present := entry["env"]; present {
		env, ok := value.(map[string]any)
		if !ok {
			return ErrClientConfig
		}
		for _, value := range env {
			if _, ok := value.(string); !ok {
				return ErrClientConfig
			}
		}
	}
	if value, present := entry["enabled"]; present {
		if _, ok := value.(bool); !ok {
			return ErrClientConfig
		}
	}
	return nil
}

func tomlEntryDigest(entry map[string]any) string {
	encoded, err := toml.Marshal(entry)
	if err != nil {
		return ""
	}
	return clientDigest(encoded)
}

type tomlRegion struct {
	start, end int
	present    bool
}

type tomlPatch struct {
	start, end int
	data       []byte
}

type codexEditRegions struct {
	command, args tomlRegion
	owned         []tomlRegion
	unsupported   bool
}

func codexRegions(data []byte) (codexEditRegions, error) {
	var parser unstable.Parser
	parser.Reset(data)
	var result codexEditRegions
	var context []string
	target := []string{"mcp_servers", ManagedServerName}
	for parser.NextExpression() {
		node := parser.Expression()
		if node.Kind != unstable.Table && node.Kind != unstable.ArrayTable && node.Kind != unstable.KeyValue {
			continue
		}
		var keys []string
		var first, last *unstable.Node
		iterator := node.Key()
		for iterator.Next() {
			key := iterator.Node()
			if first == nil {
				first = key
			}
			last = key
			keys = append(keys, string(key.Data))
		}
		if first == nil || len(keys) > 32 {
			return codexEditRegions{}, ErrClientEditShape
		}
		if node.Kind == unstable.Table || node.Kind == unstable.ArrayTable {
			context = keys
			if len(keys) >= 2 && slices.Equal(keys[:2], target) {
				if node.Kind == unstable.ArrayTable {
					result.unsupported = true
					continue
				}
				start := bytes.LastIndexByte(data[:int(first.Raw.Offset)], '\n') + 1
				for start < int(first.Raw.Offset) && (data[start] == ' ' || data[start] == '\t') {
					start++
				}
				end := int(last.Raw.Offset + last.Raw.Length)
				for end < len(data) && (data[end] == ' ' || data[end] == '\t') {
					end++
				}
				if start >= len(data) || data[start] != '[' || end >= len(data) || data[end] != ']' {
					return codexEditRegions{}, ErrClientEditShape
				}
				result.owned = append(result.owned, tomlRegion{start: start, end: end + 1, present: true})
			}
			continue
		}
		full := append(slices.Clone(context), keys...)
		if len(full) < 2 || !slices.Equal(full[:2], target) {
			continue
		}
		if len(full) == 2 {
			result.unsupported = true // inline entry: not an editable table region
			continue
		}
		start, end := int(node.Raw.Offset), int(node.Raw.Offset+node.Raw.Length)
		if end > len(data) || start >= end {
			return codexEditRegions{}, ErrClientEditShape
		}
		result.owned = append(result.owned, tomlRegion{start: start, end: end, present: true})
		if len(full) == 3 && (full[2] == "command" || full[2] == "args") {
			valueStart := int(last.Raw.Offset + last.Raw.Length)
			for valueStart < end && (data[valueStart] == ' ' || data[valueStart] == '\t') {
				valueStart++
			}
			if valueStart >= end || data[valueStart] != '=' {
				return codexEditRegions{}, ErrClientEditShape
			}
			valueStart++
			for valueStart < end && (data[valueStart] == ' ' || data[valueStart] == '\t') {
				valueStart++
			}
			region := tomlRegion{start: valueStart, end: end, present: true}
			if full[2] == "command" {
				result.command = region
			} else {
				result.args = region
			}
		}
	}
	if parser.Error() != nil {
		return codexEditRegions{}, ErrClientConfig
	}
	return result, nil
}

func patchTOML(before []byte, patches []tomlPatch) ([]byte, error) {
	sort.Slice(patches, func(i, j int) bool { return patches[i].start < patches[j].start })
	var result []byte
	end := 0
	for _, patch := range patches {
		if patch.start < end || patch.end < patch.start || patch.end > len(before) {
			return nil, ErrClientEditShape
		}
		result = append(result, before[end:patch.start]...)
		result = append(result, patch.data...)
		end = patch.end
	}
	result = append(result, before[end:]...)
	return result, nil
}

func tomlNewline(data []byte) []byte {
	if bytes.Contains(data, []byte("\r\n")) {
		return []byte("\r\n")
	}
	return []byte("\n")
}
