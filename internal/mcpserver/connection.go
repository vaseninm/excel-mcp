package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"excel-mcp/internal/relay"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ClientConnection owns the relay-issued identity and workbook selection for
// exactly one MCP stdio connection. It is safe for concurrent tool calls.
type ClientConnection struct {
	registrationMu sync.Mutex
	base           *relayClientBase
	client         *RelayClient

	selectionMu sync.RWMutex
	selected    relay.SessionID
}

// NewClientConnection creates a relay connection whose registration may happen
// on the first tool call or asynchronously in MaintainLease.
func NewClientConnection(config RelayClientConfig) (*ClientConnection, error) {
	if config.ClientConnectionID != "" {
		return nil, fmt.Errorf("%w: client connection id must be issued by the relay", ErrInvalidRelayClientConfig)
	}
	base, err := prepareRelayClient(config)
	if err != nil {
		return nil, err
	}
	return &ClientConnection{base: base}, nil
}

// MaintainLease keeps this stdio process visible without turning heartbeats
// into application activity. Relay outages are retried on the next interval.
func (connection *ClientConnection) MaintainLease(ctx context.Context) {
	if connection == nil || connection.base == nil {
		return
	}
	interval := connection.base.clientLeaseInterval
	if interval <= 0 {
		interval = relay.ClientLeaseTTL / 3
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		client, result := connection.registeredClient(ctx)
		if result == nil {
			_ = client.RenewLease(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (connection *ClientConnection) ListWorkbooksHandler() mcp.ToolHandler {
	return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if request == nil || request.Params == nil {
			return nil, errors.New("list workbooks: missing MCP request parameters")
		}
		client, result := connection.registeredClient(ctx)
		if result != nil {
			return result, nil
		}
		return client.ListWorkbooks(ctx)
	}
}

func (connection *ClientConnection) SwitchWorkbookHandler() mcp.ToolHandler {
	return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if request == nil || request.Params == nil {
			return nil, errors.New("switch workbook: missing MCP request parameters")
		}
		session, ok := explicitSession(request.Params.Arguments)
		if !ok {
			return workbookUnknownError(), nil
		}
		client, result := connection.registeredClient(ctx)
		if result != nil {
			return result, nil
		}
		result, err := client.ValidateSession(ctx, relay.SessionID(session))
		if err != nil || result.IsError {
			return result, err
		}
		connection.selectionMu.Lock()
		connection.selected = relay.SessionID(session)
		connection.selectionMu.Unlock()
		return result, nil
	}
}

// OperationStatusHandler reads the durable relay journal without resolving or
// contacting a workbook session.
func (connection *ClientConnection) OperationStatusHandler() mcp.ToolHandler {
	return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if request == nil || request.Params == nil {
			return nil, errors.New("operation status: missing MCP request parameters")
		}
		operationID := argumentOperationID(request.Params.Arguments)
		if !mcpWireIdentifier(operationID) {
			return mcpToolError("OPERATION_NOT_FOUND", "a valid operation_id is required"), nil
		}
		client, result := connection.registeredClient(ctx)
		if result != nil {
			return result, nil
		}
		return client.OperationStatus(ctx, relay.OperationID(operationID))
	}
}

// Handler resolves one Add-in tool target from an explicit override or the
// connection-local selection, then fixes that target before any network wait.
func (connection *ClientConnection) Handler(tool string) (mcp.ToolHandler, error) {
	if connection == nil || connection.base == nil {
		return nil, fmt.Errorf("%w: nil client connection", ErrInvalidRelayClientConfig)
	}
	if !addinTool(tool) {
		return nil, fmt.Errorf("%w: %q is not an Add-in tool", ErrInvalidRelayClientConfig, tool)
	}
	return func(ctx context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if request == nil || request.Params == nil {
			return nil, errors.New("proxy tool: missing MCP request parameters")
		}
		arguments := append(json.RawMessage(nil), request.Params.Arguments...)
		target, explicit := explicitSession(arguments)
		if !explicit {
			connection.selectionMu.RLock()
			target = string(connection.selected)
			connection.selectionMu.RUnlock()
		}
		if target == "" {
			return workbookNotSelectedError(), nil
		}
		client, result := connection.registeredClient(ctx)
		if result != nil {
			return result, nil
		}
		return client.Submit(ctx, tool, relay.SessionID(target), arguments)
	}, nil
}

func (connection *ClientConnection) registeredClient(ctx context.Context) (*RelayClient, *mcp.CallToolResult) {
	if connection == nil || connection.base == nil {
		return nil, relayUnavailableError()
	}
	connection.registrationMu.Lock()
	defer connection.registrationMu.Unlock()
	if connection.client != nil {
		return connection.client, nil
	}
	identifier, err := connection.base.register(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, mcpToolError("TIMEOUT", "relay client registration was cancelled")
		}
		return nil, relayUnavailableError()
	}
	connection.client = connection.base.client(identifier)
	return connection.client, nil
}
