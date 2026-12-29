//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"excel-mcp/internal/setup"
)

func TestSetupAllCommandsRejectUntrustedExecutionAndVersionBeforeDiscovery(t *testing.T) {
	inputs := []string{
		`{"version":2,"discovery":{"clients":[]}}`,
		`{"version":1,"Version":1,"discovery":{"clients":[]}}`,
		`{"version":1,"version":1,"discovery":{"clients":[]}}`,
		`{"version":1,"discovery":{"clients":[]},"plan":{"command":"DO-NOT-ECHO"}}`,
		`{"version":1,"discovery":{"clients":[]},"approve_effects":true}`,
		`{"version":1,"discovery":{"clients":[]},"certificate":"DO-NOT-ECHO"}`,
		`{"version":1,"discovery":{"clients":[]},"resource_repair":{"operation":"exec","command":"DO-NOT-ECHO"}}`,
		`{"version":1,"discovery":{"clients":[]}} {"command":"DO-NOT-ECHO"}`,
		strings.Repeat("x", setup.MaxDocumentBytes+1),
	}
	for _, action := range []string{"plan", "status", "apply", "repair", "pair", "connect", "uninstall"} {
		for index, input := range inputs {
			t.Run(fmt.Sprintf("%s/%d", action, index), func(t *testing.T) {
				deps := defaultDependencies()
				calls := 0
				deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) { calls++; return setup.DiscoveryEnvironment{}, nil }
				deps.setupInput = io.NopCloser(strings.NewReader(input + "\n"))
				var stdout, stderr bytes.Buffer
				if code := run(context.Background(), []string{"setup", action}, &stdout, &stderr, deps); code != 2 || calls != 0 || stdout.Len() != 0 || strings.Contains(stderr.String(), "DO-NOT-ECHO") {
					t.Fatal("untrusted command reached native discovery or was echoed", code, calls)
				}
			})
		}
	}
}

func TestSetupAllCommandsRefuseUnsupportedPlatformAndArbitraryArgv(t *testing.T) {
	for _, action := range []string{"plan", "status", "apply", "repair", "pair", "connect", "uninstall"} {
		t.Run(action, func(t *testing.T) {
			deps, _, base := setupCLIFixture(t)
			deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) {
				return setup.DiscoveryEnvironment{Environment: setup.Environment{Platform: setup.Platform{OS: "windows", Arch: "amd64", HomeDir: base, ConfigDir: base, UserID: 501}}}, nil
			}
			input := `{"version":1,"discovery":{"clients":[]}}`
			if action == "connect" {
				input = `{"version":1,"discovery":{"clients":[]},"panel_request":{"identity":"` + strings.Repeat("a", 64) + `","code":"0421"}}`
			}
			deps.setupInput = io.NopCloser(strings.NewReader(input + "\n"))
			var stdout, stderr bytes.Buffer
			if code := run(context.Background(), []string{"setup", action}, &stdout, &stderr, deps); code != 1 || stdout.Len() > setup.MaxDocumentBytes || bytes.Contains(stdout.Bytes(), []byte("PRIVATE KEY")) {
				t.Fatal("unsupported platform reached writes", code)
			}
			calls := 0
			deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) { calls++; return setup.DiscoveryEnvironment{}, nil }
			for _, argv := range [][]string{{"setup", action, "DO-NOT-ECHO"}, {"setup", action, "--exec", "DO-NOT-ECHO"}, {"setup", "DO-NOT-ECHO"}} {
				stdout.Reset()
				stderr.Reset()
				if code := run(context.Background(), argv, &stdout, &stderr, deps); code != 2 || calls != 0 || stdout.Len() != 0 || strings.Contains(stderr.String(), "DO-NOT-ECHO") {
					t.Fatal("arbitrary argv executed or echoed", code)
				}
			}
		})
	}
}
