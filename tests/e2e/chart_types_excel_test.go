//go:build excelintegration

package e2e_test

import (
	"context"
	"crypto/x509"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/mcpserver"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestChartTypeSampleMac probes ten additional native chart types through the
// real MCP -> relay -> Add-in route. Use a new disposable workbook and run this
// test alone; neither the sample nor a passing result completes OpenSpec 11.6.
func TestChartTypeSampleMac(t *testing.T) {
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
	sequence := 0
	nextOperation := func(label string) string {
		sequence++
		return fmt.Sprintf("chart-sample-%s-%02d-%s", suffix, sequence, label)
	}

	for _, seed := range []struct {
		address string
		values  []any
	}{
		{"AG200:AH205", []any{
			[]any{"Category", "Amount"}, []any{"A", 10}, []any{"B", 20},
			[]any{"C", 30}, []any{"D", 40}, []any{"E", 50},
		}},
		{"AJ200:AK205", []any{
			[]any{"X", "Y"}, []any{1, 10}, []any{2, 20},
			[]any{3, 30}, []any{4, 40}, []any{5, 50},
		}},
		{"AM200:AM205", []any{
			[]any{"Amount"}, []any{10}, []any{20}, []any{30},
			[]any{40}, []any{50},
		}},
	} {
		callTool(t, client, "set_range", map[string]any{
			"session": session, "operation_id": nextOperation("seed"),
			"sheet": sheet, "range": seed.address, "values": seed.values,
		})
	}

	types := []struct {
		name, source string
	}{
		{"BarStacked", "AG200:AH205"},
		{"Pie", "AG200:AH205"},
		{"XYScatter", "AJ200:AK205"},
		{"Area", "AG200:AH205"},
		{"Doughnut", "AG200:AH205"},
		{"Radar", "AG200:AH205"},
		{"Histogram", "AM200:AM205"},
		{"Boxwhisker", "AM200:AM205"},
		{"Treemap", "AG200:AH205"},
		{"Funnel", "AG200:AH205"},
	}
	for index, candidate := range types {
		t.Run(candidate.name, func(t *testing.T) {
			name := fmt.Sprintf("McpType%d%s", index, suffix)
			created, createCode := probeChartObject(t, client, map[string]any{
				"session": session, "operation_id": nextOperation("create-" + candidate.name),
				"object_type": "chart", "action": "create", "sheet": sheet,
				"name": name, "source_range": candidate.source, "chart_type": candidate.name,
			})
			if createCode != "" {
				t.Errorf("create %s: %s", candidate.name, createCode)
				if chartNamed(t, client, session, sheet, name) {
					t.Error("failed create left a chart behind")
					deleteObject(t, client, session, sheet, "chart", name, nextOperation)
				}
			} else {
				assertObjectField(t, created, "chart_type", candidate.name)
				assertListedObject(t, client, session, sheet, "chart", name, true)
				deleteObject(t, client, session, sheet, "chart", name, nextOperation)
				assertListedObject(t, client, session, sheet, "chart", name, false)
			}

			updateName := name + "Update"
			base := callObject(t, client, map[string]any{
				"session": session, "operation_id": nextOperation("base-" + candidate.name),
				"object_type": "chart", "action": "create", "sheet": sheet,
				"name": updateName, "source_range": candidate.source, "chart_type": "Line",
			})
			before := callObject(t, client, map[string]any{
				"session": session, "object_type": "chart", "action": "list", "sheet": sheet,
			})
			updated, updateCode := probeChartObject(t, client, map[string]any{
				"session": session, "operation_id": nextOperation("update-" + candidate.name),
				"object_type": "chart", "action": "update", "sheet": sheet,
				"name": updateName, "chart_type": candidate.name,
			})
			if updateCode != "" {
				after := callObject(t, client, map[string]any{
					"session": session, "object_type": "chart", "action": "list", "sheet": sheet,
				})
				if !reflect.DeepEqual(before["objects"], after["objects"]) {
					t.Errorf("update %s returned %s but mutated chart: before=%#v after=%#v", candidate.name, updateCode, before["objects"], after["objects"])
				}
				t.Errorf("update Line -> %s: %s", candidate.name, updateCode)
			} else {
				assertObjectField(t, updated, "chart_type", candidate.name)
				assertObjectField(t, updated, "id", base["id"])
			}
			deleteObject(t, client, session, sheet, "chart", updateName, nextOperation)
			assertListedObject(t, client, session, sheet, "chart", updateName, false)
		})
	}
}

func probeChartObject(t *testing.T, client *mcp.ClientSession, arguments map[string]any) (map[string]any, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: "modify_object", Arguments: arguments})
	if err != nil {
		t.Fatalf("call modify_object: %v", err)
	}
	if result == nil {
		t.Fatal("modify_object returned no result")
	}
	var envelope struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
		Error  struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Details any    `json:"details"`
		} `json:"error"`
	}
	decodeStructured(t, result.StructuredContent, &envelope)
	if result.IsError {
		if envelope.OK || envelope.Error.Code == "" {
			t.Fatalf("invalid modify_object error envelope: %#v", result.StructuredContent)
		}
		return nil, fmt.Sprintf("%s: %s (details: %v)", envelope.Error.Code, envelope.Error.Message, envelope.Error.Details)
	}
	if !envelope.OK || envelope.Result == nil {
		t.Fatalf("invalid modify_object success envelope: %#v", result.StructuredContent)
	}
	return envelope.Result, ""
}

func chartNamed(t *testing.T, client *mcp.ClientSession, session, sheet, name string) bool {
	t.Helper()
	listed := callObject(t, client, map[string]any{
		"session": session, "object_type": "chart", "action": "list", "sheet": sheet,
	})
	objects, ok := listed["objects"].([]any)
	if !ok {
		t.Fatalf("chart list omitted objects: %#v", listed)
	}
	for _, object := range objects {
		fields, ok := object.(map[string]any)
		if ok && fields["name"] == name {
			return true
		}
	}
	return false
}
