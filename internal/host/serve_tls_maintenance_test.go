package host

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/setup"
)

func TestServeCertificateFailureDoesNotStopHTTPAndShutdownJoinsWorker(t *testing.T) {
	serverTLS, clientTLS := hostTestTLS(t)
	var calls atomic.Int64
	entered, released, exited := make(chan struct{}), make(chan struct{}), make(chan struct{})
	instance, err := NewServeRuntime(ServeConfig{
		Address: "127.0.0.1:0", StateDirectory: hostTestState(t), TLSConfig: serverTLS, Assets: hostTestAssets(),
		CertificateCheckInterval: time.Millisecond,
		CertificateRefresh: func(ctx context.Context) error {
			if calls.Add(1) == 1 {
				return errors.New("PRIVATE-INJECTED-TLS-FAILURE")
			}
			close(entered)
			<-ctx.Done()
			close(exited)
			<-released
			return ctx.Err()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		select {
		case <-released:
		default:
			close(released)
		}
		_ = instance.Shutdown(context.Background())
	})
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("certificate worker did not continue after failure")
	}
	if instance.CertificateMaintenanceError() != setup.ErrTLSCertificateReload {
		t.Fatal("missing/unredacted certificate repair diagnostic")
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Get("https://" + instance.Addr().String() + "/taskpane.html")
	if err != nil {
		t.Fatal("certificate maintenance error stopped HTTPS", err)
	}
	_, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != http.StatusOK || readErr != nil {
		t.Fatal("HTTP traffic lost after refresh failure", readErr)
	}
	done := make(chan error, 1)
	go func() { done <- instance.Shutdown(context.Background()) }()
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not cancel certificate worker")
	}
	select {
	case <-done:
		t.Fatal("shutdown released state before worker exited")
	default:
	}
	close(released)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal("refresh diagnostic was treated as fatal shutdown error", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not join certificate worker")
	}
	if calls.Load() != 2 {
		t.Fatal("certificate callback ran after cancellation")
	}
}

func TestServeCertificateMaintenanceSuccessClearsRepairDiagnostic(t *testing.T) {
	serverTLS, _ := hostTestTLS(t)
	var calls atomic.Int64
	instance, err := NewServeRuntime(ServeConfig{
		Address: "127.0.0.1:0", StateDirectory: hostTestState(t), TLSConfig: serverTLS, Assets: hostTestAssets(),
		CertificateCheckInterval: time.Millisecond,
		CertificateRefresh: func(context.Context) error {
			if calls.Add(1) == 1 {
				return errors.New("PRIVATE-TLS-FAILURE")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	defer instance.Shutdown(context.Background())
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for calls.Load() < 3 {
		select {
		case <-deadline.C:
			t.Fatal("certificate worker did not repeat safe health check")
		case <-time.After(time.Millisecond):
		}
	}
	if instance.CertificateMaintenanceError() != nil {
		t.Fatal("successful refresh left stale diagnostic")
	}
}
