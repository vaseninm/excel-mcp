package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/mcpserver"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exercise the actual CLI registry over stdio, rather than registering a sheet
// handler manually (which would pass even when production omitted the tool).
func TestMCPSubprocessPublishesAndRoutesModifySheet(t *testing.T) {
	secret := subprocessPairingSecret(0x35)
	var calls atomic.Int32
	commands := make(chan map[string]json.RawMessage, 8)
	relayServer := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer "+secret {
			response.WriteHeader(http.StatusUnauthorized)
			return
		}
		response.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodPost && request.URL.Path == relay.ClientsPath:
			_, _ = fmt.Fprint(response, `{"version":"1.0.0","client_connection_id":"client-sheet"}`)
		case request.Method == http.MethodGet && request.URL.Path == relay.SessionsPath+"/session-a":
			_, _ = fmt.Fprint(response, `{"version":"1.0.0","workbook":{"session":"session-a","name":"Book.xlsx","active_sheet":"Data"}}`)
		case request.Method == http.MethodPost && request.URL.Path == relay.CommandsPath:
			var command map[string]json.RawMessage
			if err := json.NewDecoder(request.Body).Decode(&command); err != nil {
				t.Error(err)
				response.WriteHeader(http.StatusBadRequest)
				return
			}
			calls.Add(1)
			commands <- command
			var args struct {
				Action string `json:"action"`
				Name   string `json:"name"`
			}
			if err := json.Unmarshal(command["arguments"], &args); err != nil {
				t.Error(err)
				return
			}
			result := map[string]any{
				"version": protocol.CurrentVersion, "id": command["id"], "session": command["session"],
				"nonce": command["nonce"], "delivery_id": command["delivery_id"], "ok": true,
				"result": map[string]any{
					"requires_confirmation": true, "session": command["session"], "scope": "sheet",
					"sheet": args.Name, "affected_object": args.Name, "summary": "Delete sheet", "restore_supported": false,
				},
			}
			if operation, present := command["operation_id"]; present {
				result["operation_id"] = operation
				result["execution_state"] = "succeeded"
				result["mutation_outcome"] = "applied"
				result["retry_safe"] = false
				result["recovery"] = map[string]any{"state": "unavailable", "reason": "recovery_not_supported"}
				result["result"] = map[string]any{
					"success": true, "action": args.Action, "workbook": "Book.xlsx", "scope": "sheet",
					"sheet": args.Name, "affected_object": args.Name, "summary": "Modified sheet", "restore_supported": false,
				}
			}
			if err := json.NewEncoder(response).Encode(result); err != nil {
				t.Error(err)
			}
		default:
			http.NotFound(response, request)
		}
	}))
	defer relayServer.Close()
	subprocess := connectMCPSubprocess(t, relayServer.URL, writeSubprocessCA(t, relayServer), secret)
	defer subprocess.close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	listed, err := subprocess.session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	definitions, err := mcpserver.ProductionToolDefinitions()
	if err != nil || len(listed.Tools) != len(definitions) {
		t.Fatalf("production/probe registry mismatch: %+v, %v", listed, err)
	}
	seen := make(map[string]bool)
	for _, tool := range listed.Tools {
		seen[tool.Name] = true
	}
	for _, definition := range definitions {
		if !seen[definition.Name] {
			t.Fatalf("published tool missing: %s", definition.Name)
		}
	}
	if !seen["modify_sheet"] {
		t.Fatal("sheet tool missing from actual CLI")
	}
	call := func(args map[string]any) *mcp.CallToolResult {
		t.Helper()
		result, err := subprocess.session.CallTool(ctx, &mcp.CallToolParams{Name: "modify_sheet", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if result := call(map[string]any{"action": "create", "name": "Report", "operation_id": "sheet-no-target"}); !result.IsError || subprocessMCPErrorCode(result.StructuredContent) != "WORKBOOK_NOT_CONNECTED" || calls.Load() != 0 {
		t.Fatalf("sheet command ran without a selected workbook: %+v", result)
	}
	selected, err := subprocess.session.CallTool(ctx, &mcp.CallToolParams{Name: "switch_workbook", Arguments: map[string]any{"session": "session-a"}})
	if err != nil || selected.IsError {
		t.Fatalf("select workbook: %+v, %v", selected, err)
	}
	for _, args := range []map[string]any{
		{"action": "create", "name": "Report"},
		{"action": "rename", "name": "Data", "operation_id": "sheet-invalid-rename"},
		{"action": "delete", "name": "Data", "force": true},
		{"action": "unsupported", "name": "Data", "operation_id": "sheet-invalid-action"},
	} {
		if result, err := subprocess.session.CallTool(ctx, &mcp.CallToolParams{Name: "modify_sheet", Arguments: args}); err == nil && !result.IsError {
			t.Fatalf("invalid arguments accepted: %+v", args)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid arguments reached the relay")
	}
	for _, action := range []string{"create", "rename", "activate", "hide", "unhide", "delete-preview", "delete"} {
		args := map[string]any{"action": action, "name": "Report", "operation_id": "sheet-" + action}
		target := "session-a"
		switch action {
		case "create":
			args["activate"] = false
			args["session"] = "session-b"
			target = "session-b"
		case "rename":
			args["new_name"] = "Renamed"
		case "delete-preview":
			args["action"] = "delete"
			delete(args, "operation_id")
		case "delete":
			args["force"] = true
		}
		result := call(args)
		if result.IsError {
			t.Fatalf("%s failed: %+v", action, result)
		}
		command := <-commands
		var actualArgs map[string]any
		if err := json.Unmarshal(command["arguments"], &actualArgs); err != nil {
			t.Fatal(err)
		}
		var session, tool, operation string
		_ = json.Unmarshal(command["session"], &session)
		_ = json.Unmarshal(command["tool"], &tool)
		_ = json.Unmarshal(command["operation_id"], &operation)
		if tool != "modify_sheet" || session != target || actualArgs["action"] != args["action"] || actualArgs["name"] != args["name"] ||
			actualArgs["new_name"] != args["new_name"] || actualArgs["activate"] != args["activate"] || actualArgs["force"] != args["force"] {
			t.Fatalf("%s routing changed: %s", action, command)
		}
		if action == "delete-preview" {
			if operation != "" {
				t.Fatal("preview became an executing mutation")
			}
		} else if operation != args["operation_id"] {
			t.Fatalf("%s operation id changed: %s", action, operation)
		}
	}
	if calls.Load() != 7 {
		t.Fatalf("unexpected command count: %d", calls.Load())
	}
}
