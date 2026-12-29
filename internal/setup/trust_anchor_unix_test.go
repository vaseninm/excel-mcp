//go:build darwin || linux

package setup

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"testing"
	"time"
)

func TestManagedTrustAnchorRejectsBroadExpiredMalformedAndSubstitutedCA(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"valid", "broad DNS", "broad IP", "noncritical", "extra purpose", "sub CA", "external SAN", "expired", "future", "too long", "extra PEM", "key instead", "malformed", "missing"} {
		t.Run(mode, func(t *testing.T) {
			platform, state, snapshot := newState(t)
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
			now := testNow()
			c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fixture-only private CA"}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(30 * 24 * time.Hour),
				IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
				PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{"localhost"}, PermittedIPRanges: []*net.IPNet{{IP: net.IPv4(127, 0, 0, 1), Mask: net.CIDRMask(32, 32)}}}
			switch mode {
			case "broad DNS":
				c.PermittedDNSDomains = nil
			case "broad IP":
				c.PermittedIPRanges[0].Mask = net.CIDRMask(8, 32)
			case "noncritical":
				c.PermittedDNSDomainsCritical = false
			case "extra purpose":
				c.ExtKeyUsage = append(c.ExtKeyUsage, x509.ExtKeyUsageClientAuth)
			case "sub CA":
				c.MaxPathLenZero, c.MaxPathLen = false, 1
			case "external SAN":
				c.DNSNames = []string{"outside.invalid"}
			case "expired":
				c.NotAfter = now
			case "future":
				c.NotBefore = now.Add(time.Hour)
			case "too long":
				c.NotAfter = c.NotBefore.Add(367 * 24 * time.Hour)
			}
			der, err := x509.CreateCertificate(rand.Reader, c, c, &key.PublicKey, key)
			if err != nil {
				t.Fatal(err)
			}
			data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
			switch mode {
			case "extra PEM":
				data = append(data, data...)
			case "key instead":
				data = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
			case "malformed":
				data = []byte("sensitive invalid CA content")
			}
			if err := os.Mkdir(snapshot.Runtime.StateDir+"/tls", 0o700); err != nil {
				t.Fatal(err)
			}
			if mode != "missing" {
				writeFixture(t, snapshot.Runtime.TLS.CA, data)
			}
			target, err := LoadManagedTrustTarget(platform, nil, snapshot, now)
			if mode == "valid" {
				if err != nil || target.Fingerprint != contentDigest(der) || target.Certificate.SHA256 != contentDigest(data) {
					t.Fatal("exact anchor not derived", err)
				}
			} else if err == nil {
				t.Fatal("unsafe CA accepted")
			}
		})
	}
}
