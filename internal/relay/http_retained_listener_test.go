package relay

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestHTTPServerRetainedListenerPreservesExactBindAndTLS(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverTLS, clientTLS := testTLSConfigs(t)
	server, err := NewHTTPServer(HTTPServerConfig{Address: listener.Addr().String(), TLSConfig: serverTLS})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.StartWithListener(listener); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	})
	if server.Addr().String() != listener.Addr().String() {
		t.Fatal("retained endpoint changed")
	}
	if err := server.StartWithListener(listener); !errors.Is(err, ErrHTTPServerStarted) {
		t.Fatal("repeated start accepted")
	}
	transport := &http.Transport{TLSClientConfig: clientTLS}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: time.Second}
	response, err := client.Get("https://" + server.Addr().String() + "/health")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatal("retained HTTPS unavailable")
	}
	response, err = http.Get("http://" + server.Addr().String() + "/health")
	if err == nil {
		_ = response.Body.Close()
		if response.StatusCode == http.StatusOK {
			t.Fatal("plaintext bypassed TLS")
		}
	}
}

func TestHTTPServerRetainedListenerRejectsWrongPortWithoutTakingOwnership(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	serverTLS, _ := testTLSConfigs(t)
	server, err := NewHTTPServer(HTTPServerConfig{Address: "127.0.0.1:3000", TLSConfig: serverTLS})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.StartWithListener(listener); !errors.Is(err, ErrInvalidHTTPConfig) {
		t.Fatal("different port accepted", err)
	}
	if err := server.StartWithListener(nil); !errors.Is(err, ErrInvalidHTTPConfig) {
		t.Fatal("nil listener accepted", err)
	}
	if server.Addr() != nil {
		t.Fatal("failed handoff changed server")
	}
	connection, err := net.DialTimeout("tcp4", listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal("failed validation closed caller's socket", err)
	}
	_ = connection.Close()
}
