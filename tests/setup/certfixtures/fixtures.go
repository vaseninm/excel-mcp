// Package certfixtures creates isolated diagnostic certificates for the Mac
// setup feasibility gate. It is not linked into the production executable and
// never imports certificates or modifies an operating-system trust store.
package certfixtures

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const validity = 30 * 24 * time.Hour

type Report struct {
	Probe             string    `json:"probe"`
	RootCommonName    string    `json:"root_common_name"`
	RootSHA256        string    `json:"root_sha256"`
	NotBefore         time.Time `json:"not_before"`
	NotAfter          time.Time `json:"not_after"`
	TrustStoreChanged bool      `json:"trust_store_changed"`
}

type Bundle struct {
	Report Report
	files  map[string][]byte
}

func (*Bundle) String() string { return "setup diagnostic certificate bundle [PRIVATE KEYS REDACTED]" }
func (*Bundle) GoString() string {
	return "setup diagnostic certificate bundle [PRIVATE KEYS REDACTED]"
}

// Generate produces one loopback leaf, a replacement loopback leaf, and
// deliberately invalid DNS/IP/purpose/sub-CA cases. Even the diagnostic CA
// expires in 30 days; production CA lifecycle remains a separate gated task.
func Generate(now time.Time, random io.Reader) (*Bundle, error) {
	if now.IsZero() || random == nil {
		return nil, errors.New("diagnostic clock and random source are required")
	}
	before := now.UTC().Truncate(time.Second).Add(-5 * time.Minute)
	serial, err := serialNumber(random)
	if err != nil {
		return nil, err
	}
	rootTemplate := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Excel MCP Setup Probe " + serial.Text(16)},
		NotBefore:    before, NotAfter: before.Add(validity),
		IsCA: true, BasicConstraintsValid: true, MaxPathLen: 0, MaxPathLenZero: true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		ExtKeyUsage:                 []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{"localhost"},
		PermittedIPRanges:           []*net.IPNet{{IP: net.IPv4(127, 0, 0, 1), Mask: net.CIDRMask(32, 32)}},
	}
	root, rootKey, rootDER, err := issue(random, rootTemplate, nil, nil)
	if err != nil {
		return nil, err
	}
	rootPEM := certificatePEM(rootDER)
	encodedRootKey, err := privateKeyPEM(rootKey)
	if err != nil {
		return nil, err
	}
	fingerprint := sha256.Sum256(rootDER)
	bundle := &Bundle{
		Report: Report{
			Probe: "excel-mcp-setup-certificate-probe-v1", RootCommonName: root.Subject.CommonName,
			RootSHA256: hex.EncodeToString(fingerprint[:]), NotBefore: root.NotBefore, NotAfter: root.NotAfter,
		},
		files: map[string][]byte{"ca.pem": rootPEM, "ca-key.pem": encodedRootKey, "ca.der": rootDER},
	}
	cases := []struct {
		name string
		ip   net.IP
		dns  string
		use  x509.ExtKeyUsage
	}{
		{"loopback", net.IPv4(127, 0, 0, 1), "", x509.ExtKeyUsageServerAuth},
		{"renewed", net.IPv4(127, 0, 0, 1), "", x509.ExtKeyUsageServerAuth},
		{"external-ip", net.IPv4(203, 0, 113, 10), "", x509.ExtKeyUsageServerAuth},
		{"external-dns", nil, "outside.invalid", x509.ExtKeyUsageServerAuth},
		{"wrong-purpose", net.IPv4(127, 0, 0, 1), "", x509.ExtKeyUsageClientAuth},
	}
	for _, candidate := range cases {
		template, err := leafTemplate(random, before, candidate.name)
		if err != nil {
			return nil, err
		}
		template.ExtKeyUsage = []x509.ExtKeyUsage{candidate.use}
		if candidate.ip != nil {
			template.IPAddresses = []net.IP{candidate.ip}
		}
		if candidate.dns != "" {
			template.DNSNames = []string{candidate.dns}
		}
		_, key, der, err := issue(random, template, root, rootKey)
		if err != nil {
			return nil, err
		}
		bundle.files[candidate.name+".der"] = der
		bundle.files[candidate.name+".pem"] = certificatePEM(der)
		if candidate.name == "loopback" || candidate.name == "renewed" {
			encodedKey, err := privateKeyPEM(key)
			if err != nil {
				return nil, err
			}
			bundle.files[candidate.name+"-key.pem"] = encodedKey
			bundle.files[candidate.name+"-chain.pem"] = append(certificatePEM(der), rootPEM...)
		}
	}
	intermediateTemplate, err := leafTemplate(random, before, "forbidden intermediate")
	if err != nil {
		return nil, err
	}
	intermediateTemplate.IsCA = true
	intermediateTemplate.KeyUsage = x509.KeyUsageCertSign
	intermediateTemplate.MaxPathLenZero = true
	intermediateTemplate.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	intermediate, intermediateKey, intermediateDER, err := issue(random, intermediateTemplate, root, rootKey)
	if err != nil {
		return nil, err
	}
	subLeaf, err := leafTemplate(random, before, "forbidden sub-CA leaf")
	if err != nil {
		return nil, err
	}
	subLeaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	subLeaf.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)}
	_, _, subDER, err := issue(random, subLeaf, intermediate, intermediateKey)
	if err != nil {
		return nil, err
	}
	bundle.files["intermediate.der"] = intermediateDER
	bundle.files["subca.der"] = subDER
	return bundle, nil
}

func serialNumber(random io.Reader) (*big.Int, error) {
	// Fixed-size ReadFull also permits deterministic failure injection in tests.
	var bytes [16]byte
	if _, err := io.ReadFull(random, bytes[:]); err != nil {
		return nil, errors.New("diagnostic random source failed")
	}
	bytes[0] &= 0x7f
	bytes[15] |= 1
	return new(big.Int).SetBytes(bytes[:]), nil
}

func leafTemplate(random io.Reader, before time.Time, name string) (*x509.Certificate, error) {
	serial, err := serialNumber(random)
	if err != nil {
		return nil, err
	}
	return &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "Excel MCP Setup Probe " + name},
		NotBefore: before, NotAfter: before.Add(validity),
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
	}, nil
}

func issue(random io.Reader, template, parent *x509.Certificate, parentKey *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), random)
	if err != nil {
		return nil, nil, nil, errors.New("generate diagnostic certificate key failed")
	}
	if parent == nil {
		parent, parentKey = template, key
	}
	der, err := x509.CreateCertificate(random, template, parent, &key.PublicKey, parentKey)
	if err != nil {
		return nil, nil, nil, errors.New("sign diagnostic certificate failed")
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, errors.New("parse diagnostic certificate failed")
	}
	return certificate, key, der, nil
}

func certificatePEM(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func privateKeyPEM(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, errors.New("encode diagnostic private key failed")
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// WriteNew never overwrites a directory or file. The parent must already exist
// without symlink components; files are private and diagnostics never include
// their contents. Partial output on failure is deliberately retained for review.
func (bundle *Bundle) WriteNew(directory string) error {
	if bundle == nil || !filepath.IsAbs(directory) || filepath.Clean(directory) != directory {
		return errors.New("a new absolute diagnostic directory is required")
	}
	for path := filepath.Dir(directory); ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("diagnostic parent must exist without symlinks")
		}
		if path == filepath.Dir(directory) && info.Mode().Perm()&0o022 != 0 {
			return errors.New("diagnostic parent must not be writable by other users")
		}
		if filepath.Dir(path) == path {
			break
		}
	}
	if err := os.Mkdir(directory, 0o700); err != nil {
		return errors.New("diagnostic output directory already exists or cannot be created")
	}
	names := make([]string, 0, len(bundle.files))
	for name := range bundle.files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		file, err := os.OpenFile(filepath.Join(directory, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return errors.New("create private diagnostic file failed; partial output retained")
		}
		_, writeErr := file.Write(bundle.files[name])
		if writeErr == nil {
			writeErr = file.Sync()
		}
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			return errors.New("write private diagnostic file failed; partial output retained")
		}
	}
	return nil
}

// New generates using the real cryptographic random source, with no trust effects.
func New(now time.Time) (*Bundle, error) { return Generate(now, rand.Reader) }

var _ fmt.Stringer = (*Bundle)(nil)
