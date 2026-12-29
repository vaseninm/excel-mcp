package mcpserver

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/relay"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestClientLabelsAreOptionalAuthenticatedMetadataAndStatusDoesNotRegister(t *testing.T) {
	for _, label := range []string{"", "codex", "claude-desktop", "claude-code", "setup-probe"} {
		t.Run(label, func(t *testing.T) {
			var registrations atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				if request.Header.Get("Authorization") != "Bearer secret" {
					t.Error("label replaced authentication")
				}
				switch request.URL.Path {
				case relay.ClientsPath:
					if request.Header.Get(relay.ClientLabelHeader) != label {
						t.Error("label missing/drifted")
					}
					body, _ := io.ReadAll(request.Body)
					if len(body) != 0 {
						t.Error("legacy registration body changed")
					}
					registrations.Add(1)
					_, _ = io.WriteString(response, `{"version":"1.0.0","client_connection_id":"client-issued"}`)
				case relay.ClientStatusPath:
					if request.Header.Get(relay.ClientLabelHeader) != "" {
						t.Error("observer impersonates client")
					}
					_, _ = io.WriteString(response, `{"version":"1.0.0","connections":[]}`)
				case relay.SessionsPath:
					if request.Header.Get(relay.ClientIDHeader) != "client-issued" || request.Header.Get(relay.ClientLabelHeader) != label {
						t.Error("application request omitted client metadata")
					}
					_, _ = io.WriteString(response, `{"version":"1.0.0","sessions":[]}`)
				default:
					http.NotFound(response, request)
				}
			}))
			defer server.Close()
			connection, err := NewClientConnection(RelayClientConfig{Endpoint: server.URL, BearerSecret: "secret", ClientLabel: label, HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			proxy, _ := connection.Handler("get_selection")
			client := connectConnectionTestClient(t, map[string]mcp.ToolHandler{"get_selection": proxy, "list_workbooks": connection.ListWorkbooksHandler()})
			if _, err := client.ListTools(context.Background(), nil); err != nil {
				t.Fatal(err)
			}
			if _, err := connection.ClientStatus(context.Background()); err != nil {
				t.Fatal(err)
			}
			assertConnectionToolError(t, callConnectionTool(t, client, "get_selection", map[string]any{}), "WORKBOOK_NOT_CONNECTED")
			if registrations.Load() != 0 {
				t.Fatal("probe/status registered or selected book")
			}
			assertConnectionToolSuccess(t, callConnectionTool(t, client, "list_workbooks", map[string]any{}))
			if registrations.Load() != 1 {
				t.Fatal("registration not cached per subprocess")
			}
		})
	}
	for _, config := range []RelayClientConfig{
		{Endpoint: "https://127.0.0.1:3000", ClientLabel: "codex"},
		{Endpoint: "https://127.0.0.1:3000", BearerSecret: "secret", ClientLabel: "pair-v1.private"},
	} {
		if _, err := NewClientConnection(config); err == nil || strings.Contains(err.Error(), "pair-v1.") {
			t.Fatal("label authorized or leaked")
		}
	}
}

func TestMaintainLeaseRegistersAsynchronouslyAndRenewsUntilContextStops(t *testing.T) {
	var registrations atomic.Int32
	var heartbeats atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case relay.ClientsPath:
			registrations.Add(1)
			_, _ = io.WriteString(response, `{"version":"1.0.0","client_connection_id":"client-issued"}`)
		case relay.ClientHeartbeatPath:
			if request.Header.Get(relay.ClientIDHeader) != "client-issued" || request.Header.Get(relay.ClientLabelHeader) != "codex" {
				t.Error("heartbeat omitted client metadata")
			}
			heartbeats.Add(1)
			response.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(response, request)
		}
	}))
	defer server.Close()
	connection, err := NewClientConnection(RelayClientConfig{Endpoint: server.URL, BearerSecret: "secret", ClientLabel: "codex", HTTPClient: server.Client(), ClientLeaseInterval: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		connection.MaintainLease(ctx)
		close(done)
	}()
	deadline := time.Now().Add(time.Second)
	for heartbeats.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("lease worker did not stop with stdio context")
	}
	if registrations.Load() != 1 || heartbeats.Load() < 2 {
		t.Fatal("lease worker did not register once and renew")
	}
}

func TestClientStatusOldRelayAndInvalidResponsesFailClosed(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, fixture := range []struct {
		status int
		body   string
	}{
		{404, "old relay"}, {401, "private"},
		{200, `{"version":"1.0.0","connections":null}`},
		{200, fmt.Sprintf(`{"version":"1.0.0","connections":[{"client_connection_id":"client-a","label":"codex","lease_updated_at":%q}]}`, now)},
		{200, strings.Repeat("private", relay.MaxClientStatusBytes)},
	} {
		server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if request.URL.Path != relay.ClientStatusPath {
				t.Error("status query registered client")
			}
			response.WriteHeader(fixture.status)
			_, _ = io.WriteString(response, fixture.body)
		}))
		connection := newTestClientConnection(t, server)
		status, err := connection.ClientStatus(context.Background())
		if strings.Contains(fixture.body, `"client-a"`) {
			if err != nil || len(status.Connections) != 1 {
				t.Fatal("valid evidence refused", err)
			}
		} else if err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("bad evidence accepted/leaked")
		}
		server.Close()
	}
}
