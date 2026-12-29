//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"sync"
	"time"
)

type HistoricalAnchorTrustRemovalPreview struct {
	Version                int         `json:"version"`
	Scope                  string      `json:"scope"`
	PlanID                 string      `json:"plan_id"`
	InstallationID         string      `json:"installation_id"`
	Generation             uint64      `json:"generation"`
	HistoricalGeneration   uint64      `json:"historical_generation"`
	CreatedAt              time.Time   `json:"created_at"`
	ExpiresAt              time.Time   `json:"expires_at"`
	Fingerprint            string      `json:"fingerprint"`
	RecordSHA256           string      `json:"record_sha256"`
	Domain                 string      `json:"domain"`
	Purpose                string      `json:"purpose"`
	Hostname               string      `json:"hostname"`
	CANotAfter             time.Time   `json:"ca_not_after"`
	NoAtomicTrustCAS       bool        `json:"no_atomic_trust_cas"`
	ReplacementFingerprint string      `json:"replacement_fingerprint"`
	RecordedPhase          EffectPhase `json:"recorded_phase,omitempty"`
}

type HistoricalAnchorTrustRemovalResult struct {
	IntentRecorded   bool        `json:"intent_recorded"`
	NativeDispatched bool        `json:"native_dispatched"`
	RemovalCommitted bool        `json:"removal_committed"`
	EffectPending    bool        `json:"effect_pending"`
	OwnershipPending bool        `json:"ownership_pending"`
	Cancelled        bool        `json:"cancelled"`
	Phase            EffectPhase `json:"phase,omitempty"`
}

type HistoricalAnchorTrustRemovalSession struct{ native *historicalAnchorRemovalState }

type historicalAnchorRemovalState struct {
	mu         sync.Mutex
	platform   Platform
	boundary   historicalAnchorTrustBoundary
	facts      historicalAnchorTrustFacts
	job        ServiceObservation
	preview    HistoricalAnchorTrustRemovalPreview
	digest     string
	effectID   string
	last       time.Time
	record     *historicalAnchorTrustRemovalRecord
	stamp      *FileStamp
	reconcile  bool
	consumed   bool
	dispatched bool
	checkpoint func(string) error
}

func (HistoricalAnchorTrustRemovalSession) String() string {
	return "historical SSL removal session [INTERNAL]"
}
func (session HistoricalAnchorTrustRemovalSession) GoString() string { return session.String() }
func (session HistoricalAnchorTrustRemovalSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *HistoricalAnchorTrustRemovalSession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.consumed = true
	}
	return nil
}

// No supplied display target or deserialized review grants removal authority.
// The current verified replacement and archived old dispatch are derived afresh.
func BeginHistoricalAnchorTrustRemoval(ctx context.Context, platform Platform, clock func() time.Time, random io.Reader) (*HistoricalAnchorTrustRemovalSession, HistoricalAnchorTrustRemovalPreview, string, error) {
	return beginHistoricalAnchorTrustRemoval(ctx, platform, clock, random, historicalAnchorTrustBoundary{}, false)
}

func BeginHistoricalAnchorTrustRemovalReconciliation(ctx context.Context, platform Platform, clock func() time.Time, random io.Reader) (*HistoricalAnchorTrustRemovalSession, HistoricalAnchorTrustRemovalPreview, string, error) {
	return beginHistoricalAnchorTrustRemoval(ctx, platform, clock, random, historicalAnchorTrustBoundary{}, true)
}

func beginHistoricalAnchorTrustRemoval(ctx context.Context, platform Platform, clock func() time.Time, random io.Reader, boundary historicalAnchorTrustBoundary, reconcile bool) (*HistoricalAnchorTrustRemovalSession, HistoricalAnchorTrustRemovalPreview, string, error) {
	var preview HistoricalAnchorTrustRemovalPreview
	if ctx == nil || ctx.Err() != nil || clock == nil {
		return nil, preview, "", ErrTrustConsent
	}
	created := clock()
	if !timestamp(created) {
		return nil, preview, "", ErrTrustConsent
	}
	facts, err := captureHistoricalAnchorTrustAt(ctx, platform, created, boundary.generation)
	if err != nil {
		return nil, preview, "", err
	}
	if created.Before(facts.snapshot.Installation.UpdatedAt) || created.Before(facts.pair.UpdatedAt) || created.Before(facts.journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrTrustConsent
	}
	if boundary.service == nil {
		boundary.service, err = NewLocalLaunchd(facts.snapshot.Runtime, platform)
	}
	if err != nil || boundary.service == nil {
		return nil, preview, "", ErrServiceUnavailable
	}
	if boundary.verifier == nil {
		boundary.verifier = LocalRelayIdentityVerifier{Platform: platform}
	}
	if boundary.run == nil {
		boundary.run = runMacTrustHelper
	}
	boundary.clock = clock
	job, err := boundary.service.Inspect(ctx, facts.agent)
	if err != nil || !job.valid() || !job.Loaded || job.ProcessID == 0 {
		return nil, preview, "", ErrServiceRepair
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = HistoricalAnchorTrustRemovalPreview{
		Version: ModelVersion, Scope: "remove-historical-owned-user-ssl-record-only", PlanID: id,
		InstallationID: facts.snapshot.Runtime.InstallationID, Generation: facts.snapshot.Runtime.Generation,
		HistoricalGeneration: facts.edgeBundle.Generation,
		CreatedAt:            created, ExpiresAt: created.Add(15 * time.Minute), Fingerprint: facts.oldTarget.Fingerprint,
		RecordSHA256: facts.oldEffect.After.RecordSHA256, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1",
		CANotAfter: facts.oldTarget.NotAfter, NoAtomicTrustCAS: true, ReplacementFingerprint: facts.newTarget.Fingerprint}
	native := &historicalAnchorRemovalState{platform: platform, boundary: boundary, facts: facts, job: job, preview: preview, last: created, reconcile: reconcile}
	if reconcile {
		native.preview.Scope = "historical-ssl-removal-classification-only"
	}
	if err := native.withState(ctx, func(state *PrivateState) error {
		record, stamp, err := readHistoricalAnchorTrustRemovalLocked(state, facts.pair, facts.edgeBundle, facts.edgeSSL)
		if reconcile {
			if err != nil {
				return err
			}
			native.record, native.stamp = &record, &stamp
			native.preview.RecordedPhase = record.Phase
		} else if !errors.Is(err, ErrStateMissing) {
			return ErrTrustOutcome // Every recorded native attempt is reconciliation-only.
		}
		return native.checkLocked(ctx, state, nil)
	}); err != nil {
		return nil, HistoricalAnchorTrustRemovalPreview{}, "", err
	}
	if !reconcile {
		native.effectID, err = newClientAdditionEffectID(random)
		if err != nil || uninstallJournalIDs(facts.journal.Journal)[native.effectID] || native.effectID == facts.ssl.Effect.ID {
			return nil, HistoricalAnchorTrustRemovalPreview{}, "", ErrTrustConsent
		}
	}
	review, err := native.proveReplacement(ctx)
	if err != nil || !reconcile && review.Item.State != "owned-ssl-record" {
		return nil, HistoricalAnchorTrustRemovalPreview{}, "", ErrTrustConflict
	}
	raw, _ := json.Marshal(native.preview)
	native.digest = contentDigest(raw)
	return &HistoricalAnchorTrustRemovalSession{native: native}, native.preview, native.digest, nil
}

func (native *historicalAnchorRemovalState) live(ctx context.Context) error {
	now := native.boundary.clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(native.last) || !now.Before(native.preview.ExpiresAt) {
		return ErrTrustConsent
	}
	native.last = now
	return nil
}

func (native *historicalAnchorRemovalState) withState(ctx context.Context, action func(*PrivateState) error) (resultErr error) {
	if native.live(ctx) != nil {
		return ErrTrustConsent
	}
	state, err := OpenPrivateState(native.platform, nil, false)
	if err != nil {
		return err
	}
	defer func() {
		if state.Close() != nil {
			resultErr = ErrStateDurability
		}
	}()
	state.mu.Lock()
	defer state.mu.Unlock()
	return action(state)
}

func (native *historicalAnchorRemovalState) checkLocked(ctx context.Context, state *PrivateState, prepared *StatePreparedFile) error {
	if native.live(ctx) != nil {
		return ErrTrustConsent
	}
	fresh, err := captureHistoricalAnchorTrustAtLocked(ctx, state, native.last, prepared, native.facts.edgeBundle.Generation)
	if err != nil || !reflect.DeepEqual(fresh, native.facts) {
		return ErrResourceReceipt
	}
	job, err := native.boundary.service.Inspect(ctx, native.facts.agent)
	if err != nil || job != native.job {
		return ErrServiceConflict
	}
	record, stamp, err := readHistoricalAnchorTrustRemovalLocked(state, fresh.pair, fresh.edgeBundle, fresh.edgeSSL)
	if native.record == nil {
		if !errors.Is(err, ErrStateMissing) {
			return ErrTrustOutcome
		}
	} else if err != nil || native.stamp == nil || stamp != *native.stamp || !reflect.DeepEqual(record, *native.record) {
		return ErrResourceReceipt
	}
	return native.live(ctx)
}

// Complete owner HTTPS checks take place ONLY with no installation lock held.
func (native *historicalAnchorRemovalState) proveReplacement(ctx context.Context) (HistoricalAnchorSSLTrustReview, error) {
	if native.live(ctx) != nil {
		return HistoricalAnchorSSLTrustReview{}, ErrTrustConsent
	}
	review, err := observeHistoricalAnchorSSLTrust(ctx, native.platform, native.boundary)
	if err != nil || native.withState(ctx, func(state *PrivateState) error { return native.checkLocked(ctx, state, nil) }) != nil {
		return HistoricalAnchorSSLTrustReview{}, ErrTrustConflict
	}
	return review, native.live(ctx)
}

// Fixed public-DER helper. A recorded intent and this one-shot state are both
// required for remove_ssl; classification can never reach this dispatch.
func (native *historicalAnchorRemovalState) callLocked(ctx context.Context, state *PrivateState, target TrustTarget, remove bool) (MacTrustObservation, error) {
	if native.checkLocked(ctx, state, nil) != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	ca, leaf := native.facts.oldCA, native.facts.oldLeaf
	if target == native.facts.newTarget {
		ca, leaf = native.facts.newCA, native.facts.newLeaf
	} else if target != native.facts.oldTarget {
		return MacTrustObservation{}, ErrTrustConflict
	}
	request := macTrustRequest{Version: ModelVersion, Action: "observe", Target: target, CA: ca, Leaf: leaf}
	if remove {
		if native.reconcile || native.dispatched || native.record == nil || native.record.Phase != EffectIntent || native.record.After != nil || target != native.facts.oldTarget || !native.record.Consent.valid(native.last) {
			return MacTrustObservation{}, ErrTrustConsent
		}
		request.Action, request.Before, request.RemovalConsent = "remove_ssl", &native.record.Before, &native.record.Consent
	}
	raw, err := json.Marshal(request)
	if err != nil || len(raw) > MaxDocumentBytes {
		return MacTrustObservation{}, ErrTrustConsent
	}
	if native.checkLocked(ctx, state, nil) != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	if remove {
		native.dispatched = true
	}
	reply, err := native.boundary.run(ctx, native.facts.proofs.Helper.Path, raw, remove)
	if err != nil || native.checkLocked(ctx, state, nil) != nil {
		return MacTrustObservation{}, ErrTrustOutcome
	}
	return decodeMacTrustResponse(reply, target)
}

func (native *historicalAnchorRemovalState) verifySSLLocked(ctx context.Context, state *PrivateState) error {
	observed, err := native.callLocked(ctx, state, native.facts.newTarget, false)
	proof, proofErr := macSSLTrustProof(native.facts.newTarget, observed)
	if err != nil || proofErr != nil || !proof.NarrowSSL || proof != *native.facts.ssl.Effect.After {
		return ErrTrustConflict
	}
	return nil
}

func (native *historicalAnchorRemovalState) publishLocked(ctx context.Context, state *PrivateState, next historicalAnchorTrustRemovalRecord) error {
	if native.checkLocked(ctx, state, nil) != nil || next.validate(native.facts.pair, native.facts.edgeBundle, native.facts.edgeSSL, native.platform) != nil {
		return ErrResourceReceipt
	}
	if native.record == nil {
		if next.Phase != EffectIntent || next.After != nil || native.reconcile {
			return ErrTrustOutcome
		}
	} else if !validHistoricalTrustRemovalAdvance(*native.record, next) || native.record.After == nil && next.After != nil && native.reconcile {
		return ErrTrustOutcome
	}
	raw, err := json.Marshal(next)
	var decoded historicalAnchorTrustRemovalRecord
	if err != nil || len(raw)+4096 > MaxDocumentBytes || decode(bytes.NewReader(raw), &decoded) != nil || !reflect.DeepEqual(decoded, next) {
		return ErrInvalidModel
	}
	directory, ok := state.directory.(CheckpointStateDirectory)
	if !ok {
		return ErrUnsupportedPlatform
	}
	if err := directory.PublishCheckpoint(historicalAnchorTrustRemovalName(native.facts.edgeBundle.Generation), raw, native.stamp, func(prepared StatePreparedFile) error {
		if native.checkpoint != nil && native.checkpoint("receipt-prepared") != nil {
			return ErrStateDurability
		}
		return native.checkLocked(ctx, state, &prepared)
	}); err != nil {
		return err
	}
	loaded, stamp, err := readHistoricalAnchorTrustRemovalLocked(state, native.facts.pair, native.facts.edgeBundle, native.facts.edgeSSL)
	if err != nil || !reflect.DeepEqual(loaded, next) {
		return ErrStateDurability
	}
	native.record, native.stamp = &loaded, &stamp
	return nil
}

func (native *historicalAnchorRemovalState) checkpointAt(ctx context.Context, point string) error {
	if native.checkpoint != nil && native.checkpoint(point) != nil {
		return ErrStateDurability
	}
	return native.live(ctx)
}

func RemoveApprovedHistoricalAnchorTrust(ctx context.Context, session *HistoricalAnchorTrustRemovalSession, choice SSLTrustRemovalChoice) (result HistoricalAnchorTrustRemovalResult, resultErr error) {
	if session == nil || session.native == nil || ctx == nil {
		return result, ErrTrustConsent
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.reconcile {
		return result, ErrTrustConsent
	}
	native.consumed = true
	if choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrTrustConsent
	}
	if choice.Action == "cancel" || !choice.ApproveRemoval {
		result.Cancelled = true
		return result, nil
	}
	if native.live(ctx) != nil {
		return result, ErrTrustConsent
	}
	ctx, cancel := context.WithTimeout(ctx, native.preview.ExpiresAt.Sub(native.last))
	defer cancel()
	review, err := native.proveReplacement(ctx)
	if err != nil || review.Item.State != "owned-ssl-record" {
		return result, ErrTrustConflict
	}
	err = native.withState(ctx, func(state *PrivateState) error {
		if native.verifySSLLocked(ctx, state) != nil {
			return ErrTrustConflict
		}
		observed, err := native.callLocked(ctx, state, native.facts.oldTarget, false)
		before, proofErr := uninstallSSLRecordProof(native.facts.oldTarget, observed)
		expected := *native.facts.oldEffect.After
		expected.NarrowSSL = false
		if err != nil || proofErr != nil || before != expected || native.live(ctx) != nil {
			return ErrTrustConflict
		}
		record := historicalAnchorTrustRemovalRecord{Version: ModelVersion, ID: native.effectID, Runtime: native.facts.snapshot.Runtime,
			RuntimeSHA256: native.facts.snapshot.Installation.RuntimeSHA256, Selection: *native.facts.pair.AnchorSelection, Install: native.facts.oldEffect,
			Consent: sslTrustRemovalConsent{Target: native.facts.oldTarget, CreatedAt: native.preview.CreatedAt, ExpiresAt: native.preview.ExpiresAt,
				ApprovedAt: native.last, NoConcurrentTrustEdits: choice.NoConcurrentTrustEdits}, Before: before, Phase: EffectIntent, CreatedAt: native.last, UpdatedAt: native.last}
		result.EffectPending = true
		if err := native.publishLocked(ctx, state, record); err != nil {
			return err
		}
		result.IntentRecorded, result.Phase = true, EffectIntent
		if native.checkpointAt(ctx, "removal-intent-committed") != nil || native.verifySSLLocked(ctx, state) != nil {
			return ErrTrustOutcome
		}
		observed, err = native.callLocked(ctx, state, native.facts.oldTarget, false)
		proof, proofErr := uninstallSSLRecordProof(native.facts.oldTarget, observed)
		if err != nil || proofErr != nil || proof != before || native.checkpointAt(ctx, "before-native-removal") != nil {
			return ErrTrustOutcome
		}
		observed, err = native.callLocked(ctx, state, native.facts.oldTarget, true)
		result.NativeDispatched = native.dispatched
		if err != nil || native.checkpointAt(ctx, "native-removal-returned") != nil {
			return ErrTrustOutcome
		}
		after, proofErr := uninstallSSLRecordProof(native.facts.oldTarget, observed)
		if proofErr != nil || !removedSSLProof(before, after) || native.live(ctx) != nil {
			return ErrTrustOutcome
		}
		ack := native.last
		record.After, record.AcknowledgedAt, record.UpdatedAt = &after, &ack, ack
		if err := native.publishLocked(ctx, state, record); err != nil {
			return err
		}
		return native.checkpointAt(ctx, "removal-acknowledged")
	})
	if err != nil {
		return result, err
	}
	// Independent replacement/owner proof after dispatch, outside OS locks.
	if _, err := native.proveReplacement(ctx); err != nil {
		return result, ErrTrustOutcome
	}
	err = native.withState(ctx, func(state *PrivateState) error {
		observed, err := native.callLocked(ctx, state, native.facts.oldTarget, false)
		proof, proofErr := uninstallSSLRecordProof(native.facts.oldTarget, observed)
		if err != nil || proofErr != nil || native.record.After == nil || proof != *native.record.After || native.verifySSLLocked(ctx, state) != nil || native.checkpointAt(ctx, "before-removal-commit") != nil {
			return ErrTrustOutcome
		}
		next := *native.record
		next.Phase, next.UpdatedAt = EffectCommitted, native.last
		return native.publishLocked(ctx, state, next)
	})
	if err != nil {
		return result, err
	}
	result.EffectPending, result.RemovalCommitted, result.Phase = false, true, EffectCommitted
	return result, native.checkpointAt(ctx, "removal-committed")
}

// This capability has no native removal path. Even after expiry a fresh owner
// choice may classify saved ACKs, but it cannot refresh the original consent.
func ReconcileApprovedHistoricalAnchorTrustRemoval(ctx context.Context, session *HistoricalAnchorTrustRemovalSession, choice SetupApplyChoice) (result HistoricalAnchorTrustRemovalResult, resultErr error) {
	if ctx == nil || session == nil || session.native == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || !native.reconcile {
		return result, ErrSetupApproval
	}
	native.consumed = true
	if choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	if _, err := native.proveReplacement(ctx); err != nil {
		return result, err
	}
	err := native.withState(ctx, func(state *PrivateState) error {
		observed, err := native.callLocked(ctx, state, native.facts.oldTarget, false)
		proof, proofErr := uninstallSSLRecordProof(native.facts.oldTarget, observed)
		if err != nil || proofErr != nil || native.verifySSLLocked(ctx, state) != nil {
			return ErrTrustConflict
		}
		record := *native.record
		phase := EffectUnknown
		switch {
		case record.After != nil && proof == *record.After:
			phase = EffectCommitted
		case record.After == nil && proof == record.Before:
			phase = EffectNotApplied
		case !removedSSLProof(record.Before, proof):
			phase = EffectConflict
		}
		if record.Phase == EffectCommitted || record.Phase == EffectNotApplied || record.Phase == EffectConflict {
			if phase != record.Phase {
				return ErrTrustConflict
			}
		} else if phase != record.Phase {
			record.Phase, record.UpdatedAt = phase, native.last
			if err := native.publishLocked(ctx, state, record); err != nil {
				return err
			}
		}
		result.IntentRecorded, result.Phase = true, phase
		result.RemovalCommitted = phase == EffectCommitted
		result.EffectPending = phase == EffectUnknown || phase == EffectIntent || phase == EffectConflict
		return nil
	})
	return result, err
}
