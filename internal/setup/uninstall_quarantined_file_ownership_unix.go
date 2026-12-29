//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"time"
)

// This separate scope creates metadata only, after an earlier native move was
// durably committed but before any ownership pair was recorded. Neither JSON
// nor callers select an effect/path. Copies share the same one-shot capability.
type UninstallQuarantinedFileOwnershipSession struct {
	native *uninstallOwnedFileRecoveryState
}

func (UninstallQuarantinedFileOwnershipSession) String() string {
	return "quarantined file ownership session [INTERNAL]"
}
func (session UninstallQuarantinedFileOwnershipSession) GoString() string { return session.String() }
func (session UninstallQuarantinedFileOwnershipSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}

func BeginUninstallQuarantinedFileOwnership(ctx context.Context, state *PrivateState, observer UninstallServiceObserver,
	clock func() time.Time, random io.Reader) (*UninstallQuarantinedFileOwnershipSession, UninstallOwnedFileRecoveryPreview, string, error) {
	var preview UninstallOwnedFileRecoveryPreview
	if ctx == nil || ctx.Err() != nil || state == nil || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	if !timestamp(created) {
		return nil, preview, "", ErrSetupApproval
	}
	before, err := state.Load() // Ordinary state must already be fully committed.
	if err != nil {
		return nil, preview, "", err
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, preview, "", err
	}
	journal, err := store.Load()
	if err != nil || unresolvedUninstallJournal(journal.Journal) || created.Before(journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	pair, stamp, err := readInitialPublication(state.directory, state.platform)
	directory, ok := state.directory.(CheckpointStateDirectory)
	if err != nil || !ok || pair.Phase != EffectCommitted || pair.Runtime != before.Runtime ||
		!reflect.DeepEqual(pair.Installation, before.Installation) || len(pair.History) >= MaxPrivatePairHistory || created.Before(pair.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	proof, err := directory.ReadProof(initialPublicationFile)
	if err != nil || proof.Identity != stamp.Identity || proof.SHA256 != stamp.SHA256 {
		return nil, preview, "", ErrResourceReceipt
	}
	var effect *OwnedFileQuarantineEffect
	// Stable journal order, exactly one target per fresh approval. A later
	// receipt for that source supersedes earlier attempts, never its ownership.
	for index := range journal.Journal.Quarantines {
		candidate := journal.Journal.Quarantines[index]
		latest := true
		for _, later := range journal.Journal.Quarantines[index+1:] {
			latest = latest && later.Path != candidate.Path
		}
		if _, _, err := quarantinedFileOwnershipCandidate(before, candidate, created); latest && err == nil {
			effect = &candidate
			break
		}
	}
	if effect == nil {
		return nil, preview, "", ErrResourceReceipt
	}
	bootstrap, err := readClosedBootstrapProof(state.platform, before.Runtime)
	if err != nil || created.Before(bootstrap.ledger.Document.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	agent, err := ManagedLaunchAgent(before.Runtime, state.platform)
	if err != nil {
		return nil, preview, "", err
	}
	if observer == nil {
		observer, err = NewLocalLaunchd(before.Runtime, state.platform)
		if err != nil {
			return nil, preview, "", err
		}
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = UninstallOwnedFileRecoveryPreview{Version: ModelVersion, Scope: "committed-quarantine-ownership-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation + 1,
		CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute),
		Item: UninstallOwnedFileItem{Kind: effect.Kind, Path: effect.Path, State: "committed-quarantine"}}
	review := ownedFileRecoveryReview{pair: pair, stamp: stamp, publicationProof: proof, journal: journal, effect: *effect, bootstrap: bootstrap, agent: agent}
	native := &uninstallOwnedFileRecoveryState{state: state, observer: observer, review: review, preview: preview, startOwnership: true,
		observedAt: created, lastPair: pair, lastPairStamp: stamp, publicationProof: proof}
	for count := 0; count < 2; count++ {
		if ownedFileRecoveryConsent(ctx, native, clock) != nil || checkOwnedFileRecoveryLocked(ctx, native, "") != nil || ownedFileRecoveryConsent(ctx, native, clock) != nil {
			return nil, UninstallOwnedFileRecoveryPreview{}, "", ErrResourceReceipt
		}
	}
	raw, _ := json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &UninstallQuarantinedFileOwnershipSession{native: native}, preview, native.digest, nil
}

func CompleteApprovedUninstallQuarantinedFileOwnership(ctx context.Context, state *PrivateState, session *UninstallQuarantinedFileOwnershipSession,
	choice SetupApplyChoice, clock func() time.Time) (UninstallOwnedFileRecoveryResult, error) {
	if session == nil {
		return UninstallOwnedFileRecoveryResult{}, ErrSetupApproval
	}
	return recoverApprovedUninstallOwnedFile(ctx, state, &UninstallOwnedFileRecoverySession{native: session.native}, choice, clock, true)
}
