package setup

import (
	"path"
	"reflect"

	"excel-mcp/internal/auth"
)

// This is an installation metadata view, not an auth cache or recovery action.
// The enrollment ledger is still opened, locked, read and CAS-published by the
// ordinary store. Runtime/status consumers never use this exception.
func (store PrivateEnrollmentStore) installationView() (*PrivateState, RuntimeConfig, error) {
	state, err := OpenPrivateState(store.Platform, store.Backend, false)
	if err == nil {
		snapshot, loadErr := state.Load()
		if loadErr == nil && sameManagedRuntimeScope(store.Expected, snapshot.Runtime) && validateManagedTLSSelection(state, snapshot) == nil {
			if store.setupGuard != nil && store.setupGuard(state, snapshot) != nil {
				_ = state.Close()
				return nil, RuntimeConfig{}, ErrEnrollmentConflict
			}
			return state, snapshot.Runtime, nil
		}
		if state.Close() != nil {
			return nil, RuntimeConfig{}, ErrEnrollmentConflict
		}
	}
	if store.setupGuard != nil {
		// Setup consent is exact-generation authority, never the TLS-only
		// pending-publication continuity exception used by existing sessions.
		return nil, RuntimeConfig{}, ErrEnrollmentConflict
	}
	// Opening recovery is read-only. No Resume/Recover/publish is called here.
	state, err = OpenPrivatePublicationRecovery(store.Platform, store.Backend)
	if err != nil {
		return nil, RuntimeConfig{}, ErrEnrollmentConflict
	}
	runtime, err := tlsPendingEnrollmentView(state, store.Expected)
	if err != nil {
		_ = state.Close()
		return nil, RuntimeConfig{}, ErrEnrollmentConflict
	}
	return state, runtime, nil
}

func tlsPendingEnrollmentView(state *PrivateState, expected RuntimeConfig) (RuntimeConfig, error) {
	pair, _, err := readInitialPublication(state.directory, state.platform)
	if err != nil || pair.Before == nil {
		return RuntimeConfig{}, ErrEnrollmentConflict
	}
	leaf, _, err := readTLSLeafPublication(state)
	if err != nil || leaf.Phase != tlsPreparedPhase {
		return RuntimeConfig{}, ErrEnrollmentConflict
	}
	candidate, installation := leaf.candidate()
	before := leaf.Before.snapshot()
	if candidate != pair.Runtime || !reflect.DeepEqual(installation, pair.Installation) || pair.Before.Runtime != before.Runtime ||
		!reflect.DeepEqual(pair.Before.Installation, before.Installation) || pair.Before.RuntimeProof.Identity != before.RuntimeFile.Identity ||
		pair.Before.RuntimeProof.SHA256 != before.RuntimeFile.SHA256 || pair.Before.InstallationProof.Identity != before.InstallationFile.Identity ||
		pair.Before.InstallationProof.SHA256 != before.InstallationFile.SHA256 || !sameManagedRuntimeScope(expected, before.Runtime) {
		return RuntimeConfig{}, ErrEnrollmentConflict
	}
	// Both actual targets must be the exact recorded before inode or the exact
	// prepared candidate inode. A hash-only match never grants this view.
	directory, ok := state.directory.(CheckpointStateDirectory)
	if !ok {
		return RuntimeConfig{}, ErrEnrollmentConflict
	}
	for _, item := range []struct {
		name     string
		prepared *StatePreparedFile
	}{{runtimeFile, pair.PreparedRuntime}, {installationFile, pair.PreparedInstallation}} {
		decision, err := privatePairFileDecision(directory, item.name, item.prepared, pair.beforeProof(item.name))
		if err != nil || (pair.Phase == EffectCommitted && decision.Phase != EffectCommitted) {
			return RuntimeConfig{}, ErrEnrollmentConflict
		}
	}
	names, err := directory.Names()
	if err != nil {
		return RuntimeConfig{}, ErrEnrollmentConflict
	}
	for _, name := range names {
		if name == tlsLeafStageDirectory {
			return RuntimeConfig{}, ErrEnrollmentConflict // pair intent requires published leaf
		}
		if statePreparedName(name) {
			var prepared *StatePreparedFile
			for _, item := range []*StatePreparedFile{pair.PreparedRuntime, pair.PreparedInstallation} {
				if item != nil && item.Name == name {
					prepared = item
				}
			}
			proof, err := directory.ReadProof(name)
			if prepared == nil || err != nil || proof != prepared.Proof {
				return RuntimeConfig{}, ErrEnrollmentConflict
			}
		}
	}
	anchor, err := initialTLSAnchor(state, before)
	if err != nil {
		return RuntimeConfig{}, ErrEnrollmentConflict
	}
	// Native proof + signature/profile verification of the entire recorded
	// lineage establishes unchanged CA scope even when Expected predates it.
	for _, record := range append(append([]tlsLeafDirectoryRecord(nil), leaf.History...), leaf.Leaf) {
		files, err := tlsLeafFilesForRecord(state, record)
		if err != nil {
			return RuntimeConfig{}, ErrEnrollmentConflict
		}
		if _, err := files.verify(record, false, anchor, record.Info.LeafNotBefore); err != nil {
			return RuntimeConfig{}, ErrEnrollmentConflict
		}
	}
	if err := state.directory.CheckPrivateFiles([]string{"auth/pairing.json"}); err != nil {
		return RuntimeConfig{}, ErrEnrollmentConflict
	}
	owner, err := auth.LoadPairingCredential(auth.PairingConfig{Directory: path.Join(before.Runtime.StateDir, "auth")})
	if err != nil {
		return RuntimeConfig{}, ErrEnrollmentConflict
	}
	owner.Close()
	return before.Runtime, nil
}
