//go:build production

package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"io/fs"
	"testing"

	"excel-mcp/internal/host"
)

func TestServeCommandUsesEmbeddedProductionAssets(t *testing.T) {
	process := &fakeServeProcess{}
	var serveCalls int
	deps := dependencies{
		getenv:        func(string) string { return "" },
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		loadKeyPair: func(string, string) (tls.Certificate, error) {
			return tls.Certificate{}, nil
		},
		newServe: func(config host.ServeConfig) (serveProcess, error) {
			serveCalls++
			if config.Assets == nil {
				t.Fatal("production serve did not provide embedded assets")
			}
			taskpane, err := fs.ReadFile(config.Assets, "taskpane.html")
			if err != nil || len(taskpane) == 0 {
				t.Fatalf("production serve taskpane = %d bytes, %v", len(taskpane), err)
			}
			entries, err := fs.ReadDir(config.Assets, "assets")
			if err != nil || len(entries) == 0 {
				t.Fatalf("production serve assets = %d entries, %v", len(entries), err)
			}
			return process, nil
		},
	}
	var stdout, stderr bytes.Buffer
	// No --assets-dir: a production build must work with its embedded assets.
	code := run(context.Background(), []string{"serve", "--tls-cert", "cert", "--tls-key", "key"}, &stdout, &stderr, deps)
	if code != 0 || serveCalls != 1 || !process.started || !process.waited || stdout.Len() != 0 {
		t.Fatalf("production serve = code %d calls=%d started=%v waited=%v stdout bytes=%d stderr=%q", code, serveCalls, process.started, process.waited, stdout.Len(), stderr.String())
	}
}
