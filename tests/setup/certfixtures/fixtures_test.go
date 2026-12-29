package certfixtures

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) *Bundle {
	t.Helper()
	bundle, err := New(time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return bundle
}

func certificate(t *testing.T, bundle *Bundle, name string) *x509.Certificate {
	t.Helper()
	value, err := x509.ParseCertificate(bundle.files[name+".der"])
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func TestDiagnosticConstraintsAndValidity(t *testing.T) {
	bundle := fixture(t)
	root := certificate(t, bundle, "ca")
	if !root.IsCA || !root.MaxPathLenZero || root.MaxPathLen != 0 || !root.PermittedDNSDomainsCritical {
		t.Fatal("diagnostic CA does not enforce critical names and zero sub-CA depth")
	}
	if len(root.PermittedDNSDomains) != 1 || root.PermittedDNSDomains[0] != "localhost" || len(root.PermittedIPRanges) != 1 || root.PermittedIPRanges[0].String() != "127.0.0.1/32" {
		t.Fatal("diagnostic CA names are broader than the agreed local boundary")
	}
	if root.NotAfter.Sub(root.NotBefore) > validity || bundle.Report.TrustStoreChanged {
		t.Fatal("unexpected validity or trust mutation")
	}
	for _, name := range []string{"loopback", "renewed"} {
		leaf := certificate(t, bundle, name)
		if leaf.NotAfter.Sub(leaf.NotBefore) > validity || len(leaf.DNSNames) != 0 || len(leaf.IPAddresses) != 1 || leaf.IPAddresses[0].String() != "127.0.0.1" {
			t.Fatalf("invalid local leaf properties for %s", name)
		}
		if _, err := tls.X509KeyPair(bundle.files[name+"-chain.pem"], bundle.files[name+"-key.pem"]); err != nil {
			t.Fatalf("leaf key/chain mismatch for %s", name)
		}
	}
}

func TestGoVerifierAcceptsOnlyLocalServerLeaves(t *testing.T) {
	bundle := fixture(t)
	root := certificate(t, bundle, "ca")
	pool := x509.NewCertPool()
	pool.AddCert(root)
	for _, candidate := range []struct {
		name, hostname string
		accepted       bool
	}{
		{"loopback", "127.0.0.1", true},
		{"renewed", "127.0.0.1", true},
		{"external-ip", "203.0.113.10", false},
		{"external-dns", "outside.invalid", false},
		{"wrong-purpose", "127.0.0.1", false},
		{"subca", "127.0.0.1", false},
	} {
		t.Run(candidate.name, func(t *testing.T) {
			intermediates := x509.NewCertPool()
			intermediates.AddCert(certificate(t, bundle, "intermediate"))
			_, err := certificate(t, bundle, candidate.name).Verify(x509.VerifyOptions{
				Roots: pool, Intermediates: intermediates, DNSName: candidate.hostname,
				CurrentTime: root.NotBefore.Add(time.Hour), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			})
			if (err == nil) != candidate.accepted {
				t.Fatalf("accepted=%v, expected=%v", err == nil, candidate.accepted)
			}
		})
	}
	_, err := certificate(t, bundle, "loopback").Verify(x509.VerifyOptions{
		Roots: pool, CurrentTime: root.NotBefore.Add(time.Hour), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
	})
	if err == nil {
		t.Fatal("SSL-only leaf was accepted for code signing")
	}
}

func TestUniqueRootsAndRedactedOutput(t *testing.T) {
	first, second := fixture(t), fixture(t)
	if first.Report.RootSHA256 == second.Report.RootSHA256 {
		t.Fatal("separate diagnostic generations reused a CA")
	}
	public, err := json.Marshal(first.Report)
	if err != nil {
		t.Fatal(err)
	}
	for _, output := range []string{string(public), fmt.Sprintf("%v", first), fmt.Sprintf("%#v", first)} {
		if strings.Contains(output, "BEGIN PRIVATE KEY") || strings.Contains(output, string(first.files["ca-key.pem"])) {
			t.Fatal("diagnostic output exposed a private key")
		}
	}
}

func TestGenerateRequiresInputsAndRejectsRandomFailure(t *testing.T) {
	for _, run := range []func() error{
		func() error { _, err := Generate(time.Time{}, rand.Reader); return err },
		func() error { _, err := Generate(time.Now(), nil); return err },
		func() error { _, err := Generate(time.Now(), bytes.NewReader(nil)); return err },
	} {
		if run() == nil {
			t.Fatal("invalid diagnostic generation succeeded")
		}
	}
}

func TestWriteNewIsPrivateAndNeverOverwrites(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bundle := fixture(t)
	output := filepath.Join(parent, "certificates")
	if err := bundle.WriteNew(output); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Fatal("diagnostic directory permissions are not private")
	}
	for name := range bundle.files {
		path := filepath.Join(output, name)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
			t.Fatalf("diagnostic file %s is not private", name)
		}
	}
	if err := fixture(t).WriteNew(output); err == nil {
		t.Fatal("existing output was overwritten")
	}
	root, err := os.ReadFile(filepath.Join(output, "ca.der"))
	if err != nil || !bytes.Equal(root, bundle.files["ca.der"]) {
		t.Fatal("existing certificate changed")
	}
	if bundle.WriteNew("relative") == nil || bundle.WriteNew(filepath.Join(parent, "missing", "child")) == nil {
		t.Fatal("unsafe diagnostic path was accepted")
	}
}

func TestWriteRejectsSymlinkParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Mac feasibility probe uses Unix symlink rules")
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(parent, alias); err != nil {
		t.Fatal(err)
	}
	if fixture(t).WriteNew(filepath.Join(alias, "certificates")) == nil {
		t.Fatal("symlink parent accepted")
	}
	if _, err := os.Stat(filepath.Join(parent, "certificates")); !os.IsNotExist(err) {
		t.Fatal("symlink target changed")
	}
}
