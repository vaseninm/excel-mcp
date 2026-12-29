package setup

import (
	"crypto/tls"
	"errors"
	"sync/atomic"
	"time"
)

var ErrTLSCertificateReload = errors.New("setup TLS certificate reload refused; repair required")

type tlsCertificateSnapshot struct {
	certificate tls.Certificate
	info        TLSMaterialInfo
}

type tlsCertificateProviderState struct {
	clock                 func() time.Time
	caDigest, caKeyDigest string
	installationID        string
	current               atomic.Pointer[tlsCertificateSnapshot]
}

// TLSCertificateProvider owns immutable parsed pairs. Reload is a validated
// pointer swap, never mutation of a tls.Config or a certificate already used
// by an active handshake/request. Disk publication is a separate boundary.
type TLSCertificateProvider struct{ state *tlsCertificateProviderState }

func (TLSCertificateProvider) String() string   { return "setup TLS provider [PRIVATE KEYS REDACTED]" }
func (TLSCertificateProvider) GoString() string { return "setup TLS provider [PRIVATE KEYS REDACTED]" }
func (TLSCertificateProvider) MarshalJSON() ([]byte, error) {
	return []byte(`"setup TLS provider [PRIVATE KEYS REDACTED]"`), nil
}

func NewTLSCertificateProvider(material *TLSMaterial, clock func() time.Time) (*TLSCertificateProvider, error) {
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	info, err := ValidateTLSMaterial(material, clock())
	if err != nil {
		return nil, err
	}
	certificate, err := tls.X509KeyPair(material.chainPEM, material.serverKeyPEM)
	if err != nil {
		return nil, ErrTLSMaterial
	}
	state := &tlsCertificateProviderState{clock: clock, installationID: info.InstallationID,
		caDigest: contentDigest(material.caPEM), caKeyDigest: contentDigest(material.caKeyPEM)}
	state.current.Store(&tlsCertificateSnapshot{certificate: certificate, info: info})
	return &TLSCertificateProvider{state: state}, nil
}

func (provider *TLSCertificateProvider) Info() TLSMaterialInfo {
	if provider == nil || provider.state == nil {
		return TLSMaterialInfo{}
	}
	return provider.state.current.Load().info
}

// Reload only accepts the same exact anchor/key and a newer validity interval.
// Concurrent stale updates cannot roll the provider back. A failed update
// leaves the previous pair available only while that pair remains valid.
func (provider *TLSCertificateProvider) Reload(material *TLSMaterial) error {
	if provider == nil || provider.state == nil {
		return ErrTLSCertificateReload
	}
	state := provider.state
	info, err := ValidateTLSMaterial(material, state.clock())
	if err != nil || info.InstallationID != state.installationID ||
		contentDigest(material.caPEM) != state.caDigest || contentDigest(material.caKeyPEM) != state.caKeyDigest {
		return ErrTLSCertificateReload
	}
	certificate, err := tls.X509KeyPair(material.chainPEM, material.serverKeyPEM)
	if err != nil {
		return ErrTLSCertificateReload
	}
	next := &tlsCertificateSnapshot{certificate: certificate, info: info}
	for {
		current := state.current.Load()
		if info.LeafFingerprint == current.info.LeafFingerprint {
			return nil
		}
		if info.LeafNotBefore.Before(current.info.LeafNotBefore) || !info.LeafNotAfter.After(current.info.LeafNotAfter) {
			return ErrTLSCertificateReload
		}
		if state.current.CompareAndSwap(current, next) {
			return nil
		}
	}
}

// GetCertificate is used even for IP clients without SNI: Certificates stays
// empty, so crypto/tls never selects a stale static fallback. Returned pairs
// are immutable and must not be edited by callers.
func (provider *TLSCertificateProvider) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: provider.getCertificate,
		// Resumption can skip GetCertificate. VerifyConnection runs for both
		// full and resumed handshakes; existing requests are not interrupted.
		VerifyConnection: func(tls.ConnectionState) error {
			_, err := provider.getCertificate(nil)
			return err
		}}
}

func (provider *TLSCertificateProvider) getCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if provider == nil || provider.state == nil {
		return nil, ErrTLSMaterial
	}
	current := provider.state.current.Load()
	now := provider.state.clock()
	if !timestamp(now) || now.Before(current.info.LeafNotBefore) || now.Before(current.info.CANotBefore) ||
		!now.Before(current.info.LeafNotAfter) || !now.Before(current.info.CANotAfter) {
		return nil, ErrTLSMaterial
	}
	return &current.certificate, nil
}
