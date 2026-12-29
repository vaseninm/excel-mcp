package setup

import (
	"context"
	"reflect"
	"time"
)

// The default status capability can only observe the exact discovered installation.
// It neither creates trust nor converts native evidence into an ownership receipt.
type localDiagnosticSSLTrust struct {
	platform Platform
	backend  StateBackend
	snapshot Snapshot
	clock    func() time.Time
	observe  func(context.Context, TrustTarget) (MacTrustObservation, error)
}

func (probe localDiagnosticSSLTrust) current(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || probe.clock == nil {
		return ErrDiagnostic
	}
	state, err := OpenPrivateState(probe.platform, probe.backend, false)
	if err != nil {
		return ErrDiagnostic
	}
	current, err := state.Load()
	closeErr := state.Close()
	if err != nil || closeErr != nil || !reflect.DeepEqual(current, probe.snapshot) || ctx.Err() != nil {
		return ErrDiagnostic
	}
	return nil
}

func (probe localDiagnosticSSLTrust) ObserveSSLTrust(ctx context.Context, expected RuntimeConfig, fingerprint string) (SSLTrustObservation, error) {
	if expected != probe.snapshot.Runtime || !digest(fingerprint) || probe.current(ctx) != nil {
		return SSLTrustObservation{}, ErrDiagnostic
	}
	target, err := LoadManagedTrustTarget(probe.platform, probe.backend, probe.snapshot, probe.clock())
	if err != nil || target.Fingerprint != fingerprint {
		return SSLTrustObservation{}, ErrDiagnostic
	}
	observe := probe.observe
	if observe == nil {
		native, err := NewLocalMacSSLTrustNative(probe.platform, probe.snapshot, target)
		if err != nil {
			return SSLTrustObservation{}, ErrDiagnostic
		}
		observe = native.Observe // No apply/remove capability is exposed to status.
	}
	observed, err := observe(ctx, target)
	if err != nil || probe.current(ctx) != nil {
		return SSLTrustObservation{}, ErrDiagnostic
	}
	proof, err := macSSLTrustProof(target, observed)
	fresh, targetErr := LoadManagedTrustTarget(probe.platform, probe.backend, probe.snapshot, probe.clock())
	if err != nil || targetErr != nil || fresh != target || ctx.Err() != nil {
		return SSLTrustObservation{}, ErrDiagnostic
	}
	return SSLTrustObservation{Fingerprint: target.Fingerprint, Imported: proof.CertificatePresent,
		Evaluated: observed.SystemSSLVerified, Trusted: proof.NarrowSSL}, nil
}
