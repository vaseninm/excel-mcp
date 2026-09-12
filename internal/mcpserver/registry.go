// Package mcpserver registers schema-first Excel Live tools with an MCP server.
package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"excel-mcp/internal/protocol"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RegisterTools registers the intersection of the canonical public tool
// registry and handlers. It never installs placeholder handlers for
// unimplemented features.
func RegisterTools(server *mcp.Server, handlers map[string]mcp.ToolHandler) error {
	if server == nil {
		return errors.New("register tools: nil MCP server")
	}
	definitions, err := protocol.ToolDefinitions()
	if err != nil {
		return fmt.Errorf("register tools: %w", err)
	}
	known := make(map[string]struct{}, len(definitions))
	for _, definition := range definitions {
		known[definition.Name] = struct{}{}
	}
	for name, handler := range handlers {
		if _, ok := known[name]; !ok {
			return fmt.Errorf("register tools: unknown handler %q", name)
		}
		if handler == nil {
			return fmt.Errorf("register tools: nil handler for %q", name)
		}
	}

	for _, definition := range definitions {
		handler, ok := handlers[definition.Name]
		if !ok {
			continue
		}
		name := definition.Name
		server.AddTool(&mcp.Tool{
			Name:        name,
			Description: definition.Description,
			InputSchema: definition.Schema,
		}, validatingHandler(name, handler))
	}
	return nil
}

func validatingHandler(name string, next mcp.ToolHandler) mcp.ToolHandler {
	return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if request == nil || request.Params == nil {
			return nil, fmt.Errorf("validate %s arguments: missing tool request parameters", name)
		}
		arguments := request.Params.Arguments
		if len(bytes.TrimSpace(arguments)) == 0 {
			arguments = []byte(`{}`)
		}
		if err := protocol.ValidateTool(name, arguments); err != nil {
			return nil, fmt.Errorf("validate %s arguments: %w", name, err)
		}
		normalizedRequest := *request
		normalizedParams := *request.Params
		normalizedParams.Arguments = append([]byte(nil), arguments...)
		normalizedRequest.Params = &normalizedParams
		return next(ctx, &normalizedRequest)
	}
}
