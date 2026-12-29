package relay

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHTTPSBootstrapNamespaceBypassesGenericDevCORS(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	const development = "http://127.0.0.1:5173"
	server, err := NewHTTPServer(HTTPServerConfig{TLSConfig: serverTLS, DevelopmentOrigins: []string{development},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) }),
		BootstrapHandler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"version":1,"code":"ORIGIN_DENIED"}`)
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
	}()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}, Timeout: time.Second}
	defer client.CloseIdleConnections()
	for _, path := range []string{BootstrapPrefix, EnrollmentPath, EnrollmentStatusPath, InvitationIssuePath, InvitationCancelPath, EnrollmentRevokePath, EnrollmentAdminStatusPath, PanelRequestPath, PanelApprovePath, BootstrapPrefix + "/key", BootstrapPrefix + "/%65nroll"} {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodOptions} {
			request, _ := http.NewRequest(method, "https://"+server.Addr().String()+path, strings.NewReader(`{"version":1}`))
			request.Header.Set("Origin", development)
			request.Header.Set("Access-Control-Request-Method", http.MethodPost)
			request.Header.Set("Access-Control-Request-Headers", "content-type, authorization")
			response, err := client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			_, err = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
			if err != nil || response.StatusCode != 403 || response.Header.Get("Access-Control-Allow-Origin") != "" || response.Header.Get("Cache-Control") != "no-store" {
				t.Fatal("bootstrap reached generic CORS/redirect handling", path, method, err)
			}
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodOptions} {
		request, _ := http.NewRequest(method, "https://"+server.Addr().String()+"/ordinary", nil)
		request.Header.Set("Origin", development)
		request.Header.Set("Access-Control-Request-Method", http.MethodPost)
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		expected := http.StatusAccepted
		if method == http.MethodOptions {
			expected = http.StatusNoContent
		}
		if response.StatusCode != expected || response.Header.Get("Access-Control-Allow-Origin") != development {
			t.Fatal("ordinary dev policy changed")
		}
	}
}

func TestBootstrapNamespaceClassificationIsNarrow(t *testing.T) {
	for _, path := range []string{BootstrapPrefix, EnrollmentPath, BootstrapPrefix + "/unknown"} {
		if !bootstrapRequest(path) {
			t.Fatal("bootstrap path not reserved", path)
		}
	}
	for _, path := range []string{"/", "/health", "/v1/bootstrap-suffix", "/v1/events", "/v1/admin"} {
		if bootstrapRequest(path) {
			t.Fatal("ordinary path reserved", path)
		}
	}
}
