package setup

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"time"
)

// This capability observes one exact certificate only. It cannot authorise a
// trust write, remove a certificate or execute an arbitrary helper/action.
type UninstallSSLTrustObserver interface {
	Observe(context.Context, TrustTarget) (MacTrustObservation, error)
}

type UninstallTrustItem struct {
	Path        string    `json:"path"`
	Fingerprint string    `json:"fingerprint"`
	NotAfter    time.Time `json:"not_after"`
	State       string    `json:"state"`
}

// An eligible record is not consent or effect authority. Before any eventual
// removal the workflow must separately approve the exact fingerprint/record,
// journal its intent and reobserve native facts. No removal is wired here.
type UninstallTrustReview struct {
	items    []UninstallTrustItem
	snapshot Snapshot
	journal  FileEffectJournalSnapshot
	target   TrustTarget
	receipt  TrustEffect
	proof    TrustProof // Raw native facts, not a current SSL-readiness verdict.
	derived  bool
}

func (review UninstallTrustReview) Items() []UninstallTrustItem { return slices.Clone(review.items) }
func (UninstallTrustReview) String() string                     { return "uninstall trust review [INTERNAL]" }
func (UninstallTrustReview) GoString() string                   { return "uninstall trust review [INTERNAL]" }
func (review UninstallTrustReview) MarshalJSON() ([]byte, error) {
	return json.Marshal(review.Items())
}

// Caller retains the installation lock. No certificate/private key import,
// authorisation, trust removal, state publication or cleanup takes place.
func ObserveUninstallSSLTrust(ctx context.Context, state *PrivateState, observer UninstallSSLTrustObserver) (UninstallTrustReview, error) {
	var review UninstallTrustReview
	if ctx == nil || ctx.Err() != nil || state == nil {
		return review, ErrSetupApproval
	}
	before, err := state.Load()
	if err != nil {
		return review, err
	}
	review.snapshot = before
	review.items = []UninstallTrustItem{}
	var resource *OwnedResource
	for _, owned := range before.Installation.Resources {
		if owned.Kind == ResourceTrust {
			copy := owned
			resource = &copy
		}
	}
	if resource == nil {
		// Matching desired native settings do not justify discovery/adoption of
		// an unrecorded certificate or a newly created ownership resource.
		review.derived = true
		return review, nil
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return review, err
	}
	loaded, err := store.Load()
	if err != nil || unresolvedUninstallJournal(loaded.Journal) {
		return review, ErrResourceReceipt
	}
	review.journal = loaded
	item := UninstallTrustItem{Path: resource.Stamp.Path, State: "review-required"}
	for _, effect := range loaded.Journal.Trusts {
		if effect.Target.Certificate.Path == resource.Stamp.Path {
			review.receipt = effect // Only the latest recorded target receipt counts.
		}
	}
	if before.Runtime.TLS.AnchorGeneration != 0 {
		state.mu.Lock()
		pair, _, pairErr := readInitialPublication(state.directory, state.platform)
		if pairErr == nil {
			review.receipt, pairErr = selectedAnchorTrustInstallLocked(state, pair)
		}
		state.mu.Unlock()
		if pairErr != nil {
			return review, ErrResourceReceipt
		}
	}
	receipt := review.receipt
	if receipt.Validate() == nil && receipt.Phase == EffectCommitted && receipt.After != nil &&
		receipt.Target.Certificate.Path == before.Runtime.TLS.CA &&
		resource.Stamp == (ResourceStamp{Path: receipt.Target.Certificate.Path, Identity: receipt.After.RecordIdentity, SHA256: receipt.After.RecordSHA256}) {
		item.Fingerprint, item.NotAfter = receipt.Target.Fingerprint, receipt.Target.NotAfter
		// Expiry prevents granting new trust, not inspecting/removing an exact
		// old record. Read historical CA proof without changing install consent
		// or weakening the ordinary current-time TLS/trust validation path.
		target, targetErr := LoadManagedTrustTarget(state.platform, nil, before, receipt.Target.NotBefore)
		if targetErr == nil && target == receipt.Target && observer != nil {
			observed, observeErr := observeUninstallTrust(ctx, observer, target, state)
			proof, proofErr := uninstallSSLRecordProof(target, observed)
			if observeErr == nil && proofErr == nil {
				freshObservation, freshErr := observeUninstallTrust(ctx, observer, target, state)
				freshProof, freshProofErr := uninstallSSLRecordProof(target, freshObservation)
				freshTarget, freshTargetErr := LoadManagedTrustTarget(state.platform, nil, before, receipt.Target.NotBefore)
				if freshErr != nil || freshProofErr != nil || freshTargetErr != nil || freshProof != proof || freshTarget != target {
					return UninstallTrustReview{}, ErrTrustConflict
				}
				review.target, review.proof = target, proof
				expected := *receipt.After
				expected.NarrowSSL = false // Historical readiness is not present readiness.
				switch {
				case !proof.CertificatePresent:
					item.State = "certificate-missing"
				case proof.CertificateIdentity != expected.CertificateIdentity:
					// A reimport/replacement is not this installation's receipt.
				case !proof.RecordPresent:
					item.State = "record-missing"
				case proof == expected:
					item.State = "owned-ssl-record"
				}
			}
		}
	}
	review.items = []UninstallTrustItem{item}
	current, stateErr := state.Load()
	head, journalErr := store.Load()
	if ctx.Err() != nil || stateErr != nil || journalErr != nil || !reflect.DeepEqual(current, before) || !reflect.DeepEqual(head, loaded) {
		return UninstallTrustReview{}, ErrResourceReceipt
	}
	review.derived = true
	return review, nil
}

func observeUninstallTrust(ctx context.Context, observer UninstallSSLTrustObserver, target TrustTarget, state *PrivateState) (MacTrustObservation, error) {
	if native, ok := observer.(*LocalMacSSLTrustNative); ok {
		if native.journal == nil {
			state.mu.Lock()
			defer state.mu.Unlock()
			check := func() error {
				current, err := state.load()
				if err != nil || !reflect.DeepEqual(current, native.snapshot) {
					return ErrResourceReceipt
				}
				return nil
			}
			return native.observeSSLRemovalPublication(ctx, state, native.snapshot, target, check)
		}
		return native.observeTrustOwnership(ctx, target, state) // No recursive installation lock.
	}
	return observer.Observe(ctx, target)
}

// Target-local native settings proof only. SSL evaluation may legitimately
// fail for an expired owned anchor; expiry must not grant or broaden trust.
// Broad, unsupported and foreign-domain settings always require manual review.
func uninstallSSLRecordProof(target TrustTarget, observed MacTrustObservation) (TrustProof, error) {
	if _, err := macSSLTrustProof(target, observed); err != nil {
		return TrustProof{}, err
	}
	proof := observed.Proof
	if proof.RecordPresent {
		if len(observed.Rules) != 1 {
			return TrustProof{}, ErrTrustConflict
		}
		rule := observed.Rules[0]
		if rule.Policy != "ssl" || !rule.Server || rule.Hostname != target.Hostname || rule.Result != "trustRoot" ||
			rule.ApplicationBound || rule.KeyUsageBound || rule.AllowedError || rule.OtherConstraints {
			return TrustProof{}, ErrTrustConflict
		}
	}
	return proof, nil
}
