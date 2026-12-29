//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func managedFixture(t *testing.T) (Platform, RuntimeConfig, string) {
	t.Helper()
	platform, store, snapshot := newState(t)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	root := snapshot.Runtime.StateDir
	for _, folder := range []string{"auth", "tls", "recovery"} {
		if err := os.Mkdir(filepath.Join(root, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"auth/pairing.json", "tls/ca.pem", "tls/server-chain.pem", "tls/server-key.pem", "recovery/signing-keyring.json"} {
		writeFixture(t, filepath.Join(root, name), []byte("opaque fixture; no key generation"))
	}
	return platform, snapshot.Runtime, filepath.Join(root, runtimeFile)
}

func TestManagedRuntimeUsesOnePrivateSourceAndDoesNotChangeState(t *testing.T) {
	platform, expected, filename := managedFixture(t)
	before, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	for _, use := range []RuntimeUse{RuntimeServe, RuntimeMCP, RuntimeDoctor} {
		result, err := LoadManagedRuntime(filename, platform, nil, use)
		if err != nil || result.Config != expected {
			t.Fatalf("managed load %s: %v", use, err)
		}
		if use == RuntimeServe {
			capability, ok := result.Enrollment.(PrivateEnrollmentStore)
			if !ok || capability.Expected != expected || capability.Platform != platform {
				t.Fatal("serve did not receive the protected enrollment capability")
			}
			if _, err := capability.Load(context.Background()); err == nil {
				t.Fatal("missing bootstrap state silently regenerated")
			}
		} else if result.Enrollment != nil {
			t.Fatal("non-serve runtime received enrollment authority")
		}
	}
	if _, err := os.Lstat(filepath.Join(expected.StateDir, "auth/bootstrap")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read-only runtime load created bootstrap state")
	}
	after, err := os.ReadFile(filename)
	if err != nil || string(before) != string(after) {
		t.Fatal("configuration changed", err)
	}
	for _, bad := range []string{"runtime.json", filename + "/../runtime.json", filepath.Join(platform.ConfigDir, "other-runtime.json")} {
		if _, err := LoadManagedRuntime(bad, platform, nil, RuntimeServe); !errors.Is(err, ErrInvalidModel) {
			t.Fatal("arbitrary config accepted", err)
		}
	}
	if _, err := LoadManagedRuntime(filename, platform, nil, "unknown"); !errors.Is(err, ErrInvalidModel) {
		t.Fatal(err)
	}
}

func TestManagedRuntimeRejectsUnsafeAuthTLSAndRecoveryPaths(t *testing.T) {
	for _, variant := range []string{"auth-directory-symlink", "credential-symlink", "credential-mode", "TLS-directory-mode", "key-hardlink", "recovery-missing", "owner-missing", "CA-missing"} {
		t.Run(variant, func(t *testing.T) {
			platform, config, filename := managedFixture(t)
			root := config.StateDir
			switch variant {
			case "auth-directory-symlink":
				if err := os.Rename(filepath.Join(root, "auth"), filepath.Join(root, "retained-auth")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(root, "retained-auth"), filepath.Join(root, "auth")); err != nil {
					t.Fatal(err)
				}
			case "credential-symlink":
				file := filepath.Join(root, "auth/pairing.json")
				if err := os.Rename(file, file+"-retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(file+"-retained", file); err != nil {
					t.Fatal(err)
				}
			case "credential-mode":
				if err := os.Chmod(filepath.Join(root, "auth/pairing.json"), 0o644); err != nil {
					t.Fatal(err)
				}
			case "TLS-directory-mode":
				if err := os.Chmod(filepath.Join(root, "tls"), 0o755); err != nil {
					t.Fatal(err)
				}
			case "key-hardlink":
				if err := os.Link(config.TLS.PrivateKey, config.TLS.PrivateKey+"-alias"); err != nil {
					t.Fatal(err)
				}
			case "recovery-missing":
				if err := os.Remove(filepath.Join(root, "recovery/signing-keyring.json")); err != nil {
					t.Fatal(err)
				}
			case "owner-missing":
				if err := os.Remove(filepath.Join(root, "auth/pairing.json")); err != nil {
					t.Fatal(err)
				}
			case "CA-missing":
				if err := os.Remove(config.TLS.CA); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := LoadManagedRuntime(filename, platform, nil, RuntimeServe); err == nil {
				t.Fatal("unsafe managed path accepted")
			}
		})
	}
}

func TestPrivatePathCheckerRefusesEscapesAndDoesNotCreateMissingFiles(t *testing.T) {
	platform, config, _ := managedFixture(t)
	store, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, name := range []string{"", "../outside", "/outside", "tls/../auth/pairing.json", "tls\\ca.pem"} {
		if err := store.directory.CheckPrivateFiles([]string{name}); !errors.Is(err, ErrUnsafePath) {
			t.Fatal("escape accepted", err)
		}
	}
	if err := store.directory.CheckPrivateFiles([]string{"auth/missing.json"}); !errors.Is(err, ErrStateMissing) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(config.StateDir, "auth/missing.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("checker created missing file")
	}
	if err := store.directory.CheckPrivateFiles(strings.Split(strings.Repeat("x,", 16)+"x", ",")); !errors.Is(err, ErrUnsafePath) {
		t.Fatal(err)
	}
}
