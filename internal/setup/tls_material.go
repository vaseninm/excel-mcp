package setup

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"time"
)

const TLSLeafValidity = 30 * 24 * time.Hour

var (
	ErrTLSRandom      = errors.New("setup TLS generation failed")
	ErrTLSMaterial    = errors.New("setup TLS material is invalid, missing or expired; repair required")
	ErrTLSPublication = errors.New("setup TLS publication is incomplete; explicit recovery required")
)

// TLSMaterial is opaque to formatting and JSON. Its private-key bytes are
// available only to the private storage implementation in this package, not
// setup reports, command-line arguments, or a generic JSON-plan executor.
type TLSMaterial struct {
	installationID                          string
	caPEM, caKeyPEM, chainPEM, serverKeyPEM []byte
}

func (TLSMaterial) String() string   { return "setup TLS material [PRIVATE KEYS REDACTED]" }
func (TLSMaterial) GoString() string { return "setup TLS material [PRIVATE KEYS REDACTED]" }
func (TLSMaterial) MarshalJSON() ([]byte, error) {
	return []byte(`"setup TLS material [PRIVATE KEYS REDACTED]"`), nil
}

type TLSMaterialInfo struct {
	Version         int       `json:"version"`
	InstallationID  string    `json:"installation_id"`
	CAFingerprint   string    `json:"ca_fingerprint"`
	LeafFingerprint string    `json:"leaf_fingerprint"`
	CANotBefore     time.Time `json:"ca_not_before"`
	CANotAfter      time.Time `json:"ca_not_after"`
	LeafNotBefore   time.Time `json:"leaf_not_before"`
	LeafNotAfter    time.Time `json:"leaf_not_after"`
}

// Serial entropy is injectable for bounded failure fixtures. Key generation
// and certificate signing always use crypto/rand.Reader (Go 1.26 uses its secure
// source irrespective of a supplied ECDSA reader). No test entropy is compiled
// in or selected by environment/IPC flags.
func GenerateTLSMaterial(installationID string, now time.Time, serialEntropy io.Reader) (*TLSMaterial, error) {
	if !identity(installationID) || !timestamp(now) {
		return nil, ErrInvalidModel
	}
	if serialEntropy == nil {
		serialEntropy = rand.Reader
	}
	caSerial, err := tlsSerial(serialEntropy)
	if err != nil {
		return nil, err
	}
	leafSerial, err := tlsSerial(serialEntropy)
	if err != nil || caSerial.Cmp(leafSerial) == 0 {
		return nil, ErrTLSRandom
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, ErrTLSRandom
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, ErrTLSRandom
	}
	before := now.UTC().Truncate(time.Second).Add(-5 * time.Minute)
	caTemplate := &x509.Certificate{SerialNumber: caSerial, Subject: pkix.Name{CommonName: tlsCAName(installationID)},
		NotBefore: before, NotAfter: before.AddDate(1, 0, 0), IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{"localhost"},
		PermittedIPRanges: []*net.IPNet{{IP: net.IPv4(127, 0, 0, 1), Mask: net.CIDRMask(32, 32)}}}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, ErrTLSRandom
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, ErrTLSRandom
	}
	leaf := &x509.Certificate{SerialNumber: leafSerial, Subject: pkix.Name{CommonName: tlsLeafName(installationID)},
		NotBefore: before, NotAfter: before.Add(TLSLeafValidity), BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		return nil, ErrTLSRandom
	}
	caPKCS8, err := x509.MarshalPKCS8PrivateKey(caKey)
	if err != nil {
		return nil, ErrTLSRandom
	}
	leafPKCS8, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		return nil, ErrTLSRandom
	}
	material := &TLSMaterial{installationID: installationID,
		caPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), caKeyPEM: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: caPKCS8}),
		serverKeyPEM: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: leafPKCS8})}
	material.chainPEM = append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}), material.caPEM...)
	if _, err = ValidateTLSMaterial(material, now); err != nil {
		return nil, err
	}
	return material, nil
}

func tlsSerial(source io.Reader) (*big.Int, error) {
	var raw [16]byte
	if _, err := io.ReadFull(source, raw[:]); err != nil {
		return nil, ErrTLSRandom
	}
	raw[0] &= 0x7f
	raw[15] |= 1
	return new(big.Int).SetBytes(raw[:]), nil
}

func tlsCAName(id string) string   { return "Excel MCP CA " + id }
func tlsLeafName(id string) string { return "Excel MCP relay " + id }

func (material *TLSMaterial) files() map[string][]byte {
	return map[string][]byte{"ca.pem": material.caPEM, "ca-key.pem": material.caKeyPEM, "server-chain.pem": material.chainPEM, "server-key.pem": material.serverKeyPEM}
}

func ValidateTLSMaterial(material *TLSMaterial, now time.Time) (TLSMaterialInfo, error) {
	if material == nil || !identity(material.installationID) || !timestamp(now) {
		return TLSMaterialInfo{}, ErrTLSMaterial
	}
	for _, data := range material.files() {
		if len(data) == 0 || len(data) > MaxDocumentBytes {
			return TLSMaterialInfo{}, ErrTLSMaterial
		}
	}
	caDER, ok := tlsSinglePEM(material.caPEM, "CERTIFICATE")
	if !ok {
		return TLSMaterialInfo{}, ErrTLSMaterial
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil || !validManagedTrustCA(ca) || ca.Subject.CommonName != tlsCAName(material.installationID) || !tlsCurrent(ca, now) || !tlsPublicKey(ca.PublicKey) {
		return TLSMaterialInfo{}, ErrTLSMaterial
	}
	first, rest := pem.Decode(material.chainPEM)
	if first == nil || first.Type != "CERTIFICATE" || len(first.Headers) != 0 || !bytes.HasPrefix(bytes.TrimSpace(material.chainPEM), []byte("-----BEGIN CERTIFICATE-----")) {
		return TLSMaterialInfo{}, ErrTLSMaterial
	}
	chainCA, ok := tlsSinglePEM(rest, "CERTIFICATE")
	if !ok || !bytes.Equal(chainCA, caDER) {
		return TLSMaterialInfo{}, ErrTLSMaterial
	}
	leaf, err := x509.ParseCertificate(first.Bytes)
	if err != nil || !validTLSLeaf(leaf, ca, material.installationID, now) || !tlsPublicKey(leaf.PublicKey) ||
		ca.PublicKey.(*ecdsa.PublicKey).Equal(leaf.PublicKey) ||
		!tlsMatchingKey(material.caKeyPEM, ca.PublicKey) || !tlsMatchingKey(material.serverKeyPEM, leaf.PublicKey) {
		return TLSMaterialInfo{}, ErrTLSMaterial
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: now, DNSName: "127.0.0.1", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		return TLSMaterialInfo{}, ErrTLSMaterial
	}
	return TLSMaterialInfo{Version: ModelVersion, InstallationID: material.installationID, CAFingerprint: contentDigest(caDER), LeafFingerprint: contentDigest(first.Bytes),
		CANotBefore: ca.NotBefore.UTC(), CANotAfter: ca.NotAfter.UTC(), LeafNotBefore: leaf.NotBefore.UTC(), LeafNotAfter: leaf.NotAfter.UTC()}, nil
}

func validTLSLeaf(caLeaf, ca *x509.Certificate, id string, now time.Time) bool {
	l := caLeaf
	return l != nil && l.Subject.CommonName == tlsLeafName(id) && !l.IsCA && l.BasicConstraintsValid && l.KeyUsage == x509.KeyUsageDigitalSignature &&
		len(l.ExtKeyUsage) == 1 && l.ExtKeyUsage[0] == x509.ExtKeyUsageServerAuth && len(l.UnknownExtKeyUsage)+len(l.UnhandledCriticalExtensions) == 0 &&
		len(l.IPAddresses) == 1 && l.IPAddresses[0].Equal(net.IPv4(127, 0, 0, 1)) && len(l.DNSNames)+len(l.EmailAddresses)+len(l.URIs) == 0 &&
		len(l.PermittedIPRanges)+len(l.ExcludedIPRanges)+len(l.PermittedDNSDomains)+len(l.ExcludedDNSDomains)+
			len(l.PermittedEmailAddresses)+len(l.ExcludedEmailAddresses)+len(l.PermittedURIDomains)+len(l.ExcludedURIDomains) == 0 &&
		tlsCurrent(l, now) && l.NotAfter.Sub(l.NotBefore) <= TLSLeafValidity && !l.NotBefore.Before(ca.NotBefore) && !l.NotAfter.After(ca.NotAfter) &&
		l.SerialNumber.Sign() > 0 && l.SerialNumber.Cmp(ca.SerialNumber) != 0 && bytes.Equal(l.RawIssuer, ca.RawSubject) && l.CheckSignatureFrom(ca) == nil
}

func tlsCurrent(c *x509.Certificate, now time.Time) bool {
	return !now.Before(c.NotBefore) && now.Before(c.NotAfter) && c.NotAfter.After(c.NotBefore)
}
func tlsPublicKey(key any) bool {
	k, ok := key.(*ecdsa.PublicKey)
	return ok && k.Curve == elliptic.P256() && k.X != nil && k.Y != nil && k.Curve.IsOnCurve(k.X, k.Y)
}
func tlsSinglePEM(data []byte, kind string) ([]byte, bool) {
	block, rest := pem.Decode(data)
	returnValue := block != nil && block.Type == kind && len(block.Headers) == 0 && len(bytes.TrimSpace(rest)) == 0 && bytes.HasPrefix(bytes.TrimSpace(data), []byte("-----BEGIN "+kind+"-----"))
	if !returnValue {
		return nil, false
	}
	return block.Bytes, true
}
func tlsMatchingKey(data []byte, public any) bool {
	der, ok := tlsSinglePEM(data, "PRIVATE KEY")
	if !ok {
		return false
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return false
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	expected, valid := public.(*ecdsa.PublicKey)
	return ok && valid && tlsPublicKey(&key.PublicKey) && key.PublicKey.Equal(expected)
}
