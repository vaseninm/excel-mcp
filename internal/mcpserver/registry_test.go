package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"excel-mcp/internal/protocol"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRegisterToolsRegistersCanonicalRegistry(t *testing.T) {
	definitions, err := protocol.ToolDefinitions()
	if err != nil {
		t.Fatal(err)
	}
	handlers := make(map[string]mcp.ToolHandler, len(definitions))
	for _, definition := range definitions {
		handlers[definition.Name] = func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		}
	}

	server := mcp.NewServer(&mcp.Implementation{Name: "registry-test", Version: "0.0.0"}, nil)
	if err := RegisterTools(server, handlers); err != nil {
		t.Fatal(err)
	}
	clientSession := connectTestClient(t, server)
	result, err := clientSession.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(result.Tools))
	for i, tool := range result.Tools {
		got[i] = tool.Name
		if tool.InputSchema == nil {
			t.Errorf("tool %q has nil input schema", tool.Name)
		}
	}
	want := make([]string, len(definitions))
	for i, definition := range definitions {
		want[i] = definition.Name
	}
	sort.Strings(got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("registered tools = %v, want %v", got, want)
	}
}

func TestRegisterToolsRejectsArgumentsBeforeHandler(t *testing.T) {
	var calls atomic.Int32
	var received string
	server := mcp.NewServer(&mcp.Implementation{Name: "validation-test", Version: "0.0.0"}, nil)
	err := RegisterTools(server, map[string]mcp.ToolHandler{
		"list_workbooks": func(_ context.Context, request *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			calls.Add(1)
			received = string(request.Params.Arguments)
			return &mcp.CallToolResult{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	clientSession := connectTestClient(t, server)
	_, err = clientSession.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "list_workbooks",
		Arguments: map[string]any{"unexpected": true},
	})
	if err == nil {
		t.Fatal("invalid arguments were accepted")
	}
	if calls.Load() != 0 {
		t.Fatalf("handler called %d times for invalid arguments", calls.Load())
	}

	_, err = clientSession.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "list_workbooks",
	})
	if err != nil {
		t.Fatalf("valid arguments rejected: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("handler called %d times after valid arguments", calls.Load())
	}
	if received != `{}` {
		t.Fatalf("handler received arguments %q, want normalized {}", received)
	}
}

func TestSharedToolFixturesThroughMCPRegistry(t *testing.T) {
	raw, err := os.ReadFile("../../shared/fixtures/protocol.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []struct {
		Name   string          `json:"name"`
		Schema string          `json:"schema"`
		Valid  bool            `json:"valid"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}

	definitions, err := protocol.ToolDefinitions()
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	handlers := make(map[string]mcp.ToolHandler, len(definitions))
	for _, definition := range definitions {
		handlers[definition.Name] = func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			calls.Add(1)
			return &mcp.CallToolResult{}, nil
		}
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "fixtures-test", Version: "0.0.0"}, nil)
	if err := RegisterTools(server, handlers); err != nil {
		t.Fatal(err)
	}
	clientSession := connectTestClient(t, server)

	fixtureCount := 0
	for _, fixture := range fixtures {
		if !strings.HasPrefix(fixture.Schema, "tool_") {
			continue
		}
		fixtureCount++
		t.Run(fixture.Name, func(t *testing.T) {
			before := calls.Load()
			_, err := clientSession.CallTool(context.Background(), &mcp.CallToolParams{
				Name:      strings.TrimPrefix(fixture.Schema, "tool_"),
				Arguments: fixture.Data,
			})
			if fixture.Valid {
				if err != nil {
					t.Fatalf("valid fixture rejected: %v", err)
				}
				if got := calls.Load(); got != before+1 {
					t.Fatalf("valid fixture invoked handler %d times, want 1", got-before)
				}
				return
			}
			if err == nil {
				t.Fatal("invalid fixture accepted")
			}
			if got := calls.Load(); got != before {
				t.Fatalf("invalid fixture invoked handler %d times", got-before)
			}
		})
	}
	if fixtureCount == 0 {
		t.Fatal("shared fixture set contains no tool fixtures")
	}
}

func TestRegisterToolsOnlyRegistersProvidedHandlers(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "subset-test", Version: "0.0.0"}, nil)
	if err := RegisterTools(server, map[string]mcp.ToolHandler{
		"list_workbooks": func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	clientSession := connectTestClient(t, server)
	result, err := clientSession.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(result.Tools)
	if len(result.Tools) != 1 || result.Tools[0].Name != "list_workbooks" {
		t.Fatalf("registered tools = %s, want only list_workbooks", data)
	}
}

func connectTestClient(t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "0.0.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	return clientSession
}
