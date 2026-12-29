package setup

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTLSCertificateProviderHTTPSReloadPreservesActiveRequestWithoutSNI(t *testing.T) {
	original := tlsMaterialFixture(t)
	initial, _ := ValidateTLSMaterial(original, testNow())
	clock := &tlsProviderTestClock{}
	clock.set(testNow())
	provider, err := NewTLSCertificateProvider(original, clock.now)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	var calls atomic.Int64
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
			calls.Add(1)
			if request.URL.Path == "/held" {
				close(entered)
				<-release
			}
			_, _ = out.Write([]byte("completed"))
		})}
	done := make(chan error, 1)
	go func() { done <- server.Serve(tls.NewListener(listener, provider.TLSConfig())) }()
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		_ = server.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("fixture server did not stop")
		}
	})
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(original.caPEM) {
		t.Fatal("invalid root fixture")
	}
	transport := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, Time: clock.now, MinVersion: tls.VersionTLS12}}
	t.Cleanup(transport.CloseIdleConnections)
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	type observation struct {
		fingerprint, body string
		err               error
	}
	url := "https://" + listener.Addr().String()
	get := func(route string) observation {
		response, err := client.Get(url + route)
		if err != nil {
			return observation{err: err}
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if response.TLS == nil || len(response.TLS.PeerCertificates) == 0 {
			return observation{body: string(body), err: ErrTLSMaterial}
		}
		return observation{body: string(body), err: err, fingerprint: contentDigest(response.TLS.PeerCertificates[0].Raw)}
	}
	active := make(chan observation, 1)
	go func() { active <- get("/held") }()
	select {
	case <-entered:
	case result := <-active:
		t.Fatal("held fixture request failed before reload", result.err)
	case <-time.After(5 * time.Second):
		t.Fatal("held fixture request not admitted")
	}
	at := initial.LeafNotAfter.Add(-TLSLeafRenewBefore)
	clock.set(at)
	next, err := RenewTLSMaterial(original, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.Reload(next); err != nil {
		t.Fatal(err)
	}
	updated := provider.Info()
	if result := get("/new"); result.err != nil || result.body != "completed" || result.fingerprint != updated.LeafFingerprint {
		t.Fatal("new IP/no-SNI handshake did not select renewed pair", result.err)
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case result := <-active:
		if result.err != nil || result.body != "completed" || result.fingerprint != initial.LeafFingerprint {
			t.Fatal("reload disturbed the old active request", result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("active request did not finish")
	}
	if calls.Load() != 2 {
		t.Fatal("request was replayed or lost")
	}
}

func TestTLSCertificateProviderResumptionChecksCurrentExpiry(t *testing.T) {
	for _, version := range []uint16{tls.VersionTLS12, tls.VersionTLS13} {
		t.Run(map[uint16]string{tls.VersionTLS12: "TLS12", tls.VersionTLS13: "TLS13"}[version], func(t *testing.T) {
			material := tlsMaterialFixture(t)
			info, _ := ValidateTLSMaterial(material, testNow())
			clock := &tlsProviderTestClock{}
			clientTime := info.LeafNotAfter.Add(-time.Minute)
			clock.set(clientTime)
			provider, err := NewTLSCertificateProvider(material, clock.now)
			if err != nil {
				t.Fatal(err)
			}
			next, err := RenewTLSMaterial(material, clientTime, nil)
			if err != nil {
				t.Fatal(err)
			}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			serverConfig := provider.TLSConfig()
			serverConfig.Time = clock.now
			var calls atomic.Int64
			server := &http.Server{ReadHeaderTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0),
				Handler: http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
					calls.Add(1)
					_, _ = out.Write([]byte("completed"))
				})}
			done := make(chan error, 1)
			go func() { done <- server.Serve(tls.NewListener(listener, serverConfig)) }()
			t.Cleanup(func() {
				_ = server.Close()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Error("fixture did not stop")
				}
			})
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM(material.caPEM) {
				t.Fatal("fixture CA")
			}
			transport := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots,
				MinVersion: version, MaxVersion: version, Time: func() time.Time { return clientTime },
				ClientSessionCache: tls.NewLRUClientSessionCache(2)}}
			t.Cleanup(transport.CloseIdleConnections)
			client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
			get := func() (*http.Response, error) {
				response, err := client.Get("https://" + listener.Addr().String())
				if err != nil {
					return nil, err
				}
				_, err = io.Copy(io.Discard, response.Body)
				_ = response.Body.Close()
				return response, err
			}
			first, err := get()
			if err != nil || first.TLS == nil || first.TLS.DidResume {
				t.Fatal("initial verified handshake", err)
			}
			second, err := get()
			if err != nil || second.TLS == nil || !second.TLS.DidResume {
				t.Fatal("valid session did not resume", err)
			}
			clock.set(info.LeafNotAfter.Add(time.Minute))
			if _, err := get(); err == nil || calls.Load() != 2 {
				t.Fatal("expired resumed handshake reached handler")
			}
			if err := provider.Reload(next); err != nil {
				t.Fatal(err)
			}
			// The failed handshake may evict the old ticket. Obtain a fresh one,
			// then prove resumption still works under the unchanged trust anchor.
			if _, err := get(); err != nil {
				t.Fatal("renewed current leaf unavailable", err)
			}
			resumed, err := get()
			if err != nil || resumed.TLS == nil || !resumed.TLS.DidResume || calls.Load() != 4 {
				t.Fatal("renewal disabled resumption", err)
			}
			clock.set(provider.Info().CANotAfter)
			if err := serverConfig.VerifyConnection(tls.ConnectionState{DidResume: true}); err != ErrTLSMaterial {
				t.Fatal("expired root accepted", err)
			}
		})
	}
}
