package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"path"
	"reflect"
)

const journalFile = "journal.json"

type FileEffectJournalSnapshot struct {
	Journal FileEffectJournal
	Stamp   FileStamp
}

// This private journal is scoped to an already-loaded and OS-locked managed
// installation. No constructor/operation regenerates keys, adopts manual state
// or writes external targets. Models/stamps are not authority for a file effect.
// Private-pair publication has its own core record. Typed service and trust
// effects use dedicated native evidence; neither is a generic file effect.
type PrivateFileEffectJournal struct{ state *PrivateState }

func NewPrivateFileEffectJournal(state *PrivateState) (*PrivateFileEffectJournal, error) {
	if _, err := state.Load(); err != nil {
		return nil, err
	}
	return &PrivateFileEffectJournal{state: state}, nil
}

// Load creates neither a directory nor lock/journal files.
func (store *PrivateFileEffectJournal) Load() (FileEffectJournalSnapshot, error) {
	if store == nil || store.state == nil {
		return FileEffectJournalSnapshot{}, ErrStateClosed
	}
	state := store.state
	state.mu.Lock()
	defer state.mu.Unlock()
	owned, err := state.load()
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(owned.Runtime.StateDir, "setup"), state.platform.UserID, false)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	defer directory.Close()
	if err = lockEffectJournal(directory, false); err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	return readEffectJournal(directory, state, owned)
}

// Publish is a private bounded CAS, not execution of the recorded intent. A
// failure keeps the intent/partial protected directory for explicit repair;
// callers must reload instead of blind retry on durability-unknown outcomes.
func (store *PrivateFileEffectJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	if store == nil || store.state == nil {
		return FileEffectJournalSnapshot{}, ErrStateClosed
	}
	state := store.state
	state.mu.Lock()
	defer state.mu.Unlock()
	owned, err := state.load()
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	if len(next.Services) == 0 {
		next.Services = nil
	}
	if len(next.Trusts) == 0 {
		next.Trusts = nil
	}
	if len(next.Directories) == 0 {
		next.Directories = nil
	}
	if len(next.ManifestDirectories) == 0 {
		next.ManifestDirectories = nil
	}
	if len(next.Quarantines) == 0 {
		next.Quarantines = nil
	}
	history, err := effectRuntimeHistory(state, owned)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	if next.Validate() != nil || next.InstallationID != owned.Runtime.InstallationID || next.Generation != owned.Runtime.Generation || !serviceEffectsBound(next, owned.Runtime, state.platform, history) || !trustEffectsBoundForState(state, next, owned.Runtime, history) || !manifestEffectsBound(next, owned.Runtime, state.platform) || !clientDirectoryEffectsBound(next, owned.Runtime, history) || !manifestDirectoryEffectsBound(next, owned.Runtime, state.platform, history) || !ownedFileQuarantinesBound(next, owned.Runtime, state.platform, history) {
		return FileEffectJournalSnapshot{}, ErrInvalidModel
	}
	if !resourceRepairSourcesBound(state, owned, next) {
		return FileEffectJournalSnapshot{}, ErrResourceReceipt
	}
	if before == nil {
		if next.Sequence != 1 || next.effectCount() > 1 || (len(next.Effects) == 1 && (next.Effects[0].Phase != EffectIntent || next.Effects[0].Backup != nil || next.Effects[0].Prepared != nil)) ||
			(len(next.Services) == 1 && (next.Services[0].Phase != EffectIntent || next.Services[0].Prepared != nil || next.Services[0].Generation != next.Generation)) ||
			(len(next.Trusts) == 1 && (next.Trusts[0].Phase != EffectIntent || next.Trusts[0].After != nil || next.Trusts[0].Generation != next.Generation)) ||
			(len(next.Directories) == 1 && (next.Directories[0].Phase != EffectIntent || next.Directories[0].After != nil || next.Directories[0].Generation != next.Generation)) ||
			(len(next.ManifestDirectories) == 1 && (next.ManifestDirectories[0].Phase != EffectIntent || next.ManifestDirectories[0].After != nil || next.ManifestDirectories[0].Generation != next.Generation)) || len(next.Quarantines) != 0 {
			return FileEffectJournalSnapshot{}, ErrInvalidModel
		}
	} else if !validJournalAdvance(before.Journal, next) {
		return FileEffectJournalSnapshot{}, ErrInvalidModel
	}
	raw, err := json.Marshal(next)
	if err != nil || len(raw) > MaxDocumentBytes {
		return FileEffectJournalSnapshot{}, ErrInvalidModel
	}
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(owned.Runtime.StateDir, "setup"), state.platform.UserID, before == nil)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	defer directory.Close()
	if err = lockEffectJournal(directory, before == nil); err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	var stamp *FileStamp
	if before != nil {
		current, err := readEffectJournal(directory, state, owned)
		if err != nil {
			return FileEffectJournalSnapshot{}, err
		}
		if current.Stamp != before.Stamp || !reflect.DeepEqual(current.Journal, before.Journal) {
			return FileEffectJournalSnapshot{}, ErrStateConflict
		}
		stamp = &current.Stamp
	} else {
		if _, err := directory.Read(journalFile); !errors.Is(err, ErrStateMissing) {
			if err == nil {
				return FileEffectJournalSnapshot{}, ErrStateConflict
			}
			return FileEffectJournalSnapshot{}, err
		}
	}
	if err := directory.Publish(journalFile, raw, stamp); err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	result, err := readEffectJournal(directory, state, owned)
	if err != nil || !reflect.DeepEqual(result.Journal, next) {
		return FileEffectJournalSnapshot{}, ErrStateDurability
	}
	return result, nil
}

func lockEffectJournal(directory StateDirectory, create bool) error {
	names, err := directory.Names()
	if err != nil {
		return err
	}
	if len(names) == 0 && create {
		return directory.Lock(true)
	}
	if len(names) != 2 {
		return ErrStateCorrupt
	}
	var lock, journal bool
	for _, name := range names {
		lock = lock || name == lockFile
		journal = journal || name == journalFile
	}
	if !lock || !journal {
		return ErrStateCorrupt
	}
	return directory.Lock(false)
}

func readEffectJournal(directory StateDirectory, state *PrivateState, owned Snapshot) (FileEffectJournalSnapshot, error) {
	file, err := directory.Read(journalFile)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	journal, err := ReadFileEffectJournal(bytes.NewReader(file.Data))
	history, historyErr := effectRuntimeHistory(state, owned)
	runtime, platform := owned.Runtime, state.platform
	if err != nil || historyErr != nil || journal.InstallationID != runtime.InstallationID || journal.Generation > runtime.Generation || !serviceEffectsBound(journal, runtime, platform, history) || !trustEffectsBoundForState(state, journal, runtime, history) || !manifestEffectsBound(journal, runtime, platform) || !clientDirectoryEffectsBound(journal, runtime, history) || !manifestDirectoryEffectsBound(journal, runtime, platform, history) || !ownedFileQuarantinesBound(journal, runtime, platform, history) {
		return FileEffectJournalSnapshot{}, ErrStateCorrupt
	}
	if !resourceRepairSourcesBound(state, owned, journal) {
		return FileEffectJournalSnapshot{}, ErrStateCorrupt
	}
	return FileEffectJournalSnapshot{Journal: journal, Stamp: file.Stamp}, nil
}

func validJournalAdvance(before, next FileEffectJournal) bool {
	if before.Validate() != nil || next.Validate() != nil || before.InstallationID != next.InstallationID || next.Generation < before.Generation ||
		before.Sequence == ^uint64(0) || next.Sequence != before.Sequence+1 || next.UpdatedAt.Before(before.UpdatedAt) ||
		len(next.Effects) < len(before.Effects) || len(next.Effects) > len(before.Effects)+1 {
		return false
	}
	if len(next.Services) < len(before.Services) || len(next.Services) > len(before.Services)+1 {
		return false
	}
	if len(next.Trusts) < len(before.Trusts) || len(next.Trusts) > len(before.Trusts)+1 {
		return false
	}
	if len(next.Directories) < len(before.Directories) || len(next.Directories) > len(before.Directories)+1 {
		return false
	}
	if len(next.ManifestDirectories) < len(before.ManifestDirectories) || len(next.ManifestDirectories) > len(before.ManifestDirectories)+1 {
		return false
	}
	if len(next.Quarantines) < len(before.Quarantines) || len(next.Quarantines) > len(before.Quarantines)+1 {
		return false
	}
	changed := 0
	for index, old := range before.Effects {
		current := next.Effects[index]
		if reflect.DeepEqual(old, current) {
			continue
		}
		changed++
		immutableOld, immutableCurrent := old, current
		immutableOld.Phase, immutableCurrent.Phase = "", ""
		immutableOld.After, immutableCurrent.After = nil, nil
		immutableOld.Backup, immutableCurrent.Backup = nil, nil
		immutableOld.Prepared, immutableCurrent.Prepared = nil, nil
		immutableOld.UpdatedAt, immutableCurrent.UpdatedAt = old.CreatedAt, old.CreatedAt
		if !reflect.DeepEqual(immutableOld, immutableCurrent) || current.UpdatedAt.Before(old.UpdatedAt) {
			return false
		}
		if !reflect.DeepEqual(old.Backup, current.Backup) && (old.Backup != nil || old.Phase != EffectIntent || current.Phase != EffectIntent || old.Prepared != nil || current.Prepared != nil) {
			return false
		}
		if !reflect.DeepEqual(old.Prepared, current.Prepared) && (old.Prepared != nil || old.Phase != EffectIntent || current.Phase != EffectIntent || (old.Kind == ResourceClient && old.Backup == nil) || !reflect.DeepEqual(old.Backup, current.Backup)) {
			return false
		}
		if old.After != nil && (!reflect.DeepEqual(old.After, current.After) || (current.Phase != EffectCommitted && current.Phase != EffectConflict)) {
			return false
		}
		if old.Phase == EffectNotApplied {
			return false
		} // A retry is a separately journalled fresh intent.
		if old.Phase != EffectIntent && current.Phase == EffectIntent {
			return false
		}
		if old.After == nil && current.After != nil && current.Phase != EffectCommitted {
			return false
		}
	}
	if len(next.Effects) > len(before.Effects) {
		changed++
		added := next.Effects[len(next.Effects)-1]
		if added.Phase != EffectIntent || added.After != nil || added.Prepared != nil || added.Backup != nil || added.Generation != next.Generation || added.CreatedAt.Before(before.UpdatedAt) {
			return false
		}
	}
	for index, old := range before.Services {
		current := next.Services[index]
		if reflect.DeepEqual(old, current) {
			continue
		}
		changed++
		if !validServiceAdvance(old, current) {
			return false
		}
	}
	if len(next.Services) > len(before.Services) {
		changed++
		added := next.Services[len(next.Services)-1]
		if added.Phase != EffectIntent || added.Prepared != nil || added.Generation != next.Generation || added.CreatedAt.Before(before.UpdatedAt) {
			return false
		}
	}
	for index, old := range before.Trusts {
		current := next.Trusts[index]
		if reflect.DeepEqual(old, current) {
			continue
		}
		changed++
		if !validTrustAdvance(old, current) {
			return false
		}
	}
	if len(next.Trusts) > len(before.Trusts) {
		changed++
		added := next.Trusts[len(next.Trusts)-1]
		if added.Phase != EffectIntent || added.After != nil || added.Generation != next.Generation || added.CreatedAt.Before(before.UpdatedAt) {
			return false
		}
	}
	for index, old := range before.Directories {
		current := next.Directories[index]
		if reflect.DeepEqual(old, current) {
			continue
		}
		changed++
		if !validClientDirectoryAdvance(old, current) {
			return false
		}
	}
	if len(next.Directories) > len(before.Directories) {
		changed++
		added := next.Directories[len(next.Directories)-1]
		if added.Phase != EffectIntent || added.After != nil || added.Generation != next.Generation || added.CreatedAt.Before(before.UpdatedAt) {
			return false
		}
	}
	for index, old := range before.ManifestDirectories {
		current := next.ManifestDirectories[index]
		if reflect.DeepEqual(old, current) {
			continue
		}
		changed++
		if !validManifestDirectoryAdvance(old, current) {
			return false
		}
	}
	if len(next.ManifestDirectories) > len(before.ManifestDirectories) {
		changed++
		added := next.ManifestDirectories[len(next.ManifestDirectories)-1]
		if added.Phase != EffectIntent || added.After != nil || added.Generation != next.Generation || added.CreatedAt.Before(before.UpdatedAt) {
			return false
		}
	}
	for index, old := range before.Quarantines {
		current := next.Quarantines[index]
		if !reflect.DeepEqual(old, current) {
			changed++
			if !validOwnedFileQuarantineAdvance(old, current) {
				return false
			}
		}
	}
	if len(next.Quarantines) > len(before.Quarantines) {
		changed++
		added := next.Quarantines[len(next.Quarantines)-1]
		if added.Phase != EffectIntent || added.Prepared != nil || added.After != nil || added.Generation != next.Generation || added.CreatedAt.Before(before.UpdatedAt) {
			return false
		}
	}
	return changed <= 1
}
