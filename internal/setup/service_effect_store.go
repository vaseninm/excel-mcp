package setup

import "reflect"

// Every operation reacquires/revalidates the private pair and releases its OS
// lock BEFORE returning. This capability is intentionally different from the
// write-phase client journal: owner HTTPS identity also loads this private pair.
// A durable pending intent prevents concurrent masters from bootstrapping twice.
// No method here executes native effects or holds a lock during network I/O.
type PrivateServiceEffectJournal struct {
	platform Platform
	backend  StateBackend
	expected Snapshot
}

func NewPrivateServiceEffectJournal(platform Platform, backend StateBackend, expected Snapshot) (*PrivateServiceEffectJournal, error) {
	if _, err := validateServiceSnapshot(expected, platform); err != nil {
		return nil, err
	}
	access := &PrivateServiceEffectJournal{platform: platform, backend: backend, expected: expected}
	state, err := access.open()
	if err != nil {
		return nil, err
	}
	if err = state.Close(); err != nil {
		return nil, err
	}
	return access, nil
}

func (access *PrivateServiceEffectJournal) open() (*PrivateState, error) {
	if access == nil {
		return nil, ErrStateClosed
	}
	state, err := OpenPrivateState(access.platform, access.backend, false)
	if err != nil {
		return nil, err
	}
	snapshot, err := state.Load()
	if err != nil || !reflect.DeepEqual(snapshot, access.expected) {
		_ = state.Close()
		if err != nil {
			return nil, err
		}
		return nil, ErrStateConflict
	}
	return state, nil
}

func (access *PrivateServiceEffectJournal) Snapshot() (Snapshot, error) {
	state, err := access.open()
	if err != nil {
		return Snapshot{}, err
	}
	defer state.Close()
	return state.Load()
}

func serviceEffectsBound(journal FileEffectJournal, expected RuntimeConfig, platform Platform, history ...map[uint64]string) bool {
	agent, err := ManagedLaunchAgent(expected, platform)
	if err != nil || journal.InstallationID != agent.InstallationID {
		return false
	}
	for _, effect := range journal.Services {
		bound, valid := effectRuntimeDigest(expected, effect.Generation, history...)
		if !valid || effect.Agent != agent || effect.Origin != expected.Origin || effect.RuntimeSHA256 != bound {
			return false
		}
	}
	return true
}

func (access *PrivateServiceEffectJournal) Load() (FileEffectJournalSnapshot, error) {
	state, err := access.open()
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	defer state.Close()
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	return store.Load()
}

func (access *PrivateServiceEffectJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	state, err := access.open()
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	defer state.Close()
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	return store.Publish(before, next)
}
