//go:build !production

package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"strings"
	"testing"

	"excel-mcp/internal/host"
	"excel-mcp/internal/setup"
)

func TestServeCommandRequiresEmbeddedOrExplicitDevelopmentAssets(t *testing.T) {
	var serveCalls, secretReads int
	deps := dependencies{
		getenv: func(string) string {
			secretReads++
			return "must-not-be-read"
		},
		userConfigDir: func() (string, error) { return t.TempDir(), nil },
		loadKeyPair: func(string, string) (tls.Certificate, error) {
			return tls.Certificate{}, nil
		},
		newServe: func(host.ServeConfig) (serveProcess, error) {
			serveCalls++
			return nil, errors.New("must not run")
		},
	}
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"serve", "--tls-cert", "cert", "--tls-key", "key"}, &stdout, &stderr, deps)
	if code != 1 || serveCalls != 0 || !strings.Contains(stderr.String(), "production Add-in assets are not embedded") {
		t.Fatalf("development serve without assets = code %d calls=%d stderr=%q", code, serveCalls, stderr.String())
	}
	if secretReads != 0 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "--assets-dir") {
		t.Fatalf("development asset failure: secret reads=%d stdout bytes=%d stderr=%q", secretReads, stdout.Len(), stderr.String())
	}
}

func TestManagedDevelopmentAssetFailureDoesNotStartTLSRenewal(t *testing.T) {
	managed := managedCLIConfig()
	deps := dependencies{
		userConfigDir:      func() (string, error) { return "/Users/setup-test/Library/Application Support", nil },
		loadManagedRuntime: func(string, setup.RuntimeUse) (setup.ManagedRuntime, error) { return managed, nil },
		loadKeyPair: func(string, string) (tls.Certificate, error) {
			t.Fatal("managed static TLS load")
			return tls.Certificate{}, nil
		},
		newManagedTLS: func(context.Context, setup.RuntimeConfig) (managedTLS, error) {
			t.Fatal("missing assets triggered renewal")
			return nil, nil
		},
		getenv:   func(string) string { t.Fatal("managed secret environment read"); return "" },
		newServe: func(host.ServeConfig) (serveProcess, error) { t.Fatal("missing assets started host"); return nil, nil },
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"serve", "--config", managed.Config.StateDir + "/runtime.json"}, &stdout, &stderr, deps); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "production Add-in assets are not embedded") {
		t.Fatalf("managed asset refusal: %d %s", code, stderr.String())
	}
}
