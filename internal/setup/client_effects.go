package setup

import (
	"errors"
	"time"
)

type ClientEffectJournalAccess interface {
	Load() (FileEffectJournalSnapshot, error)
	Publish(*FileEffectJournalSnapshot, FileEffectJournal) (FileEffectJournalSnapshot, error)
}

type VerifiedClientBackups interface {
	ClientBackupSink
	Verify(ClientBackupRef, FileProof) error
}

type JournalledClientPublication struct {
	Publication ClientPublication
	Journal     *FileEffectJournalSnapshot
}

// ApplyJournalledClientEdit is an internal effect boundary, not a JSON-plan
// executor. The caller must locally derive the edit/selected capabilities,
// retain the installation lock, and revalidate the approved plan/consent.
// No configuration bytes are put into the journal or returned over setup IPC.
func ApplyJournalledClientEdit(files CheckpointClientFiles, backups VerifiedClientBackups, journal ClientEffectJournalAccess,
	runtime RuntimeConfig, before ClientFileSnapshot, edit ClientEdit, effectID string, clock func() time.Time) (JournalledClientPublication, error) {
	var result JournalledClientPublication
	if files == nil || backups == nil || journal == nil || clock == nil || runtime.Validate() != nil || !effectIdentity(effectID) {
		return result, ErrInvalidModel
	}
	proof, err := ClientFileProof(before)
	if err != nil || edit.BeforeExists != before.Exists || edit.BeforeSHA256 != clientDigest(before.Data) || len(edit.After) > MaxClientConfigBytes {
		return result, ErrInvalidModel
	}
	now := clock()
	if !timestamp(now) {
		return result, ErrInvalidModel
	}
	if !edit.Changed {
		result.Publication, err = ApplyClientEdit(files, backups, before, edit, now)
		return result, err
	}
	if before.Exists && before.Mode&0o200 == 0 {
		return result, ErrClientReadOnly
	}
	if before.Target.Client == ClientCodex {
		if _, err := readCodexTOML(edit.After); err != nil {
			return result, err
		}
	} else if validateClientConfiguration(before.Target.Client, edit.After) != nil {
		return result, ErrClientConfig
	}
	desired := proof
	desired.Exists, desired.Identity, desired.SHA256 = true, "", clientDigest(edit.After)
	if !before.Exists {
		desired.Mode = 0o600
	} // native group/attributes are not yet observed
	effect := FileEffect{ID: effectID, Generation: runtime.Generation, Kind: ResourceClient, Client: before.Target.Client,
		Path: before.Target.Path, Before: proof, Desired: desired, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
	if effect.Validate() != nil {
		return result, ErrInvalidModel
	}
	var previous *FileEffectJournalSnapshot
	loaded, err := journal.Load()
	if err == nil {
		previous = &loaded
	} else if !errors.Is(err, ErrStateMissing) {
		return result, err
	}
	next := FileEffectJournal{Version: ModelVersion, InstallationID: runtime.InstallationID, Generation: runtime.Generation,
		Sequence: 1, UpdatedAt: now, Effects: []FileEffect{effect}}
	if previous != nil {
		if previous.Journal.InstallationID != runtime.InstallationID || previous.Journal.Generation > runtime.Generation || now.Before(previous.Journal.UpdatedAt) {
			return result, ErrStateConflict
		}
		next.Sequence = previous.Journal.Sequence + 1
		next.Effects = append(append([]FileEffect(nil), previous.Journal.Effects...), effect)
		next.Services = append([]ServiceEffect(nil), previous.Journal.Services...)
		next.Trusts = append([]TrustEffect(nil), previous.Journal.Trusts...)
		next.Directories = append([]ClientDirectoryEffect(nil), previous.Journal.Directories...)
		next.ManifestDirectories = append([]ManifestDirectoryEffect(nil), previous.Journal.ManifestDirectories...)
		next.Quarantines = append([]OwnedFileQuarantineEffect(nil), previous.Journal.Quarantines...)
	}
	intent, err := journal.Publish(previous, next)
	if err != nil {
		return result, err
	}
	result.Journal = &intent
	index := len(intent.Journal.Effects) - 1
	advance := func(change func(*FileEffect)) error {
		current := result.Journal
		next := current.Journal
		next.Sequence++
		next.UpdatedAt = clock()
		next.Effects = append([]FileEffect(nil), next.Effects...)
		change(&next.Effects[index])
		next.Effects[index].UpdatedAt = next.UpdatedAt
		published, err := journal.Publish(current, next)
		if err != nil {
			return err
		}
		result.Journal = &published
		return nil
	}
	sink := &checkpointBackup{save: func(snapshot ClientFileSnapshot, when time.Time) (ClientBackupRef, error) {
		ref, err := backups.Save(snapshot, when)
		if err != nil {
			return ref, err
		}
		if err := backups.Verify(ref, proof); err != nil {
			return ref, err
		}
		err = advance(func(effect *FileEffect) { effect.Backup = &ref })
		return ref, err
	}}
	access := &checkpointFiles{files: files, checkpoint: func(prepared ClientPreparedFile) error {
		return advance(func(effect *FileEffect) { effect.Prepared = &prepared })
	}}
	result.Publication, err = ApplyClientEdit(access, sink, before, edit, now)
	if err != nil {
		return result, err
	} // Keep intent/prepared evidence. Never replay here.
	observed, err := ClientFileProof(result.Publication.File)
	if err != nil {
		return result, ErrClientFileOutcome
	}
	err = advance(func(effect *FileEffect) {
		effect.After, effect.Phase = &observed, EffectCommitted
	})
	return result, err
}

type checkpointBackup struct {
	save func(ClientFileSnapshot, time.Time) (ClientBackupRef, error)
}

func (sink *checkpointBackup) Save(before ClientFileSnapshot, now time.Time) (ClientBackupRef, error) {
	return sink.save(before, now)
}

type checkpointFiles struct {
	files      CheckpointClientFiles
	checkpoint ClientFileCheckpoint
}

func (access *checkpointFiles) Read(target ClientTarget) (ClientFileSnapshot, error) {
	return access.files.Read(target)
}
func (access *checkpointFiles) Publish(before ClientFileSnapshot, data []byte) (ClientFileSnapshot, error) {
	return access.files.PublishCheckpoint(before, data, access.checkpoint)
}

// ReconcileJournalledClientEffect makes only a durable classification. The old
// writer must be stopped and its lock released before calling this under the
// installation lock. A NotApplied result is not permission to repeat an old
// plan; a later retry needs a freshly derived, approved intent and CAS.
func ReconcileJournalledClientEffect(files ClientFileAccess, backups VerifiedClientBackups, journal ClientEffectJournalAccess,
	effectID string, now time.Time) (FileEffectJournalSnapshot, FileEffectDecision, error) {
	if files == nil || backups == nil || journal == nil || !effectIdentity(effectID) || !timestamp(now) {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, ErrInvalidModel
	}
	loaded, err := journal.Load()
	if err != nil {
		return loaded, FileEffectDecision{}, err
	}
	index := -1
	for i, effect := range loaded.Journal.Effects {
		if effect.ID == effectID {
			index = i
		}
	}
	if index < 0 {
		return loaded, FileEffectDecision{}, ErrInvalidModel
	}
	effect := loaded.Journal.Effects[index]
	if effect.Kind != ResourceClient {
		return loaded, FileEffectDecision{}, ErrInvalidModel
	}
	for _, later := range loaded.Journal.Effects[index+1:] {
		if later.Path == effect.Path {
			return loaded, FileEffectDecision{}, ErrStateConflict
		}
	}
	if effect.Backup != nil {
		if err := backups.Verify(*effect.Backup, effect.Before); err != nil {
			return loaded, FileEffectDecision{}, err
		}
	}
	current, err := files.Read(ClientTarget{Client: effect.Client, Path: effect.Path})
	if err != nil {
		return loaded, FileEffectDecision{}, err
	}
	proof, err := ClientFileProof(current)
	if err != nil {
		return loaded, FileEffectDecision{}, err
	}
	decision, err := ReconcileFileEffect(effect, proof, now)
	if err != nil || decision.Phase == effect.Phase {
		return loaded, decision, err
	}
	// A terminal not-applied intent cannot be repurposed after an external edit.
	if effect.Phase == EffectNotApplied {
		return loaded, decision, ErrStateConflict
	}
	next := loaded.Journal
	next.Generation, err = effectClassificationGeneration(journal, loaded.Journal)
	if err != nil {
		return loaded, decision, err
	}
	next.Sequence++
	next.UpdatedAt = now
	next.Effects = append([]FileEffect(nil), next.Effects...)
	next.Effects[index].Phase, next.Effects[index].UpdatedAt = decision.Phase, now
	if decision.Phase == EffectCommitted {
		next.Effects[index].After = &proof
	}
	published, err := journal.Publish(&loaded, next)
	return published, decision, err
}

type PreparedClientCleanup interface {
	ClientFileAccess
	CleanupPrepared(ClientTarget, ClientPreparedFile) error
}

// CleanupReconciledClientPreparation is bounded recoverable staging cleanup,
// not undo or a retry. The old writer must have stopped before this operation.
func CleanupReconciledClientPreparation(files PreparedClientCleanup, backups VerifiedClientBackups, journal ClientEffectJournalAccess, effectID string) error {
	if files == nil || backups == nil || journal == nil || !effectIdentity(effectID) {
		return ErrInvalidModel
	}
	loaded, err := journal.Load()
	if err != nil {
		return err
	}
	index := -1
	for i, effect := range loaded.Journal.Effects {
		if effect.ID == effectID {
			index = i
		}
	}
	if index < 0 {
		return ErrInvalidModel
	}
	effect := loaded.Journal.Effects[index]
	if effect.Kind != ResourceClient || effect.Prepared == nil || effect.Backup == nil || (effect.Phase != EffectNotApplied && effect.Phase != EffectCommitted) {
		return ErrInvalidModel
	}
	for _, later := range loaded.Journal.Effects[index+1:] {
		if later.Path == effect.Path {
			return ErrStateConflict
		}
	}
	if err := backups.Verify(*effect.Backup, effect.Before); err != nil {
		return err
	}
	target := ClientTarget{Client: effect.Client, Path: effect.Path}
	current, err := files.Read(target)
	if err != nil {
		return err
	}
	proof, err := ClientFileProof(current)
	if err != nil {
		return err
	}
	expected := effect.Before
	if effect.Phase == EffectCommitted {
		expected = *effect.After
	}
	if proof != expected {
		return ErrClientFileConflict
	}
	return files.CleanupPrepared(target, *effect.Prepared)
}
