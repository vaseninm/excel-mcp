package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	DefaultImplementationName    = "excel-live-mcp"
	DefaultImplementationVersion = "0.1.0"
)

type ServerConfig struct {
	ImplementationName    string
	ImplementationVersion string
	Handlers              map[string]mcp.ToolHandler
}

// Server owns one MCP SDK server intended for exactly one stdio connection.
// It writes no diagnostics to stdout, which is reserved for MCP framing.
type Server struct {
	sdk *mcp.Server
}

// serverInstructions tells a client how to reach a workbook and whom to ask
// when it cannot; selection stays explicit even with a single open workbook.
const serverInstructions = `Works with workbooks the user has open in Microsoft Excel on this computer.
Start with list_workbooks, then call switch_workbook with the session of the workbook the user means; if several fit, ask which one.
If list_workbooks returns no sessions, ask the user to open the workbook in Excel and choose Home → Add-ins → Excel MCP; every workbook needs its own panel.
On an error, read error.details.reason and follow error.message. Before repeating a change whose result is unknown, call get_operation_status with its operation_id.`

func NewServer(config ServerConfig) (*Server, error) {
	name := strings.TrimSpace(config.ImplementationName)
	if name == "" {
		name = DefaultImplementationName
	}
	version := strings.TrimSpace(config.ImplementationVersion)
	if version == "" {
		version = DefaultImplementationVersion
	}
	server := mcp.NewServer(&mcp.Implementation{Name: name, Version: version}, &mcp.ServerOptions{Instructions: serverInstructions})
	if err := RegisterTools(server, config.Handlers); err != nil {
		return nil, err
	}
	return &Server{sdk: server}, nil
}

func (server *Server) Run(ctx context.Context, transport mcp.Transport) error {
	if server == nil || server.sdk == nil || transport == nil {
		return errors.New("run MCP server: server and transport are required")
	}
	return server.sdk.Run(ctx, transport)
}

func (server *Server) RunStdio(ctx context.Context) error {
	return server.Run(ctx, &mcp.StdioTransport{})
}
