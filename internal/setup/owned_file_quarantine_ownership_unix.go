//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"path"
	"reflect"
	"time"
)

type ownedFileQuarantineOwnershipResult struct {
	publicationDispatched bool
	committed             bool
}

// Metadata-only continuation of a proven native quarantine. This internal
// foundation accepts the enclosing owner's original consent guard, not a JSON
// receipt as authority. It has no source/quarantine writer and never resumes an
// uncertain private pair automatically. All external data and keys remain.
func finishOwnedFileQuarantineOwnership(ctx context.Context, state *PrivateState, id string, clock func() time.Time,
	approvalGuard func() error, checkpoint func(string) error) (ownedFileQuarantineOwnershipResult, error) {
	var result ownedFileQuarantineOwnershipResult
	if ctx == nil || ctx.Err() != nil || state == nil || !effectIdentity(id) || clock == nil || approvalGuard == nil || approvalGuard() != nil {
		return result, ErrSetupApproval
	}
	before, err := state.Load()
	if err != nil {
		return result, err
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	loaded, err := store.Load()
	if err != nil || unresolvedUninstallJournal(loaded.Journal) {
		return result, ErrResourceReceipt
	}
	var effect *OwnedFileQuarantineEffect
	for index := range loaded.Journal.Quarantines {
		candidate := &loaded.Journal.Quarantines[index]
		if candidate.ID == id {
			effect = candidate
			for _, later := range loaded.Journal.Quarantines[index+1:] {
				if later.Path == candidate.Path {
					return result, ErrResourceReceipt
				}
			}
		}
	}
	if effect == nil {
		return result, ErrResourceReceipt
	}
	created := clock()
	runtime, installation, err := quarantinedFileOwnershipCandidate(before, *effect, created)
	if err != nil || created.Before(loaded.Journal.UpdatedAt) {
		return result, ErrResourceReceipt
	}
	last := created
	consent := func() error {
		now := clock()
		if ctx.Err() != nil || !timestamp(now) || now.Before(last) || approvalGuard() != nil {
			return ErrSetupApproval
		}
		last = now
		return nil
	}
	target := ClientTarget{Path: effect.Path}
	files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{target: true}}
	observe := func() error {
		if consent() != nil {
			return ErrSetupApproval
		}
		decision, err := observeOwnedFileQuarantine(files, *effect)
		if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe {
			return ErrResourceReceipt
		}
		return consent()
	}
	if observe() != nil {
		return result, ErrResourceReceipt
	}
	fresh, err := state.Load()
	head, journalErr := store.Load()
	if err != nil || journalErr != nil || !reflect.DeepEqual(fresh, before) || !reflect.DeepEqual(head, loaded) || observe() != nil {
		return result, ErrResourceReceipt
	}
	// The private-pair publisher holds state.mu. Its callback must not call
	// state.Load/PrivateFileEffectJournal.Load or reacquire the installation lock.
	// It independently checks the original journal and the live native proofs.
	publicationGuard := func(point string) error {
		if checkpoint != nil && checkpoint(point) != nil {
			return ErrStateDurability
		}
		if observe() != nil || quarantineOwnershipJournalUnchangedLocked(state, loaded) != nil {
			return ErrResourceReceipt
		}
		return consent()
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if publicationGuard("ownership:before-publication") != nil {
		return result, ErrResourceReceipt
	}
	result.publicationDispatched = true
	_, err = state.publishJournalledWithCheckpoint(before, runtime, installation, created, publicationGuard)
	if err != nil {
		return result, err // Retain pair receipts; no native move or blind retry.
	}
	if publicationGuard("ownership:committed") != nil {
		return result, ErrResourceReceipt // Historical commit remains, not readiness.
	}
	result.committed = true
	return result, nil
}

func quarantinedFileOwnershipCandidate(before Snapshot, effect OwnedFileQuarantineEffect, now time.Time) (RuntimeConfig, Installation, error) {
	if effect.Validate() != nil || effect.Phase != EffectCommitted || effect.After == nil || before.Runtime.Validate() != nil ||
		before.Installation.Validate() != nil || before.Runtime.Generation == ^uint64(0) || before.Runtime.Generation < effect.Generation ||
		before.Installation.InstallationID != before.Runtime.InstallationID || before.Installation.Generation != before.Runtime.Generation ||
		!timestamp(now) || now.Before(before.Installation.UpdatedAt) || now.Before(effect.UpdatedAt) {
		return RuntimeConfig{}, Installation{}, ErrResourceReceipt
	}
	resource := OwnedResource{Kind: effect.Kind, Stamp: ResourceStamp{Path: effect.Path, Identity: effect.Before.Identity, SHA256: effect.Before.SHA256}}
	runtime, installation := before.Runtime, before.Installation
	installation.Resources = []OwnedResource{}
	removed := 0
	for _, current := range before.Installation.Resources {
		if current == resource {
			removed++
		} else {
			installation.Resources = append(installation.Resources, current)
		}
	}
	if removed != 1 {
		return RuntimeConfig{}, Installation{}, ErrResourceReceipt
	}
	runtime.Generation++
	installation.Generation, installation.UpdatedAt = runtime.Generation, now
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	return runtime, installation, nil
}

func quarantineOwnershipJournalUnchangedLocked(state *PrivateState, before FileEffectJournalSnapshot) (resultErr error) {
	if state.directory == nil {
		return ErrStateClosed
	}
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(state.platform.ConfigDir, "excel-live-mcp/setup"), state.platform.UserID, false)
	if err != nil {
		return ErrResourceReceipt
	}
	defer func() {
		if directory.Close() != nil {
			resultErr = ErrResourceReceipt
		}
	}()
	if lockEffectJournal(directory, false) != nil {
		return ErrResourceReceipt
	}
	file, err := directory.Read(journalFile)
	if err != nil || file.Stamp != before.Stamp {
		return ErrResourceReceipt
	}
	return nil
}
