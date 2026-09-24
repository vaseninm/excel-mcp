//go:build excelintegration

package e2e_test

import (
	"fmt"
	"runtime"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/mcpserver"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRestrictedOfficeJsConfirmationOnMac(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Excel for Mac integration test")
	}
	relayOrigin := requiredEnvironment(t, relayEnvironment)
	stateDirectory := requiredEnvironment(t, stateEnvironment)
	caPath := requiredEnvironment(t, caEnvironment)
	workbookName := requiredEnvironment(t, workbookEnvironment)
	excelVersion := requiredEnvironment(t, "EXCEL_LIVE_MCP_E2E_EXCEL_VERSION")
	officeJsVersion := requiredEnvironment(t, "EXCEL_LIVE_MCP_E2E_OFFICEJS_VERSION")
	t.Logf("Mac integration evidence: Excel=%s Office.js=%s", excelVersion, officeJsVersion)

	credential, err := auth.LoadPairingCredential(auth.PairingConfig{Directory: stateDirectory + "/auth"})
	if err != nil {
		t.Fatalf("load pairing credential: %v", err)
	}
	t.Cleanup(credential.Close)
	connection, err := mcpserver.NewClientConnection(mcpserver.RelayClientConfig{
		Endpoint: relayOrigin, Authorizer: credential, HTTPClient: integrationHTTPClient(t, caPath),
	})
	if err != nil {
		t.Fatalf("create relay connection: %v", err)
	}

	handlers := map[string]mcp.ToolHandler{"list_workbooks": connection.ListWorkbooksHandler()}
	for _, tool := range []string{"execute_officejs", "get_range"} {
		handler, handlerErr := connection.Handler(tool)
		if handlerErr != nil {
			t.Fatalf("create %s handler: %v", tool, handlerErr)
		}
		handlers[tool] = handler
	}
	client := integrationClient(t, handlers)
	listing := callTool(t, client, "list_workbooks", nil)
	session, _ := exactWorkbookSession(t, listing.StructuredContent, workbookName)
	prefix := fmt.Sprintf("officejs-e2e-%d", time.Now().UnixNano())
	sheet := fmt.Sprintf("OJ%d", time.Now().UnixNano()%100_000_000)

	createCode := fmt.Sprintf(`const sheet = context.workbook.worksheets.add(%q); const range = sheet.getRange("A1"); range.values = [[17]]; return 17;`, sheet)
	confirmedOfficeJs(t, client, session, prefix+"-create", createCode)
	assertRange(t, client, session, sheet, "A1", [][]any{{float64(17)}}, [][]any{{""}})

	deleteCode := fmt.Sprintf(`const sheet = context.workbook.worksheets.getItem(%q); sheet.delete(); return null;`, sheet)
	preview := previewOfficeJs(t, client, session, deleteCode)
	assertRange(t, client, session, sheet, "A1", [][]any{{float64(17)}}, [][]any{{""}})
	forceOfficeJs(t, client, session, prefix+"-delete", deleteCode, preview)
	if code := callToolErrorCode(t, client, "get_range", map[string]any{
		"session": session, "sheet": sheet, "range": "A1", "include": []any{"values"},
	}); code != "SHEET_NOT_FOUND" {
		t.Fatalf("deleted sheet error code = %q, want SHEET_NOT_FOUND", code)
	}
}

func previewOfficeJs(t *testing.T, client *mcp.ClientSession, session, code string) string {
	t.Helper()
	result := callTool(t, client, "execute_officejs", map[string]any{"session": session, "code": code})
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			RequiresConfirmation bool   `json:"requires_confirmation"`
			Effects              string `json:"effects"`
			RestoreSupported     bool   `json:"restore_supported"`
			ConfirmationToken    string `json:"confirmation_token"`
		} `json:"result"`
	}
	decodeStructured(t, result.StructuredContent, &envelope)
	if !envelope.OK || !envelope.Result.RequiresConfirmation || envelope.Result.Effects != "unknown" ||
		envelope.Result.RestoreSupported || envelope.Result.ConfirmationToken == "" {
		t.Fatalf("Office.js preview did not fail closed: %#v", result.StructuredContent)
	}
	return envelope.Result.ConfirmationToken
}

func confirmedOfficeJs(t *testing.T, client *mcp.ClientSession, session, operationID, code string) {
	t.Helper()
	forceOfficeJs(t, client, session, operationID, code, previewOfficeJs(t, client, session, code))
}

func forceOfficeJs(t *testing.T, client *mcp.ClientSession, session, operationID, code, token string) {
	t.Helper()
	callTool(t, client, "execute_officejs", map[string]any{
		"session": session, "operation_id": operationID, "code": code,
		"force": true, "confirmation_token": token,
	})
}
