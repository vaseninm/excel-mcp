package setup

import (
	"encoding/json"
	"errors"
	"reflect"
)

// Effect receipts bind the runtime that actually dispatched them, not whatever
// leaf happens to be current on a later repair. Only the exact protected pair's
// committed history supplies older hashes; a model/IPC hash is not authority.
// Called under the installation lock, without reopening/reconciling anything.
func effectRuntimeHistory(state *PrivateState, snapshot Snapshot) (map[uint64]string, error) {
	record, _, err := readInitialPublication(state.directory, state.platform)
	if errors.Is(err, ErrStateMissing) && snapshot.Runtime.TLS.LeafGeneration == 0 && snapshot.Runtime.TLS.AnchorGeneration == 0 {
		return nil, nil // Preserve the existing fixed-path legacy fixture boundary.
	}
	if err != nil || record.Phase != EffectCommitted || record.Runtime != snapshot.Runtime || !reflect.DeepEqual(record.Installation, snapshot.Installation) {
		return nil, ErrStateCorrupt
	}
	history := make(map[uint64]string, len(record.History)+1)
	for _, previous := range record.History {
		history[previous.Generation] = previous.Runtime.SHA256
	}
	history[snapshot.Runtime.Generation] = snapshot.Installation.RuntimeSHA256
	return history, nil
}

func effectRuntimeDigest(runtime RuntimeConfig, generation uint64, history ...map[uint64]string) (string, bool) {
	if generation == 0 || generation > runtime.Generation || len(history) > 1 {
		return "", false
	}
	if len(history) == 1 && history[0] != nil {
		value, present := history[0][generation]
		return value, present && digest(value)
	}
	runtime.Generation = generation
	raw, err := json.Marshal(runtime)
	return contentDigest(raw), err == nil
}

// A classification is written in the currently locked/expected generation,
// while its immutable effect retains the original dispatch generation/hash.
// Minimal in-memory test capabilities keep their existing generation; actual
// private stores and service/trust capabilities provide a fresh scope check.
func effectClassificationGeneration(journal ClientEffectJournalAccess, loaded FileEffectJournal) (uint64, error) {
	if source, ok := journal.(interface{ currentGeneration() (uint64, error) }); ok {
		generation, err := source.currentGeneration()
		if err != nil || generation < loaded.Generation {
			return 0, ErrStateConflict
		}
		return generation, nil
	}
	if source, ok := journal.(interface{ Snapshot() (Snapshot, error) }); ok {
		snapshot, err := source.Snapshot()
		if err != nil || snapshot.Runtime.Validate() != nil || snapshot.Runtime.InstallationID != loaded.InstallationID || snapshot.Runtime.Generation < loaded.Generation {
			return 0, ErrStateConflict
		}
		return snapshot.Runtime.Generation, nil
	}
	return loaded.Generation, nil
}

func (store *PrivateFileEffectJournal) currentGeneration() (uint64, error) {
	if store == nil || store.state == nil {
		return 0, ErrStateClosed
	}
	snapshot, err := store.state.Load()
	return snapshot.Runtime.Generation, err
}
