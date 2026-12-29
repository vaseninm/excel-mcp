package host

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

type hostInstallationSource struct{ generation atomic.Uint64 }

func (source *hostInstallationSource) InstallationStatus(context.Context) (relay.InstallationStatus, error) {
	return relay.InstallationStatus{Version: protocol.CurrentVersion, InstallationID: "install-v1." + strings.Repeat("a", 32), Generation: source.generation.Load(), Origin: "https://127.0.0.1:3000", ProcessID: 123}, nil
}

func TestServeRoutesOwnerInstallationIdentityWithoutWorkbookOrClientRegistration(t *testing.T) {
	serverTLS, clientTLS := hostTestTLS(t)
	secret := hostTestPairingSecret(0x73)
	source := &hostInstallationSource{}
	source.generation.Store(1)
	instance, err := NewServeRuntime(ServeConfig{Address: "127.0.0.1:0", StateDirectory: hostTestState(t), TLSConfig: serverTLS, Assets: fstest.MapFS{"taskpane.html": {Data: []byte("fixture")}}, PairingSecret: secret, Installation: source})
	if err != nil {
		t.Fatal(err)
	}
	if err := instance.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		instance.Shutdown(ctx)
	}()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}, Timeout: time.Second}
	defer client.CloseIdleConnections()
	url := "https://" + instance.Addr().String() + relay.InstallationStatusPath
	for _, credential := range []string{"", "addin-v1.fixture", secret} {
		request, _ := http.NewRequest(http.MethodGet, url, nil)
		if credential != "" {
			request.Header.Set("Authorization", "Bearer "+credential)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if credential != secret {
			if response.StatusCode != http.StatusUnauthorized {
				t.Fatal("non-owner identity allowed")
			}
			continue
		}
		status, err := relay.ParseInstallationStatus(raw)
		if err != nil || status.Generation != 1 || response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("host identity route", err)
		}
	}
	source.generation.Store(2)
	request, _ := http.NewRequest(http.MethodGet, url, nil)
	request.Header.Set("Authorization", "Bearer "+secret)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(response.Body)
	response.Body.Close()
	status, err := relay.ParseInstallationStatus(raw)
	if err != nil || status.Generation != 2 {
		t.Fatal("host cached setup generation")
	}
}
