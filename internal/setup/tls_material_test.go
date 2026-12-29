package setup

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func tlsMaterialFixture(t *testing.T) *TLSMaterial {
	t.Helper()
	material, err := GenerateTLSMaterial(testRuntime().InstallationID, testNow(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return material
}

func TestTLSMaterialUniqueInstallationCAExactLoopbackProfileAndPrivateRedaction(t *testing.T) {
	first := tlsMaterialFixture(t)
	second := tlsMaterialFixture(t)
	a, err := ValidateTLSMaterial(first, testNow())
	if err != nil {
		t.Fatal(err)
	}
	b, err := ValidateTLSMaterial(second, testNow())
	if err != nil {
		t.Fatal(err)
	}
	if a.CAFingerprint == b.CAFingerprint || a.LeafFingerprint == b.LeafFingerprint || bytes.Equal(first.caKeyPEM, second.caKeyPEM) || bytes.Equal(first.serverKeyPEM, second.serverKeyPEM) {
		t.Fatal("reused cryptographic material")
	}
	if a.LeafNotAfter.Sub(a.LeafNotBefore) != TLSLeafValidity || a.CANotAfter != a.CANotBefore.AddDate(1, 0, 0) || a.LeafNotBefore != testNow().Add(-5*time.Minute) {
		t.Fatal("incorrect validity")
	}
	caDER, _ := tlsSinglePEM(first.caPEM, "CERTIFICATE")
	ca, _ := x509.ParseCertificate(caDER)
	leafPEM, _ := pem.Decode(first.chainPEM)
	leaf, _ := x509.ParseCertificate(leafPEM.Bytes)
	if !validManagedTrustCA(ca) || ca.Subject.CommonName != tlsCAName(a.InstallationID) || leaf.IsCA || len(leaf.IPAddresses) != 1 || !leaf.IPAddresses[0].Equal(net.IPv4(127, 0, 0, 1)) || len(leaf.DNSNames) != 0 {
		t.Fatal("unexpected CA/leaf profile")
	}
	if _, err := tls.X509KeyPair(first.chainPEM, first.serverKeyPEM); err != nil {
		t.Fatal("Go TLS cannot use generated server keypair")
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	for _, hostname := range []string{"127.0.0.1", "localhost", "203.0.113.10", "outside.invalid"} {
		_, err := leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: testNow(), DNSName: hostname, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
		if (hostname == "127.0.0.1") != (err == nil) {
			t.Fatal("unexpected hostname verification", hostname)
		}
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: testNow(), DNSName: "127.0.0.1", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err == nil {
		t.Fatal("non-server purpose accepted")
	}
	for _, value := range []any{first, *first} {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{string(encoded), fmt.Sprintf("%v", value), fmt.Sprintf("%+v", value), fmt.Sprintf("%#v", value)} {
			if !strings.Contains(text, "REDACTED") || strings.Contains(text, "BEGIN PRIVATE KEY") || strings.Contains(text, string(first.caKeyPEM)) || strings.Contains(text, string(first.serverKeyPEM)) {
				t.Fatal("private material formatting leaked")
			}
		}
	}
}

func TestTLSMaterialStrictKeysPEMAndCertificateValidation(t *testing.T) {
	original := tlsMaterialFixture(t)
	other := tlsMaterialFixture(t)
	caDER, _ := tlsSinglePEM(original.caPEM, "CERTIFICATE")
	ca, _ := x509.ParseCertificate(caDER)
	caKeyDER, _ := tlsSinglePEM(original.caKeyPEM, "PRIVATE KEY")
	parsed, _ := x509.ParsePKCS8PrivateKey(caKeyDER)
	caKey := parsed.(*ecdsa.PrivateKey)
	block, _ := pem.Decode(original.chainPEM)
	leaf, _ := x509.ParseCertificate(block.Bytes)
	for _, mode := range []string{"missing CA key", "missing server key", "corrupt CA key", "corrupt server key", "wrong CA key", "wrong server key", "extra key", "key preamble", "extra chain", "wrong chain CA", "wrong installation", "wrong SAN", "extra SAN", "DNS only", "wrong purpose", "too long", "expired", "future", "CA leaf", "same CA key"} {
		t.Run(mode, func(t *testing.T) {
			material := *original
			template := *leaf
			resign := false
			public := leaf.PublicKey
			switch mode {
			case "missing CA key":
				material.caKeyPEM = nil
			case "missing server key":
				material.serverKeyPEM = nil
			case "corrupt CA key":
				material.caKeyPEM = []byte("sensitive invalid CA key")
			case "corrupt server key":
				material.serverKeyPEM = []byte("sensitive invalid server key")
			case "wrong CA key":
				material.caKeyPEM = other.caKeyPEM
			case "wrong server key":
				material.serverKeyPEM = other.serverKeyPEM
			case "extra key":
				material.caKeyPEM = append(append([]byte(nil), original.caKeyPEM...), original.serverKeyPEM...)
			case "key preamble":
				material.caKeyPEM = append([]byte("untrusted preamble\n"), original.caKeyPEM...)
			case "extra chain":
				material.chainPEM = append(append([]byte(nil), original.chainPEM...), original.caPEM...)
			case "wrong chain CA":
				material.chainPEM = append(pem.EncodeToMemory(block), other.caPEM...)
			case "wrong installation":
				material.installationID = "install-v1." + strings.Repeat("e", 32)
			case "wrong SAN":
				template.IPAddresses = []net.IP{net.IPv4(203, 0, 113, 1)}
				resign = true
			case "extra SAN":
				template.IPAddresses = append(append([]net.IP(nil), template.IPAddresses...), net.IPv4(127, 0, 0, 2))
				resign = true
			case "DNS only":
				template.IPAddresses = nil
				template.DNSNames = []string{"localhost"}
				resign = true
			case "wrong purpose":
				template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
				resign = true
			case "too long":
				template.NotAfter = template.NotBefore.Add(TLSLeafValidity + time.Second)
				resign = true
			case "expired":
				template.NotAfter = testNow()
				resign = true
			case "future":
				template.NotBefore = testNow().Add(time.Minute)
				resign = true
			case "CA leaf":
				template.IsCA = true
				template.KeyUsage = x509.KeyUsageCertSign
				resign = true
			case "same CA key":
				public = ca.PublicKey
				material.serverKeyPEM = original.caKeyPEM
				resign = true
			}
			if resign {
				der, err := x509.CreateCertificate(rand.Reader, &template, ca, public, caKey)
				if err != nil {
					t.Fatal(err)
				}
				material.chainPEM = append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), original.caPEM...)
			}
			_, err := ValidateTLSMaterial(&material, testNow())
			if err != ErrTLSMaterial || strings.Contains(err.Error(), "sensitive") {
				t.Fatal("invalid private material accepted/leaked", err)
			}
		})
	}
}

func TestTLSMaterialGenerationFailuresValidityBoundariesAndNoTestEntropy(t *testing.T) {
	for _, source := range []io.Reader{bytes.NewReader(nil), bytes.NewReader(make([]byte, 16)), bytes.NewReader(make([]byte, 32))} {
		if material, err := GenerateTLSMaterial(testRuntime().InstallationID, testNow(), source); err != ErrTLSRandom || material != nil {
			t.Fatal("entropy failure/collision accepted", err)
		}
	}
	if _, err := GenerateTLSMaterial("not-an-installation", testNow(), nil); err != ErrInvalidModel {
		t.Fatal(err)
	}
	material := tlsMaterialFixture(t)
	info, err := ValidateTLSMaterial(material, testNow())
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{info.CANotBefore.Add(-time.Second), info.LeafNotAfter, info.CANotAfter} {
		if _, err := ValidateTLSMaterial(material, at); err != ErrTLSMaterial {
			t.Fatal("expiry/not-before ignored", err)
		}
	}
	if _, err := ValidateTLSMaterial(material, info.LeafNotAfter.Add(-time.Second)); err != nil {
		t.Fatal("last valid second rejected", err)
	}
}

func FuzzTLSInitialPublicationDecode(f *testing.F) {
	f.Add([]byte(`{"version":1,"installation_id":"bad"}`))
	f.Add([]byte(`{"private_key":"do-not-echo"}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		record, err := ReadTLSInitialPublication(bytes.NewReader(data))
		if err == nil && record.Validate() != nil {
			t.Fatal("invalid TLS receipt accepted")
		}
	})
}
