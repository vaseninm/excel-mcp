package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/relay"
	"excel-mcp/internal/setup"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPSubprocessMaintainsAuthenticatedInformationalClientLease(t *testing.T) {
	for _, label := range []string{"", "codex", "claude-desktop", "claude-code", "gemini-cli", "antigravity", "setup-probe"} {
		t.Run(label, func(t *testing.T) {
			secret := subprocessPairingSecret(0x61)
			var registrations atomic.Int32
			var heartbeats atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				if request.Header.Get("Authorization") != "Bearer "+secret {
					t.Error("missing authentication")
				}
				switch request.URL.Path {
				case relay.ClientsPath:
					if request.Header.Get(relay.ClientLabelHeader) != label {
						t.Error("CLI label not forwarded")
					}
					registrations.Add(1)
					_, _ = io.WriteString(response, `{"version":"1.0.0","client_connection_id":"client-a"}`)
				case relay.ClientHeartbeatPath:
					if request.Header.Get(relay.ClientIDHeader) != "client-a" || request.Header.Get(relay.ClientLabelHeader) != label {
						t.Error("CLI lease metadata not forwarded")
					}
					heartbeats.Add(1)
					response.WriteHeader(http.StatusNoContent)
				case relay.SessionsPath:
					if request.Header.Get(relay.ClientIDHeader) != "client-a" || request.Header.Get(relay.ClientLabelHeader) != label {
						t.Error("CLI request metadata not forwarded")
					}
					_, _ = io.WriteString(response, `{"version":"1.0.0","sessions":[]}`)
				default:
					http.NotFound(response, request)
				}
			}))
			defer server.Close()
			process := connectMCPSubprocess(t, server.URL, writeSubprocessCA(t, server), secret, "--client-name", label)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := process.session.ListTools(ctx, nil); err != nil {
				t.Fatal(err)
			}
			if label == setup.ProbeClientLabel {
				// The wizard's probe only lists tools: it must not appear as a
				// connected client or start the service.
				time.Sleep(200 * time.Millisecond)
				if registrations.Load() != 0 || heartbeats.Load() != 0 {
					t.Fatal("setup probe contacted the relay without a tool call")
				}
			} else {
				deadline := time.Now().Add(time.Second)
				for heartbeats.Load() == 0 && time.Now().Before(deadline) {
					time.Sleep(time.Millisecond)
				}
				if registrations.Load() != 1 || heartbeats.Load() == 0 {
					t.Fatal("stdio process did not establish its renewable lease")
				}
			}
			selection, err := process.session.CallTool(ctx, &mcp.CallToolParams{Name: "get_selection"})
			if err != nil || !selection.IsError || subprocessMCPErrorCode(selection.StructuredContent) != "WORKBOOK_NOT_CONNECTED" {
				t.Fatal("label selected workbook")
			}
			listing, err := process.session.CallTool(ctx, &mcp.CallToolParams{Name: "list_workbooks"})
			if err != nil || listing.IsError || registrations.Load() != 1 {
				t.Fatal("authenticated registration failed", err)
			}
			if process.close() != nil {
				t.Fatal("child shutdown failed")
			}
		})
	}
}
