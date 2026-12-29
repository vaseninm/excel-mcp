//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"io"
	"path"
	"time"
)

// Explicit fresh consent after interruption. This scope owns no TLS generator
// or partial-file writer: every file and directory must already have its native
// prepared proof in the retained receipt. Unknown mkdir/write outcomes remain
// review-only. It still cannot select runtime or establish SSL trust.
func BeginExpiredAnchorBundleRecovery(ctx context.Context, state *PrivateState, clock func() time.Time, random io.Reader) (*ExpiredAnchorPublicationSession,
	ExpiredAnchorPublicationPreview, string, error) {
	var preview ExpiredAnchorPublicationPreview
	if ctx == nil || ctx.Err() != nil || state == nil || state.platform.OS != "darwin" || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	state.mu.Lock()
	defer state.mu.Unlock()
	native, err := recordedAnchorEvidenceLocked(ctx, state, created, clock)
	if err != nil {
		return nil, preview, "", err
	}
	record, before, files, candidate := native.record, native.candidate.before, native.files, native.candidate
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	if native.guardLocked(ctx) != nil {
		return nil, preview, "", ErrResourceReceipt
	}
	_, staged, err := files.presence()
	if err != nil {
		return nil, preview, "", err
	}
	verified := TLSInitialPublication{Version: ModelVersion, InstallationID: before.Runtime.InstallationID, Generation: record.Generation,
		RuntimeSHA256: before.Installation.RuntimeSHA256, Directory: record.Directory, Files: record.Files, Phase: tlsPreparedPhase,
		CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt}
	material, err := files.verify(verified, staged)
	if err != nil {
		return nil, preview, "", err
	}
	info, err := ValidateTLSMaterial(material, clock())
	for _, raw := range material.files() {
		clear(raw)
	}
	if err != nil || info != record.Info || native.guardLocked(ctx) != nil {
		return nil, preview, "", ErrTLSMaterial
	}
	preview = ExpiredAnchorPublicationPreview{Version: ModelVersion, Scope: "prepared-expired-anchor-bundle-continuation-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, Origin: before.Runtime.Origin, Previous: record.Previous,
		Candidate: record.Info, CandidatePath: path.Join(files.root.path, files.installedName, "ca.pem"), CreatedAt: created, ExpiresAt: candidate.preview.ExpiresAt}
	raw, _ := json.Marshal(preview)
	native.preview, native.digest = preview, contentDigest(raw)
	return &ExpiredAnchorPublicationSession{native: native}, preview, native.digest, nil
}

// Existing-only bounded native evidence. Caller owns state.mu; this helper
// issues no IDs, returns only native proofs/digests (not TLS key material),
// opens no owner/recovery keys and changes no persistent state.
func recordedAnchorEvidenceLocked(ctx context.Context, state *PrivateState, created time.Time, clock func() time.Time) (*expiredAnchorPublicationState, error) {
	if state.directory == nil {
		return nil, ErrStateClosed
	}
	record, stamp, err := readPendingTLSAnchorPublication(state)
	if err != nil || !timestamp(created) || created.Before(record.UpdatedAt) || record.Directory == nil || len(record.Files) != len(tlsMaterialNames) {
		return nil, ErrResourceReceipt
	}
	root, ok := state.directory.(*localStateDirectory)
	if !ok {
		return nil, ErrUnsupportedPlatform
	}
	source := record.Source
	before := Snapshot{Runtime: source.Runtime, Installation: source.Installation,
		RuntimeFile:      FileStamp{Identity: source.PreparedRuntime.Proof.Identity, SHA256: source.PreparedRuntime.Proof.SHA256},
		InstallationFile: FileStamp{Identity: source.PreparedInstallation.Proof.Identity, SHA256: source.PreparedInstallation.Proof.SHA256}}
	enrollment, err := readRepairEnrollmentLocked(state, before.Runtime)
	if err != nil || created.Before(enrollment.UpdatedAt) {
		return nil, ErrEnrollment
	}
	journal, err := readAnchorEffectJournalLocked(state, before)
	if err != nil || journal != nil && (unresolvedUninstallJournal(journal.Journal) || created.Before(journal.Journal.UpdatedAt)) {
		return nil, ErrResourceReceipt
	}
	candidate := &expiredAnchorCandidateState{state: state, before: before, pair: source,
		pairStamp: FileStamp{Identity: record.SourceStamp.Identity, SHA256: record.SourceStamp.SHA256}, initial: record.Initial,
		tlsStamp: FileStamp{Identity: record.InitialStamp.Identity, SHA256: record.InitialStamp.SHA256}, directory: *record.Initial.Directory, caProof: record.Initial.Files["ca.pem"],
		clock: clock, observedAt: created, preview: ExpiredAnchorCandidatePreview{CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute), Previous: record.Previous}}
	if source.Runtime.TLS.AnchorGeneration != 0 {
		_, previous, _, err := nativeAnchorSelection(state.directory, state.platform, source)
		if err != nil || previous.Directory == nil {
			return nil, ErrResourceReceipt
		}
		candidate.directory, candidate.caProof = *previous.Directory, previous.Files["ca.pem"]
	}
	files := &localTLSMaterialFiles{root: root, installedName: tlsAnchorDirectoryName(record.Generation), stageName: anchorBundleStageName(record)}
	native := &expiredAnchorPublicationState{candidate: candidate, record: record, persisted: &record, stamp: &stamp, files: files, enrollment: enrollment, journal: journal}
	// The persisted copy must not share future mutation pointers/maps.
	persisted, _, err := readPendingTLSAnchorPublication(state)
	if err != nil {
		return nil, err
	}
	native.persisted = &persisted
	if native.guardLocked(ctx) != nil {
		return nil, ErrResourceReceipt
	}
	return native, nil
}

func ResumeApprovedExpiredAnchorBundle(ctx context.Context, state *PrivateState, session *ExpiredAnchorPublicationSession, choice SetupApplyChoice) (result ExpiredAnchorPublicationResult, resultErr error) {
	if state == nil || session == nil || session.native == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.candidate.state != state {
		return result, ErrSetupApproval
	}
	native.consumed = true
	if native.preview.Scope != "prepared-expired-anchor-bundle-continuation-only" || native.candidate.material != nil || ctx == nil || ctx.Err() != nil ||
		choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	checkpoint := func(point string) error {
		if native.checkpoint != nil && native.checkpoint(point) != nil {
			return ErrStateDurability
		}
		return native.guardLocked(ctx)
	}
	if checkpoint("before-continuation") != nil {
		return result, ErrResourceReceipt
	}
	if native.record.Phase == EffectCommitted {
		result.BundleCommitted = true
		return result, nil
	}
	result.BundlePending = true
	if native.record.Phase == EffectIntent {
		native.record.Phase = tlsPreparedPhase
		if err := native.publishLocked(ctx); err != nil {
			return result, err
		}
		if checkpoint("prepared") != nil {
			return result, ErrResourceReceipt
		}
	}
	return finishExpiredAnchorBundleLocked(ctx, native, checkpoint, result)
}
