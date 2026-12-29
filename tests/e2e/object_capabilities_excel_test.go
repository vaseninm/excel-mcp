//go:build excelintegration

package e2e_test

import (
	"crypto/x509"
	"fmt"
	"os"
	"reflect"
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
		withoutHeaders := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("table-no-headers"),
			"object_type": "table", "action": "update", "sheet": sheet,
			"name": tableName, "has_headers": false,
		})
		assertObjectField(t, withoutHeaders, "has_headers", false)
		withHeaders := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("table-headers"),
			"object_type": "table", "action": "update", "sheet": sheet,
			"name": tableName, "has_headers": true,
		})
		assertObjectField(t, withHeaders, "has_headers", true)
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
		beforeRejectedUpdate := callObject(t, client, map[string]any{
			"session": session, "object_type": "chart", "action": "list", "sheet": sheet,
		})
		if code := callToolErrorCode(t, client, "modify_object", map[string]any{
			"session": session, "operation_id": nextOperation("chart-waterfall"),
			"object_type": "chart", "action": "update", "sheet": sheet,
			"name": chartName, "chart_type": "waterfall",
		}); code != "API_NOT_SUPPORTED" {
			t.Fatalf("Mac waterfall chart update code = %q, want API_NOT_SUPPORTED", code)
		}
		afterRejectedUpdate := callObject(t, client, map[string]any{
			"session": session, "object_type": "chart", "action": "list", "sheet": sheet,
		})
		if !reflect.DeepEqual(afterRejectedUpdate["objects"], beforeRejectedUpdate["objects"]) {
			t.Fatalf("chart changed after API_NOT_SUPPORTED: before=%#v after=%#v", beforeRejectedUpdate["objects"], afterRejectedUpdate["objects"])
		}
		waterfallName := chartName + "Waterfall"
		waterfall := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("chart-waterfall-create"),
			"object_type": "chart", "action": "create", "sheet": sheet,
			"name": waterfallName, "source_range": "D200:E205", "chart_type": "waterfall",
		})
		assertObjectField(t, waterfall, "chart_type", "Waterfall")
		deleteObject(t, client, session, sheet, "chart", waterfallName, nextOperation)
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
		listed := callObject(t, client, map[string]any{
			"session": session, "object_type": "pivot_table", "action": "list", "sheet": sheet,
		})
		sourceMetadataSupported := assertPivotCapabilities(t, listed)

		inspected := callObject(t, client, map[string]any{
			"session": session, "object_type": "pivot_table", "action": "inspect",
			"sheet": sheet, "name": pivotName,
		})
		assertObjectField(t, inspected, "name", pivotName)
		if got := assertPivotCapabilities(t, inspected); got != sourceMetadataSupported {
			t.Fatalf("pivot source metadata capability changed between list and inspect: %t -> %t", sourceMetadataSupported, got)
		}
		source, ok := inspected["source"].(map[string]any)
		if !ok {
			t.Fatalf("pivot inspect did not report source availability: %#v", inspected)
		}
		if available, ok := source["available"].(bool); !ok || available != sourceMetadataSupported || (available && source["reference"] == "") || (!available && source["reason"] == "") {
			t.Fatalf("pivot source metadata is incomplete: %#v", source)
		}
		refreshed := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("pivot-refresh"),
			"object_type": "pivot_table", "action": "refresh", "sheet": sheet, "name": pivotName,
		})
		assertObjectField(t, refreshed, "refreshed", true)
		if code := callToolErrorCode(t, client, "modify_object", map[string]any{
			"session": session, "operation_id": nextOperation("pivot-source"),
			"object_type": "pivot_table", "action": "update", "sheet": sheet,
			"name": pivotName, "source_range": "H200:J204",
		}); code != "API_NOT_SUPPORTED" {
			t.Fatalf("pivot source update code = %q, want API_NOT_SUPPORTED", code)
		}
		afterRejectedUpdate := callObject(t, client, map[string]any{
			"session": session, "object_type": "pivot_table", "action": "inspect",
			"sheet": sheet, "name": pivotName,
		})
		for _, field := range []string{"id", "name", "range"} {
			assertObjectField(t, afterRejectedUpdate, field, inspected[field])
		}
		if !reflect.DeepEqual(afterRejectedUpdate["source"], inspected["source"]) {
			t.Fatalf("pivot source changed after API_NOT_SUPPORTED: before=%#v after=%#v", inspected["source"], afterRejectedUpdate["source"])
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

		formulaName := "McpFormula" + suffix
		formulaCreated := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("formula-name-create"),
			"object_type": "named_range", "action": "create", "sheet": sheet,
			"name": formulaName, "formula": "=T200:T204",
		})
		assertObjectField(t, formulaCreated, "range", sheet+"!T200:T204")
		formulaUpdated := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("formula-name-update"),
			"object_type": "named_range", "action": "update", "sheet": sheet,
			"name": formulaName, "formula": "=T201:T205",
		})
		assertObjectField(t, formulaUpdated, "range", sheet+"!T201:T205")
		deleteObject(t, client, session, sheet, "named_range", formulaName, nextOperation)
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

		cellValueCreated := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("cell-value-format-create"),
			"object_type": "conditional_format", "action": "create", "sheet": sheet,
			"range":  "Y200:Y205",
			"rule":   map[string]any{"type": "cell_value", "operator": "Between", "formula1": 10, "formula2": 30},
			"format": map[string]any{"fill": "#D9EAD3", "font": map[string]any{"color": "#0000FF", "underline": "single"}, "number_format": "0.00"},
		})
		cellValueID := requiredObjectString(t, cellValueCreated, "affected_object")
		assertObjectField(t, cellValueCreated, "type", "CellValue")
		cellValueUpdated := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("cell-value-format-update"),
			"object_type": "conditional_format", "action": "update", "sheet": sheet,
			"name":   cellValueID,
			"rule":   map[string]any{"type": "cell_value", "operator": "GreaterThan", "formula1": 20},
			"format": map[string]any{"font": map[string]any{"underline": "double"}},
		})
		assertObjectField(t, cellValueUpdated, "type", "CellValue")
		deleteObject(t, client, session, sheet, "conditional_format", cellValueID, nextOperation)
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
		assertObjectField(t, created, "type", "List")
		updated := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("validation-update"),
			"object_type": "data_validation", "action": "update", "sheet": sheet,
			"name": validationRange,
			"rule": map[string]any{
				"type": "whole_number", "operator": "Between", "formula1": 1, "formula2": 10,
			},
		})
		assertObjectField(t, updated, "range", sheet+"!X200:X205")
		assertObjectField(t, updated, "type", "WholeNumber")
		if code := callToolErrorCode(t, client, "modify_object", map[string]any{
			"session": session, "operation_id": nextOperation("validation-move-rejected"),
			"object_type": "data_validation", "action": "update", "sheet": sheet,
			"name": validationRange, "range": "AC200:AC205",
			"rule": map[string]any{"type": "whole_number", "operator": "Between", "formula1": 1, "formula2": 10},
		}); code != "INVALID_ARGUMENTS" {
			t.Fatalf("data validation move code = %q, want INVALID_ARGUMENTS", code)
		}
		if code := callToolErrorCode(t, client, "modify_object", map[string]any{
			"session": session, "operation_id": nextOperation("validation-move-target-check"),
			"object_type": "data_validation", "action": "update", "sheet": sheet,
			"name": "AC200:AC205",
			"rule": map[string]any{"type": "whole_number", "operator": "Between", "formula1": 1, "formula2": 10},
		}); code != "OBJECT_NOT_FOUND" {
			t.Fatalf("data validation move target code = %q, want OBJECT_NOT_FOUND", code)
		}
		stillPresent := callObject(t, client, map[string]any{
			"session": session, "operation_id": nextOperation("validation-after-rejected-move"),
			"object_type": "data_validation", "action": "update", "sheet": sheet,
			"name": validationRange,
			"rule": map[string]any{"type": "whole_number", "operator": "Between", "formula1": 1, "formula2": 10},
		})
		assertObjectField(t, stillPresent, "range", sheet+"!X200:X205")
		deleteObject(t, client, session, sheet, "data_validation", validationRange, nextOperation)

		variants := []struct {
			name, address, nativeType string
			rule                      map[string]any
		}{
			{"custom", "Z200:Z205", "Custom", map[string]any{"type": "custom", "formula": "=Z200>0", "ignore_blanks": true}},
			{"decimal", "AA200:AA205", "Decimal", map[string]any{"type": "decimal", "operator": "Between", "formula1": 1.5, "formula2": 9.5}},
			{"text_length", "AB200:AB205", "TextLength", map[string]any{"type": "text_length", "operator": "LessThanOrEqualTo", "formula1": 12}},
		}
		for _, variant := range variants {
			t.Run(variant.name, func(t *testing.T) {
				created := callObject(t, client, map[string]any{
					"session": session, "operation_id": nextOperation("validation-" + variant.name),
					"object_type": "data_validation", "action": "create", "sheet": sheet,
					"range": variant.address, "rule": variant.rule,
				})
				assertObjectField(t, created, "range", sheet+"!"+variant.address)
				assertObjectField(t, created, "type", variant.nativeType)
				deleteObject(t, client, session, sheet, "data_validation", requiredObjectString(t, created, "affected_object"), nextOperation)
			})
		}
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
	assertObjectField(t, preview, "restore_supported", false)
	assertObjectField(t, preview, "scope", "object")
	assertObjectField(t, preview, "affected_object", name)
	if objectType == "table" || objectType == "chart" || objectType == "pivot_table" || objectType == "named_range" {
		assertListedObject(t, client, session, sheet, objectType, name, true)
	}
	deleted := callObject(t, client, map[string]any{
		"session": session, "operation_id": nextOperation(objectType + "-delete"),
		"object_type": objectType, "action": "delete", "sheet": sheet, "name": name, "force": true,
	})
	assertObjectField(t, deleted, "affected_object", name)
	assertObjectField(t, deleted, "restore_supported", false)
}

func assertPivotCapabilities(t *testing.T, result map[string]any) bool {
	t.Helper()
	capabilities, ok := result["capabilities"].(map[string]any)
	if !ok {
		t.Fatalf("pivot capabilities missing: %#v", result)
	}
	for field, want := range map[string]bool{
		"list": true, "create": true, "inspect": true, "refresh": true,
		"delete": true, "modify_source": false,
	} {
		if got, ok := capabilities[field].(bool); !ok || got != want {
			t.Fatalf("pivot capability %s = %#v, want %t", field, capabilities[field], want)
		}
	}
	sourceMetadata, ok := capabilities["source_metadata"].(bool)
	if !ok {
		t.Fatalf("pivot source_metadata capability is not boolean: %#v", capabilities)
	}
	return sourceMetadata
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
