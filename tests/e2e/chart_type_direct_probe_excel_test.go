//go:build excelintegration

package e2e_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestDirectChartTypeOfficeJsProbeMac runs a fixed, test-build-only Excel.run
// probe in the disposable workbook Книга8. It does not use the chart adapter.
func TestDirectChartTypeOfficeJsProbeMac(t *testing.T) {
	client, session, sheet := officeJsSafetyClient(t)
	const code = "/* excel-live-mcp-test-chart-type-direct-v1 */ return null;"
	result := forceOfficeJsResult(t, client, session,
		fmt.Sprintf("chart-direct-probe-%d", time.Now().UnixNano()), code)
	if result == nil || result.IsError {
		t.Fatalf("direct chart probe failed: %#v", result)
	}
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			ScriptResult struct {
				Probe   string `json:"probe"`
				Results []struct {
					Target       string `json:"target"`
					Variant      string `json:"variant"`
					Create       any    `json:"create"`
					Update       any    `json:"update"`
					ObservedType any    `json:"observed_type"`
					Cleanup      any    `json:"cleanup"`
				} `json:"results"`
			} `json:"script_result"`
		} `json:"result"`
	}
	decodeStructured(t, result.StructuredContent, &envelope)
	if !envelope.OK || envelope.Result.ScriptResult.Probe != "direct_chart_type_v1" ||
		len(envelope.Result.ScriptResult.Results) != 10 {
		t.Fatalf("unexpected direct chart probe result: %#v", result.StructuredContent)
	}
	for _, candidate := range envelope.Result.ScriptResult.Results {
		t.Logf("%s %s: create=%v update=%v observed=%v cleanup=%v",
			candidate.Target, candidate.Variant, candidate.Create, candidate.Update,
			candidate.ObservedType, candidate.Cleanup)
		if candidate.Cleanup != "ok" {
			t.Errorf("%s %s: chart cleanup failed: %v", candidate.Target,
				candidate.Variant, candidate.Cleanup)
		}
	}
	assertNoDirectProbeCharts(t, client, session, sheet)
}

func TestDirectChartProbeChartInventoryMac(t *testing.T) {
	client, session, sheet := officeJsSafetyClient(t)
	assertNoDirectProbeCharts(t, client, session, sheet)
}

func assertNoDirectProbeCharts(t *testing.T, client *mcp.ClientSession, session, sheet string) {
	t.Helper()
	listing := callObject(t, client, map[string]any{
		"session": session, "object_type": "chart", "action": "list", "sheet": sheet,
	})
	objects, ok := listing["objects"].([]any)
	if !ok {
		t.Fatalf("invalid chart list: %#v", listing)
	}
	for _, object := range objects {
		fields, ok := object.(map[string]any)
		if !ok {
			t.Fatalf("invalid chart entry: %#v", object)
		}
		t.Logf("remaining chart: name=%v type=%v", fields["name"], fields["chart_type"])
		if name, ok := fields["name"].(string); ok && strings.HasPrefix(name, "McpDirect") {
			t.Errorf("direct probe chart was not removed: %s", name)
		}
	}
}
