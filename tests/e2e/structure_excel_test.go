//go:build excelintegration

package e2e_test

import (
	"context"
	"crypto/x509"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/mcpserver"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestNativeStructureFormulaReferencesAndErrors(t *testing.T) {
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

	httpClient := integrationHTTPClient(t, caPath)
	connection, err := mcpserver.NewClientConnection(mcpserver.RelayClientConfig{
		Endpoint:   relayOrigin,
		Authorizer: credential,
		HTTPClient: httpClient,
	})
	if err != nil {
		t.Fatalf("create relay connection: %v", err)
	}

	handlers := map[string]mcp.ToolHandler{
		"list_workbooks": connection.ListWorkbooksHandler(),
	}
	for _, tool := range []string{"set_range", "modify_structure", "get_range"} {
		handler, handlerErr := connection.Handler(tool)
		if handlerErr != nil {
			t.Fatalf("create %s handler: %v", tool, handlerErr)
		}
		handlers[tool] = handler
	}
	client := integrationClient(t, handlers)

	listing := callTool(t, client, "list_workbooks", nil)
	session, sheet := exactWorkbookSession(t, listing.StructuredContent, workbookName)
	operationPrefix := fmt.Sprintf("structure-e2e-%d", time.Now().UnixNano())

	callTool(t, client, "set_range", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-seed-row",
		"sheet":        sheet,
		"range":        "A100:B100",
		"values":       []any{[]any{10, nil}},
		"formulas":     []any{[]any{nil, "=A100*2"}},
	})
	callTool(t, client, "modify_structure", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-insert-row",
		"action":       "insert_rows",
		"sheet":        sheet,
		"row":          100,
		"count":        1,
	})
	assertRange(t, client, session, sheet, "A100:B101", [][]any{
		{"", ""},
		{float64(10), float64(20)},
	}, [][]any{
		{"", ""},
		{"", "=A101*2"},
	})
	callTool(t, client, "modify_structure", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-delete-row",
		"action":       "delete_rows",
		"sheet":        sheet,
		"row":          100,
		"count":        1,
		"force":        true,
	})
	assertRange(t, client, session, sheet, "A100:B100", [][]any{
		{float64(10), float64(20)},
	}, [][]any{
		{"", "=A100*2"},
	})

	callTool(t, client, "set_range", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-seed-column",
		"sheet":        sheet,
		"range":        "J100:K100",
		"values":       []any{[]any{7, nil}},
		"formulas":     []any{[]any{nil, "=J100+1"}},
	})
	callTool(t, client, "modify_structure", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-insert-column",
		"action":       "insert_columns",
		"sheet":        sheet,
		"column":       "J",
		"count":        1,
	})
	assertRange(t, client, session, sheet, "J100:L100", [][]any{
		{"", float64(7), float64(8)},
	}, [][]any{
		{"", "", "=K100+1"},
	})
	callTool(t, client, "modify_structure", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-delete-column",
		"action":       "delete_columns",
		"sheet":        sheet,
		"column":       "J",
		"count":        1,
		"force":        true,
	})
	assertRange(t, client, session, sheet, "J100:K100", [][]any{
		{float64(7), float64(8)},
	}, [][]any{
		{"", "=J100+1"},
	})

	missingSheet := fmt.Sprintf("__xlmcp_missing_%d", time.Now().UnixNano())
	if code := callToolErrorCode(t, client, "modify_structure", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-missing-sheet",
		"action":       "insert_rows",
		"sheet":        missingSheet,
		"row":          1,
		"count":        1,
	}); code != "SHEET_NOT_FOUND" {
		t.Fatalf("missing sheet error code = %q, want SHEET_NOT_FOUND", code)
	}
	if code := callToolErrorCode(t, client, "modify_structure", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-invalid-range",
		"action":       "merge",
		"sheet":        sheet,
		"range":        "XFE1",
	}); code != "RANGE_INVALID" {
		t.Fatalf("invalid range error code = %q, want RANGE_INVALID", code)
	}
}

func TestDeleteRecoveryCandidatesRemainUnsupported(t *testing.T) {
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
	for _, tool := range []string{"set_range", "modify_sheet", "modify_structure", "get_range"} {
		handler, handlerErr := connection.Handler(tool)
		if handlerErr != nil {
			t.Fatalf("create %s handler: %v", tool, handlerErr)
		}
		handlers[tool] = handler
	}
	client := integrationClient(t, handlers)

	listing := callTool(t, client, "list_workbooks", nil)
	session, sheet := exactWorkbookSession(t, listing.StructuredContent, workbookName)
	operationPrefix := fmt.Sprintf("delete-recovery-e2e-%d", time.Now().UnixNano())
	deletedSheet := fmt.Sprintf("RbkRefs%d", time.Now().UnixNano()%100_000_000)

	t.Run("delete sheet reconstruction does not repair external references", func(t *testing.T) {
		callTool(t, client, "modify_sheet", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-create-sheet",
			"action":       "create",
			"name":         deletedSheet,
			"activate":     false,
		})
		assertRestoreUnsupportedPreview(t, callTool(t, client, "modify_sheet", map[string]any{
			"session": session,
			"action":  "delete",
			"name":    deletedSheet,
			"force":   false,
		}).StructuredContent)
		callTool(t, client, "set_range", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-seed-deleted-sheet",
			"sheet":        deletedSheet,
			"range":        "A1",
			"values":       []any{[]any{17}},
		})
		original := "=" + deletedSheet + "!A1"
		callTool(t, client, "set_range", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-seed-sheet-reference",
			"sheet":        sheet,
			"range":        "Z1",
			"formulas":     []any{[]any{original}},
		})
		callTool(t, client, "modify_sheet", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-delete-sheet",
			"action":       "delete",
			"name":         deletedSheet,
			"force":        true,
		})
		callTool(t, client, "modify_sheet", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-recreate-sheet",
			"action":       "create",
			"name":         deletedSheet,
			"activate":     false,
		})
		callTool(t, client, "set_range", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-restore-sheet-value",
			"sheet":        deletedSheet,
			"range":        "A1",
			"values":       []any{[]any{17}},
		})
		assertBrokenFormula(t, client, session, sheet, "Z1", original)
	})

	t.Run("delete row inverse does not repair deleted-cell references", func(t *testing.T) {
		assertRestoreUnsupportedPreview(t, callTool(t, client, "modify_structure", map[string]any{
			"session": session,
			"action":  "delete_rows",
			"sheet":   sheet,
			"row":     200,
			"count":   1,
			"force":   false,
		}).StructuredContent)
		callTool(t, client, "set_range", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-seed-row-value",
			"sheet":        sheet,
			"range":        "A200",
			"values":       []any{[]any{23}},
		})
		callTool(t, client, "set_range", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-seed-row-reference",
			"sheet":        sheet,
			"range":        "C210",
			"formulas":     []any{[]any{"=A200"}},
		})
		callTool(t, client, "modify_structure", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-delete-row-candidate",
			"action":       "delete_rows",
			"sheet":        sheet,
			"row":          200,
			"count":        1,
			"force":        true,
		})
		callTool(t, client, "modify_structure", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-insert-row-candidate",
			"action":       "insert_rows",
			"sheet":        sheet,
			"row":          200,
			"count":        1,
		})
		callTool(t, client, "set_range", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-restore-row-value",
			"sheet":        sheet,
			"range":        "A200",
			"values":       []any{[]any{23}},
		})
		assertBrokenFormula(t, client, session, sheet, "C210", "=A200")
	})

	t.Run("delete column inverse does not repair deleted-cell references", func(t *testing.T) {
		assertRestoreUnsupportedPreview(t, callTool(t, client, "modify_structure", map[string]any{
			"session": session,
			"action":  "delete_columns",
			"sheet":   sheet,
			"column":  "T",
			"count":   1,
			"force":   false,
		}).StructuredContent)
		callTool(t, client, "set_range", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-seed-column-value",
			"sheet":        sheet,
			"range":        "T200",
			"values":       []any{[]any{31}},
		})
		callTool(t, client, "set_range", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-seed-column-reference",
			"sheet":        sheet,
			"range":        "Z200",
			"formulas":     []any{[]any{"=T200"}},
		})
		callTool(t, client, "modify_structure", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-delete-column-candidate",
			"action":       "delete_columns",
			"sheet":        sheet,
			"column":       "T",
			"count":        1,
			"force":        true,
		})
		callTool(t, client, "modify_structure", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-insert-column-candidate",
			"action":       "insert_columns",
			"sheet":        sheet,
			"column":       "T",
			"count":        1,
		})
		callTool(t, client, "set_range", map[string]any{
			"session":      session,
			"operation_id": operationPrefix + "-restore-column-value",
			"sheet":        sheet,
			"range":        "T200",
			"values":       []any{[]any{31}},
		})
		assertBrokenFormula(t, client, session, sheet, "Z200", "=T200")
	})
}

func integrationHTTPClient(t *testing.T, caPath string) *http.Client {
	t.Helper()
	certificate, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatalf("read relay CA: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) {
		t.Fatal("relay CA does not contain a PEM certificate")
	}
	return (&httpClientWithTLS{roots: roots}).client()
}

func assertRange(
	t *testing.T,
	client *mcp.ClientSession,
	session string,
	sheet string,
	rangeAddress string,
	wantValues [][]any,
	wantFormulas [][]any,
) {
	t.Helper()
	read := callTool(t, client, "get_range", map[string]any{
		"session": session,
		"sheet":   sheet,
		"range":   rangeAddress,
		"include": []any{"values", "formulas"},
	})
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			Values   [][]any `json:"values"`
			Formulas [][]any `json:"formulas"`
		} `json:"result"`
	}
	decodeStructured(t, read.StructuredContent, &envelope)
	if !envelope.OK {
		t.Fatalf("get_range returned a non-success envelope: %#v", read.StructuredContent)
	}
	assertJSONEqual(t, envelope.Result.Values, wantValues, rangeAddress+" values")
	assertJSONEqual(t, envelope.Result.Formulas, wantFormulas, rangeAddress+" formulas")
}

func callToolErrorCode(
	t *testing.T,
	client *mcp.ClientSession,
	name string,
	arguments map[string]any,
) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("call %s did not return an error: %#v", name, result)
	}
	var envelope struct {
		OK    bool `json:"ok"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	decodeStructured(t, result.StructuredContent, &envelope)
	if envelope.OK || envelope.Error.Code == "" {
		t.Fatalf("call %s returned an invalid error envelope: %#v", name, result.StructuredContent)
	}
	return envelope.Error.Code
}

func assertRestoreUnsupportedPreview(t *testing.T, value any) {
	t.Helper()
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			RequiresConfirmation bool `json:"requires_confirmation"`
			RestoreSupported     bool `json:"restore_supported"`
		} `json:"result"`
	}
	decodeStructured(t, value, &envelope)
	if !envelope.OK || !envelope.Result.RequiresConfirmation || envelope.Result.RestoreSupported {
		t.Fatalf("delete preview does not fail closed: %#v", value)
	}
}

func assertBrokenFormula(
	t *testing.T,
	client *mcp.ClientSession,
	session string,
	sheet string,
	address string,
	original string,
) {
	t.Helper()
	read := callTool(t, client, "get_range", map[string]any{
		"session": session,
		"sheet":   sheet,
		"range":   address,
		"include": []any{"formulas"},
	})
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			Formulas [][]any `json:"formulas"`
		} `json:"result"`
	}
	decodeStructured(t, read.StructuredContent, &envelope)
	if !envelope.OK || len(envelope.Result.Formulas) != 1 || len(envelope.Result.Formulas[0]) != 1 {
		t.Fatalf("invalid formula read for %s: %#v", address, read.StructuredContent)
	}
	formula, ok := envelope.Result.Formulas[0][0].(string)
	if !ok || formula == original || !strings.Contains(formula, "#REF!") {
		t.Fatalf("%s formula after candidate inverse = %#v; want a #REF! distinct from %q", address, envelope.Result.Formulas[0][0], original)
	}
}
