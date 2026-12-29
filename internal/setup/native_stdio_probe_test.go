//go:build darwin

package setup

import (
	"bytes"
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/auth"
)

func TestNativeManagedWizardProbeUsesProductionCLIAndNeverTouchesRelayOrClientSettings(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	defer server.Close()
	platform := statePlatform(t)
	platform.Arch = runtime.GOARCH
	platform.ConfigDir = filepath.Join(platform.HomeDir, "Library/Application Support")
	if err := os.MkdirAll(platform.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := stateRuntime(platform)
	config.Origin = server.URL
	config.Listen = strings.TrimPrefix(server.URL, "https://")
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.Initialize(config, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	} // Both parent reload and child need the normal installation lock.
	if _, err := auth.OpenPairing(auth.PairingConfig{Directory: filepath.Join(config.StateDir, "auth"), Random: bytes.NewReader(bytes.Repeat([]byte{0x43}, 32))}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(config.StateDir, "tls"), 0o700); err != nil {
		t.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(config.TLS.CA, ca, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(config.Executable), 0o700); err != nil {
		t.Fatal(err)
	}
	source, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	buildContext, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	build := exec.CommandContext(buildContext, "go", "build", "-tags", "production", "-o", config.Executable, "./cmd/excel-live-mcp")
	build.Dir = source
	// Build diagnostics contain no fixture credentials; only this temporary
	// executable is produced. Go is a developer-test dependency, not user setup.
	if err := build.Run(); err != nil {
		t.Fatal("fixture production CLI build failed", err)
	}
	filename := filepath.Join(config.StateDir, runtimeFile)
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		check, err := ProbeManagedStdio(context.Background(), filename, platform, client)
		if err != nil || check.Validate() != nil || check.Evidence != EvidenceStdioProbe || check.Client != client || check.State != StateVerified {
			t.Fatal("native managed probe failed", err)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("initialization/tools-list contacted relay or selected workbook")
	}
	pairing := filepath.Join(config.StateDir, "auth/pairing.json")
	if err := os.Rename(pairing, pairing+".fixture-retained"); err != nil {
		t.Fatal(err)
	}
	if _, err := ProbeManagedStdio(context.Background(), filename, platform, ClientCodex); err == nil {
		t.Fatal("missing owner credential accepted")
	}
	if _, err := os.Lstat(pairing); !os.IsNotExist(err) {
		t.Fatal("probe regenerated missing owner credential")
	}
	if requests.Load() != 0 {
		t.Fatal("invalid managed state reached relay")
	}
}
