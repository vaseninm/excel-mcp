//go:build excelintegration

package e2e_test

import (
	"crypto/x509"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/mcpserver"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestObjectCapabilityMatrix exercises every public object action through the
// real MCP -> relay -> Add-in -> Excel for Mac route. Run it only in a new,
// disposable workbook: it writes source data in rows 200-205 and creates native
// workbook objects before deleting them again.
func TestObjectCapabilityMatrix(t *testing.T) {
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

	certificate, err := os.ReadFile(caPath)
	if err != nil {
		t.Fatalf("read relay CA: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) {
		t.Fatal("relay CA does not contain a PEM certificate")
	}
	connection, err := mcpserver.NewClientConnection(mcpserver.RelayClientConfig{
		Endpoint:   relayOrigin,
		Authorizer: credential,
		HTTPClient: (&httpClientWithTLS{roots: roots}).client(),
	})
	if err != nil {
		t.Fatalf("create relay connection: %v", err)
	}

	handlers := map[string]mcp.ToolHandler{"list_workbooks": connection.ListWorkbooksHandler()}
	for _, tool := range []string{"set_range", "modify_object"} {
		handler, handlerErr := connection.Handler(tool)
		if handlerErr != nil {
			t.Fatalf("create %s handler: %v", tool, handlerErr)
		}
		handlers[tool] = handler
	}
	client := integrationClient(t, handlers)

	listing := callTool(t, client, "list_workbooks", nil)
	session, sheet := exactWorkbookSession(t, listing.StructuredContent, workbookName)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	tableName := "McpTable" + suffix
	chartName := "McpChart" + suffix
	pivotName := "McpPivot" + suffix
	namedRangeName := "McpRange" + suffix
	operationPrefix := "objects-e2e-" + suffix
	operationSequence := 0
	nextOperation := func(label string) string {
		operationSequence++
		return fmt.Sprintf("%s-%02d-%s", operationPrefix, operationSequence, label)
	}

	seedObjectRanges(t, client, session, sheet, nextOperation)

	t.Run("table", func(t *testing.T) {
		created := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("table-create"),
			"object_type": "table", "action": "create", "sheet": sheet,
			"name": tableName, "source_range": "A200:B204", "has_headers": true,
		})
		assertObjectField(t, created, "affected_object", tableName)
		assertListedObject(t, client, session, sheet, "table", tableName, true)

		updated := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("table-update"),
			"object_type": "table", "action": "update", "sheet": sheet,
			"name": tableName, "source_range": "A200:B205", "has_headers": true,
		})
		assertObjectField(t, updated, "range", sheet+"!A200:B205")
		deleteObject(t, client, session, sheet, "table", tableName, nextOperation)
		assertListedObject(t, client, session, sheet, "table", tableName, false)
	})

	t.Run("chart", func(t *testing.T) {
		created := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("chart-create"),
			"object_type": "chart", "action": "create", "sheet": sheet,
			"name": chartName, "source_range": "D200:E204", "chart_type": "line",
			"title": "Initial chart", "left": 40, "top": 40, "width": 360, "height": 220,
		})
		assertObjectField(t, created, "affected_object", chartName)
		assertListedObject(t, client, session, sheet, "chart", chartName, true)

		updated := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("chart-update"),
			"object_type": "chart", "action": "update", "sheet": sheet,
			"name": chartName, "source_range": "D200:E205", "chart_type": "column_clustered",
			"title": "Updated chart", "left": 80, "top": 70, "width": 420, "height": 240,
		})
		assertObjectField(t, updated, "name", chartName)
		assertObjectField(t, updated, "title", "Updated chart")
		deleteObject(t, client, session, sheet, "chart", chartName, nextOperation)
		assertListedObject(t, client, session, sheet, "chart", chartName, false)
	})

	t.Run("pivot_table", func(t *testing.T) {
		created := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("pivot-create"),
			"object_type": "pivot_table", "action": "create", "sheet": sheet,
			"name": pivotName, "source_range": "H200:J205", "range": "M200",
		})
		assertObjectField(t, created, "affected_object", pivotName)
		assertListedObject(t, client, session, sheet, "pivot_table", pivotName, true)

		inspected := callObject(t, client, map[string]any{
			"session": session, "object_type": "pivot_table", "action": "inspect",
			"sheet": sheet, "name": pivotName,
		})
		assertObjectField(t, inspected, "name", pivotName)
		callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("pivot-refresh"),
			"object_type": "pivot_table", "action": "refresh", "sheet": sheet, "name": pivotName,
		})
		if code := callToolErrorCode(t, client, "modify_object", map[string]any{
			"session": session, "operation_id": nextOperation("pivot-source"),
			"object_type": "pivot_table", "action": "update", "sheet": sheet,
			"name": pivotName, "source_range": "H200:J204",
		}); code != "API_NOT_SUPPORTED" {
			t.Fatalf("pivot source update code = %q, want API_NOT_SUPPORTED", code)
		}
		deleteObject(t, client, session, sheet, "pivot_table", pivotName, nextOperation)
		assertListedObject(t, client, session, sheet, "pivot_table", pivotName, false)
	})

	t.Run("named_range", func(t *testing.T) {
		created := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("name-create"),
			"object_type": "named_range", "action": "create", "sheet": sheet,
			"name": namedRangeName, "range": "T200:T204",
		})
		assertObjectField(t, created, "affected_object", namedRangeName)
		assertListedObject(t, client, session, sheet, "named_range", namedRangeName, true)

		updated := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("name-update"),
			"object_type": "named_range", "action": "update", "sheet": sheet,
			"name": namedRangeName, "range": "T201:T205",
		})
		assertObjectField(t, updated, "range", sheet+"!T201:T205")
		deleteObject(t, client, session, sheet, "named_range", namedRangeName, nextOperation)
		assertListedObject(t, client, session, sheet, "named_range", namedRangeName, false)
	})

	t.Run("conditional_format", func(t *testing.T) {
		if code := callToolErrorCode(t, client, "modify_object", map[string]any{
			"session": session, "object_type": "conditional_format", "action": "list", "sheet": sheet,
		}); code != "API_NOT_SUPPORTED" {
			t.Fatalf("conditional format list code = %q, want API_NOT_SUPPORTED", code)
		}
		created := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("format-create"),
			"object_type": "conditional_format", "action": "create", "sheet": sheet,
			"range":  "V200:V205",
			"rule":   map[string]any{"type": "custom", "formula": "=V200>10"},
			"format": map[string]any{"fill": "#FFF2CC", "font": map[string]any{"bold": true}},
		})
		formatID := requiredObjectString(t, created, "affected_object")
		updated := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("format-update"),
			"object_type": "conditional_format", "action": "update", "sheet": sheet,
			"name": formatID, "range": "W200:W205",
			"rule":   map[string]any{"type": "custom", "formula": "=W200>20"},
			"format": map[string]any{"fill": "#F4CCCC", "font": map[string]any{"italic": true}},
		})
		assertObjectField(t, updated, "range", sheet+"!W200:W205")
		deleteObject(t, client, session, sheet, "conditional_format", formatID, nextOperation)
	})

	t.Run("data_validation", func(t *testing.T) {
		if code := callToolErrorCode(t, client, "modify_object", map[string]any{
			"session": session, "object_type": "data_validation", "action": "list", "sheet": sheet,
		}); code != "API_NOT_SUPPORTED" {
			t.Fatalf("data validation list code = %q, want API_NOT_SUPPORTED", code)
		}
		created := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("validation-create"),
			"object_type": "data_validation", "action": "create", "sheet": sheet,
			"range": "X200:X205",
			"rule": map[string]any{
				"type": "list", "source": "Yes,No", "in_cell_dropdown": true, "ignore_blanks": false,
			},
		})
		validationRange := requiredObjectString(t, created, "affected_object")
		updated := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("validation-update"),
			"object_type": "data_validation", "action": "update", "sheet": sheet,
			"name": validationRange,
			"rule": map[string]any{
				"type": "whole_number", "operator": "Between", "formula1": 1, "formula2": 10,
			},
		})
		assertObjectField(t, updated, "range", sheet+"!X200:X205")
		deleteObject(t, client, session, sheet, "data_validation", validationRange, nextOperation)
	})
}

func seedObjectRanges(
	t *testing.T,
	client *mcp.ClientSession,
	session string,
	sheet string,
	nextOperation func(string) string,
) {
	t.Helper()
	seeds := []struct {
		label   string
		address string
		values  []any
	}{
		{"table", "A200:B205", []any{
			[]any{"Item", "Amount"}, []any{"A", 10}, []any{"B", 20},
			[]any{"C", 30}, []any{"D", 40}, []any{"E", 50},
		}},
		{"chart", "D200:E205", []any{
			[]any{"Month", "Revenue"}, []any{"Jan", 10}, []any{"Feb", 20},
			[]any{"Mar", 30}, []any{"Apr", 40}, []any{"May", 50},
		}},
		{"pivot", "H200:J205", []any{
			[]any{"Category", "Region", "Amount"}, []any{"A", "North", 10},
			[]any{"A", "South", 20}, []any{"B", "North", 30},
			[]any{"B", "South", 40}, []any{"C", "North", 50},
		}},
		{"format", "V200:W205", []any{
			[]any{5, 5}, []any{15, 15}, []any{25, 25},
			[]any{35, 35}, []any{45, 45}, []any{55, 55},
		}},
	}
	for _, seed := range seeds {
		callTool(t, client, "set_range", map[string]any{
			"session": session, "operation_id": nextOperation("seed-" + seed.label),
			"sheet": sheet, "range": seed.address, "values": seed.values,
		})
	}
}

func callObject(t *testing.T, client *mcp.ClientSession, arguments map[string]any) map[string]any {
	t.Helper()
	result := callTool(t, client, "modify_object", arguments)
	var envelope struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	decodeStructured(t, result.StructuredContent, &envelope)
	if !envelope.OK || envelope.Result == nil {
		t.Fatalf("modify_object returned an invalid success envelope: %#v", result.StructuredContent)
	}
	return envelope.Result
}

func assertListedObject(
	t *testing.T,
	client *mcp.ClientSession,
	session string,
	sheet string,
	objectType string,
	name string,
	want bool,
) {
	t.Helper()
	result := callObject(t, client, map[string]any{
		"session": session, "object_type": objectType, "action": "list", "sheet": sheet,
	})
	objects, ok := result["objects"].([]any)
	if !ok {
		t.Fatalf("%s list has invalid objects: %#v", objectType, result)
	}
	found := false
	for _, candidate := range objects {
		fields, fieldsOK := candidate.(map[string]any)
		if fieldsOK && strings.EqualFold(fmt.Sprint(fields["name"]), name) {
			found = true
			break
		}
	}
	if found != want {
		t.Fatalf("%s %q present = %t, want %t; objects=%#v", objectType, name, found, want, objects)
	}
}

func deleteObject(
	t *testing.T,
	client *mcp.ClientSession,
	session string,
	sheet string,
	objectType string,
	name string,
	nextOperation func(string) string,
) {
	t.Helper()
	preview := callObject(t, client, map[string]any{
		"session": session, "object_type": objectType, "action": "delete", "sheet": sheet, "name": name,
	})
	if confirmed, _ := preview["requires_confirmation"].(bool); !confirmed {
		t.Fatalf("%s delete preview did not require confirmation: %#v", objectType, preview)
	}
	deleted := callObject(t, client, map[string]any{
		"session": session, "operation_id": nextOperation(objectType + "-delete"),
		"object_type": objectType, "action": "delete", "sheet": sheet, "name": name, "force": true,
	})
	assertObjectField(t, deleted, "affected_object", name)
}

func assertObjectField(t *testing.T, result map[string]any, field string, want any) {
	t.Helper()
	if got := result[field]; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("object result %s = %#v, want %#v; result=%#v", field, got, want, result)
	}
}

func requiredObjectString(t *testing.T, result map[string]any, field string) string {
	t.Helper()
	value, ok := result[field].(string)
	if !ok || value == "" {
		t.Fatalf("object result %s is not a non-empty string: %#v", field, result)
	}
	return value
}
