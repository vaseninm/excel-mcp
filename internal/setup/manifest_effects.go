package setup

import (
	"context"
	"errors"
	"path"
	"reflect"
	"time"
)

func manifestEffectsBound(journal FileEffectJournal, runtime RuntimeConfig, platform Platform) bool {
	target, err := ManagedManifest(runtime, platform)
	if err != nil || journal.InstallationID != target.InstallationID {
		return false
	}
	for _, effect := range journal.Effects {
		if effect.Kind == ResourceManifest && (effect.Path != target.Path ||
			(effect.Before.Exists && effect.Before.Mode != 0o600) || (effect.Desired.Exists && effect.Desired.Mode != 0o600)) {
			return false
		}
	}
	return true
}

// Observation-only recovery of the exact latest manifest effect. It neither
// refreshes invitations nor rewrites XML, and desired bytes without prepared
// native identity remain unknown. Called under the installation lock after the
// original writer has stopped; a retry still needs a fresh approved workflow.
func ReconcileJournalledManifestEffect(ctx context.Context, state *PrivateState, files *LocalManifestFiles, id string, now time.Time) (FileEffectJournalSnapshot, FileEffectDecision, error) {
	if ctx == nil || ctx.Err() != nil || state == nil || files == nil || !effectIdentity(id) || !timestamp(now) {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, ErrInvalidModel
	}
	snapshot, err := state.Load()
	if err != nil {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, err
	}
	target, err := ManagedManifest(snapshot.Runtime, state.platform)
	if err != nil || files.Target() != target {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, ErrResourceReceipt
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, err
	}
	loaded, err := store.Load()
	if err != nil {
		return loaded, FileEffectDecision{}, err
	}
	index := -1
	for current, effect := range loaded.Journal.Effects {
		if effect.ID == id && effect.Kind == ResourceManifest && effect.Path == target.Path {
			index = current
		}
	}
	if index < 0 {
		return loaded, FileEffectDecision{}, ErrInvalidModel
	}
	effect := loaded.Journal.Effects[index]
	for _, later := range loaded.Journal.Effects[index+1:] {
		if later.Path == target.Path {
			return loaded, FileEffectDecision{}, ErrStateConflict
		}
	}
	actual, err := files.Read(target)
	if err != nil || ctx.Err() != nil {
		return loaded, FileEffectDecision{}, ErrResourceReceipt
	}
	decision, err := ReconcileFileEffect(effect, actual.Proof, now)
	if err != nil || decision.Phase == effect.Phase {
		return loaded, decision, err
	}
	if effect.Phase == EffectNotApplied {
		return loaded, decision, ErrStateConflict
	}
	next := loaded.Journal
	next.Generation, next.Sequence, next.UpdatedAt = snapshot.Runtime.Generation, next.Sequence+1, now
	next.Effects = append([]FileEffect(nil), next.Effects...)
	next.Effects[index].Phase, next.Effects[index].UpdatedAt = decision.Phase, now
	if decision.Phase == EffectCommitted {
		next.Effects[index].After = &actual.Proof
	}
	published, err := store.Publish(&loaded, next)
	return published, decision, err
}

// Reads the exact committed digest-only enrollment ledger using an already
// OS-locked private installation. It cannot create state or reacquire the outer
// installation lock. Unresolved ledger publications fail closed.
func readManifestEnrollment(state *PrivateState) (result EnrollmentDocument, resultErr error) {
	if state == nil {
		return EnrollmentDocument{}, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	owned, err := state.load()
	if err != nil {
		return EnrollmentDocument{}, err
	}
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(owned.Runtime.StateDir, "auth/bootstrap"), state.platform.UserID, false)
	if err != nil {
		return EnrollmentDocument{}, ErrEnrollment
	}
	defer func() {
		if directory.Close() != nil {
			result, resultErr = EnrollmentDocument{}, ErrEnrollment
		}
	}()
	native, ok := directory.(CheckpointStateDirectory)
	if !ok {
		return EnrollmentDocument{}, ErrEnrollment
	}
	names, err := directory.Names()
	if err != nil {
		return EnrollmentDocument{}, ErrEnrollment
	}
	for _, name := range names {
		if name != lockFile && name != enrollmentFile && name != enrollmentPublicationFile && !statePreparedName(name) {
			return EnrollmentDocument{}, ErrEnrollment
		}
	}
	if directory.Lock(false) != nil {
		return EnrollmentDocument{}, ErrEnrollment
	}
	loaded, _, _, err := readCommittedEnrollment(native, owned.Runtime)
	if err != nil {
		return EnrollmentDocument{}, err
	}
	return loaded.Document, nil
}

// This is a native publication receipt boundary, NOT a wizard/plan executor.
// Callers retain the installation lock, derive consent and persist the returned
// file's resource stamp in the private installation pair before reporting a
// completed setup step. A lost receipt is reconciled by native prepared proof;
// matching XML/hash alone never authorizes adoption or replay.
func NewJournalledManifestCheckpoints(state *PrivateState, target ManifestTarget, effectID string, clock func() time.Time) (ManifestFileCheckpoints, error) {
	if state == nil || clock == nil || !effectIdentity(effectID) {
		return ManifestFileCheckpoints{}, ErrInvalidModel
	}
	owned, err := state.Load()
	if err != nil {
		return ManifestFileCheckpoints{}, err
	}
	expected, err := ManagedManifest(owned.Runtime, state.platform)
	if err != nil || target != expected {
		return ManifestFileCheckpoints{}, ErrInvalidModel
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return ManifestFileCheckpoints{}, err
	}
	var receipt *FileEffectJournalSnapshot
	index := -1
	advance := func(change func(*FileEffect)) error {
		if receipt == nil || index < 0 {
			return ErrInvalidModel
		}
		next := receipt.Journal
		next.Sequence++
		next.UpdatedAt = clock()
		next.Effects = append([]FileEffect(nil), next.Effects...)
		change(&next.Effects[index])
		next.Effects[index].UpdatedAt = next.UpdatedAt
		published, err := store.Publish(receipt, next)
		if err != nil {
			return err
		}
		receipt = &published
		return nil
	}
	return ManifestFileCheckpoints{
		Authority: func() (EnrollmentDocument, error) { return readManifestEnrollment(state) },
		Intent: func(got ManifestTarget, before, desired FileProof) error {
			if got != target || receipt != nil {
				return ErrInvalidModel
			}
			fresh, err := state.Load()
			if err != nil || !reflect.DeepEqual(fresh, owned) {
				return ErrStateConflict
			}
			now := clock()
			effect := FileEffect{ID: effectID, Generation: owned.Runtime.Generation, Kind: ResourceManifest, Path: target.Path,
				Before: before, Desired: desired, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
			var previous *FileEffectJournalSnapshot
			loaded, err := store.Load()
			if err == nil {
				previous = &loaded
			} else if !errors.Is(err, ErrStateMissing) {
				return err
			}
			next := FileEffectJournal{Version: ModelVersion, InstallationID: owned.Runtime.InstallationID, Generation: owned.Runtime.Generation,
				Sequence: 1, UpdatedAt: now, Effects: []FileEffect{effect}}
			if previous != nil {
				next.Sequence = previous.Journal.Sequence + 1
				next.Effects = append(append([]FileEffect(nil), previous.Journal.Effects...), effect)
				next.Services = append([]ServiceEffect(nil), previous.Journal.Services...)
				next.Trusts = append([]TrustEffect(nil), previous.Journal.Trusts...)
				next.Directories = append([]ClientDirectoryEffect(nil), previous.Journal.Directories...)
				next.ManifestDirectories = append([]ManifestDirectoryEffect(nil), previous.Journal.ManifestDirectories...)
				next.Quarantines = append([]OwnedFileQuarantineEffect(nil), previous.Journal.Quarantines...)
			}
			published, err := store.Publish(previous, next)
			if err != nil {
				return err
			}
			receipt = &published
			index = len(published.Journal.Effects) - 1
			return nil
		},
		Prepared: func(got ManifestTarget, prepared ClientPreparedFile) error {
			if got != target {
				return ErrInvalidModel
			}
			return advance(func(effect *FileEffect) { effect.Prepared = &prepared })
		},
		Commit: func(file ManifestFile) error {
			if file.Target != target {
				return ErrInvalidModel
			}
			return advance(func(effect *FileEffect) { effect.After = &file.Proof; effect.Phase = EffectCommitted })
		},
	}, nil
}
