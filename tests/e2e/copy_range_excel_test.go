//go:build excelintegration

package e2e_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/mcpserver"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	relayEnvironment    = "EXCEL_LIVE_MCP_E2E_RELAY"
	stateEnvironment    = "EXCEL_LIVE_MCP_E2E_STATE_DIR"
	caEnvironment       = "EXCEL_LIVE_MCP_E2E_TLS_CA"
	workbookEnvironment = "EXCEL_LIVE_MCP_E2E_WORKBOOK"
)

func TestNativeCopyRangeFormulaSemantics(t *testing.T) {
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
	httpClient := &httpClientWithTLS{roots: roots}
	connection, err := mcpserver.NewClientConnection(mcpserver.RelayClientConfig{
		Endpoint:   relayOrigin,
		Authorizer: credential,
		HTTPClient: httpClient.client(),
	})
	if err != nil {
		t.Fatalf("create relay connection: %v", err)
	}

	handlers := map[string]mcp.ToolHandler{
		"list_workbooks": connection.ListWorkbooksHandler(),
	}
	for _, tool := range []string{"set_range", "copy_range", "recalculate", "get_range"} {
		handler, handlerErr := connection.Handler(tool)
		if handlerErr != nil {
			t.Fatalf("create %s handler: %v", tool, handlerErr)
		}
		handlers[tool] = handler
	}
	client := integrationClient(t, handlers)

	listing := callTool(t, client, "list_workbooks", nil)
	session, sheet := exactWorkbookSession(t, listing.StructuredContent, workbookName)
	operationPrefix := fmt.Sprintf("copy-e2e-%d", time.Now().UnixNano())

	callTool(t, client, "set_range", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-seed",
		"sheet":        sheet,
		"range":        "A30:F32",
		"values": []any{
			[]any{2, nil, nil, nil, nil, "=literal"},
			[]any{3, nil, nil, nil, nil, nil},
			[]any{4, nil, nil, nil, nil, nil},
		},
		"formulas": []any{
			[]any{nil, "=A30*10+$A$30", nil, nil, nil, nil},
			[]any{nil, nil, nil, nil, nil, nil},
			[]any{nil, nil, nil, nil, nil, nil},
		},
	})
	callTool(t, client, "copy_range", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-right",
		"source":       map[string]any{"sheet": sheet, "range": "B30"},
		"destination":  map[string]any{"sheet": sheet, "range": "C30:E30"},
		"mode":         "formulas",
	})
	callTool(t, client, "copy_range", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-down",
		"source":       map[string]any{"sheet": sheet, "range": "B30"},
		"destination":  map[string]any{"sheet": sheet, "range": "B31:B32"},
		"mode":         "formulas",
	})
	callTool(t, client, "recalculate", map[string]any{
		"session":      session,
		"operation_id": operationPrefix + "-calculate",
		"mode":         "workbook",
	})

	read := callTool(t, client, "get_range", map[string]any{
		"session": session,
		"sheet":   sheet,
		"range":   "A30:F32",
		"include": []any{"values", "formulas"},
	})
	var envelope struct {
		OK     bool `json:"ok"`
		Result struct {
			Values   [][]any `json:"values"`
			Formulas [][]any `json:"formulas"`
		} `json:"result"`
	}
	decodeStructured(t, read.StructuredContent, &envelope)
	if !envelope.OK {
		t.Fatalf("get_range returned a non-success envelope: %#v", read.StructuredContent)
	}

	wantValues := [][]any{
		{float64(2), float64(22), float64(222), float64(2222), float64(22222), "=literal"},
		{float64(3), float64(32), "", "", "", ""},
		{float64(4), float64(42), "", "", "", ""},
	}
	wantFormulas := [][]any{
		{"", "=A30*10+$A$30", "=B30*10+$A$30", "=C30*10+$A$30", "=D30*10+$A$30", ""},
		{"", "=A31*10+$A$30", "", "", "", ""},
		{"", "=A32*10+$A$30", "", "", "", ""},
	}
	assertJSONEqual(t, envelope.Result.Values, wantValues, "computed values")
	assertJSONEqual(t, envelope.Result.Formulas, wantFormulas, "native formulas")
}

type httpClientWithTLS struct{ roots *x509.CertPool }

func (config *httpClientWithTLS) client() *http.Client {
	return &http.Client{
		Timeout: 35 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			RootCAs: config.roots, MinVersion: tls.VersionTLS12,
		}},
	}
}

func integrationClient(t *testing.T, handlers map[string]mcp.ToolHandler) *mcp.ClientSession {
	t.Helper()
	server, err := mcpserver.NewServer(mcpserver.ServerConfig{Handlers: handlers})
	if err != nil {
		t.Fatal(err)
	}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	serverDone := make(chan error, 1)
	go func() { serverDone <- server.Run(ctx, serverTransport) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-serverDone:
		case <-time.After(3 * time.Second):
			t.Error("integration MCP server did not stop")
		}
	})
	client := mcp.NewClient(&mcp.Implementation{Name: "copy-range-excel-integration", Version: "0.1.0"}, nil)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callTool(t *testing.T, client *mcp.ClientSession, name string, arguments map[string]any) *mcp.CallToolResult {
	t.Helper()
	if arguments == nil {
		arguments = map[string]any{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	if result == nil || result.IsError {
		t.Fatalf("call %s returned an error: %#v", name, result)
	}
	return result
}

func exactWorkbookSession(t *testing.T, value any, workbookName string) (string, string) {
	t.Helper()
	var listing struct {
		Sessions []struct {
			Session     string `json:"session"`
			Name        string `json:"name"`
			ActiveSheet string `json:"active_sheet"`
		} `json:"sessions"`
	}
	decodeStructured(t, value, &listing)
	var session, sheet string
	for _, candidate := range listing.Sessions {
		if candidate.Name != workbookName {
			continue
		}
		if session != "" {
			t.Fatalf("more than one connected workbook is named %q", workbookName)
		}
		session, sheet = candidate.Session, candidate.ActiveSheet
	}
	if session == "" || sheet == "" {
		t.Fatalf("disposable workbook %q is not connected: %#v", workbookName, listing.Sessions)
	}
	return session, sheet
}

func requiredEnvironment(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		t.Fatalf("%s is required", name)
	}
	return value
}

func decodeStructured(t *testing.T, value, destination any) {
	t.Helper()
	payload, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(payload, destination); err != nil {
		t.Fatalf("decode structured result: %v; payload=%s", err, payload)
	}
}

func assertJSONEqual(t *testing.T, got, want any, label string) {
	t.Helper()
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("%s = %s, want %s", label, gotJSON, wantJSON)
	}
}
