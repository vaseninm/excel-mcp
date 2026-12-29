//go:build production && (darwin || linux)

package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"os"
	"reflect"
	"strings"
	"testing"

	"excel-mcp/internal/host"
	"excel-mcp/internal/setup"
)

type fixtureManagedTLS struct{}

func (fixtureManagedTLS) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return &tls.Certificate{}, nil }}
}

type retainedServeListener struct {
	address string
	closed  int
}

func (listener *retainedServeListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (listener *retainedServeListener) Close() error              { listener.closed++; return nil }
func (listener *retainedServeListener) Addr() net.Addr {
	address, _ := net.ResolveTCPAddr("tcp4", listener.address)
	return address
}

func TestProductionManagedServeClaimsBeforeTLSAndClosesOnAllFailures(t *testing.T) {
	for _, failure := range []string{"success", "handoff", "tls", "constructor"} {
		t.Run(failure, func(t *testing.T) {
			deps, config, filename := managedCommandFixture(t)
			for _, name := range []string{config.TLS.Certificate, config.TLS.PrivateKey} {
				if err := os.WriteFile(name, []byte("opaque TLS fixture"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			listener := &retainedServeListener{address: config.Listen}
			var order []string
			deps.receiveInitialListener = func(ctx context.Context, received setup.RuntimeConfig) (net.Listener, error) {
				order = append(order, "handoff")
				if ctx == nil || received != config {
					t.Fatal("handoff scope changed")
				}
				if failure == "handoff" {
					return listener, errors.New("PRIVATE-HANDOFF-ERROR")
				}
				return listener, nil
			}
			deps.newManagedTLS = func(context.Context, setup.RuntimeConfig) (managedTLS, error) {
				order = append(order, "tls")
				if failure == "tls" {
					return nil, errors.New("PRIVATE-TLS-ERROR")
				}
				return fixtureManagedTLS{}, nil
			}
			process := &fakeServeProcess{}
			deps.newServe = func(received host.ServeConfig) (serveProcess, error) {
				order = append(order, "host")
				if received.RetainedListener != listener || received.Address != config.Listen || received.TLSConfig == nil || received.AllowUnsafeExternalBind || received.ProductionOrigin != config.Origin {
					t.Fatal("retained socket weakened managed host config")
				}
				if failure == "constructor" {
					return nil, errors.New("fixture constructor failure")
				}
				return process, nil
			}
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"serve", "--config", filename}, &stdout, &stderr, deps)
			wantOrder, wantCode := []string{"handoff", "tls", "host"}, 1
			if failure == "handoff" {
				wantOrder = wantOrder[:1]
			} else if failure == "tls" {
				wantOrder = wantOrder[:2]
			} else if failure == "success" {
				wantCode = 0
			}
			if code != wantCode || !reflect.DeepEqual(order, wantOrder) || listener.closed != 1 || stdout.Len() != 0 || strings.Contains(stderr.String(), "PRIVATE-") || process.started != (failure == "success") {
				t.Fatal("managed retained failure path", code, order, listener.closed, stderr.String())
			}
		})
	}
}
func (fixtureManagedTLS) Refresh(context.Context) error { return nil }

func TestProductionManagedServeUsesEmbeddedAssetsAndExistingPairing(t *testing.T) {
	deps, config, filename := managedCommandFixture(t)
	// Fixture files exist only to satisfy the protected-path boundary; TLS key
	// parsing is independently tested by the normal loader and certificate suite.
	for _, name := range []string{config.TLS.Certificate, config.TLS.PrivateKey} {
		if err := os.WriteFile(name, []byte("opaque TLS fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	deps.loadKeyPair = func(string, string) (tls.Certificate, error) {
		t.Fatal("managed serve used legacy static TLS loader")
		return tls.Certificate{}, nil
	}
	deps.newManagedTLS = func(ctx context.Context, expected setup.RuntimeConfig) (managedTLS, error) {
		if expected != config || ctx == nil {
			t.Fatal("managed TLS installation scope drifted")
		}
		return fixtureManagedTLS{}, nil
	}
	process := &fakeServeProcess{}
	deps.newServe = func(received host.ServeConfig) (serveProcess, error) {
		if received.Address != config.Listen || received.ProductionOrigin != config.Origin || received.StateDirectory != config.StateDir || received.PairingSecret != "" || !received.RequireExistingPairing || received.Assets == nil || received.Enrollment == nil || len(received.DevelopmentOrigins) != 0 || received.AllowUnsafeExternalBind || received.CertificateRefresh == nil || received.TLSConfig == nil || received.TLSConfig.GetCertificate == nil || len(received.TLSConfig.Certificates) != 0 {
			t.Fatal("unsafe or inconsistent managed serve config")
		}
		return process, nil
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"serve", "--config", filename}, &stdout, &stderr, deps); code != 0 || !process.started || !process.waited || stdout.Len() != 0 {
		t.Fatalf("managed serve: %d %s", code, stderr.String())
	}
	if bytes.Contains(stderr.Bytes(), []byte("pair-v1.")) {
		t.Fatal("managed serve printed a credential")
	}
}

type unavailableManagedTLS struct{}

func (unavailableManagedTLS) TLSConfig() *tls.Config        { return nil }
func (unavailableManagedTLS) Refresh(context.Context) error { return nil }

func TestProductionManagedServeTLSFailureNeverLoadsLegacyOrStartsHost(t *testing.T) {
	for _, variant := range []string{"error", "nil-controller", "nil-config", "missing-factory"} {
		t.Run(variant, func(t *testing.T) {
			managed := managedCLIConfig()
			deps := dependencies{
				userConfigDir:      func() (string, error) { return "/Users/setup-test/Library/Application Support", nil },
				loadManagedRuntime: func(string, setup.RuntimeUse) (setup.ManagedRuntime, error) { return managed, nil },
				loadKeyPair: func(string, string) (tls.Certificate, error) {
					t.Fatal("static fallback on managed failure")
					return tls.Certificate{}, nil
				},
				getenv: func(string) string { t.Fatal("managed failure read secret environment"); return "" },
				newServe: func(host.ServeConfig) (serveProcess, error) {
					t.Fatal("managed TLS failure started host")
					return nil, nil
				},
				newManagedTLS: func(context.Context, setup.RuntimeConfig) (managedTLS, error) {
					switch variant {
					case "error":
						return nil, errors.New("PRIVATE-ERROR-MUST-NOT-ESCAPE")
					case "nil-controller":
						return nil, nil
					default:
						return unavailableManagedTLS{}, nil
					}
				},
			}
			if variant == "missing-factory" {
				deps.newManagedTLS = nil
			}
			var stdout, stderr bytes.Buffer
			if code := run(context.Background(), []string{"serve", "--config", managed.Config.StateDir + "/runtime.json"}, &stdout, &stderr, deps); code != 1 || stdout.Len() != 0 || strings.Contains(stderr.String(), "PRIVATE-ERROR-MUST-NOT-ESCAPE") {
				t.Fatalf("managed TLS failure: %d %s", code, stderr.String())
			}
		})
	}
}
