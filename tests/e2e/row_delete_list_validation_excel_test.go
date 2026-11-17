//go:build excelintegration

package e2e_test

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestPublicRowDeleteAndListValidation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Excel for Mac integration test")
	}
	binary := requiredEnvironment(t, "EXCEL_LIVE_MCP_E2E_BINARY")
	workbookName := requiredEnvironment(t, workbookEnvironment)
	command := exec.Command(binary, "mcp",
		"--relay", requiredEnvironment(t, relayEnvironment),
		"--state-dir", requiredEnvironment(t, stateEnvironment),
		"--tls-ca", requiredEnvironment(t, caEnvironment))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	client, err := mcp.NewClient(
		&mcp.Implementation{Name: "row-delete-list-validation-excel-integration", Version: "1.0.0"}, nil,
	).Connect(ctx, &mcp.CommandTransport{Command: command, TerminateDuration: 5 * time.Second}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	list, err := client.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := make(map[string]bool, len(list.Tools))
	for _, tool := range list.Tools {
		names[tool.Name] = true
	}
	if !names["delete_rows"] || !names["set_data_validation"] {
		t.Fatalf("public tools missing from tools/list: %v", names)
	}

	workbooks := callTool(t, client, "list_workbooks", nil)
	session, sheet := exactWorkbookSession(t, workbooks.StructuredContent, workbookName)
	callTool(t, client, "switch_workbook", map[string]any{"session": session})
	prefix := fmt.Sprintf("rows-validation-e2e-%d", time.Now().UnixNano())

	t.Run("delete two whole rows and update formula references", func(t *testing.T) {
		callTool(t, client, "set_range", map[string]any{
			"session": session, "sheet": sheet, "range": "A4:B7",
			"operation_id": prefix + "-seed-rows",
			"values":       [][]any{{11, nil}, {22, nil}, {33, nil}, {44, nil}},
			"formulas":     [][]any{{nil, nil}, {nil, nil}, {nil, "=A6*2"}, {nil, "=$A$7+1"}},
		})
		callTool(t, client, "set_range", map[string]any{
			"session": session, "sheet": sheet, "range": "Z1:AA1",
			"operation_id": prefix + "-seed-refs",
			"formulas":     [][]any{{"=$A$6", "=A4"}},
		})
		preview := callTool(t, client, "delete_rows", map[string]any{"sheet": sheet, "row": 4, "count": 2})
		assertRestoreUnsupportedPreview(t, preview.StructuredContent)
		var envelope struct {
			Result struct {
				AffectedRange string `json:"affected_range"`
			} `json:"result"`
		}
		decodeStructured(t, preview.StructuredContent, &envelope)
		if envelope.Result.AffectedRange != "4:5" {
			t.Fatalf("preview affected range = %q", envelope.Result.AffectedRange)
		}
		assertRange(t, client, session, sheet, "A4:A7", [][]any{{11}, {22}, {33}, {44}}, [][]any{{""}, {""}, {""}, {""}})

		deletion := map[string]any{
			"sheet": sheet, "row": 4, "count": 2, "force": true, "operation_id": prefix + "-delete",
		}
		callTool(t, client, "delete_rows", deletion)
		callTool(t, client, "delete_rows", deletion) // The same id must never shift the rows twice.
		assertRange(t, client, session, sheet, "A4:B5", [][]any{{33, 66}, {44, 45}},
			[][]any{{"", "=A4*2"}, {"", "=$A$5+1"}})
		// Excel preserves an absolute reference to the surviving row and breaks the removed reference.
		assertRange(t, client, session, sheet, "Z1:AA1", [][]any{{33, "#REF!"}}, [][]any{{"=$A$4", "=#REF!"}})
		status := callTool(t, client, "get_operation_status", map[string]any{"operation_id": prefix + "-delete"})
		var operation struct {
			Tool    string `json:"tool"`
			Outcome string `json:"mutation_outcome"`
		}
		decodeStructured(t, status.StructuredContent, &operation)
		if operation.Tool != "delete_rows" || operation.Outcome != "applied" {
			t.Fatalf("delete status: %#v", status.StructuredContent)
		}
	})

	t.Run("create and replace a native list without changing cells", func(t *testing.T) {
		const target = "D12:D14"
		callTool(t, client, "set_range", map[string]any{
			"session": session, "sheet": sheet, "range": target,
			"operation_id": prefix + "-seed-validation",
			"values":       [][]any{{"Существующее"}, {nil}, {nil}},
			"formulas":     [][]any{{nil}, {`="Общий"`}, {nil}},
		})
		callTool(t, client, "set_data_validation", map[string]any{
			"session": session, "sheet": sheet, "range": "D12:D13",
			"operation_id": prefix + "-create-list", "options": []string{"Общий", "Командный"},
		})
		wantValues := [][]any{{"Существующее"}, {"Общий"}, {""}}
		wantFormulas := [][]any{{""}, {`="Общий"`}, {""}}
		assertRange(t, client, session, sheet, target, wantValues, wantFormulas)

		replacement := map[string]any{
			"session": session, "sheet": sheet, "range": "D13:D14", "allow_blank": false,
			"operation_id": prefix + "-refuse-list", "options": []string{"Командный", "Прочий"},
		}
		if code := callToolErrorCode(t, client, "set_data_validation", replacement); code != "INVALID_ARGUMENTS" {
			t.Fatalf("overlapping list error = %q, want INVALID_ARGUMENTS", code)
		}
		replacement["replace"] = true
		replacement["operation_id"] = prefix + "-replace-list"
		callTool(t, client, "set_data_validation", replacement)
		assertRange(t, client, session, sheet, target, wantValues, wantFormulas)
	})
}
