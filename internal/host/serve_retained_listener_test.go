package host

import (
	"context"
	"net"
	"net/http"
	"testing"
	"testing/fstest"
	"time"
)

func TestServeRetainedListenerStartsAndUnstartedShutdownClosesOwnership(t *testing.T) {
	for _, start := range []bool{false, true} {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := listener.Addr().String()
		serverTLS, clientTLS := hostTestTLS(t)
		runtime, err := NewServeRuntime(ServeConfig{Address: address, RetainedListener: listener,
			StateDirectory: hostTestState(t), TLSConfig: serverTLS, Assets: fstest.MapFS{"taskpane.html": {Data: []byte("fixture")}}})
		if err != nil {
			_ = listener.Close()
			t.Fatal(err)
		}
		if start {
			if err := runtime.Start(); err != nil {
				t.Fatal(err)
			}
			transport := &http.Transport{TLSClientConfig: clientTLS}
			client := &http.Client{Transport: transport, Timeout: time.Second}
			response, err := client.Get("https://" + address + "/health")
			if err != nil {
				t.Fatal(err)
			}
			_ = response.Body.Close()
			transport.CloseIdleConnections()
			if response.StatusCode != http.StatusOK {
				t.Fatal("retained serve not ready")
			}
		}
		if err := runtime.Shutdown(context.Background()); err != nil {
			t.Fatal(err)
		}
		probe, err := net.Listen("tcp4", address)
		if err != nil {
			t.Fatal("owned retained listener leaked", err)
		}
		_ = probe.Close()
	}
}
