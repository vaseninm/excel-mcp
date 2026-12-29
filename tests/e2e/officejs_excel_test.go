//go:build excelintegration

package e2e_test

import (
	"context"
	"fmt"
	"runtime"
	"strings"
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

func TestRestrictedOfficeJsStopsBeforeSyncOnMac(t *testing.T) {
	client, session, sheet := officeJsSafetyClient(t)
	const address = "Z81"
	assertRange(t, client, session, sheet, address, [][]any{{""}}, [][]any{{""}})
	code := `const range = context.workbook.worksheets.getActiveWorksheet().getRange("Z81"); ` +
		`range.values = [[81]]; for (const item of [` + strings.Repeat("0,", 1001) +
		`]) { let current = item; } return null;`
	operationID := fmt.Sprintf("officejs-before-sync-%d", time.Now().UnixNano())
	result := forceOfficeJsResult(t, client, session, operationID, code)
	assertOfficeJsFailure(t, result, "SCRIPT_BUDGET_EXCEEDED", "execute")
	assertRange(t, client, session, sheet, address, [][]any{{""}}, [][]any{{""}})
}

func TestRestrictedOfficeJsDeadlineDuringSyncAndQueueOnMac(t *testing.T) {
	client, session, sheet := officeJsSafetyClient(t)
	observer, observerSession, observerSheet := officeJsSafetyClient(t)
	if observerSession != session || observerSheet != sheet {
		t.Fatalf("independent MCP clients resolved different workbook targets")
	}
	const address = "Z82"
	assertRange(t, observer, session, sheet, address, [][]any{{""}}, [][]any{{""}})
	code := `/* excel-live-mcp-test-final-sync-delay */ ` +
		`const range = context.workbook.worksheets.getActiveWorksheet().getRange("Z82"); ` +
		`range.values = [[82]]; return null;`
	operationID := fmt.Sprintf("officejs-sync-deadline-%d", time.Now().UnixNano())
	token := previewOfficeJs(t, client, session, code)

	firstResult := make(chan *mcp.CallToolResult, 1)
	firstError := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		result, err := client.CallTool(ctx, &mcp.CallToolParams{
			Name: "execute_officejs",
			Arguments: map[string]any{
				"session": session, "operation_id": operationID, "code": code,
				"force": true, "confirmation_token": token,
			},
		})
		firstResult <- result
		firstError <- err
	}()

	// The test-only executor delays the real final sync for four seconds.
	time.Sleep(1200 * time.Millisecond)
	readStarted := time.Now()
	assertRange(t, observer, session, sheet, address, [][]any{{float64(82)}}, [][]any{{""}})
	readWait := time.Since(readStarted)
	if readWait < 2*time.Second {
		t.Fatalf("read completed after %s while the first sync should still hold the workbook queue", readWait)
	}
	if err := <-firstError; err != nil {
		t.Fatalf("execute_officejs: %v", err)
	}
	assertOfficeJsFailure(t, <-firstResult, "SCRIPT_BUDGET_EXCEEDED", "final_sync")
	t.Logf("queued read waited %s for the delayed final sync", readWait)
}

func officeJsSafetyClient(t *testing.T) (*mcp.ClientSession, string, string) {
	t.Helper()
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
		Endpoint: relayOrigin, Authorizer: credential, HTTPClient: integrationHTTPClient(t, caPath),
	})
	if err != nil {
		t.Fatalf("create relay connection: %v", err)
	}
	handlers := map[string]mcp.ToolHandler{"list_workbooks": connection.ListWorkbooksHandler()}
	for _, tool := range []string{"execute_officejs", "get_range", "modify_object"} {
		handler, handlerErr := connection.Handler(tool)
		if handlerErr != nil {
			t.Fatalf("create %s handler: %v", tool, handlerErr)
		}
		handlers[tool] = handler
	}
	client := integrationClient(t, handlers)
	listing := callTool(t, client, "list_workbooks", nil)
	session, sheet := exactWorkbookSession(t, listing.StructuredContent, workbookName)
	return client, session, sheet
}

func forceOfficeJsResult(
	t *testing.T, client *mcp.ClientSession, session, operationID, code string,
) *mcp.CallToolResult {
	t.Helper()
	token := previewOfficeJs(t, client, session, code)
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{
		Name: "execute_officejs",
		Arguments: map[string]any{
			"session": session, "operation_id": operationID, "code": code,
			"force": true, "confirmation_token": token,
		},
	})
	if err != nil {
		t.Fatalf("execute_officejs: %v", err)
	}
	return result
}

func assertOfficeJsFailure(t *testing.T, result *mcp.CallToolResult, code, phase string) {
	t.Helper()
	if result == nil || !result.IsError {
		t.Fatalf("execute_officejs did not return a script error: %#v", result)
	}
	var envelope struct {
		OK              bool   `json:"ok"`
		MutationOutcome string `json:"mutation_outcome"`
		Error           struct {
			Code    string `json:"code"`
			Details struct {
				Phase string `json:"phase"`
			} `json:"details"`
		} `json:"error"`
	}
	decodeStructured(t, result.StructuredContent, &envelope)
	if envelope.OK || envelope.Error.Code != code || envelope.Error.Details.Phase != phase ||
		envelope.MutationOutcome != "unknown" {
		t.Fatalf("script failure = %#v, want %s during %s with unknown outcome", result.StructuredContent, code, phase)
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
