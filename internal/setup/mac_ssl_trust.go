package setup

import (
	"context"
	"time"
)

// MacTrustRule is a projection produced by a trusted Security.framework
// boundary. Unsupported keys/values must set OtherConstraints; absence of that
// flag is not permission to discard native settings during projection.
type MacTrustRule struct {
	Policy           string `json:"policy"`
	Server           bool   `json:"server"`
	Hostname         string `json:"hostname"`
	Result           string `json:"result"`
	ApplicationBound bool   `json:"application_bound"`
	KeyUsageBound    bool   `json:"key_usage_bound"`
	AllowedError     bool   `json:"allowed_error"`
	OtherConstraints bool   `json:"other_constraints"`
}

// MacTrustObservation contains only target-local native facts. Native identity
// and canonical settings hashes must come from observed persistent references
// / modification metadata, not be synthesised from desired settings. Existing
// broad/unsupported records remain observable but never qualify as NarrowSSL.
// ForeignDomainRecord covers settings for this exact certificate in another
// trust domain; it does not describe unrelated certificates.
type MacTrustObservation struct {
	Fingerprint         string         `json:"fingerprint"`
	UserID              int            `json:"user_id"`
	Domain              string         `json:"domain"`
	Proof               TrustProof     `json:"proof"`
	Rules               []MacTrustRule `json:"rules"`
	ForeignDomainRecord bool           `json:"foreign_domain_record"`
	SystemSSLVerified   bool           `json:"system_ssl_verified"`
}

// MacSSLTrustNative is a trusted native capability, not JSON plan execution.
// Observe must project every native constraint, verify the exact certificate
// and evaluate system SSL without explicit anchors/allowed-error overrides.
// AuthorizeAndApplySSL must obtain OS authorisation without reading a password,
// check target/approval validity, compare the native before state immediately
// before invoking its write API, set ONLY user-domain
// SSL server trust for 127.0.0.1, preserve unrelated settings, and never retry.
// macOS has no atomic compare-and-set across an OS authorisation prompt: the
// separately approved workflow forbids concurrent edits to this exact
// certificate during the prompt and checks before/after states. It never
// claims to lock Keychain against other apps. Unknown outcomes are not replayed.
// The native binding uses Security.framework, not a shell command.
type MacSSLTrustNative interface {
	Observe(context.Context, TrustTarget) (MacTrustObservation, error)
	AuthorizeAndApplySSL(context.Context, TrustTarget, TrustProof, TrustConsent) (MacTrustObservation, error)
}

// MacSSLTrustAdapter validates native evidence independently of a successful
// import/write response. Setup IPC may not supply a native implementation or
// approve itself merely by deserialising TrustConsent.
type MacSSLTrustAdapter struct {
	target  TrustTarget
	consent TrustConsent
	clock   func() time.Time
	native  MacSSLTrustNative
}

var _ TrustEffectAdapter = (*MacSSLTrustAdapter)(nil)

func NewMacSSLTrustAdapter(platform Platform, target TrustTarget, consent TrustConsent,
	clock func() time.Time, native MacSSLTrustNative) (*MacSSLTrustAdapter, error) {
	if platform.Validate() != nil || target.Validate() != nil || target.UserID != platform.UserID || clock == nil || native == nil {
		return nil, ErrInvalidModel
	}
	now := clock()
	if !timestamp(now) || consent.Target != target || !consent.valid(now) {
		return nil, ErrTrustConsent
	}
	return &MacSSLTrustAdapter{target: target, consent: consent, clock: clock, native: native}, nil
}

func (adapter *MacSSLTrustAdapter) Target() TrustTarget {
	if adapter == nil {
		return TrustTarget{}
	}
	return adapter.target
}

func (adapter *MacSSLTrustAdapter) Observe(ctx context.Context) (TrustProof, error) {
	if adapter == nil || adapter.native == nil || ctx == nil || ctx.Err() != nil {
		return TrustProof{}, ErrTrustUnavailable
	}
	observation, err := adapter.native.Observe(ctx, adapter.target)
	if err != nil || ctx.Err() != nil {
		return TrustProof{}, ErrTrustUnavailable
	}
	return macSSLTrustProof(adapter.target, observation)
}

// Package-private read-only projection used by resource ownership publication.
// Other trusted adapters retain their ordinary observer; only the local native
// adapter has a lock-aware capability. No cached proof or write is substituted.
func (adapter *MacSSLTrustAdapter) observeTrustOwnership(ctx context.Context, state *PrivateState) (TrustProof, error) {
	if adapter == nil || adapter.native == nil || ctx == nil || ctx.Err() != nil || state == nil {
		return TrustProof{}, ErrTrustUnavailable
	}
	native, ok := adapter.native.(*LocalMacSSLTrustNative)
	if !ok {
		return adapter.Observe(ctx)
	}
	observation, err := native.observeTrustOwnership(ctx, adapter.target, state)
	if err != nil || ctx.Err() != nil {
		return TrustProof{}, ErrTrustUnavailable
	}
	return macSSLTrustProof(adapter.target, observation)
}

func (adapter *MacSSLTrustAdapter) ApplySSL(ctx context.Context, before TrustProof) (TrustProof, error) {
	if adapter == nil || adapter.native == nil || adapter.clock == nil || ctx == nil || ctx.Err() != nil {
		return TrustProof{}, ErrTrustConsent
	}
	now := adapter.clock()
	if !timestamp(now) || adapter.consent.Target != adapter.target || !adapter.consent.valid(now) {
		return TrustProof{}, ErrTrustConsent
	}
	if !before.valid() || before.RecordPresent {
		return TrustProof{}, ErrTrustConflict
	}
	current, err := adapter.Observe(ctx)
	if err != nil {
		return TrustProof{}, err
	}
	if current != before {
		return TrustProof{}, ErrTrustConflict
	}
	// Recheck consent after observation, before native authorisation/dispatch.
	now = adapter.clock()
	if ctx.Err() != nil || !timestamp(now) || !adapter.consent.valid(now) {
		return TrustProof{}, ErrTrustConsent
	}
	observation, err := adapter.native.AuthorizeAndApplySSL(ctx, adapter.target, before, adapter.consent)
	now = adapter.clock()
	if err != nil || ctx.Err() != nil || !timestamp(now) || !adapter.consent.valid(now) {
		return TrustProof{}, ErrTrustOutcome // Native text or partial import is not a receipt.
	}
	after, err := macSSLTrustProof(adapter.target, observation)
	if err != nil || !after.NarrowSSL || before.CertificatePresent && after.CertificateIdentity != before.CertificateIdentity {
		return TrustProof{}, ErrTrustOutcome
	}
	// Independently observe after the native return; a stale/success-shaped reply
	// must not become a committed journal receipt.
	verified, err := adapter.Observe(ctx)
	now = adapter.clock()
	if err != nil || ctx.Err() != nil || verified != after || !timestamp(now) || !adapter.consent.valid(now) {
		return TrustProof{}, ErrTrustOutcome
	}
	return verified, nil
}

func macSSLTrustProof(target TrustTarget, observed MacTrustObservation) (TrustProof, error) {
	if target.Validate() != nil || observed.Fingerprint != target.Fingerprint || observed.UserID != target.UserID || observed.Domain != "user" {
		return TrustProof{}, ErrTrustConflict
	}
	proof := observed.Proof
	// Native callers must supply raw presence/identity/hash facts, not choose the
	// verdict. This prevents a ready=true/import result from bypassing policy checks.
	if proof.NarrowSSL || !proof.valid() || len(observed.Rules) > 16 || !proof.RecordPresent && len(observed.Rules) != 0 ||
		observed.SystemSSLVerified && !proof.CertificatePresent {
		return TrustProof{}, ErrTrustUnavailable
	}
	if observed.ForeignDomainRecord {
		return TrustProof{}, ErrTrustConflict
	}
	if proof.RecordPresent && len(observed.Rules) == 1 {
		rule := observed.Rules[0]
		proof.NarrowSSL = rule.Policy == "ssl" && rule.Server && rule.Hostname == target.Hostname && rule.Result == "trustRoot" &&
			!rule.ApplicationBound && !rule.KeyUsageBound && !rule.AllowedError && !rule.OtherConstraints && observed.SystemSSLVerified
	}
	return proof, nil
}
