package winsetup

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"excel-mcp/internal/setup"
)

// The setup window runs one command, sends one JSON request to it and reads one
// JSON object per line: any number of steps, then the result.

type commandRequest struct {
	Version int                 `json:"version"`
	Apply   *ApplyRequest       `json:"apply,omitempty"`
	Panel   *setup.PanelRequest `json:"panel_request,omitempty"`
}

type commandStep struct {
	Type string `json:"type"` // "step"
	Step string `json:"step"`
}

type commandProblem struct {
	Code   string       `json:"code"`
	Client setup.Client `json:"client,omitempty"`
}

type commandResult struct {
	Type     string           `json:"type"` // "result"
	Version  int              `json:"version"`
	OK       bool             `json:"ok"`
	Problems []commandProblem `json:"problems"`
	Status   *Status          `json:"status,omitempty"`
}

const usage = "Usage: excel-live-mcp windows-setup status|apply|connect|stop|uninstall|uninstall-keep-entries"

// Command runs one request of the setup window. exclusive is not needed for
// reading the status.
func Command(ctx context.Context, arguments []string, input io.Reader, output, diagnostics io.Writer, engine Engine, exclusive func() (func(), error)) int {
	if len(arguments) != 1 {
		fmt.Fprintln(diagnostics, usage)
		return 2
	}
	var request commandRequest
	action := arguments[0]
	switch action {
	case "status", "stop", "uninstall", "uninstall-keep-entries":
	case "apply", "connect":
		reader := bufio.NewReader(io.LimitReader(input, 64<<10))
		if mark, err := reader.Peek(3); err == nil && string(mark) == "\ufeff" {
			_, _ = reader.Discard(3) // .NET adds it when the system code page is UTF-8.
		}
		decoder := json.NewDecoder(reader)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil || request.Version != setup.ModelVersion ||
			(action == "apply") != (request.Apply != nil) || (action == "connect") != (request.Panel != nil) {
			fmt.Fprintln(diagnostics, "excel-live-mcp windows-setup: invalid request")
			return 2
		}
	default:
		fmt.Fprintln(diagnostics, usage)
		return 2
	}
	lines := json.NewEncoder(output)
	engine.Progress = func(step string) { _ = lines.Encode(commandStep{Type: "step", Step: step}) }
	var err error
	if action != "status" && exclusive != nil {
		var release func()
		if release, err = exclusive(); err != nil {
			err = failed("BUSY", err)
		} else {
			defer release()
		}
	}
	if err == nil {
		switch action {
		case "apply":
			err = engine.Apply(ctx, *request.Apply)
		case "connect":
			err = engine.Connect(ctx, *request.Panel)
		case "stop":
			err = engine.Stop(ctx)
		case "uninstall", "uninstall-keep-entries":
			err = engine.Uninstall(ctx, action == "uninstall-keep-entries")
		}
	}
	result := commandResult{Type: "result", Version: setup.ModelVersion, OK: err == nil, Problems: problems(err)}
	if action == "status" || action == "apply" || action == "connect" {
		status := engine.Status(ctx)
		result.Status = &status
	}
	if err != nil {
		fmt.Fprintf(diagnostics, "excel-live-mcp windows-setup %s: %v\n", action, err)
	}
	if lines.Encode(result) != nil {
		return 1
	}
	return exitCode(result.Problems)
}

// ExitEntriesLeft: only entries in the settings of assistants are left.
const ExitEntriesLeft = 3

func exitCode(problems []commandProblem) int {
	if len(problems) == 0 {
		return 0
	}
	for _, problem := range problems {
		if problem.Client == "" {
			return 1
		}
	}
	return ExitEntriesLeft
}

func problems(err error) []commandProblem {
	result := []commandProblem{}
	if err == nil {
		return result
	}
	var list interface{ Unwrap() []error }
	if errors.As(err, &list) {
		if _, single := err.(*Problem); !single {
			for _, each := range list.Unwrap() {
				result = append(result, problems(each)...)
			}
			return result
		}
	}
	var problem *Problem
	if errors.As(err, &problem) {
		return append(result, commandProblem{Code: problem.Code, Client: problem.Client})
	}
	return append(result, commandProblem{Code: "UNKNOWN"})
}
