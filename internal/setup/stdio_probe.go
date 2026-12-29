package setup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os/exec"
	"path"
	"reflect"
	"sync"
	"time"

	"excel-mcp/internal/mcpserver"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	stdioProbeTimeout     = 8 * time.Second
	stdioProbeStdoutLimit = 1 << 20
	stdioProbeStderrLimit = 64 << 10
	stdioProbeInputLimit  = 64 << 10
)

// ProbeClientLabel marks the wizard's own command check. A process started with
// it stays off the relay until a tool is called.
const ProbeClientLabel = "setup-probe"

var ErrStdioProbe = errors.New("managed MCP command probe failed")

// ProbeManagedStdio reloads the locally discovered private runtime before
// direct execution. It accepts no executable/argv/shell/environment from IPC.
// Only initialize, initialized notification and tools/list are sent: no tool
// invocation, workbook selection, relay startup or client approval bypass.
func ProbeManagedStdio(ctx context.Context, filename string, platform Platform, client Client) (Check, error) {
	if !client.valid() {
		return Check{}, ErrInvalidModel
	}
	managed, err := LoadManagedRuntime(filename, platform, LocalStateBackend{}, RuntimeMCP)
	if err != nil {
		return Check{}, err
	}
	command := exec.Command(managed.Config.Executable, "mcp", "--config", path.Join(managed.Config.StateDir, runtimeFile), "--client-name", ProbeClientLabel)
	// No ambient pairing credential, profile overrides or arbitrary PATH tools.
	command.Env = commandEnvironment(platform)
	return probeStdioCommand(ctx, command, client, stdioProbeTimeout)
}

func probeStdioCommand(ctx context.Context, command *exec.Cmd, client Client, timeout time.Duration) (check Check, resultErr error) {
	if ctx == nil || command == nil || !client.valid() || timeout <= 0 || timeout > stdioProbeTimeout {
		return Check{}, ErrInvalidModel
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stdout, err := command.StdoutPipe()
	if err != nil {
		return Check{}, ErrStdioProbe
	}
	defer stdout.Close()
	stdin, err := command.StdinPipe()
	if err != nil {
		return Check{}, ErrStdioProbe
	}
	defer stdin.Close()
	stderrBudget := &probeBudget{remaining: stdioProbeStderrLimit, cancel: cancel}
	inputBudget := &probeBudget{remaining: stdioProbeInputLimit, cancel: cancel}
	command.Stderr = &probeDiscard{budget: stderrBudget}
	command.WaitDelay = 250 * time.Millisecond
	if command.Start() != nil {
		return Check{}, ErrStdioProbe
	}
	// A deadline or parent cancellation terminates only our direct child; closing
	// pipes unblocks readers even if an inherited pipe remains open elsewhere.
	stopKill := context.AfterFunc(ctx, func() { _ = command.Process.Kill() })
	defer stopKill()
	defer func() {
		_ = stdin.Close()
		_ = stdout.Close()
		waited := make(chan error, 1)
		go func() { waited <- command.Wait() }()
		select {
		case err := <-waited:
			if err != nil {
				check, resultErr = Check{}, ErrStdioProbe
			}
		case <-time.After(time.Second):
			_ = command.Process.Kill()
			<-waited
			check, resultErr = Check{}, ErrStdioProbe
		}
		if stderrBudget.exceeded() || inputBudget.exceeded() || ctx.Err() != nil {
			check, resultErr = Check{}, ErrStdioProbe
		}
	}()
	outputBudget := &probeBudget{remaining: stdioProbeStdoutLimit, cancel: cancel}
	transport := &mcp.IOTransport{
		Reader: &probeReader{ReadCloser: stdout, budget: outputBudget},
		Writer: &probeWriter{WriteCloser: stdin, budget: inputBudget},
	}
	probe := mcp.NewClient(&mcp.Implementation{Name: "excel-live-mcp-setup-probe", Version: "1"}, &mcp.ClientOptions{
		Capabilities: &mcp.ClientCapabilities{}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	session, err := probe.Connect(ctx, transport, nil)
	if err != nil {
		return Check{}, ErrStdioProbe
	}
	defer session.Close()
	initial := session.InitializeResult()
	if initial == nil || initial.ServerInfo == nil || initial.ServerInfo.Name != mcpserver.DefaultImplementationName ||
		initial.ServerInfo.Version != mcpserver.DefaultImplementationVersion || initial.Capabilities == nil || initial.Capabilities.Tools == nil {
		return Check{}, ErrStdioProbe
	}
	listing, err := session.ListTools(ctx, nil)
	if err != nil || !validProbeTools(listing) || outputBudget.exceeded() {
		return Check{}, ErrStdioProbe
	}
	now := time.Now().UTC()
	check = Check{Component: "client-command", Client: client, State: StateVerified, Evidence: EvidenceStdioProbe, ObservedAt: &now, NextAction: "none"}
	return check, check.Validate()
}

func validProbeTools(listing *mcp.ListToolsResult) bool {
	definitions, err := mcpserver.ProductionToolDefinitions()
	if err != nil || listing == nil || listing.NextCursor != "" || len(listing.Tools) != len(definitions) {
		return false
	}
	expected := make(map[string]any, len(definitions))
	for _, definition := range definitions {
		var schema any
		if json.Unmarshal(definition.Schema, &schema) != nil {
			return false
		}
		expected[definition.Name] = schema
	}
	for _, tool := range listing.Tools {
		if tool == nil {
			return false
		}
		want, found := expected[tool.Name]
		raw, err := json.Marshal(tool.InputSchema)
		var schema any
		if !found || err != nil || json.Unmarshal(raw, &schema) != nil || !reflect.DeepEqual(want, schema) {
			return false
		}
		delete(expected, tool.Name)
	}
	return len(expected) == 0
}

// Budgets bound aggregate output as well as single messages. stderr bytes are
// discarded, never returned/logged. Overflow cancels the subprocess context.
type probeBudget struct {
	mu        sync.Mutex
	remaining int
	overflow  bool
	cancel    context.CancelFunc
}

func (budget *probeBudget) consume(size int) bool {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if size > budget.remaining {
		budget.overflow = true
		budget.cancel()
		return false
	}
	budget.remaining -= size
	return true
}

func (budget *probeBudget) allowance(size int) int {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if size > budget.remaining+1 {
		return budget.remaining + 1
	}
	return size
}

func (budget *probeBudget) exceeded() bool {
	budget.mu.Lock()
	defer budget.mu.Unlock()
	return budget.overflow
}

type probeReader struct {
	io.ReadCloser
	budget *probeBudget
}

func (reader *probeReader) Read(data []byte) (int, error) {
	n, err := reader.ReadCloser.Read(data[:reader.budget.allowance(len(data))])
	if !reader.budget.consume(n) {
		return 0, ErrStdioProbe
	}
	return n, err
}

type probeWriter struct {
	io.WriteCloser
	budget *probeBudget
}

func (writer *probeWriter) Write(data []byte) (int, error) {
	if !writer.budget.consume(len(data)) {
		return 0, ErrStdioProbe
	}
	return writer.WriteCloser.Write(data)
}

type probeDiscard struct{ budget *probeBudget }

func (writer *probeDiscard) Write(data []byte) (int, error) {
	writer.budget.consume(len(data))
	return len(data), nil
}
