package setup

import (
	"context"
	"errors"
	"io"
	"reflect"
	"sync"
	"time"
)

type sslTrustRemovalDispatch struct {
	mu         sync.Mutex
	consumed   bool
	checkpoint func(string) error // Fixture-only, never public IPC input.
}

type sslTrustRemovalWriter interface {
	removeOwnedSSL(context.Context, *ApprovedSSLTrustRemoval) (MacTrustObservation, error)
}

type SSLTrustRemovalResult struct {
	IntentRecorded   bool `json:"intent_recorded"`
	NativeDispatched bool `json:"native_dispatched"`
	RemovalCommitted bool `json:"removal_committed"`
	EffectPending    bool `json:"effect_pending"`
	OwnershipPending bool `json:"ownership_pending"`
}

// Independent exact-record uninstall phase. The enclosing workflow must first
// revoke bootstrap and stop the owned service. Recovery, certificates and all
// other external resources are retained. Every attempt consumes native consent;
// uncertain outcomes need explicit reconciliation, not another native call.
func RemoveApprovedSSLTrust(ctx context.Context, state *PrivateState, approval *ApprovedSSLTrustRemoval, clock func() time.Time, random io.Reader) (SSLTrustRemovalResult, error) {
	var result SSLTrustRemovalResult
	if ctx == nil || state == nil || approval == nil || approval.state != state || approval.dispatch == nil || clock == nil {
		return result, ErrTrustConsent
	}
	dispatch := approval.dispatch
	dispatch.mu.Lock()
	defer dispatch.mu.Unlock()
	if dispatch.consumed {
		return result, ErrTrustConsent
	}
	dispatch.consumed = true
	consent := sslTrustRemovalConsent{Target: approval.review.target, CreatedAt: approval.createdAt, ExpiresAt: approval.expiresAt,
		ApprovedAt: approval.approvedAt, NoConcurrentTrustEdits: approval.noConcurrentTrustEdits}
	last := approval.approvedAt
	live := func() error {
		now := clock()
		if ctx.Err() != nil || !timestamp(now) || now.Before(last) || !consent.valid(now) {
			return ErrTrustConsent
		}
		last = now
		return nil
	}
	check := func(point string) error {
		if dispatch.checkpoint != nil && dispatch.checkpoint(point) != nil {
			return ErrTrustOutcome
		}
		return live()
	}
	guard := func() error {
		if live() != nil {
			return ErrTrustConsent
		}
		fresh, err := ObserveUninstallSSLTrust(ctx, state, approval.observer)
		if err != nil || !reflect.DeepEqual(fresh, approval.review) {
			return ErrTrustConflict
		}
		return live()
	}
	writer, ok := approval.observer.(sslTrustRemovalWriter)
	if !ok || writer == nil || guard() != nil {
		return result, ErrTrustConflict
	}
	prior, priorStamp, priorErr := readSSLTrustRemoval(state)
	if priorErr != nil && !errors.Is(priorErr, ErrStateMissing) || priorErr == nil && (prior.Phase != EffectNotApplied ||
		len(prior.Previous) >= MaxFileEffects || prior.Before != approval.review.proof || !reflect.DeepEqual(prior.Install, approval.review.receipt)) {
		return result, ErrTrustOutcome // Unknown/conflict cannot authorise a retry.
	}
	id, err := newClientAdditionEffectID(random)
	if err != nil || uninstallJournalIDs(approval.review.journal.Journal)[id] || guard() != nil || check("before-removal-intent") != nil {
		return result, ErrTrustConsent
	}
	var resource OwnedResource
	for _, item := range approval.review.snapshot.Installation.Resources {
		if item.Kind == ResourceTrust {
			resource = item
		}
	}
	record := sslTrustRemovalRecord{Version: ModelVersion, ID: id, Runtime: approval.review.snapshot.Runtime,
		RuntimeSHA: approval.review.snapshot.Installation.RuntimeSHA256, Resource: resource, Install: approval.review.receipt,
		Consent: consent, Before: approval.review.proof, Phase: EffectIntent, CreatedAt: last, UpdatedAt: last}
	var expected *sslTrustRemovalRecord
	var expectedStamp *FileStamp
	if priorErr == nil {
		previous := prior
		previous.Previous = nil
		record.Previous = append(append([]sslTrustRemovalRecord(nil), prior.Previous...), previous)
		expected, expectedStamp = &prior, &priorStamp
	}
	result.EffectPending = true // Publication may lose its durable acknowledgement.
	stamp, err := publishSSLTrustRemoval(state, expected, expectedStamp, record)
	if err != nil {
		return result, ErrTrustOutcome
	}
	result.IntentRecorded = true
	if check("removal-intent-committed") != nil || guard() != nil || check("before-native-removal") != nil {
		return result, ErrTrustOutcome
	}
	result.NativeDispatched = true
	observed, err := writer.removeOwnedSSL(ctx, approval)
	if err != nil || check("native-removal-returned") != nil {
		return result, ErrTrustOutcome
	}
	proof, err := uninstallSSLRecordProof(record.Consent.Target, observed)
	if err != nil || !removedSSLProof(record.Before, proof) || live() != nil {
		return result, ErrTrustOutcome
	}
	// The native helper already checked all other trust records. Independently
	// reobserve the exact target before claiming a committed removal receipt.
	current, err := observeUninstallTrust(ctx, approval.observer, record.Consent.Target, state)
	freshProof, proofErr := uninstallSSLRecordProof(record.Consent.Target, current)
	before, stateErr := state.Load()
	store, storeErr := NewPrivateFileEffectJournal(state)
	if err != nil || proofErr != nil || freshProof != proof || stateErr != nil || !reflect.DeepEqual(before, approval.review.snapshot) || storeErr != nil {
		return result, ErrTrustOutcome
	}
	head, journalErr := store.Load()
	if journalErr != nil || !reflect.DeepEqual(head, approval.review.journal) || check("before-removal-commit") != nil {
		return result, ErrTrustOutcome
	}
	next := record
	next.After, next.Phase, next.UpdatedAt = &proof, EffectCommitted, last
	if _, err := publishSSLTrustRemoval(state, &record, &stamp, next); err != nil {
		return result, ErrTrustOutcome
	}
	result.EffectPending, result.RemovalCommitted, result.OwnershipPending = false, true, true
	// Removal receipt publication is separate from private ownership repair.
	// A later approved phase must remove exactly this resource from metadata.
	if check("removal-committed") != nil {
		return result, ErrTrustOutcome
	}
	return result, nil
}
