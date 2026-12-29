package setup

import (
	"errors"
	"reflect"
	"time"
)

var (
	ErrTrustConsent     = errors.New("exact installation SSL trust approval is required")
	ErrTrustConflict    = errors.New("installation SSL trust target changed; review required")
	ErrTrustUnavailable = errors.New("installation SSL trust could not be observed")
	ErrTrustOutcome     = errors.New("installation SSL trust outcome is unknown; reconcile before retry")
)

// TrustTarget is a locally derived capability, not an executable JSON plan.
// The private certificate inode/content and DER fingerprint are both bound.
// Neither its subject name nor a keychain import establishes SSL trust.
type TrustTarget struct {
	InstallationID string        `json:"installation_id"`
	Certificate    ResourceStamp `json:"certificate"`
	Fingerprint    string        `json:"fingerprint"`
	UserID         int           `json:"user_id"`
	Domain         string        `json:"domain"`
	Purpose        string        `json:"purpose"`
	Hostname       string        `json:"hostname"`
	NotBefore      time.Time     `json:"not_before"`
	NotAfter       time.Time     `json:"not_after"`
}

func (target TrustTarget) Validate() error {
	if !identity(target.InstallationID) || target.Certificate.Validate() != nil || !digest(target.Fingerprint) || target.UserID <= 0 ||
		target.Domain != "user" || target.Purpose != "ssl" || target.Hostname != "127.0.0.1" ||
		!timestamp(target.NotBefore) || !timestamp(target.NotAfter) || !target.NotAfter.After(target.NotBefore) {
		return ErrInvalidModel
	}
	return nil
}

// Consent is supplied through a trusted owner UI boundary after displaying the
// exact target. Reading this structure from untrusted IPC does not grant consent.
// It deliberately cannot approve a replacement anchor or a different purpose.
type TrustConsent struct {
	Target     TrustTarget `json:"target"`
	ApprovedAt time.Time   `json:"approved_at"`
}

func (consent TrustConsent) valid(now time.Time) bool {
	return consent.Target.Validate() == nil && timestamp(consent.ApprovedAt) && !consent.ApprovedAt.After(now) &&
		!consent.ApprovedAt.Before(consent.Target.NotBefore) && consent.ApprovedAt.Before(consent.Target.NotAfter) &&
		!now.Before(consent.Target.NotBefore) && now.Before(consent.Target.NotAfter)
}

// TrustProof contains only bounded native identities and canonical settings
// digests, never certificate bytes, passwords or raw trust settings. A trusted
// target-bound adapter must verify NarrowSSL against the exact user-domain SSL
// hostname policy and reject additional purposes; it is not an Excel HTTPS test.
type TrustProof struct {
	CertificatePresent  bool   `json:"certificate_present"`
	CertificateIdentity string `json:"certificate_identity"`
	RecordPresent       bool   `json:"record_present"`
	RecordIdentity      string `json:"record_identity"`
	RecordSHA256        string `json:"record_sha256"`
	NarrowSSL           bool   `json:"narrow_ssl"`
}

func (proof TrustProof) valid() bool {
	if proof.CertificatePresent != (proof.CertificateIdentity != "") || proof.CertificatePresent && !safeLabel(proof.CertificateIdentity) {
		return false
	}
	if proof.RecordPresent {
		if !proof.CertificatePresent || !safeLabel(proof.RecordIdentity) || !digest(proof.RecordSHA256) {
			return false
		}
	} else if proof.RecordIdentity != "" || proof.RecordSHA256 != "" || proof.NarrowSSL {
		return false
	}
	return true
}

type TrustEffect struct {
	ID            string       `json:"id"`
	Generation    uint64       `json:"generation"`
	RuntimeSHA256 string       `json:"runtime_sha256"`
	Target        TrustTarget  `json:"target"`
	Consent       TrustConsent `json:"consent"`
	Before        TrustProof   `json:"before"`
	After         *TrustProof  `json:"after,omitempty"`
	Phase         EffectPhase  `json:"phase"`
	CreatedAt     time.Time    `json:"created_at"`
	UpdatedAt     time.Time    `json:"updated_at"`
}

func (effect TrustEffect) Validate() error {
	if !effectIdentity(effect.ID) || effect.Generation == 0 || !digest(effect.RuntimeSHA256) || effect.Target.Validate() != nil ||
		effect.Consent.Target != effect.Target || !effect.Consent.valid(effect.CreatedAt) || !effect.Before.valid() || effect.Before.RecordPresent ||
		!timestamp(effect.CreatedAt) || !timestamp(effect.UpdatedAt) || effect.UpdatedAt.Before(effect.CreatedAt) {
		return ErrInvalidModel
	}
	if effect.After != nil && (!effect.After.valid() || !effect.After.NarrowSSL ||
		(effect.Before.CertificatePresent && effect.After.CertificateIdentity != effect.Before.CertificateIdentity)) {
		return ErrInvalidModel
	}
	switch effect.Phase {
	case EffectCommitted:
		if effect.After == nil {
			return ErrInvalidModel
		}
	case EffectIntent, EffectUnknown, EffectNotApplied:
		if effect.After != nil {
			return ErrInvalidModel
		}
	case EffectConflict: // Keep the previously verified receipt, even after an external edit.
	default:
		return ErrInvalidModel
	}
	return nil
}

func validTrustAdvance(old, current TrustEffect) bool {
	if old.Validate() != nil || current.Validate() != nil || current.UpdatedAt.Before(old.UpdatedAt) || old.Phase == EffectNotApplied {
		return false
	}
	a, b := old, current
	a.Phase, b.Phase = "", ""
	a.After, b.After = nil, nil
	a.UpdatedAt, b.UpdatedAt = old.CreatedAt, old.CreatedAt
	if !reflect.DeepEqual(a, b) || old.Phase != EffectIntent && current.Phase == EffectIntent {
		return false
	}
	if old.After != nil && (!reflect.DeepEqual(old.After, current.After) || current.Phase != EffectCommitted && current.Phase != EffectConflict) {
		return false
	}
	return old.After != nil || current.After == nil || current.Phase == EffectCommitted
}

func pendingTrust(effect TrustEffect) bool {
	return effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict
}

// Pure observation-only reconciliation. Even identical desired settings cannot
// prove who changed native trust after a lost receipt. Current absence likewise
// does not prove that a native operation was never dispatched. Never replay.
func ReconcileTrustEffect(effect TrustEffect, current TrustProof, now time.Time) (FileEffectDecision, error) {
	if effect.Validate() != nil || !current.valid() || !timestamp(now) || now.Before(effect.UpdatedAt) {
		return FileEffectDecision{}, ErrInvalidModel
	}
	if effect.After != nil {
		if current == *effect.After {
			return FileEffectDecision{Phase: EffectCommitted}, nil
		}
		return FileEffectDecision{Phase: EffectConflict}, nil
	}
	if current == effect.Before {
		return FileEffectDecision{Phase: EffectNotApplied}, nil
	}
	if effect.Before.CertificatePresent && current.CertificateIdentity != effect.Before.CertificateIdentity {
		return FileEffectDecision{Phase: EffectConflict}, nil
	}
	if current.NarrowSSL || !effect.Before.CertificatePresent && current.CertificatePresent && !current.RecordPresent {
		return FileEffectDecision{Phase: EffectUnknown}, nil
	}
	return FileEffectDecision{Phase: EffectConflict}, nil
}
