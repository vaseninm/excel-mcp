package setup

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"net"
	"time"
)

const TLSLeafRenewBefore = 5 * 24 * time.Hour

// TLSLeafRenewalDue accepts an expired server leaf only as a verified renewal
// source under its still-current original CA. Ordinary validation/loading
// continues to reject that leaf for serving. Future/corrupt/missing material
// and expired anchors are never repaired by generating another CA or keyring.
func TLSLeafRenewalDue(material *TLSMaterial, now time.Time) (TLSMaterialInfo, bool, error) {
	if material == nil || !timestamp(now) || len(material.chainPEM) > MaxDocumentBytes {
		return TLSMaterialInfo{}, false, ErrTLSMaterial
	}
	block, _ := pem.Decode(material.chainPEM)
	if block == nil {
		return TLSMaterialInfo{}, false, ErrTLSMaterial
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return TLSMaterialInfo{}, false, ErrTLSMaterial
	}
	verifyAt := now
	if !now.Before(leaf.NotAfter) {
		verifyAt = leaf.NotBefore
	}
	info, err := ValidateTLSMaterial(material, verifyAt)
	if err != nil || now.Before(info.LeafNotBefore) || now.Before(info.CANotBefore) || !now.Before(info.CANotAfter) {
		return TLSMaterialInfo{}, false, ErrTLSMaterial
	}
	return info, !now.Before(info.LeafNotAfter.Add(-TLSLeafRenewBefore)), nil
}

// RenewTLSMaterial is a pure material operation: no filesystem, trust, auth,
// workbook, service or config mutation. A healthy leaf is reused without
// reading entropy. Persistence/reconciliation owns publication separately.
func RenewTLSMaterial(material *TLSMaterial, now time.Time, serialEntropy io.Reader) (*TLSMaterial, error) {
	info, due, err := TLSLeafRenewalDue(material, now)
	if err != nil {
		return nil, err
	}
	if !due {
		return material, nil
	}
	before := now.UTC().Truncate(time.Second).Add(-5 * time.Minute)
	after := before.Add(TLSLeafValidity)
	if after.After(info.CANotAfter) {
		after = info.CANotAfter
	}
	// Do not repeatedly reissue equivalent root-limited leaves. Extending or
	// replacing the anchor is a distinct repair requiring fresh trust consent.
	if !after.After(info.LeafNotAfter) {
		return nil, ErrTLSMaterial
	}
	if serialEntropy == nil {
		serialEntropy = rand.Reader
	}
	serial, err := tlsSerial(serialEntropy)
	if err != nil {
		return nil, err
	}
	caDER, _ := tlsSinglePEM(material.caPEM, "CERTIFICATE")
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, ErrTLSMaterial
	}
	oldBlock, _ := pem.Decode(material.chainPEM)
	oldLeaf, err := x509.ParseCertificate(oldBlock.Bytes)
	if err != nil || serial.Cmp(ca.SerialNumber) == 0 || serial.Cmp(oldLeaf.SerialNumber) == 0 {
		return nil, ErrTLSRandom
	}
	keyDER, _ := tlsSinglePEM(material.caKeyPEM, "PRIVATE KEY")
	parsed, err := x509.ParsePKCS8PrivateKey(keyDER)
	if err != nil {
		return nil, ErrTLSMaterial
	}
	caKey, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, ErrTLSMaterial
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, ErrTLSRandom
	}
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: tlsLeafName(material.installationID)},
		NotBefore: before, NotAfter: after, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		return nil, ErrTLSRandom
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		return nil, ErrTLSRandom
	}
	next := &TLSMaterial{installationID: material.installationID,
		caPEM: bytes.Clone(material.caPEM), caKeyPEM: bytes.Clone(material.caKeyPEM),
		serverKeyPEM: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})}
	next.chainPEM = append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), next.caPEM...)
	if _, err := ValidateTLSMaterial(next, now); err != nil {
		return nil, err
	}
	return next, nil
}
