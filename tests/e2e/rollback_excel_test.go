//go:build excelintegration

package e2e_test

import (
	"fmt"
	"math"
	"runtime"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/mcpserver"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const recoveryWorksheetName = "_xlmcp_recovery_v1"

func TestSetRangeRollbackSemantics(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Excel for Mac integration test")
	}
	relayOrigin := requiredEnvironment(t, relayEnvironment)
	stateDirectory := requiredEnvironment(t, stateEnvironment)
	caPath := requiredEnvironment(t, caEnvironment)
	workbookName := requiredEnvironment(t, workbookEnvironment)

	credential, err := auth.LoadPairingCredential(auth.PairingConfig{Directory: stateDirectory + "/auth"})
	if err != nil {
		t.Fatalf("load pairing credential: %v", err)
	}
	t.Cleanup(credential.Close)

	connection, err := mcpserver.NewClientConnection(mcpserver.RelayClientConfig{
		Endpoint:   relayOrigin,
		Authorizer: credential,
		HTTPClient: integrationHTTPClient(t, caPath),
	})
	if err != nil {
		t.Fatalf("create relay connection: %v", err)
	}
	handlers := map[string]mcp.ToolHandler{
		"list_workbooks": connection.ListWorkbooksHandler(),
	}
	for _, tool := range []string{
		"set_range",
		"get_range",
		"restore_operation",
		"modify_sheet",
		"execute_officejs",
	} {
		handler, handlerErr := connection.Handler(tool)
		if handlerErr != nil {
			t.Fatalf("create %s handler: %v", tool, handlerErr)
		}
		handlers[tool] = handler
	}
	client := integrationClient(t, handlers)

	listing := callTool(t, client, "list_workbooks", nil)
	session, sheet := exactWorkbookSession(t, listing.StructuredContent, workbookName)
	operationPrefix := fmt.Sprintf("rollback-e2e-%d", time.Now().UnixNano())
	sourceSheet := fmt.Sprintf("RbkSource%d", time.Now().UnixNano()%100_000_000)

	callTool(t, client, "modify_sheet", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-create-source",
		"action":       "create",
		"name":         sourceSheet,
		"activate":     false,
	})
	setRangeAndToken(t, client, session, operationPrefix+"-seed-inputs", map[string]any{
		"sheet":  sheet,
		"range":  "A1",
		"values": []any{[]any{5}},
	})
	setRangeAndToken(t, client, session, operationPrefix+"-seed-source", map[string]any{
		"sheet":  sourceSheet,
		"range":  "A1",
		"values": []any{[]any{7}},
	})

	t.Run("exact formulas literals blanks and dimensions", func(t *testing.T) {
		formula := "='" + sourceSheet + "'!$A$1"
		setRangeAndToken(t, client, session, operationPrefix+"-seed-footprint", map[string]any{
			"sheet": sheet,
			"range": "B10:H10",
			"values": []any{[]any{
				nil, nil, nil, nil, nil, nil, "=text",
			}},
			"formulas": []any{[]any{
				"=A1", "=A1+1", "=$A$1+2", "=A$1+$A10", formula, nil, nil,
			}},
			"format": map[string]any{"row_height": 23, "column_width": 71},
		})
		before := readRollbackRange(t, client, session, sheet, "B10:H10")
		assertJSONEqual(t, before.Formulas[0][:4], []any{"=A1", "=A1+1", "=$A$1+2", "=A$1+$A10"}, "seeded formulas")
		crossSheet := before.Formulas[0][4]
		if crossSheet != formula && crossSheet != "="+sourceSheet+"!$A$1" {
			t.Fatalf("seeded cross-sheet formula = %#v", crossSheet)
		}

		token := setRangeAndToken(t, client, session, operationPrefix+"-overwrite-footprint", map[string]any{
			"sheet":  sheet,
			"range":  "B10:H10",
			"values": []any{[]any{91, 92, 93, 94, 95, 96, 97}},
			"format": map[string]any{"row_height": 37, "column_width": 109},
		})
		after := readRollbackRange(t, client, session, sheet, "B10:H10")
		assertDimensionsChanged(t, before.Formatting, after.Formatting)

		restoreRange(t, client, session, operationPrefix+"-restore-footprint", token)
		restored := readRollbackRange(t, client, session, sheet, "B10:H10")
		// Excel may remove unnecessary quotes around a simple sheet name when
		// storing the seed. Restore must preserve what Excel actually stored.
		assertJSONEqual(t, restored.Formulas, before.Formulas, "restored exact formulas")
		if restored.Values[0][5] != "" || restored.Values[0][6] != "=text" {
			t.Fatalf("restored blank/literal values = %#v, want blank and =text", restored.Values[0][5:])
		}
		assertSameDimensions(t, restored.Formatting, before.Formatting)
	})

	t.Run("conflict retains the original snapshot", func(t *testing.T) {
		setRangeAndToken(t, client, session, operationPrefix+"-seed-conflict", map[string]any{
			"sheet": sheet, "range": "B20", "formulas": []any{[]any{"=A1"}},
		})
		first := setRangeAndToken(t, client, session, operationPrefix+"-first-conflict", map[string]any{
			"sheet": sheet, "range": "B20", "values": []any{[]any{101}},
		})
		second := setRangeAndToken(t, client, session, operationPrefix+"-second-conflict", map[string]any{
			"sheet": sheet, "range": "B20", "values": []any{[]any{202}},
		})
		if code := callToolErrorCode(t, client, "restore_operation", map[string]any{
			"session": session, "operation_id": operationPrefix + "-conflicting-restore", "restore_token": first,
		}); code != "RESTORE_CONFLICT" {
			t.Fatalf("conflicting restore code = %q, want RESTORE_CONFLICT", code)
		}
		restoreRange(t, client, session, operationPrefix+"-restore-second", second)
		restoreRange(t, client, session, operationPrefix+"-retry-first", first)
		restored := readRollbackRange(t, client, session, sheet, "B20")
		assertJSONEqual(t, restored.Formulas, [][]any{{"=A1"}}, "formula after retained snapshot retry")
	})

	t.Run("snapshot registration failure leaves the target unchanged", func(t *testing.T) {
		setRangeAndToken(t, client, session, operationPrefix+"-seed-failure", map[string]any{
			"sheet": sheet, "range": "B30", "values": []any{[]any{123}},
		})
		// Excel for Mac does not permit deleting a VeryHidden worksheet. Corrupt only
		// the recovery marker through the integration-only, confirmed script path.
		// Restore it before leaving this subtest so later snapshots remain usable.
		markerScript := func(value string) string {
			return fmt.Sprintf(`const sheet = context.workbook.worksheets.getItem(%q); sheet.getRange("A1").values = [[%q]]; return null;`, recoveryWorksheetName, value)
		}
		t.Cleanup(func() {
			confirmedOfficeJs(t, client, session, operationPrefix+"-restore-recovery-marker", markerScript("excel-live-mcp:recovery:v1"))
		})
		confirmedOfficeJs(t, client, session, operationPrefix+"-collide-recovery", markerScript("e2e-collision"))
		if code := callToolErrorCode(t, client, "set_range", map[string]any{
			"session": session, "operation_id": operationPrefix + "-snapshot-failure", "sheet": sheet,
			"range": "B30", "values": []any{[]any{456}},
		}); code != "OFFICEJS_ERROR" {
			t.Fatalf("snapshot registration failure code = %q, want OFFICEJS_ERROR", code)
		}
		unchanged := readRollbackRange(t, client, session, sheet, "B30")
		assertJSONEqual(t, unchanged.Values, [][]any{{float64(123)}}, "target after snapshot failure")
	})

	callTool(t, client, "modify_sheet", map[string]any{
		"session": session, "operation_id": operationPrefix + "-delete-source", "action": "delete",
		"name": sourceSheet, "force": true,
	})
}

type rollbackRange struct {
	Values     [][]any `json:"values"`
	Formulas   [][]any `json:"formulas"`
	Formatting [][]struct {
		RowHeight   float64 `json:"rowHeight"`
		ColumnWidth float64 `json:"columnWidth"`
	} `json:"formatting"`
}

func setRangeAndToken(
	t *testing.T,
	client *mcp.ClientSession,
	session string,
	operationID string,
	arguments map[string]any,
) string {
	t.Helper()
	arguments["session"] = session
	arguments["operation_id"] = operationID
	result := callTool(t, client, "set_range", arguments)
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			RestoreSupported bool   `json:"restore_supported"`
			RestoreToken     string `json:"restore_token"`
		} `json:"result"`
	}
	decodeStructured(t, result.StructuredContent, &envelope)
	if !envelope.OK || !envelope.Result.RestoreSupported || envelope.Result.RestoreToken == "" {
		t.Fatalf("set_range did not return a usable restore token: %#v", result.StructuredContent)
	}
	return envelope.Result.RestoreToken
}

func restoreRange(
	t *testing.T,
	client *mcp.ClientSession,
	session string,
	operationID string,
	token string,
) {
	t.Helper()
	callTool(t, client, "restore_operation", map[string]any{
		"session": session, "operation_id": operationID, "restore_token": token,
	})
}

func readRollbackRange(
	t *testing.T,
	client *mcp.ClientSession,
	session string,
	sheet string,
	address string,
) rollbackRange {
	t.Helper()
	result := callTool(t, client, "get_range", map[string]any{
		"session": session, "sheet": sheet, "range": address,
		"include": []any{"values", "formulas", "formatting"},
	})
	var envelope struct {
		OK     bool          `json:"ok"`
		Result rollbackRange `json:"result"`
	}
	decodeStructured(t, result.StructuredContent, &envelope)
	if !envelope.OK || len(envelope.Result.Formatting) == 0 {
		t.Fatalf("get_range returned an invalid rollback range: %#v", result.StructuredContent)
	}
	return envelope.Result
}

func assertDimensionsChanged(t *testing.T, before, after [][]struct {
	RowHeight   float64 `json:"rowHeight"`
	ColumnWidth float64 `json:"columnWidth"`
}) {
	t.Helper()
	if len(before) != len(after) || len(before[0]) != len(after[0]) {
		t.Fatalf("dimension matrix changed shape: before=%#v after=%#v", before, after)
	}
	if nearlyEqual(before[0][0].RowHeight, after[0][0].RowHeight) ||
		nearlyEqual(before[0][0].ColumnWidth, after[0][0].ColumnWidth) {
		t.Fatalf("requested dimensions did not change: before=%#v after=%#v", before[0][0], after[0][0])
	}
}

func assertSameDimensions(t *testing.T, got, want [][]struct {
	RowHeight   float64 `json:"rowHeight"`
	ColumnWidth float64 `json:"columnWidth"`
}) {
	t.Helper()
	if len(got) != len(want) || len(got[0]) != len(want[0]) {
		t.Fatalf("dimension matrix shape = %dx%d, want %dx%d", len(got), len(got[0]), len(want), len(want[0]))
	}
	for row := range want {
		for column := range want[row] {
			if !nearlyEqual(got[row][column].RowHeight, want[row][column].RowHeight) ||
				!nearlyEqual(got[row][column].ColumnWidth, want[row][column].ColumnWidth) {
				t.Fatalf("restored dimensions[%d][%d] = %#v, want %#v", row, column, got[row][column], want[row][column])
			}
		}
	}
}

func nearlyEqual(left, right float64) bool {
	return math.Abs(left-right) <= 0.01
}
