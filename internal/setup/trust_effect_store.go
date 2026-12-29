package setup

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"net"
	"path"
	"reflect"
	"time"
)

// LoadManagedTrustTarget reads only the fixed private public-CA file. It creates
// nothing, does not read a private key and never opens or changes Keychain.
func LoadManagedTrustTarget(platform Platform, backend StateBackend, snapshot Snapshot, now time.Time) (TrustTarget, error) {
	if snapshot.Runtime.ValidatePlatform(platform) != nil || !timestamp(now) {
		return TrustTarget{}, ErrInvalidModel
	}
	if backend == nil {
		backend = LocalStateBackend{}
	}
	directory, err := backend.OpenPrivateDirectory(path.Dir(snapshot.Runtime.TLS.CA), platform.UserID, false)
	if err != nil {
		return TrustTarget{}, err
	}
	defer directory.Close()
	stored, err := readPrivateTrustCA(directory)
	if err != nil {
		return TrustTarget{}, err
	}
	block, rest := pem.Decode(stored.Data)
	if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return TrustTarget{}, ErrStateCorrupt
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !validManagedTrustCA(certificate) || now.Before(certificate.NotBefore) || !now.Before(certificate.NotAfter) {
		return TrustTarget{}, ErrStateCorrupt
	}
	target := TrustTarget{InstallationID: snapshot.Runtime.InstallationID,
		Certificate: ResourceStamp{Path: snapshot.Runtime.TLS.CA, Identity: stored.Stamp.Identity, SHA256: stored.Stamp.SHA256},
		Fingerprint: contentDigest(certificate.Raw), UserID: platform.UserID, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1",
		NotBefore: certificate.NotBefore.UTC(), NotAfter: certificate.NotAfter.UTC()}
	if target.Validate() != nil {
		return TrustTarget{}, ErrStateCorrupt
	}
	return target, nil
}

func validManagedTrustCA(c *x509.Certificate) bool {
	if c == nil || !c.IsCA || !c.BasicConstraintsValid || !c.MaxPathLenZero || c.MaxPathLen != 0 ||
		c.KeyUsage != x509.KeyUsageCertSign|x509.KeyUsageCRLSign || len(c.ExtKeyUsage) != 1 || c.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth ||
		len(c.UnknownExtKeyUsage) != 0 || len(c.UnhandledCriticalExtensions) != 0 || !c.PermittedDNSDomainsCritical ||
		len(c.DNSNames)+len(c.IPAddresses)+len(c.EmailAddresses)+len(c.URIs) != 0 ||
		len(c.PermittedDNSDomains) != 1 || c.PermittedDNSDomains[0] != "localhost" || len(c.PermittedIPRanges) != 1 ||
		len(c.ExcludedIPRanges)+len(c.ExcludedDNSDomains)+len(c.PermittedEmailAddresses)+len(c.ExcludedEmailAddresses)+
			len(c.PermittedURIDomains)+len(c.ExcludedURIDomains) != 0 ||
		!c.NotAfter.After(c.NotBefore) || c.NotAfter.Sub(c.NotBefore) > 366*24*time.Hour ||
		!bytes.Equal(c.RawIssuer, c.RawSubject) || c.CheckSignatureFrom(c) != nil {
		return false
	}
	allowed := c.PermittedIPRanges[0]
	ones, bits := allowed.Mask.Size()
	return bits == 32 && ones == 32 && allowed.IP.Equal(net.IPv4(127, 0, 0, 1))
}

// Like the service journal, release the installation lock between operations.
// The pending durable intent blocks another master, without holding a lock
// while an OS authorisation prompt or trust observation is in flight.
type PrivateTrustEffectJournal struct {
	base   *PrivateServiceEffectJournal
	target TrustTarget
}

func NewPrivateTrustEffectJournal(platform Platform, backend StateBackend, expected Snapshot, target TrustTarget) (*PrivateTrustEffectJournal, error) {
	if target.Validate() != nil || !trustTargetBound(target, expected.Runtime, platform) {
		return nil, ErrInvalidModel
	}
	base, err := NewPrivateServiceEffectJournal(platform, backend, expected)
	if err != nil {
		return nil, err
	}
	access := &PrivateTrustEffectJournal{base: base, target: target}
	state, err := access.open()
	if err != nil {
		return nil, err
	}
	if err = state.Close(); err != nil {
		return nil, err
	}
	return access, nil
}

func (access *PrivateTrustEffectJournal) Target() TrustTarget {
	if access == nil {
		return TrustTarget{}
	}
	return access.target
}

func (access *PrivateTrustEffectJournal) Snapshot() (Snapshot, error) {
	state, err := access.open()
	if err != nil {
		return Snapshot{}, err
	}
	defer state.Close()
	return state.Load()
}

func (access *PrivateTrustEffectJournal) open() (*PrivateState, error) {
	if access == nil || access.base == nil {
		return nil, ErrStateClosed
	}
	state, err := access.base.open()
	if err != nil {
		return nil, err
	}
	// Expiry is not corruption during read-only recovery. Apply checks real time;
	// historical records still need to be inspectable after anchor expiry.
	current, err := LoadManagedTrustTarget(access.base.platform, access.base.backend, access.base.expected, access.target.NotBefore)
	if err != nil || current != access.target {
		_ = state.Close()
		if err != nil {
			return nil, err
		}
		return nil, ErrTrustConflict
	}
	return state, nil
}

func (access *PrivateTrustEffectJournal) Load() (FileEffectJournalSnapshot, error) {
	state, err := access.open()
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	defer state.Close()
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	return store.Load()
}

func (access *PrivateTrustEffectJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	state, err := access.open()
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	defer state.Close()
	// Any newly appended trust operation must use the exact loaded anchor, not
	// merely a syntactically valid replacement fingerprint from an IPC plan.
	oldCount := 0
	if before != nil {
		oldCount = len(before.Journal.Trusts)
	}
	for _, effect := range next.Trusts[min(oldCount, len(next.Trusts)):] {
		if !reflect.DeepEqual(effect.Target, access.target) {
			return FileEffectJournalSnapshot{}, ErrInvalidModel
		}
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	return store.Publish(before, next)
}

func trustTargetBound(target TrustTarget, runtime RuntimeConfig, platform Platform) bool {
	return target.Validate() == nil && target.InstallationID == runtime.InstallationID && target.Certificate.Path == runtime.TLS.CA && target.UserID == platform.UserID
}

func trustEffectsBound(journal FileEffectJournal, expected RuntimeConfig, platform Platform, history ...map[uint64]string) bool {
	for _, effect := range journal.Trusts {
		bound, valid := effectRuntimeDigest(expected, effect.Generation, history...)
		if !valid || !trustTargetBound(effect.Target, expected, platform) || effect.RuntimeSHA256 != bound {
			return false
		}
	}
	return true
}
