package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

const (
	ManagedServerName    = "excel-live-mcp"
	MaxClientConfigBytes = 1024 * 1024
)

var (
	ErrClientConfig    = errors.New("client configuration is malformed or unsupported; existing settings were not changed")
	ErrClientCollision = errors.New("same-name MCP entry is not owned by this installation")
	ErrClientOwnership = errors.New("owned MCP entry changed or is missing; review and replan before writing")
)

// OwnedClientEntry must come from trusted installation metadata, not from the
// client file or an externally supplied plan. Matching our command is never
// sufficient proof of ownership. The entry digest deliberately covers unknown
// fields too, so a user's changed approval/disabled choice is not overwritten.
type OwnedClientEntry struct {
	InstallationID string
	Client         Client
	EntrySHA256    string
}

// ClientEdit is an in-memory preview, not write authority. The file adapter
// must back up privately, validate ownership/type and recheck file identity and
// BeforeSHA256 immediately before publishing. No settings are logged here.
type ClientEdit struct {
	BeforeExists bool
	BeforeSHA256 string
	After        []byte
	EntrySHA256  string
	Changed      bool
}

// EditClaudeDesktop changes only the named user-scope MCP subtree. A nil input
// means the file is absent; a present zero-length file is malformed, not empty
// settings that can be silently replaced. Unknown JSON fields/numbers remain
// raw JSON, with no lossy float or typed-model round trip.
func EditClaudeDesktop(before []byte, config RuntimeConfig, owned *OwnedClientEntry, remove bool) (ClientEdit, error) {
	return editClaudeJSON(before, config, ClientClaudeDesktop, owned, remove)
}

func editClaudeJSON(before []byte, config RuntimeConfig, client Client, owned *OwnedClientEntry, remove bool) (ClientEdit, error) {
	command, err := ManagedStdioCommand(config, client)
	if err != nil || (client != ClientClaudeDesktop && client != ClientClaudeCode && client != ClientGeminiCLI && client != ClientAntigravity) {
		return ClientEdit{}, ErrInvalidModel
	}
	root := make(map[string]json.RawMessage)
	if before != nil {
		if err := validateClientJSON(before); err != nil {
			return ClientEdit{}, err
		}
		root, err = jsonObject(before)
		if err != nil {
			return ClientEdit{}, err
		}
	}
	servers := make(map[string]json.RawMessage)
	if raw, present := root["mcpServers"]; present {
		servers, err = jsonObject(raw)
		if err != nil {
			return ClientEdit{}, err
		}
	}
	for _, server := range servers {
		if err := validateServerJSON(server); err != nil {
			return ClientEdit{}, err
		}
	}
	entry, present := servers[ManagedServerName]
	if owned != nil {
		if owned.InstallationID != config.InstallationID || owned.Client != client || !digest(owned.EntrySHA256) || !present {
			return ClientEdit{}, ErrClientOwnership
		}
		if entryDigest(entry) != owned.EntrySHA256 {
			return ClientEdit{}, ErrClientOwnership
		}
	} else if present {
		return ClientEdit{}, ErrClientCollision
	}
	result := ClientEdit{BeforeExists: before != nil, BeforeSHA256: clientDigest(before)}
	if remove {
		if !present {
			result.After = bytes.Clone(before)
			return result, nil
		}
		delete(servers, ManagedServerName)
	} else {
		fields := make(map[string]json.RawMessage)
		if present {
			fields, _ = jsonObject(entry) // already checked above
		}
		fields["command"], _ = json.Marshal(command.Command)
		fields["args"], _ = json.Marshal(command.Args)
		if client == ClientClaudeCode {
			fields["type"] = json.RawMessage(`"stdio"`)
		}
		encoded, err := json.Marshal(fields)
		if err != nil {
			return ClientEdit{}, ErrClientConfig
		}
		servers[ManagedServerName] = encoded
		result.EntrySHA256 = entryDigest(encoded)
		// Preserve the entire original byte stream for a semantic no-op, including
		// formatting, trailing newline and all unrelated raw subtrees.
		if present && entryDigest(entry) == result.EntrySHA256 {
			result.After = bytes.Clone(before)
			return result, nil
		}
	}
	root["mcpServers"], _ = json.Marshal(servers)
	result.After, err = json.MarshalIndent(root, "", "  ")
	if err != nil || len(result.After)+1 > MaxClientConfigBytes {
		return ClientEdit{}, ErrClientConfig
	}
	result.After = append(result.After, '\n')
	result.Changed = true
	return result, nil
}

func validateClientJSON(data []byte) error {
	if len(data) == 0 || len(data) > MaxClientConfigBytes || !utf8.Valid(data) || !validJSONSurrogates(data) {
		return ErrClientConfig
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := uniqueJSON(decoder, 0); err != nil {
		return ErrClientConfig
	}
	if _, err := decoder.Token(); err != io.EOF {
		return ErrClientConfig
	}
	return nil
}

func jsonObject(data []byte) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil || object == nil {
		return nil, ErrClientConfig
	}
	return object, nil
}

func validateServerJSON(data []byte) error {
	object, err := jsonObject(data)
	if err != nil {
		return err
	}
	// Validate only known field types; unknown client/vendor transports and
	// fields are preserved, not executed or forced into the stdio schema.
	for _, key := range []string{"command", "type", "url", "headersHelper"} {
		if raw, present := object[key]; present {
			var value string
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
				return ErrClientConfig
			}
		}
	}
	if raw, present := object["args"]; present {
		var values []json.RawMessage
		if json.Unmarshal(raw, &values) != nil || values == nil {
			return ErrClientConfig
		}
		for _, raw := range values {
			var value string
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
				return ErrClientConfig
			}
		}
	}
	for _, key := range []string{"env", "headers"} {
		if raw, present := object[key]; present {
			values, err := jsonObject(raw)
			if err != nil {
				return err
			}
			for _, raw := range values {
				var value string
				if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
					return ErrClientConfig
				}
			}
		}
	}
	return nil
}

func clientDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func entryDigest(data []byte) string {
	// encoding/json compacts RawMessage values without floating-point changes.
	object, err := jsonObject(data)
	if err != nil {
		return ""
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		return ""
	}
	return clientDigest(encoded)
}

// encoding/json replaces unpaired UTF-16 escapes with U+FFFD. That can silently
// change unknown settings or make distinct keys ambiguous, so reject them. JSON
// grammar is checked separately; this scanner only validates surrogate pairs.
func validJSONSurrogates(data []byte) bool {
	for index := 0; index < len(data); index++ {
		if data[index] != '\\' {
			continue
		}
		index++
		if index >= len(data) {
			return false
		}
		if data[index] != 'u' {
			continue
		}
		value, ok := jsonHex4(data, index+1)
		if !ok {
			return false
		}
		index += 4
		if value >= 0xdc00 && value <= 0xdfff {
			return false
		}
		if value >= 0xd800 && value <= 0xdbff {
			if index+2 >= len(data) || data[index+1] != '\\' || data[index+2] != 'u' {
				return false
			}
			low, ok := jsonHex4(data, index+3)
			if !ok || low < 0xdc00 || low > 0xdfff {
				return false
			}
			index += 6
		}
	}
	return true
}

func jsonHex4(data []byte, start int) (uint16, bool) {
	if start+4 > len(data) {
		return 0, false
	}
	var value uint16
	for _, character := range data[start : start+4] {
		value <<= 4
		switch {
		case character >= '0' && character <= '9':
			value |= uint16(character - '0')
		case character >= 'a' && character <= 'f':
			value |= uint16(character - 'a' + 10)
		case character >= 'A' && character <= 'F':
			value |= uint16(character - 'A' + 10)
		default:
			return 0, false
		}
	}
	return value, true
}
