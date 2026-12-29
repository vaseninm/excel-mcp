package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path"
	"sync"
	"time"
)

var (
	ErrRuntimeMissing  = errors.New("runtime configuration is missing")
	ErrRuntimeInvalid  = errors.New("runtime configuration is invalid")
	ErrStateMissing    = errors.New("setup state is missing")
	ErrStateCorrupt    = errors.New("setup state is corrupt or incomplete")
	ErrUnmanagedState  = errors.New("existing state is not owned by setup")
	ErrUnsafePath      = errors.New("setup state path has unsafe ownership, type or permissions")
	ErrStateLocked     = errors.New("another setup process owns the installation lock")
	ErrStateConflict   = errors.New("setup state changed since it was loaded")
	ErrStateIO         = errors.New("setup private-state I/O failed")
	ErrStateDurability = errors.New("setup publication durability is unknown; reload required")
	ErrStateClosed     = errors.New("setup state is closed")
)

const (
	installationFile = "installation.json"
	runtimeFile      = "runtime.json"
	lockFile         = "setup.lock"
)

// StateBackend is a private filesystem capability. The default implementation
// uses anchored no-follow descriptors, exact owner modes, a nonblocking lock,
// bounded reads and durable compare-before-publish. Tests can inject failures.
type StateBackend interface {
	OpenPrivateDirectory(string, int, bool) (StateDirectory, error)
}

type FileStamp struct {
	Identity string
	SHA256   string
}

type StoredFile struct {
	Data  []byte
	Stamp FileStamp
}

type StateDirectory interface {
	Names() ([]string, error)
	Lock(create bool) error
	Read(name string) (StoredFile, error)
	Publish(name string, data []byte, before *FileStamp) error
	CheckPrivateFiles(relativeNames []string) error
	Close() error
}

type Snapshot struct {
	Runtime          RuntimeConfig
	Installation     Installation
	RuntimeFile      FileStamp
	InstallationFile FileStamp
}

// PrivateState never opens auth/recovery files or generates their keys. A
// mismatch after a partial publish is deliberately fail-closed; the effect
// journal/reconciliation workflow must decide whether to finish or repair it.
type PrivateState struct {
	mu        sync.Mutex
	directory StateDirectory
	platform  Platform
	fresh     bool
}

// OpenPrivateState only creates the state root/lock when create is explicit and
// the root is empty. It refuses existing manual/corrupt state before any write.
// A read-only open creates neither directories nor the lock file.
func OpenPrivateState(platform Platform, backend StateBackend, create bool) (*PrivateState, error) {
	if err := platform.Validate(); err != nil {
		return nil, err
	}
	if backend == nil {
		backend = LocalStateBackend{}
	}
	directory, err := backend.OpenPrivateDirectory(path.Join(platform.ConfigDir, "excel-live-mcp"), platform.UserID, create)
	if err != nil {
		return nil, err
	}
	failed := true
	defer func() {
		if failed {
			_ = directory.Close()
		}
	}()
	names, err := directory.Names()
	if err != nil {
		return nil, err
	}
	fresh := len(names) == 0
	locked := false
	if !fresh {
		foundInstallation, foundRuntime, foundLock := false, false, false
		for _, name := range names {
			foundInstallation = foundInstallation || name == installationFile
			foundRuntime = foundRuntime || name == runtimeFile
			foundLock = foundLock || name == lockFile
		}
		if foundLock {
			if err := directory.Lock(false); err != nil {
				return nil, err
			}
			locked = true
		}
		if !foundInstallation && !foundRuntime {
			if foundLock {
				return nil, ErrStateCorrupt
			}
			return nil, ErrUnmanagedState
		}
		if !foundRuntime {
			return nil, errors.Join(ErrStateCorrupt, ErrRuntimeMissing)
		}
		if !foundInstallation {
			return nil, ErrStateCorrupt
		}
	}
	if fresh && !create {
		return nil, ErrStateMissing
	}
	if !locked {
		if err := directory.Lock(fresh && create); err != nil {
			return nil, err
		}
	}
	state := &PrivateState{directory: directory, platform: platform, fresh: fresh}
	// Re-read under the lock, never silently adopt a concurrent publication.
	if fresh {
		names, err = directory.Names()
		if err != nil {
			return nil, err
		}
		if len(names) != 1 || names[0] != lockFile {
			return nil, ErrStateConflict
		}
	} else {
		if _, err := state.load(); err != nil {
			return nil, err
		}
	}
	failed = false
	return state, nil
}

func (state *PrivateState) Load() (Snapshot, error) {
	if state == nil {
		return Snapshot{}, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.load()
}

func (state *PrivateState) load() (Snapshot, error) {
	if state.directory == nil {
		return Snapshot{}, ErrStateClosed
	}
	runtimeFileData, err := state.directory.Read(runtimeFile)
	if err != nil {
		if errors.Is(err, ErrStateMissing) {
			return Snapshot{}, errors.Join(ErrStateCorrupt, ErrRuntimeMissing)
		}
		return Snapshot{}, err
	}
	installationFileData, err := state.directory.Read(installationFile)
	if err != nil {
		if errors.Is(err, ErrStateMissing) {
			return Snapshot{}, ErrStateCorrupt
		}
		return Snapshot{}, err
	}
	runtime, err := ReadRuntime(bytes.NewReader(runtimeFileData.Data))
	if err != nil || runtime.ValidatePlatform(state.platform) != nil {
		return Snapshot{}, errors.Join(ErrStateCorrupt, ErrRuntimeInvalid)
	}
	installation, err := ReadInstallation(bytes.NewReader(installationFileData.Data))
	if err != nil || installation.InstallationID != runtime.InstallationID || installation.Generation != runtime.Generation ||
		installation.RuntimeSHA256 != contentDigest(runtimeFileData.Data) {
		return Snapshot{}, ErrStateCorrupt
	}
	// Journalled first publication is not visible to ordinary consumers until
	// its pair commit is durable. Legacy states without this record still load.
	if record, _, recordErr := readInitialPublication(state.directory, state.platform); recordErr == nil {
		if record.Phase != EffectCommitted || record.Runtime.Generation != runtime.Generation || record.Runtime.InstallationID != runtime.InstallationID || record.Runtime.Listen != runtime.Listen ||
			record.Runtime.Origin != runtime.Origin || record.Runtime.StateDir != runtime.StateDir || record.Runtime.AppBundle != runtime.AppBundle || record.Installation.CreatedAt != installation.CreatedAt {
			return Snapshot{}, ErrStateCorrupt
		}
		{
			directory, ok := state.directory.(CheckpointStateDirectory)
			if !ok {
				return Snapshot{}, ErrUnsupportedPlatform
			}
			var observed [2]FileProof
			for index, item := range []struct {
				name  string
				stamp FileStamp
			}{{runtimeFile, runtimeFileData.Stamp}, {installationFile, installationFileData.Stamp}} {
				proof, err := directory.ReadProof(item.name)
				if err != nil {
					return Snapshot{}, ErrStateCorrupt
				}
				if proof.Identity != item.stamp.Identity || proof.SHA256 != item.stamp.SHA256 {
					return Snapshot{}, ErrStateConflict
				}
				observed[index] = proof
			}
			if !matchesCommittedPrivatePair(state.platform, record, observed) {
				return Snapshot{}, ErrStateCorrupt
			}
		}
	} else if !errors.Is(recordErr, ErrStateMissing) {
		return Snapshot{}, recordErr
	} else if runtime.TLS.AnchorGeneration != 0 {
		return Snapshot{}, ErrStateCorrupt // Never admit a syntax-only root in legacy state.
	}
	return Snapshot{Runtime: runtime, Installation: installation, RuntimeFile: runtimeFileData.Stamp, InstallationFile: installationFileData.Stamp}, nil
}

func (state *PrivateState) Initialize(runtime RuntimeConfig, now time.Time) (Snapshot, error) {
	if state == nil {
		return Snapshot{}, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.directory == nil {
		return Snapshot{}, ErrStateClosed
	}
	if !state.fresh {
		return Snapshot{}, ErrStateConflict
	}
	if err := runtime.ValidatePlatform(state.platform); err != nil {
		return Snapshot{}, err
	}
	if runtime.Generation != 1 || !timestamp(now) {
		return Snapshot{}, ErrInvalidModel
	}
	names, err := state.directory.Names()
	if err != nil {
		return Snapshot{}, err
	}
	if len(names) != 1 || names[0] != lockFile {
		return Snapshot{}, ErrStateConflict
	}
	runtimeData, err := json.Marshal(runtime)
	if err != nil {
		return Snapshot{}, ErrInvalidModel
	}
	installation := Installation{Version: ModelVersion, InstallationID: runtime.InstallationID, Generation: runtime.Generation,
		RuntimeSHA256: contentDigest(runtimeData), State: StateConfigured, CreatedAt: now, UpdatedAt: now, Resources: []OwnedResource{}}
	installationData, err := json.Marshal(installation)
	if err != nil {
		return Snapshot{}, ErrInvalidModel
	}
	// As soon as publication starts, retry cannot generate a replacement ID.
	state.fresh = false
	if err := state.directory.Publish(runtimeFile, runtimeData, nil); err != nil {
		return Snapshot{}, err
	}
	if err := state.directory.Publish(installationFile, installationData, nil); err != nil {
		return Snapshot{}, err
	}
	return state.load()
}

// Publish replaces each owned private file atomically and durably. This is not
// a two-file transaction: publication interruption is visible as corrupt or
// mismatched generation, for later journal reconciliation (not key regeneration).
func (state *PrivateState) Publish(before Snapshot, runtime RuntimeConfig, installation Installation) (Snapshot, error) {
	if state == nil {
		return Snapshot{}, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.directory == nil {
		return Snapshot{}, ErrStateClosed
	}
	current, err := state.load()
	if err != nil {
		return Snapshot{}, err
	}
	if before.RuntimeFile != current.RuntimeFile || before.InstallationFile != current.InstallationFile {
		return Snapshot{}, ErrStateConflict
	}
	if _, _, err := readInitialPublication(state.directory, state.platform); err == nil {
		return Snapshot{}, ErrStateConflict // Managed journalled states must use PublishJournalled.
	} else if !errors.Is(err, ErrStateMissing) {
		return Snapshot{}, err
	}
	if err := runtime.ValidatePlatform(state.platform); err != nil {
		return Snapshot{}, err
	}
	if err := installation.Validate(); err != nil {
		return Snapshot{}, err
	}
	if runtime.TLS.AnchorGeneration != 0 || current.Runtime.Generation == ^uint64(0) || runtime.Generation != current.Runtime.Generation+1 ||
		runtime.InstallationID != current.Runtime.InstallationID || installation.InstallationID != runtime.InstallationID ||
		installation.Generation != runtime.Generation || installation.CreatedAt != current.Installation.CreatedAt ||
		installation.UpdatedAt.Before(current.Installation.UpdatedAt) || runtime.StateDir != current.Runtime.StateDir ||
		runtime.AppBundle != current.Runtime.AppBundle || runtime.Listen != current.Runtime.Listen || runtime.Origin != current.Runtime.Origin {
		return Snapshot{}, ErrStateConflict
	}
	runtimeData, err := json.Marshal(runtime)
	if err != nil || installation.RuntimeSHA256 != contentDigest(runtimeData) {
		return Snapshot{}, ErrInvalidModel
	}
	installationData, err := json.Marshal(installation)
	if err != nil {
		return Snapshot{}, ErrInvalidModel
	}
	if err := state.directory.Publish(runtimeFile, runtimeData, &current.RuntimeFile); err != nil {
		return Snapshot{}, err
	}
	if err := state.directory.Publish(installationFile, installationData, &current.InstallationFile); err != nil {
		return Snapshot{}, err
	}
	return state.load()
}

func (state *PrivateState) Close() error {
	if state == nil {
		return nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.directory == nil {
		return nil
	}
	directory := state.directory
	state.directory = nil
	return directory.Close()
}

func contentDigest(data []byte) string {
	value := sha256.Sum256(data)
	return hex.EncodeToString(value[:])
}

// LocalStateBackend has no environment-variable/path discovery side effects.
type LocalStateBackend struct{}
