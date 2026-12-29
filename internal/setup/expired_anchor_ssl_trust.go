//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"reflect"
	"runtime"
	"sync"
	"time"
)

// Effect snapshots/FileStamp are internal Go values without wire tags. Keep a
// dedicated canonical history projection; do not relax the strict model codec.
type tlsAnchorJournalHistory struct {
	Journal FileEffectJournal `json:"journal"`
	Stamp   tlsLeafStamp      `json:"stamp"`
}

func anchorSSLJournalHistory(snapshot *FileEffectJournalSnapshot) *tlsAnchorJournalHistory {
	if snapshot == nil {
		return nil
	}
	return &tlsAnchorJournalHistory{Journal: snapshot.Journal, Stamp: tlsLeafStamp{Identity: snapshot.Stamp.Identity, SHA256: snapshot.Stamp.SHA256}}
}

// This receipt is separate from the active anchor's effect journal. It binds
// ONLY the already committed replacement bundle, retaining the previous leaf
// and external-effect history before either can be superseded. It cannot select
// runtime, replace ownership, remove old trust or establish Excel readiness.
type tlsAnchorSSLTrustRecord struct {
	Version                int                      `json:"version"`
	Publication            FileProof                `json:"publication"`
	PreviousLeaf           *tlsLeafPublication      `json:"previous_leaf,omitempty"`
	PreviousLeafProof      *FileProof               `json:"previous_leaf_proof,omitempty"`
	PreviousJournal        *tlsAnchorJournalHistory `json:"previous_journal,omitempty"`
	Effect                 TrustEffect              `json:"effect"`
	AcknowledgedAt         *time.Time               `json:"acknowledged_at,omitempty"`
	PlanID                 string                   `json:"plan_id"`
	CreatedAt              time.Time                `json:"created_at"`
	ExpiresAt              time.Time                `json:"expires_at"`
	NoConcurrentTrustEdits bool                     `json:"no_concurrent_trust_edits"`
}

func anchorSSLTarget(record tlsAnchorPublication, platform Platform) TrustTarget {
	proof := record.Files["ca.pem"]
	return TrustTarget{InstallationID: record.Source.Runtime.InstallationID,
		Certificate: ResourceStamp{Path: record.Source.Runtime.StateDir + "/" + tlsAnchorDirectoryName(record.Generation) + "/ca.pem",
			Identity: proof.Identity, SHA256: proof.SHA256}, Fingerprint: record.Info.CAFingerprint,
		UserID: platform.UserID, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", NotBefore: record.Info.CANotBefore, NotAfter: record.Info.CANotAfter}
}

func (record tlsAnchorSSLTrustRecord) Validate(publication tlsAnchorPublication, platform Platform) error {
	raw, _ := json.Marshal(publication)
	if version(record.Version) != nil || publication.Validate(platform) != nil || publication.Phase != EffectCommitted ||
		record.Publication.validate(true) != nil || !record.Publication.Exists || record.Publication.Mode != 0o600 || record.Publication.SHA256 != contentDigest(raw) ||
		!identity(record.PlanID) || !timestamp(record.CreatedAt) || !timestamp(record.ExpiresAt) || record.ExpiresAt != record.CreatedAt.Add(15*time.Minute) ||
		record.CreatedAt.Before(publication.UpdatedAt) || !record.NoConcurrentTrustEdits || record.Effect.Validate() != nil ||
		record.Effect.Target != anchorSSLTarget(publication, platform) || record.Effect.Generation != publication.Source.Runtime.Generation ||
		record.Effect.RuntimeSHA256 != publication.Source.Installation.RuntimeSHA256 || record.Effect.CreatedAt.Before(record.CreatedAt) ||
		!record.Effect.CreatedAt.Before(record.ExpiresAt) || record.Effect.Consent.ApprovedAt != record.Effect.CreatedAt {
		return ErrInvalidModel
	}
	// An acknowledged native proof must originate within its own SSL consent,
	// while a later fresh metadata-only classification may follow that deadline.
	if (record.Effect.After == nil) != (record.AcknowledgedAt == nil) || record.AcknowledgedAt != nil &&
		(!timestamp(*record.AcknowledgedAt) || record.AcknowledgedAt.Before(record.Effect.CreatedAt) ||
			!record.AcknowledgedAt.Before(record.ExpiresAt) || record.Effect.UpdatedAt.Before(*record.AcknowledgedAt)) {
		return ErrInvalidModel
	}
	if (record.PreviousLeaf == nil) != (record.PreviousLeafProof == nil) {
		return ErrInvalidModel
	}
	if record.PreviousLeaf == nil {
		if publication.Source.Runtime.TLS.LeafGeneration != 0 {
			return ErrInvalidModel
		}
	} else {
		leaf, proof := record.PreviousLeaf, record.PreviousLeafProof
		raw, _ := json.Marshal(leaf)
		selected, _ := leaf.candidate()
		selected.Generation = publication.Source.Runtime.Generation
		if leaf.Validate(platform) != nil || leaf.Phase != EffectCommitted || selected != publication.Source.Runtime ||
			leaf.Leaf.Info.CAFingerprint != publication.Previous.Fingerprint || record.CreatedAt.Before(leaf.UpdatedAt) ||
			proof.validate(true) != nil || !proof.Exists || proof.Mode != 0o600 || proof.SHA256 != contentDigest(raw) {
			return ErrInvalidModel
		}
	}
	if record.PreviousJournal != nil {
		journal := record.PreviousJournal
		raw, _ := json.Marshal(journal.Journal)
		history := map[uint64]string{publication.Source.Runtime.Generation: publication.Source.Installation.RuntimeSHA256}
		for _, previous := range publication.Source.History {
			history[previous.Generation] = previous.Runtime.SHA256
		}
		if journal.Journal.Validate() != nil || journal.Journal.InstallationID != publication.Source.Runtime.InstallationID ||
			journal.Journal.Generation > publication.Source.Runtime.Generation || record.CreatedAt.Before(journal.Journal.UpdatedAt) ||
			!safeLabel(journal.Stamp.Identity) || journal.Stamp.SHA256 != contentDigest(raw) || unresolvedUninstallJournal(journal.Journal) ||
			publication.Source.Runtime.TLS.AnchorGeneration == 0 && !trustEffectsBound(journal.Journal, publication.Source.Runtime, platform, history) ||
			!serviceEffectsBound(journal.Journal, publication.Source.Runtime, platform, history) {
			return ErrInvalidModel
		}
	}
	return nil
}

func readAnchorSSLTrustRecord(state *PrivateState, publication tlsAnchorPublication) (tlsAnchorSSLTrustRecord, FileStamp, error) {
	if state == nil || state.directory == nil {
		return tlsAnchorSSLTrustRecord{}, FileStamp{}, ErrStateClosed
	}
	file, err := state.directory.Read(anchorBundleReceiptName(publication, "ssl-trust"))
	if err != nil {
		return tlsAnchorSSLTrustRecord{}, FileStamp{}, err
	}
	var record tlsAnchorSSLTrustRecord
	if decode(bytes.NewReader(file.Data), &record) != nil || record.Validate(publication, state.platform) != nil {
		return record, FileStamp{}, ErrTrustConflict
	}
	return record, file.Stamp, nil
}

type ExpiredAnchorSSLTrustPreview struct {
	Version             int                  `json:"version"`
	Scope               string               `json:"scope"`
	PlanID              string               `json:"plan_id"`
	InstallationID      string               `json:"installation_id"`
	Generation          uint64               `json:"generation"`
	CandidateGeneration uint64               `json:"candidate_generation"`
	PreviousFingerprint string               `json:"previous_fingerprint"`
	SSL                 SetupSSLTrustPreview `json:"ssl"`
	CreatedAt           time.Time            `json:"created_at"`
	ExpiresAt           time.Time            `json:"expires_at"`
}

type ExpiredAnchorSSLTrustResult struct {
	Cancelled      bool
	TrustPending   bool
	TrustCommitted bool
	Proof          TrustProof
	Phase          EffectPhase
}

type ExpiredAnchorSSLTrustSession struct{ native *expiredAnchorSSLTrustState }
type expiredAnchorSSLTrustState struct {
	mu         sync.Mutex
	observer   *expiredAnchorTrustReviewState
	preview    ExpiredAnchorSSLTrustPreview
	digest     string
	effectID   string
	record     *tlsAnchorSSLTrustRecord
	stamp      *FileStamp
	leaf       *tlsLeafPublication
	leafProof  *FileProof
	consumed   bool
	dispatched bool
	checkpoint func(string) error
}

func (ExpiredAnchorSSLTrustSession) String() string {
	return "expired anchor SSL trust session [INTERNAL]"
}
func (session ExpiredAnchorSSLTrustSession) GoString() string { return session.String() }
func (session ExpiredAnchorSSLTrustSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *ExpiredAnchorSSLTrustSession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.consumed = true
	}
	return nil
}

// Both factories observe only. An observation-only digest, generic effect
// choice or a deserialized session cannot grant replacement SSL authority.
func BeginExpiredAnchorSSLTrust(ctx context.Context, state *PrivateState, clock func() time.Time, random io.Reader) (*ExpiredAnchorSSLTrustSession, ExpiredAnchorSSLTrustPreview, string, error) {
	return beginExpiredAnchorSSLTrust(ctx, state, clock, random, false)
}
func BeginExpiredAnchorSSLTrustReconciliation(ctx context.Context, state *PrivateState, clock func() time.Time, random io.Reader) (*ExpiredAnchorSSLTrustSession, ExpiredAnchorSSLTrustPreview, string, error) {
	return beginExpiredAnchorSSLTrust(ctx, state, clock, random, true)
}

func beginExpiredAnchorSSLTrust(ctx context.Context, state *PrivateState, clock func() time.Time, random io.Reader, reconcile bool) (*ExpiredAnchorSSLTrustSession, ExpiredAnchorSSLTrustPreview, string, error) {
	var preview ExpiredAnchorSSLTrustPreview
	review, original, _, err := BeginExpiredAnchorTrustReview(ctx, state, clock, random)
	if err != nil {
		return nil, preview, "", err
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	native := &expiredAnchorSSLTrustState{observer: review.native}
	publication := native.observer.publication
	leaf, _, leafErr := readTLSLeafPublication(state)
	if !errors.Is(leafErr, ErrStateMissing) {
		if leafErr != nil || leaf.Phase != EffectCommitted {
			return nil, preview, "", ErrTLSPublication
		}
		proof, err := state.directory.(CheckpointStateDirectory).ReadProof(tlsLeafJournalName(publication.record.Source.Runtime))
		if err != nil {
			return nil, preview, "", err
		}
		native.leaf, native.leafProof = &leaf, &proof
	}
	record, stamp, err := readAnchorSSLTrustRecord(state, publication.record)
	scope := "committed-expired-anchor-separate-ssl-write-only"
	if reconcile {
		if err != nil || !reflect.DeepEqual(record.PreviousLeaf, native.leaf) || !reflect.DeepEqual(record.PreviousLeafProof, native.leafProof) ||
			!reflect.DeepEqual(record.PreviousJournal, anchorSSLJournalHistory(publication.journal)) {
			return nil, preview, "", ErrTrustConflict
		}
		native.record, native.stamp = &record, &stamp
		scope = "recorded-expired-anchor-ssl-classification-only"
	} else {
		if !errors.Is(err, ErrStateMissing) {
			return nil, preview, "", ErrTrustOutcome // Never replay any recorded native attempt.
		}
		native.effectID, err = newClientAdditionEffectID(random)
		if err != nil {
			return nil, preview, "", err
		}
		if publication.journal != nil && uninstallJournalIDs(publication.journal.Journal)[native.effectID] {
			return nil, preview, "", ErrTrustConflict
		}
	}
	preview = ExpiredAnchorSSLTrustPreview{Version: ModelVersion, Scope: scope, PlanID: original.PlanID, InstallationID: original.InstallationID,
		Generation: original.Generation, CandidateGeneration: publication.record.Generation, PreviousFingerprint: original.Previous.Fingerprint,
		SSL: SetupSSLTrustPreview{Fingerprint: original.Candidate.Fingerprint, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1",
			NotBefore: original.Candidate.NotBefore, NotAfter: original.Candidate.NotAfter, OriginalExpiry: original.ExpiresAt, NoAtomicTrustCAS: true},
		CreatedAt: original.CreatedAt, ExpiresAt: original.ExpiresAt}
	native.preview = preview
	raw, _ := json.Marshal(preview)
	native.digest = contentDigest(raw)
	if native.guardLocked(ctx) != nil {
		return nil, ExpiredAnchorSSLTrustPreview{}, "", ErrTrustConflict
	}
	return &ExpiredAnchorSSLTrustSession{native: native}, preview, native.digest, nil
}

// Caller owns both native.mu and state.mu. Every checkpoint checks the old
// scope, immutable replacement, bundled helper, auth ledger, retained journals
// and native receipt identity. No cache is substituted for a protected read.
func (native *expiredAnchorSSLTrustState) guardLocked(ctx context.Context) error {
	if native.observer.guardLocked(ctx) != nil {
		return ErrTrustConflict
	}
	state := native.observer.publication.candidate.state
	leaf, _, err := readTLSLeafPublication(state)
	if native.leaf == nil {
		if !errors.Is(err, ErrStateMissing) || native.observer.publication.record.Source.Runtime.TLS.LeafGeneration != 0 {
			return ErrTrustConflict
		}
	} else {
		proof, proofErr := state.directory.(CheckpointStateDirectory).ReadProof(tlsLeafJournalName(native.observer.publication.record.Source.Runtime))
		selected, _ := leaf.candidate()
		selected.Generation = native.observer.publication.record.Source.Runtime.Generation
		if err != nil || proofErr != nil || leaf.Phase != EffectCommitted || selected != native.observer.publication.record.Source.Runtime ||
			leaf.Leaf.Info.CAFingerprint != native.observer.publication.record.Previous.Fingerprint ||
			!reflect.DeepEqual(leaf, *native.leaf) || proof != *native.leafProof {
			return ErrTrustConflict
		}
	}
	record, stamp, err := readAnchorSSLTrustRecord(state, native.observer.publication.record)
	if native.record == nil {
		if !errors.Is(err, ErrStateMissing) {
			return ErrTrustConflict
		}
	} else if err != nil || native.stamp == nil || stamp != *native.stamp || !reflect.DeepEqual(record, *native.record) {
		return ErrTrustConflict
	}
	if native.record != nil {
		proof, err := state.directory.(CheckpointStateDirectory).ReadProof(anchorBundleReceiptName(native.observer.publication.record, "publication"))
		if err != nil || proof != native.record.Publication {
			return ErrTrustConflict
		}
	}
	return native.observer.publication.consent(ctx)
}

func (native *expiredAnchorSSLTrustState) checkpointLocked(ctx context.Context, point string) error {
	if native.checkpoint != nil && native.checkpoint(point) != nil {
		return ErrStateDurability
	}
	return native.guardLocked(ctx)
}

func (native *expiredAnchorSSLTrustState) publishLocked(ctx context.Context, next tlsAnchorSSLTrustRecord) error {
	publication := native.observer.publication
	if next.Validate(publication.record, publication.candidate.state.platform) != nil || native.guardLocked(ctx) != nil {
		return ErrTrustConflict
	}
	if native.record != nil {
		old, updated := *native.record, next
		old.Effect, updated.Effect = TrustEffect{}, TrustEffect{}
		old.AcknowledgedAt, updated.AcknowledgedAt = nil, nil
		if !reflect.DeepEqual(old, updated) || !validTrustAdvance(native.record.Effect, next.Effect) {
			return ErrTrustConflict
		}
		if native.record.AcknowledgedAt != nil && !reflect.DeepEqual(native.record.AcknowledgedAt, next.AcknowledgedAt) ||
			native.record.AcknowledgedAt == nil && next.AcknowledgedAt != nil && native.preview.Scope != "committed-expired-anchor-separate-ssl-write-only" {
			return ErrTrustConflict
		}
	} else if next.Effect.Phase != EffectIntent || next.Effect.After != nil {
		return ErrTrustConflict
	}
	raw, err := json.Marshal(next)
	// Reserve enough room for the acknowledged native proof before dispatch.
	if err != nil || len(raw)+4096 > MaxDocumentBytes {
		return ErrInvalidModel
	}
	var decoded tlsAnchorSSLTrustRecord
	if decode(bytes.NewReader(raw), &decoded) != nil || decoded.Validate(publication.record, publication.candidate.state.platform) != nil || !reflect.DeepEqual(decoded, next) {
		return ErrInvalidModel // Depth/shape/canonical checks precede any durable intent.
	}
	directory := publication.candidate.state.directory.(CheckpointStateDirectory)
	if err := directory.PublishCheckpoint(anchorBundleReceiptName(publication.record, "ssl-trust"), raw, native.stamp, func(StatePreparedFile) error {
		return native.checkpointLocked(ctx, "receipt-prepared")
	}); err != nil {
		return err
	}
	loaded, stamp, err := readAnchorSSLTrustRecord(publication.candidate.state, publication.record)
	if err != nil || !reflect.DeepEqual(loaded, next) {
		return ErrStateDurability
	}
	native.record, native.stamp = &loaded, &stamp
	return nil
}

// The only native dispatch capability for this separate phase. It is private,
// fixed-helper/public-DER only, and an apply requires its own saved intent.
type expiredAnchorSSLNative struct{ state *expiredAnchorSSLTrustState }

func (native *expiredAnchorSSLNative) Observe(ctx context.Context, target TrustTarget) (MacTrustObservation, error) {
	return native.callLocked(ctx, target, nil, nil)
}
func (native *expiredAnchorSSLNative) AuthorizeAndApplySSL(ctx context.Context, target TrustTarget, before TrustProof, consent TrustConsent) (MacTrustObservation, error) {
	source := native.state
	if source.dispatched || source.preview.Scope != "committed-expired-anchor-separate-ssl-write-only" || source.record == nil || source.record.Effect.Phase != EffectIntent ||
		source.record.Effect.Before != before || source.record.Effect.Consent != consent || !source.record.NoConcurrentTrustEdits {
		return MacTrustObservation{}, ErrTrustConsent
	}
	source.dispatched = true // Native attempt is one-shot even after a lost reply.
	return native.callLocked(ctx, target, &before, &consent)
}
func (native *expiredAnchorSSLNative) callLocked(ctx context.Context, target TrustTarget, before *TrustProof, consent *TrustConsent) (MacTrustObservation, error) {
	source, observer := native.state, native.state.observer
	platform := observer.publication.candidate.state.platform
	if runtime.GOOS != "darwin" || platform.UserID != os.Getuid() || observer.run == nil || target != observer.target || source.guardLocked(ctx) != nil {
		return MacTrustObservation{}, ErrTrustUnavailable
	}
	ca, leaf, err := observer.publicBundleLocked()
	if err != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	action := "observe"
	if before != nil {
		action = "apply_ssl"
	}
	raw, err := json.Marshal(macTrustRequest{Version: ModelVersion, Action: action, Target: target, CA: ca, Leaf: leaf, Before: before, Consent: consent})
	if err != nil || len(raw) > MaxDocumentBytes || source.checkpointLocked(ctx, "before-native-"+action) != nil {
		return MacTrustObservation{}, ErrTrustConflict
	}
	reply, err := observer.run(ctx, observer.helper.Path, raw, before != nil)
	if err != nil || source.guardLocked(ctx) != nil {
		return MacTrustObservation{}, ErrTrustOutcome
	}
	freshCA, freshLeaf, err := observer.publicBundleLocked()
	if err != nil || !bytes.Equal(ca, freshCA) || !bytes.Equal(leaf, freshLeaf) {
		return MacTrustObservation{}, ErrTrustOutcome
	}
	return decodeMacTrustResponse(reply, target)
}

func ApplyApprovedExpiredAnchorSSLTrust(ctx context.Context, state *PrivateState, session *ExpiredAnchorSSLTrustSession, choice SetupSSLTrustChoice) (result ExpiredAnchorSSLTrustResult, resultErr error) {
	if state == nil || session == nil || session.native == nil || ctx == nil {
		return result, ErrTrustConsent
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.observer.publication.candidate.state != state {
		return result, ErrTrustConsent
	}
	native.consumed = true
	if native.preview.Scope != "committed-expired-anchor-separate-ssl-write-only" || choice.Validate() != nil ||
		choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest || choice.Fingerprint != native.observer.target.Fingerprint {
		return result, ErrTrustConsent
	}
	if choice.Action == "cancel" {
		result.Cancelled = true
		return result, nil
	}
	remaining := native.preview.ExpiresAt.Sub(native.observer.publication.candidate.clock())
	if remaining <= 0 {
		return result, ErrTrustConsent
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	state.mu.Lock()
	defer state.mu.Unlock()
	if native.checkpointLocked(ctx, "before-trust") != nil {
		return result, ErrTrustConsent
	}
	clock := native.observer.publication.candidate.clock
	consent := TrustConsent{Target: native.observer.target, ApprovedAt: clock()}
	adapter, err := NewMacSSLTrustAdapter(state.platform, consent.Target, consent, clock, &expiredAnchorSSLNative{state: native})
	if err != nil {
		return result, err
	}
	before, err := adapter.Observe(ctx)
	if err != nil || !before.valid() || before.RecordPresent {
		return result, ErrTrustConflict // Existing trust is not adopted, even if narrow.
	}
	publication := native.observer.publication
	proof, err := state.directory.(CheckpointStateDirectory).ReadProof(anchorBundleReceiptName(native.observer.publication.record, "publication"))
	if err != nil {
		return result, err
	}
	record := tlsAnchorSSLTrustRecord{Version: ModelVersion, Publication: proof, PreviousLeaf: native.leaf, PreviousLeafProof: native.leafProof,
		PreviousJournal: anchorSSLJournalHistory(publication.journal), PlanID: native.preview.PlanID, CreatedAt: native.preview.CreatedAt, ExpiresAt: native.preview.ExpiresAt,
		NoConcurrentTrustEdits: choice.NoConcurrentTrustEdits, Effect: TrustEffect{ID: native.effectID, Generation: native.preview.Generation,
			RuntimeSHA256: publication.record.Source.Installation.RuntimeSHA256, Target: consent.Target, Consent: consent, Before: before,
			Phase: EffectIntent, CreatedAt: consent.ApprovedAt, UpdatedAt: consent.ApprovedAt}}
	result.TrustPending = true
	if err := native.publishLocked(ctx, record); err != nil {
		return result, err
	}
	if err := native.checkpointLocked(ctx, "trust-intent"); err != nil {
		return result, err
	}
	after, err := adapter.ApplySSL(ctx, before)
	if err != nil {
		return result, ErrTrustOutcome
	}
	result.Proof = after
	if err := native.checkpointLocked(ctx, "native-trust-verified"); err != nil {
		return result, err
	}
	record.Effect.After, record.Effect.Phase, record.Effect.UpdatedAt = &after, EffectCommitted, clock()
	acknowledged := record.Effect.UpdatedAt
	record.AcknowledgedAt = &acknowledged
	if err := native.publishLocked(ctx, record); err != nil {
		return result, err
	}
	result.TrustPending, result.TrustCommitted, result.Phase = false, true, EffectCommitted
	if err := native.checkpointLocked(ctx, "trust-committed"); err != nil {
		return result, err // Keep the known committed receipt on late acknowledgement failure.
	}
	return result, nil
}

// Fresh classification-only approval. Matching desired settings without an
// acknowledged native After proof remains unknown, never installer ownership.
// No apply/remove action, key regeneration or automatic retry is reachable.
func ReconcileApprovedExpiredAnchorSSLTrust(ctx context.Context, state *PrivateState, session *ExpiredAnchorSSLTrustSession, choice SetupApplyChoice) (result ExpiredAnchorSSLTrustResult, resultErr error) {
	if state == nil || session == nil || session.native == nil || ctx == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.observer.publication.candidate.state != state {
		return result, ErrSetupApproval
	}
	native.consumed = true
	if native.preview.Scope != "recorded-expired-anchor-ssl-classification-only" || choice.Validate() != nil ||
		choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	remaining := native.preview.ExpiresAt.Sub(native.observer.publication.candidate.clock())
	if remaining <= 0 {
		return result, ErrSetupApproval
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	state.mu.Lock()
	defer state.mu.Unlock()
	if native.checkpointLocked(ctx, "before-classification") != nil {
		return result, ErrTrustConflict
	}
	observed, err := (&expiredAnchorSSLNative{state: native}).Observe(ctx, native.observer.target)
	if err != nil {
		return result, ErrTrustUnavailable
	}
	proof, err := macSSLTrustProof(native.observer.target, observed)
	if err != nil {
		return result, err
	}
	decision, err := ReconcileTrustEffect(native.record.Effect, proof, native.observer.publication.candidate.clock())
	if err != nil {
		return result, err
	}
	result.Proof, result.Phase = proof, decision.Phase
	result.TrustPending = decision.Phase != EffectCommitted && decision.Phase != EffectNotApplied
	if decision.Phase != native.record.Effect.Phase {
		record := *native.record
		record.Effect.Phase, record.Effect.UpdatedAt = decision.Phase, native.observer.publication.candidate.clock()
		if err := native.publishLocked(ctx, record); err != nil {
			return result, err
		}
	}
	result.TrustCommitted = decision.Phase == EffectCommitted
	return result, nil
}
