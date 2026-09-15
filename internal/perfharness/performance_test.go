package perfharness

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeCaller struct {
	calls  []*mcp.CallToolParams
	failAt int
}

func (caller *fakeCaller) CallTool(_ context.Context, params *mcp.CallToolParams) (*mcp.CallToolResult, error) {
	caller.calls = append(caller.calls, params)
	if caller.failAt == len(caller.calls) {
		return nil, errors.New("fixture failure")
	}
	if params.Name == "get_range" {
		return &mcp.CallToolResult{StructuredContent: map[string]any{
			"sheet": "Data", "address": "A1:B2", "original_range": "A1:B2",
			"values":    []any{[]any{1, 2}},
			"truncated": false,
		}}, nil
	}
	return &mcp.CallToolResult{StructuredContent: map[string]any{
		"workbook": "Book.xlsx", "sheet": "Data", "address": "A1:B2",
		"values": []any{[]any{1}}, "formulas": []any{[]any{nil}},
		"numberFormats": []any{[]any{"General"}},
	}}, nil
}

type fakeClock struct {
	times []time.Time
	index int
}

func (clock *fakeClock) Now() time.Time {
	value := clock.times[clock.index]
	clock.index++
	return value
}

func TestRunWarmsOnceAndMeasuresAlternatingEndToEndCalls(t *testing.T) {
	base := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	clock := &fakeClock{times: []time.Time{
		base,
		base, base.Add(100 * time.Millisecond),
		base, base.Add(40 * time.Millisecond),
		base, base.Add(300 * time.Millisecond),
		base, base.Add(80 * time.Millisecond),
		base, base.Add(200 * time.Millisecond),
		base, base.Add(60 * time.Millisecond),
	}}
	caller := new(fakeCaller)
	report, err := run(context.Background(), caller, Config{
		Session: "session-a", Sheet: "Data", Range: "A1:B2",
		Warmup: 1, Samples: 3, CallTimeout: time.Second,
	}, clock)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, call := range caller.calls {
		names = append(names, call.Name)
	}
	wantNames := []string{
		"get_range", "get_selection",
		"get_range", "get_selection",
		"get_range", "get_selection",
		"get_range", "get_selection",
	}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("call order = %v, want %v", names, wantNames)
	}
	if !reflect.DeepEqual(report.GetRange.SamplesMS, []float64{100, 300, 200}) {
		t.Fatalf("range samples = %v", report.GetRange.SamplesMS)
	}
	if report.GetRange.MedianMS != 200 || report.GetRange.P95MS != 300 || report.GetRange.MaxMS != 300 {
		t.Fatalf("range summary = %+v", report.GetRange)
	}
	if report.GetSelection.MedianMS != 60 || report.GetSelection.P95MS != 80 || !report.TargetsPass {
		t.Fatalf("selection summary = %+v report=%+v", report.GetSelection, report)
	}
	if !report.FunctionalPass || report.MeasuredAt != base || report.Path != "mcp_stdio_relay_addin_excel" {
		t.Fatalf("report = %+v", report)
	}
	arguments := caller.calls[0].Arguments.(map[string]any)
	if _, exists := arguments["session"]; exists {
		t.Fatal("timed calls must use the already selected workbook")
	}
}

func TestSummarizeUsesConventionalMedianAndNearestRankP95(t *testing.T) {
	odd := summarize(CaseReport{TargetMS: 100, SamplesMS: []float64{30, 10, 20}})
	if odd.MedianMS != 20 || odd.P95MS != 30 || odd.MaxMS != 30 || !odd.TargetMet {
		t.Fatalf("odd summary = %+v", odd)
	}
	even := summarize(CaseReport{TargetMS: 35, SamplesMS: []float64{40, 10, 30, 20}})
	if even.MedianMS != 25 || even.P95MS != 40 || even.MaxMS != 40 || even.TargetMet {
		t.Fatalf("even summary = %+v", even)
	}
}

func TestRunReportsFunctionalFailureWithoutLeakingStructuredContents(t *testing.T) {
	base := time.Unix(0, 0)
	caller := &fakeCaller{failAt: 2}
	report, err := run(context.Background(), caller, Config{
		Session: "session-a", Sheet: "Data", Range: "A1",
		Warmup: 1, Samples: 1, CallTimeout: time.Second,
	}, &fakeClock{times: []time.Time{base}})
	if err == nil || report.FunctionalPass || report.Error != "get_selection warmup 1: fixture failure" {
		t.Fatalf("report=%+v error=%v", report, err)
	}
}

func TestSmallRangeValidationRejectsPagination(t *testing.T) {
	err := validateSmallRange("Data")(&mcp.CallToolResult{StructuredContent: map[string]any{
		"sheet": "Data", "address": "A1", "original_range": "A1",
		"values":    []any{[]any{1}},
		"truncated": true, "next_cursor": "opaque",
	}})
	if err == nil {
		t.Fatal("paginated small range was accepted")
	}
}
