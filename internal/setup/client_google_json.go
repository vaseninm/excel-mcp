package setup

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

func googleClient(client Client) bool {
	return client == ClientGeminiCLI || client == ClientAntigravity
}

// Comments become spaces, never tokens. Offsets remain bound to the original
// source, allowing an owned-entry edit without rewriting unrelated settings.
func googleComments(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data) > MaxClientConfigBytes || !utf8.Valid(data) {
		return nil, ErrClientConfig
	}
	clean := bytes.Clone(data)
	inString := false
	for i := 0; i < len(clean); i++ {
		if inString {
			if clean[i] == '\\' {
				i++
				continue
			}
			if clean[i] == '"' {
				inString = false
			}
			continue
		}
		if clean[i] == '"' {
			inString = true
			continue
		}
		if clean[i] != '/' || i+1 >= len(clean) {
			continue
		}
		start := i
		switch clean[i+1] {
		case '/':
			i += 2
			for i < len(clean) && clean[i] != '\n' && clean[i] != '\r' {
				i++
			}
		case '*':
			i += 2
			for i+1 < len(clean) && !(clean[i] == '*' && clean[i+1] == '/') {
				i++
			}
			if i+1 >= len(clean) {
				return nil, ErrClientConfig
			}
			i += 2
		default:
			continue
		}
		for j := start; j < i; j++ {
			if clean[j] != '\n' && clean[j] != '\r' {
				clean[j] = ' '
			}
		}
		i--
	}
	return clean, nil
}

func googleJSON(data []byte) ([]byte, error) {
	clean, err := googleComments(data)
	if err != nil {
		return nil, err
	}
	// Match Gemini CLI's JSON.parse(stripJsonComments(...)): do not repair
	// trailing commas or other malformed syntax while editing a user's file.
	if validateClientJSON(clean) != nil {
		return nil, ErrClientConfig
	}
	return clean, nil
}

func jsonSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }

func validateClientConfiguration(client Client, data []byte) error {
	if googleClient(client) {
		_, err := googleJSON(data)
		return err
	}
	return validateClientJSON(data)
}

type googleMember struct {
	name            string
	key, start, end int
}

// The input has already passed bounded, duplicate-aware JSON validation.
func googleMembers(clean []byte) ([]googleMember, int, error) {
	if _, err := jsonObject(clean); err != nil {
		return nil, 0, err
	}
	decoder := json.NewDecoder(bytes.NewReader(clean))
	if _, err := decoder.Token(); err != nil {
		return nil, 0, ErrClientConfig
	}
	var members []googleMember
	for decoder.More() {
		keyStart := int(decoder.InputOffset())
		for keyStart < len(clean) && (jsonSpace(clean[keyStart]) || clean[keyStart] == ',') {
			keyStart++
		}
		key, err := decoder.Token()
		if err != nil {
			return nil, 0, ErrClientConfig
		}
		name, ok := key.(string)
		if !ok {
			return nil, 0, ErrClientConfig
		}
		start := int(decoder.InputOffset())
		for start < len(clean) && (jsonSpace(clean[start]) || clean[start] == ':') {
			start++
		}
		var raw json.RawMessage
		if decoder.Decode(&raw) != nil {
			return nil, 0, ErrClientConfig
		}
		members = append(members, googleMember{name, keyStart, start, int(decoder.InputOffset())})
	}
	end := len(clean) - 1
	for end >= 0 && jsonSpace(clean[end]) {
		end--
	}
	if end < 0 || clean[end] != '}' {
		return nil, 0, ErrClientConfig
	}
	return members, end, nil
}

func spliceGoogleEntry(source, clean, entry []byte, remove bool) ([]byte, error) {
	members, closeAt, err := googleMembers(clean)
	if err != nil {
		return nil, err
	}
	for _, member := range members {
		if member.name != "mcpServers" {
			continue
		}
		mapClean := clean[member.start:member.end]
		servers, mapClose, err := googleMembers(mapClean)
		if err != nil {
			return nil, err
		}
		for index, server := range servers {
			if server.name != ManagedServerName {
				continue
			}
			from, to, replacement := server.start, server.end, entry
			if remove {
				replacement = nil
				if index+1 < len(servers) {
					from, to = server.key, servers[index+1].key
				} else if index > 0 {
					from = servers[index-1].end
				} else {
					from = server.key
				}
			}
			return replaceGoogleBytes(source, member.start+from, member.start+to, replacement), nil
		}
		if remove {
			return bytes.Clone(source), nil
		}
		at, prefix := mapClose, ""
		if len(servers) != 0 {
			at, prefix = servers[len(servers)-1].end, ","
		}
		return replaceGoogleBytes(source, member.start+at, member.start+at, append([]byte(prefix+`"`+ManagedServerName+`":`), entry...)), nil
	}
	if remove {
		return bytes.Clone(source), nil
	}
	at, prefix := closeAt, ""
	if len(members) != 0 {
		at, prefix = members[len(members)-1].end, ","
	}
	property := append([]byte(prefix+`"mcpServers":{"`+ManagedServerName+`":`), entry...)
	property = append(property, '}')
	return replaceGoogleBytes(source, at, at, property), nil
}

func replaceGoogleBytes(source []byte, from, to int, replacement []byte) []byte {
	result := append(bytes.Clone(source[:from]), replacement...)
	return append(result, source[to:]...)
}

func editGoogleJSON(before []byte, config RuntimeConfig, client Client, owned *OwnedClientEntry, remove bool) (ClientEdit, error) {
	if !googleClient(client) {
		return ClientEdit{}, ErrInvalidModel
	}
	var clean []byte
	var err error
	if before != nil {
		clean, err = googleJSON(before)
		if err != nil {
			return ClientEdit{}, err
		}
	}
	if client == ClientGeminiCLI && !remove && before != nil {
		if err := googleMCPRestrictions(clean); err != nil {
			return ClientEdit{}, err
		}
	}
	result, err := editClaudeJSON(clean, config, client, owned, remove)
	if err != nil {
		return ClientEdit{}, err
	}
	result.BeforeExists, result.BeforeSHA256 = before != nil, clientDigest(before)
	if !result.Changed {
		result.After = bytes.Clone(before)
		return result, nil
	}
	if before == nil {
		return result, nil
	}
	var entry []byte
	if !remove {
		root, _ := jsonObject(result.After)
		servers, _ := jsonObject(root["mcpServers"])
		entry = servers[ManagedServerName]
	}
	result.After, err = spliceGoogleEntry(before, clean, entry, remove)
	if err != nil || validateClientConfiguration(client, result.After) != nil || len(result.After) > MaxClientConfigBytes {
		return ClientEdit{}, ErrClientConfig
	}
	return result, nil
}
