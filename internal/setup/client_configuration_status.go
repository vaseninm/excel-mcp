package setup

import (
	"encoding/json"
	"errors"
	"reflect"
)

// Readiness is independent of write ownership. This observer never derives an
// OwnedClientEntry, edits a file or executes the command found in a config.
func clientConfigurationStatus(client ClientDiscovery, snapshot *Snapshot, files ReadOnlyFS) Check {
	check := Check{Component: "client-config", Client: client.Client, State: StateNotConfigured, Evidence: EvidenceNone, NextAction: "approve-setup"}
	_, present, err := discoveryEntry(client.Client, client.file.Data)
	if err != nil {
		check.State, check.Code, check.NextAction = StateFailed, "CONFIG_INVALID", "review-conflict"
		return check
	}
	if !present {
		return check
	}
	var entry map[string]any
	if client.Client == ClientCodex {
		root, _ := readCodexTOML(client.file.Data)
		entry = root["mcp_servers"].(map[string]any)[ManagedServerName].(map[string]any)
	} else {
		data := client.file.Data
		if googleClient(client.Client) {
			data, _ = googleJSON(data)
		}
		// Decode only the MCP subtree; unrelated preferences need not be objects.
		object, _ := jsonObject(data)
		var servers map[string]json.RawMessage
		_ = json.Unmarshal(object["mcpServers"], &servers)
		_ = json.Unmarshal(servers[ManagedServerName], &entry)
	}
	conflict := func(code string) Check {
		check.State, check.Code, check.NextAction = StateConflict, code, "review-conflict"
		return check
	}
	if entry["enabled"] == false || entry["disabled"] == true {
		return conflict("CLIENT_DISABLED")
	}
	if _, exists := entry["url"]; exists {
		return conflict("TRANSPORT_CONFLICT")
	}
	if kind, exists := entry["type"]; exists && kind != "stdio" {
		return conflict("TRANSPORT_CONFLICT")
	}
	if snapshot == nil {
		check.State, check.Code, check.NextAction = StateNotTested, "RUNTIME_UNAVAILABLE", "none"
		return check
	}
	expected, err := ManagedStdioCommand(snapshot.Runtime, client.Client)
	if err != nil {
		check.State, check.Code, check.NextAction = StateNotTested, "RUNTIME_UNAVAILABLE", "none"
		return check
	}
	if entry["command"] != expected.Command {
		return conflict("COMMAND_CONFLICT")
	}
	args := make([]any, len(expected.Args))
	for i, arg := range expected.Args {
		args[i] = arg
	}
	if !reflect.DeepEqual(entry["args"], args) {
		return conflict("ARGS_CONFLICT")
	}
	if files != nil && !discoverExecutable(files, expected.Command).Present {
		check.State, check.Code, check.NextAction = StateFailed, "BINARY_UNAVAILABLE", "review-conflict"
		return check
	}
	check.State, check.Evidence, check.NextAction = StateConfigured, EvidenceConfiguration, "none"
	return check // Observation time is attached when building the report.
}

func privateDiagnosticCode(err error) string {
	switch {
	case errors.Is(err, ErrRuntimeInvalid):
		return "RUNTIME_INVALID"
	case errors.Is(err, ErrRuntimeMissing), errors.Is(err, ErrStateMissing):
		return "RUNTIME_MISSING"
	case errors.Is(err, ErrStateLocked):
		return "STATE_BUSY"
	case errors.Is(err, ErrUnsafePath):
		return "STATE_ACCESS"
	case errors.Is(err, ErrStateCorrupt), errors.Is(err, ErrUnmanagedState):
		return "STATE_INVALID"
	case errors.Is(err, ErrStateConflict):
		return "STATE_CHANGED"
	default:
		return "STATE_UNAVAILABLE"
	}
}
