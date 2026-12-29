package setup

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type tlsProviderTestClock struct{ nanos atomic.Int64 }

func (clock *tlsProviderTestClock) now() time.Time   { return time.Unix(0, clock.nanos.Load()).UTC() }
func (clock *tlsProviderTestClock) set(at time.Time) { clock.nanos.Store(at.UnixNano()) }

func TestTLSCertificateProviderReloadRejectsForeignCorruptStaleAndExpiredMaterial(t *testing.T) {
	original := tlsMaterialFixture(t)
	initial, _ := ValidateTLSMaterial(original, testNow())
	clock := &tlsProviderTestClock{}
	clock.set(testNow())
	provider, err := NewTLSCertificateProvider(original, clock.now)
	if err != nil {
		t.Fatal(err)
	}
	config := provider.TLSConfig()
	if len(config.Certificates) != 0 || config.GetCertificate == nil || config.MinVersion != tls.VersionTLS12 {
		t.Fatal("static certificate fallback or insecure TLS config")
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
	updated, _ := ValidateTLSMaterial(next, at)
	if provider.Info() != updated || provider.Reload(next) != nil {
		t.Fatal("new pair not installed/idempotent")
	}
	corrupt := *next
	corrupt.serverKeyPEM = []byte("private invalid key must not escape")
	for _, candidate := range []*TLSMaterial{nil, original, &corrupt, tlsMaterialFixture(t)} {
		if err := provider.Reload(candidate); err != ErrTLSCertificateReload || provider.Info() != updated {
			t.Fatal("failed reload replaced current pair or leaked", err)
		}
	}
	cert, err := config.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil || contentDigest(cert.Certificate[0]) != updated.LeafFingerprint {
		t.Fatal("non-SNI callback did not select current pair", err)
	}
	clock.set(updated.LeafNotAfter)
	if cert, err := config.GetCertificate(&tls.ClientHelloInfo{}); cert != nil || err != ErrTLSMaterial {
		t.Fatal("expired pair was served after failed renewal", err)
	}
	for _, value := range []any{provider, *provider} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, output := range []string{string(raw), fmt.Sprintf("%v", value), fmt.Sprintf("%+v", value), fmt.Sprintf("%#v", value)} {
			if !strings.Contains(output, "REDACTED") || strings.Contains(output, "BEGIN PRIVATE KEY") ||
				strings.Contains(output, string(next.serverKeyPEM)) || strings.Contains(output, string(next.caKeyPEM)) {
				t.Fatal("provider formatting leaked")
			}
		}
	}
}

func TestTLSCertificateProviderConcurrentReloadAndReaders(t *testing.T) {
	original := tlsMaterialFixture(t)
	initial, _ := ValidateTLSMaterial(original, testNow())
	at := initial.LeafNotAfter.Add(-TLSLeafRenewBefore)
	provider, err := NewTLSCertificateProvider(original, func() time.Time { return at })
	if err != nil {
		t.Fatal(err)
	}
	next, err := RenewTLSMaterial(original, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	updated, _ := ValidateTLSMaterial(next, at)
	config := provider.TLSConfig()
	var workers sync.WaitGroup
	for i := 0; i < 20; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for j := 0; j < 20; j++ {
				if err := provider.Reload(next); err != nil {
					t.Error("concurrent reload", err)
				}
				cert, err := config.GetCertificate(&tls.ClientHelloInfo{})
				if err != nil {
					t.Error("concurrent reader", err)
					return
				}
				fingerprint := contentDigest(cert.Certificate[0])
				if fingerprint != initial.LeafFingerprint && fingerprint != updated.LeafFingerprint {
					t.Error("reader saw an unverified pair")
				}
			}
		}()
	}
	workers.Wait()
	if provider.Info() != updated {
		t.Fatal("provider rolled back")
	}
}

func TestTLSCertificateProviderInvalidConstructionAndZeroValueFailClosed(t *testing.T) {
	if provider, err := NewTLSCertificateProvider(nil, testNow); provider != nil || err != ErrTLSMaterial {
		t.Fatal("missing material accepted", err)
	}
	var zero TLSCertificateProvider
	for _, provider := range []*TLSCertificateProvider{nil, &zero} {
		if err := provider.Reload(nil); err != ErrTLSCertificateReload {
			t.Fatal(err)
		}
		if certificate, err := provider.TLSConfig().GetCertificate(nil); certificate != nil || err != ErrTLSMaterial {
			t.Fatal("zero-value provider served a certificate", err)
		}
		if err := provider.TLSConfig().VerifyConnection(tls.ConnectionState{DidResume: true}); err != ErrTLSMaterial {
			t.Fatal("zero-value provider accepted resumed handshake", err)
		}
	}
}

func TestTLSCertificateProviderDefaultUTCClock(t *testing.T) {
	now := time.Now().UTC()
	original, err := GenerateTLSMaterial(testRuntime().InstallationID, now.Add(-25*24*time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := NewTLSCertificateProvider(original, nil)
	if err != nil {
		t.Fatal("default constructor refused currently valid material", err)
	}
	if _, err := provider.TLSConfig().GetCertificate(nil); err != nil {
		t.Fatal(err)
	}
	next, err := RenewTLSMaterial(original, now, nil)
	if err != nil || provider.Reload(next) != nil {
		t.Fatal("default clock reload failed", err)
	}
	if err := provider.TLSConfig().VerifyConnection(tls.ConnectionState{DidResume: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewTLSCertificateProvider(next, func() time.Time { return now.In(time.FixedZone("non-UTC", 3600)) }); err != ErrTLSMaterial {
		t.Fatal("explicit invalid clock policy was relaxed", err)
	}
}

func TestTLSCertificateProviderHandshakeClockPolicy(t *testing.T) {
	material := tlsMaterialFixture(t)
	info, _ := ValidateTLSMaterial(material, testNow())
	clock := &tlsProviderTestClock{}
	clock.set(testNow())
	provider, err := NewTLSCertificateProvider(material, clock.now)
	if err != nil {
		t.Fatal(err)
	}
	config := provider.TLSConfig()
	for _, at := range []time.Time{time.Time{}, info.LeafNotBefore.Add(-time.Second), info.CANotBefore.Add(-time.Second), info.LeafNotAfter, info.CANotAfter} {
		clock.set(at)
		for _, resumed := range []bool{false, true} {
			if err := config.VerifyConnection(tls.ConnectionState{DidResume: resumed}); err != ErrTLSMaterial {
				t.Fatal("invalid server time accepted", resumed, err)
			}
		}
	}
	clock.set(testNow())
	if err := config.VerifyConnection(tls.ConnectionState{DidResume: true}); err != nil {
		t.Fatal(err)
	}
}
