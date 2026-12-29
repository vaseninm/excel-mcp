package setup

import (
	"encoding/json"
	"errors"
	"time"
)

const MaxPrivatePairHistory = 32

type PrivatePairBefore struct {
	Runtime           RuntimeConfig `json:"runtime"`
	Installation      Installation  `json:"installation"`
	RuntimeProof      FileProof     `json:"runtime_proof"`
	InstallationProof FileProof     `json:"installation_proof"`
}

func (before PrivatePairBefore) Validate(platform Platform) error {
	runtimeRaw, err := json.Marshal(before.Runtime)
	installationRaw, installationErr := json.Marshal(before.Installation)
	if err != nil || installationErr != nil || before.Runtime.ValidatePlatform(platform) != nil || before.Installation.Validate() != nil ||
		before.Installation.InstallationID != before.Runtime.InstallationID || before.Installation.Generation != before.Runtime.Generation ||
		before.Installation.RuntimeSHA256 != contentDigest(runtimeRaw) || before.RuntimeProof.validate(true) != nil || !before.RuntimeProof.Exists || before.RuntimeProof.Mode != 0o600 ||
		before.InstallationProof.validate(true) != nil || !before.InstallationProof.Exists || before.InstallationProof.Mode != 0o600 ||
		before.RuntimeProof.SHA256 != contentDigest(runtimeRaw) || before.InstallationProof.SHA256 != contentDigest(installationRaw) {
		return ErrInvalidModel
	}
	return nil
}

type PrivatePairCommit struct {
	Generation   uint64    `json:"generation"`
	Runtime      FileProof `json:"runtime"`
	Installation FileProof `json:"installation"`
	CommittedAt  time.Time `json:"committed_at"`
}

func validPrivatePairUpdate(beforeRuntime RuntimeConfig, beforeInstallation Installation, runtime RuntimeConfig, installation Installation) bool {
	return beforeRuntime.Generation != ^uint64(0) && runtime.Generation == beforeRuntime.Generation+1 && runtime.InstallationID == beforeRuntime.InstallationID &&
		installation.InstallationID == runtime.InstallationID && installation.Generation == runtime.Generation && installation.CreatedAt == beforeInstallation.CreatedAt &&
		!installation.UpdatedAt.Before(beforeInstallation.UpdatedAt) && runtime.StateDir == beforeRuntime.StateDir && runtime.AppBundle == beforeRuntime.AppBundle &&
		runtime.Executable == beforeRuntime.Executable && runtime.Listen == beforeRuntime.Listen && runtime.Origin == beforeRuntime.Origin &&
		runtime.TLS.AnchorGeneration == beforeRuntime.TLS.AnchorGeneration &&
		(runtime.TLS == beforeRuntime.TLS || (runtime.TLS.CA == beforeRuntime.TLS.CA && runtime.TLS.LeafGeneration == runtime.Generation &&
			runtime.TLS.LeafGeneration > beforeRuntime.TLS.LeafGeneration))
}

func (record InitialPublication) beforeProof(name string) FileProof {
	if record.Before == nil {
		return FileProof{}
	}
	if name == runtimeFile {
		return record.Before.RuntimeProof
	}
	return record.Before.InstallationProof
}

// PublishJournalled preserves the prior committed private pair in the record,
// plus bounded commit-proof history. It rejects stale snapshots, endpoint/CA
// changes, unproven leaf selection, pending records and history overflow.
// Model data is not effect consent; the caller still owns the approved workflow.
func (state *PrivateState) PublishJournalled(before Snapshot, runtime RuntimeConfig, installation Installation, now time.Time) (Snapshot, error) {
	if state == nil {
		return Snapshot{}, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.publishJournalled(before, runtime, installation, now)
}

func (state *PrivateState) publishJournalled(before Snapshot, runtime RuntimeConfig, installation Installation, now time.Time) (Snapshot, error) {
	return state.publishJournalledWithCheckpoint(before, runtime, installation, now, nil)
}

func (state *PrivateState) publishJournalledWithCheckpoint(before Snapshot, runtime RuntimeConfig, installation Installation, now time.Time, checkpoint func(string) error) (Snapshot, error) {
	if state.directory == nil {
		return Snapshot{}, ErrStateClosed
	}
	directory, ok := state.directory.(CheckpointStateDirectory)
	if !ok {
		return Snapshot{}, ErrUnsupportedPlatform
	}
	current, err := state.load()
	if err != nil {
		return Snapshot{}, err
	}
	if before.RuntimeFile != current.RuntimeFile || before.InstallationFile != current.InstallationFile {
		return Snapshot{}, ErrStateConflict
	}
	previous, stamp, err := readInitialPublication(directory, state.platform)
	if err != nil {
		return Snapshot{}, err
	} // Legacy/manual state is not converted silently.
	if previous.Phase != EffectCommitted || previous.Runtime.Generation != current.Runtime.Generation || len(previous.History) >= MaxPrivatePairHistory ||
		!timestamp(now) || now.Before(previous.UpdatedAt) || runtime.ValidatePlatform(state.platform) != nil || installation.Validate() != nil ||
		!validPrivatePairUpdate(current.Runtime, current.Installation, runtime, installation) {
		return Snapshot{}, ErrStateConflict
	}
	if runtime.TLS != current.Runtime.TLS {
		if err := validateTLSLeafPublication(state, current, runtime, now); err != nil {
			return Snapshot{}, err
		}
	} else {
		leaf, _, err := readTLSLeafPublication(state)
		if err != nil && !errors.Is(err, ErrStateMissing) {
			return Snapshot{}, err
		}
		if err == nil && leaf.Phase != EffectCommitted {
			return Snapshot{}, ErrTLSPublication
		}
	}
	runtimeProof, err := directory.ReadProof(runtimeFile)
	if err != nil {
		return Snapshot{}, err
	}
	installationProof, err := directory.ReadProof(installationFile)
	if err != nil {
		return Snapshot{}, err
	}
	if !matchesCommittedPrivatePair(state.platform, previous, [2]FileProof{runtimeProof, installationProof}) {
		return Snapshot{}, ErrStateConflict
	}
	prior := PrivatePairBefore{Runtime: current.Runtime, Installation: current.Installation, RuntimeProof: runtimeProof, InstallationProof: installationProof}
	history := append(append([]PrivatePairCommit(nil), previous.History...), PrivatePairCommit{Generation: current.Runtime.Generation, Runtime: runtimeProof, Installation: installationProof, CommittedAt: previous.UpdatedAt})
	next := InitialPublication{Version: ModelVersion, Runtime: runtime, Installation: installation, Before: &prior, History: history, AnchorSelection: previous.AnchorSelection, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
	if next.Validate(state.platform) != nil {
		return Snapshot{}, ErrInvalidModel
	}
	raw, err := json.Marshal(next)
	if err != nil || len(raw) > MaxDocumentBytes {
		return Snapshot{}, ErrInvalidModel
	}
	if err := directory.Publish(initialPublicationFile, raw, &stamp); err != nil {
		return Snapshot{}, err
	}
	if checkpoint != nil && checkpoint("pair:intent") != nil {
		return Snapshot{}, ErrStateDurability
	}
	return state.finishInitialPublicationWithCheckpoint(directory, now, checkpoint)
}

func OpenPrivatePublicationRecovery(platform Platform, backend StateBackend) (*PrivateState, error) {
	return openPrivatePairRecovery(platform, backend, false)
}

// ResumePrivatePublication finishes only the recorded exact generation under
// the existing lock. Original ID/origin/keys are preserved; neither a changed
// target nor a missing formerly existing file can be repaired by blind replay.
func (state *PrivateState) ResumePrivatePublication(now time.Time) (Snapshot, error) {
	if state == nil {
		return Snapshot{}, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.directory == nil {
		return Snapshot{}, ErrStateClosed
	}
	directory, ok := state.directory.(CheckpointStateDirectory)
	if !ok {
		return Snapshot{}, ErrUnsupportedPlatform
	}
	return state.finishInitialPublication(directory, now)
}
