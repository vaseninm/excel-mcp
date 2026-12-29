package host

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"excel-mcp/internal/auth"
)

func TestManagedServeRefusesLostPairingWithoutGeneratingKeys(t *testing.T) {
	serverTLS, _ := hostTestTLS(t)
	directory := hostTestState(t)
	config := ServeConfig{Address: "127.0.0.1:0", StateDirectory: directory, TLSConfig: serverTLS,
		Assets: fstest.MapFS{"taskpane.html": {Data: []byte("fixture")}}, RequireExistingPairing: true}
	if _, err := NewServeRuntime(config); !errors.Is(err, auth.ErrPairingStateMissing) {
		t.Fatal("lost pairing accepted", err)
	}
	authDir := filepath.Join(directory, "auth")
	if _, err := os.Lstat(authDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("managed startup generated auth directory")
	}
	if _, err := auth.OpenPairing(auth.PairingConfig{Directory: authDir}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(authDir, "pairing.json")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := NewServeRuntime(config)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.PairingSource() != auth.PairingSourcePersisted {
		t.Fatal("managed startup did not reuse persisted pairing")
	}
	if err := runtime.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("owner credential changed", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, err := NewServeRuntime(config); !errors.Is(err, auth.ErrPairingStateMissing) {
		t.Fatal("managed startup regenerated lost credential", err)
	}
	config.PairingSecret = hostTestPairingSecret(0x12)
	if _, err := NewServeRuntime(config); err == nil {
		t.Fatal("managed startup allowed configured-credential override")
	}
}
