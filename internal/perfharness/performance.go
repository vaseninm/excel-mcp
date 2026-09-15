// Package perfharness measures the complete local MCP read path against a
// running relay and a real, paired Excel Add-in. It is deliberately opt-in and
// is not part of the ordinary unit-test timing budget.
package perfharness

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"sort"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	SchemaVersion   = "1.0.0"
	RangeTarget     = time.Second
	SelectionTarget = 500 * time.Millisecond
)

// Config identifies one live workbook and controls the opt-in measurement.
// Pairing credentials remain outside the report and are inherited by the MCP
// subprocess through the normal host configuration.
type Config struct {
	Binary                   string
	RelayEndpoint            string
	StateDirectory           string
	CertificateAuthorityPath string
	Session                  string
	Sheet                    string
	Range                    string
	Warmup                   int
	Samples                  int
	CallTimeout              time.Duration
	EnforceTargets           bool
}

type Report struct {
	SchemaVersion  string       `json:"schema_version"`
	Path           string       `json:"path"`
	MeasuredAt     time.Time    `json:"measured_at"`
	Config         ReportConfig `json:"config"`
	GetRange       CaseReport   `json:"get_range"`
	GetSelection   CaseReport   `json:"get_selection"`
	FunctionalPass bool         `json:"functional_pass"`
	TargetsPass    bool         `json:"targets_pass"`
	Error          string       `json:"error,omitempty"`
}

type ReportConfig struct {
	Session        string `json:"session"`
	Sheet          string `json:"sheet"`
	Range          string `json:"range"`
	Warmup         int    `json:"warmup"`
	Samples        int    `json:"samples"`
	CallTimeoutMS  int64  `json:"call_timeout_ms"`
	EnforceTargets bool   `json:"enforce_targets"`
}

type CaseReport struct {
	TargetMS  float64   `json:"target_ms"`
	SamplesMS []float64 `json:"samples_ms"`
	MedianMS  float64   `json:"median_ms"`
	P95MS     float64   `json:"p95_ms"`
	MaxMS     float64   `json:"max_ms"`
	TargetMet bool      `json:"target_met"`
}

type toolCaller interface {
	CallTool(context.Context, *mcp.CallToolParams) (*mcp.CallToolResult, error)
}

type wallClock interface {
	Now() time.Time
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

// RunSubprocess starts one persistent MCP stdio child and measures calls only
// after initialization and workbook selection have completed.
func RunSubprocess(ctx context.Context, config Config) (Report, error) {
	if err := validateConfig(config); err != nil {
		return Report{}, err
	}
	report := newReport(config, time.Now().UTC())
	arguments := []string{
		"mcp",
		"--relay", config.RelayEndpoint,
		"--state-dir", config.StateDirectory,
	}
	if config.CertificateAuthorityPath != "" {
		arguments = append(arguments, "--tls-ca", config.CertificateAuthorityPath)
	}
	command := exec.CommandContext(ctx, config.Binary, arguments...)
	stderr := new(bytes.Buffer)
	command.Stderr = stderr
	client := mcp.NewClient(
		&mcp.Implementation{Name: "excel-live-mcp-performance", Version: SchemaVersion},
		nil,
	)
	connectContext, cancel := context.WithTimeout(ctx, config.CallTimeout)
	session, err := client.Connect(connectContext, &mcp.CommandTransport{
		Command: command, TerminateDuration: 5 * time.Second,
	}, nil)
	cancel()
	if err != nil {
		report, runErr := failedReport(report, fmt.Errorf("connect MCP subprocess: %w", err))
		return report, fmt.Errorf("%w%s", runErr, stderrSuffix(stderr))
	}

	selectContext, cancel := context.WithTimeout(ctx, config.CallTimeout)
	selected, err := session.CallTool(selectContext, &mcp.CallToolParams{
		Name: "switch_workbook", Arguments: map[string]any{"session": config.Session},
	})
	cancel()
	if err != nil {
		_ = session.Close()
		return failedReport(report, fmt.Errorf("select workbook: %w", err))
	}
	if err := validateSuccess("switch_workbook", selected); err != nil {
		_ = session.Close()
		return failedReport(report, err)
	}

	report, runErr := run(ctx, session, config, systemClock{})
	if closeErr := session.Close(); runErr == nil && closeErr != nil {
		report.FunctionalPass = false
		report.TargetsPass = false
		report.Error = "close MCP subprocess: " + closeErr.Error()
		runErr = errors.New(report.Error)
	}
	if runErr != nil && stderr.Len() > 0 {
		runErr = fmt.Errorf("%w%s", runErr, stderrSuffix(stderr))
	}
	return report, runErr
}

func run(ctx context.Context, caller toolCaller, config Config, clock wallClock) (Report, error) {
	report := newReport(config, clock.Now().UTC())
	rangeCall := &mcp.CallToolParams{
		Name: "get_range",
		Arguments: map[string]any{
			"sheet": config.Sheet, "range": config.Range, "include": []string{"values"},
		},
	}
	selectionCall := &mcp.CallToolParams{Name: "get_selection", Arguments: map[string]any{}}
	rangeValidator := validateSmallRange(config.Sheet)

	for index := 0; index < config.Warmup; index++ {
		if err := callAndValidate(ctx, caller, config.CallTimeout, rangeCall, rangeValidator); err != nil {
			return failedReport(report, fmt.Errorf("get_range warmup %d: %w", index+1, err))
		}
		if err := callAndValidate(ctx, caller, config.CallTimeout, selectionCall, validateSelection); err != nil {
			return failedReport(report, fmt.Errorf("get_selection warmup %d: %w", index+1, err))
		}
	}

	for index := 0; index < config.Samples; index++ {
		duration, err := measureCall(
			ctx, caller, config.CallTimeout, rangeCall, rangeValidator, clock,
		)
		if err != nil {
			return failedReport(report, fmt.Errorf("get_range sample %d: %w", index+1, err))
		}
		report.GetRange.SamplesMS = append(report.GetRange.SamplesMS, milliseconds(duration))

		duration, err = measureCall(
			ctx, caller, config.CallTimeout, selectionCall, validateSelection, clock,
		)
		if err != nil {
			return failedReport(report, fmt.Errorf("get_selection sample %d: %w", index+1, err))
		}
		report.GetSelection.SamplesMS = append(
			report.GetSelection.SamplesMS, milliseconds(duration),
		)
	}
	report.GetRange = summarize(report.GetRange)
	report.GetSelection = summarize(report.GetSelection)
	report.FunctionalPass = true
	report.TargetsPass = report.GetRange.TargetMet && report.GetSelection.TargetMet
	return report, nil
}

func newReport(config Config, measuredAt time.Time) Report {
	return Report{
		SchemaVersion: SchemaVersion,
		Path:          "mcp_stdio_relay_addin_excel",
		MeasuredAt:    measuredAt,
		Config: ReportConfig{
			Session: config.Session, Sheet: config.Sheet, Range: config.Range,
			Warmup: config.Warmup, Samples: config.Samples,
			CallTimeoutMS: config.CallTimeout.Milliseconds(), EnforceTargets: config.EnforceTargets,
		},
		GetRange:     CaseReport{TargetMS: milliseconds(RangeTarget)},
		GetSelection: CaseReport{TargetMS: milliseconds(SelectionTarget)},
	}
}

func callAndValidate(
	ctx context.Context,
	caller toolCaller,
	timeout time.Duration,
	params *mcp.CallToolParams,
	validate func(*mcp.CallToolResult) error,
) error {
	callContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := caller.CallTool(callContext, params)
	if err != nil {
		return err
	}
	if err := validateSuccess(params.Name, result); err != nil {
		return err
	}
	return validate(result)
}

func measureCall(
	ctx context.Context,
	caller toolCaller,
	timeout time.Duration,
	params *mcp.CallToolParams,
	validate func(*mcp.CallToolResult) error,
	clock wallClock,
) (time.Duration, error) {
	started := clock.Now()
	err := callAndValidate(ctx, caller, timeout, params, validate)
	duration := clock.Now().Sub(started)
	if duration < 0 {
		return 0, errors.New("wall clock moved backwards")
	}
	return duration, err
}

func validateSuccess(tool string, result *mcp.CallToolResult) error {
	if result == nil {
		return fmt.Errorf("%s returned no result", tool)
	}
	if !result.IsError {
		return nil
	}
	code := resultErrorCode(result.StructuredContent)
	if code == "" {
		code = "UNKNOWN"
	}
	return fmt.Errorf("%s returned tool error %s", tool, code)
}

func validateSmallRange(expectedSheet string) func(*mcp.CallToolResult) error {
	return func(result *mcp.CallToolResult) error {
		structured, ok := result.StructuredContent.(map[string]any)
		if !ok {
			return errors.New("get_range returned non-object structured content")
		}
		if truncated, _ := structured["truncated"].(bool); truncated {
			return errors.New("small range unexpectedly requires pagination")
		}
		if _, exists := structured["next_cursor"]; exists {
			return errors.New("small range unexpectedly returned a continuation cursor")
		}
		if sheet, ok := structured["sheet"].(string); !ok || sheet != expectedSheet {
			return errors.New("get_range result identifies a different sheet")
		}
		for _, field := range []string{"address", "original_range"} {
			if value, ok := structured[field].(string); !ok || value == "" {
				return fmt.Errorf("get_range result has no %s", field)
			}
		}
		if _, _, err := matrixShape(structured["values"]); err != nil {
			return fmt.Errorf("get_range values: %w", err)
		}
		return nil
	}
}

func validateSelection(result *mcp.CallToolResult) error {
	structured, ok := result.StructuredContent.(map[string]any)
	if !ok {
		return errors.New("get_selection returned non-object structured content")
	}
	for _, field := range []string{"workbook", "sheet", "address"} {
		if value, ok := structured[field].(string); !ok || value == "" {
			return fmt.Errorf("get_selection result has no %s", field)
		}
	}
	var expectedRows, expectedColumns int
	for index, field := range []string{"values", "formulas", "numberFormats"} {
		rows, columns, err := matrixShape(structured[field])
		if err != nil {
			return fmt.Errorf("get_selection %s: %w", field, err)
		}
		if index == 0 {
			expectedRows, expectedColumns = rows, columns
		} else if rows != expectedRows || columns != expectedColumns {
			return errors.New("get_selection matrices have different shapes")
		}
	}
	return nil
}

func matrixShape(value any) (int, int, error) {
	matrix, ok := value.([]any)
	if !ok || len(matrix) == 0 {
		return 0, 0, errors.New("result is not a non-empty matrix")
	}
	columns := -1
	for _, value := range matrix {
		row, ok := value.([]any)
		if !ok || len(row) == 0 {
			return 0, 0, errors.New("result contains an empty or non-array row")
		}
		if columns < 0 {
			columns = len(row)
		} else if len(row) != columns {
			return 0, 0, errors.New("result matrix is not rectangular")
		}
	}
	return len(matrix), columns, nil
}

func summarize(report CaseReport) CaseReport {
	sorted := append([]float64(nil), report.SamplesMS...)
	sort.Float64s(sorted)
	middle := len(sorted) / 2
	if len(sorted)%2 == 0 {
		report.MedianMS = rounded((sorted[middle-1] + sorted[middle]) / 2)
	} else {
		report.MedianMS = sorted[middle]
	}
	report.P95MS = sorted[int(math.Ceil(float64(len(sorted))*0.95))-1]
	report.MaxMS = sorted[len(sorted)-1]
	report.TargetMet = report.P95MS < report.TargetMS
	return report
}

func failedReport(report Report, err error) (Report, error) {
	report.FunctionalPass = false
	report.TargetsPass = false
	report.Error = err.Error()
	return report, err
}

func validateConfig(config Config) error {
	for _, field := range []struct{ name, value string }{
		{"binary", config.Binary}, {"relay", config.RelayEndpoint},
		{"state-dir", config.StateDirectory}, {"session", config.Session},
		{"sheet", config.Sheet}, {"range", config.Range},
	} {
		if field.value == "" {
			return fmt.Errorf("%s must be provided", field.name)
		}
	}
	if config.Warmup < 0 || config.Samples < 1 {
		return errors.New("warmup must be non-negative and samples must be positive")
	}
	if config.CallTimeout <= 0 {
		return errors.New("call timeout must be positive")
	}
	return nil
}

func resultErrorCode(value any) string {
	structured, _ := value.(map[string]any)
	errorObject, _ := structured["error"].(map[string]any)
	code, _ := errorObject["code"].(string)
	return code
}

func stderrSuffix(stderr *bytes.Buffer) string {
	if stderr.Len() == 0 {
		return ""
	}
	return "; MCP stderr: " + stderr.String()
}

func milliseconds(duration time.Duration) float64 {
	return rounded(float64(duration) / float64(time.Millisecond))
}

func rounded(value float64) float64 {
	return math.Round(value*1000) / 1000
}
