package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"path"
	goruntime "runtime"
	"strconv"
	"strings"
	"time"
)

const initialPublicationFile = "initial-publication.json"

type StatePreparedFile struct {
	Name  string    `json:"name"`
	Proof FileProof `json:"proof"`
}

func (prepared StatePreparedFile) Validate() error {
	const prefix = ".setup-publish-"
	if len(prepared.Name) != len(prefix)+32 || prepared.Name[:len(prefix)] != prefix || !lowerHex(prepared.Name[len(prefix):], 32) ||
		!prepared.Proof.Exists || prepared.Proof.Mode != 0o600 || prepared.Proof.validate(true) != nil {
		return ErrInvalidModel
	}
	return nil
}

type StateFileCheckpoint func(StatePreparedFile) error
type CheckpointStateDirectory interface {
	StateDirectory
	ReadProof(string) (FileProof, error)
	PublishCheckpoint(string, []byte, *FileStamp, StateFileCheckpoint) error
	CleanupPrepared(StatePreparedFile) error
}

// The private-pair record contains no secrets and cannot change an installed
// endpoint. It authorizes no external service/trust/client effect.
// Partial private publication remains unreadable by ordinary runtime consumers.
type InitialPublication struct {
	Version              int                 `json:"version"`
	Runtime              RuntimeConfig       `json:"runtime"`
	Installation         Installation        `json:"installation"`
	Before               *PrivatePairBefore  `json:"before,omitempty"`
	History              []PrivatePairCommit `json:"history,omitempty"`
	AnchorSelection      *FileProof          `json:"anchor_selection,omitempty"`
	PreparedRuntime      *StatePreparedFile  `json:"prepared_runtime,omitempty"`
	PreparedInstallation *StatePreparedFile  `json:"prepared_installation,omitempty"`
	Phase                EffectPhase         `json:"phase"`
	CreatedAt            time.Time           `json:"created_at"`
	UpdatedAt            time.Time           `json:"updated_at"`
}

func (record InitialPublication) Validate(platform Platform) error {
	raw, err := json.Marshal(record.Runtime)
	if err != nil || version(record.Version) != nil || record.Runtime.ValidatePlatform(platform) != nil || record.Installation.Validate() != nil ||
		record.Installation.InstallationID != record.Runtime.InstallationID || record.Installation.Generation != record.Runtime.Generation || record.Installation.RuntimeSHA256 != contentDigest(raw) ||
		!timestamp(record.CreatedAt) || !timestamp(record.UpdatedAt) || record.UpdatedAt.Before(record.CreatedAt) || record.Installation.UpdatedAt.After(record.CreatedAt) {
		return ErrInvalidModel
	}
	if record.Before == nil {
		if record.Runtime.Generation != 1 || record.Runtime.TLS.AnchorGeneration != 0 || len(record.Installation.Resources) != 0 || record.Installation.State != StateConfigured ||
			record.Installation.CreatedAt != record.CreatedAt || record.Installation.UpdatedAt != record.CreatedAt || len(record.History) != 0 {
			return ErrInvalidModel
		}
	} else {
		if record.Before.Validate(platform) != nil || (!validPrivatePairUpdate(record.Before.Runtime, record.Before.Installation, record.Runtime, record.Installation) &&
			!(record.AnchorSelection != nil && validAnchorPairShape(record.Before.Runtime, record.Before.Installation, record.Runtime, record.Installation))) ||
			len(record.History) == 0 || len(record.History) > MaxPrivatePairHistory || uint64(len(record.History)) != record.Before.Runtime.Generation {
			return ErrInvalidModel
		}
		for index, old := range record.History {
			if old.Generation != uint64(index)+1 || old.Runtime.validate(true) != nil || !old.Runtime.Exists || old.Runtime.Mode != 0o600 ||
				old.Installation.validate(true) != nil || !old.Installation.Exists || old.Installation.Mode != 0o600 || !timestamp(old.CommittedAt) || old.CommittedAt.After(record.CreatedAt) ||
				(index > 0 && old.CommittedAt.Before(record.History[index-1].CommittedAt)) {
				return ErrInvalidModel
			}
		}
		last := record.History[len(record.History)-1]
		if last.Runtime != record.Before.RuntimeProof || last.Installation != record.Before.InstallationProof {
			return ErrInvalidModel
		}
	}
	if (record.AnchorSelection == nil) != (record.Runtime.TLS.AnchorGeneration == 0) || record.AnchorSelection != nil &&
		(record.AnchorSelection.validate(true) != nil || !record.AnchorSelection.Exists || record.AnchorSelection.Mode != 0o600) {
		return ErrInvalidModel
	}
	installationRaw, err := json.Marshal(record.Installation)
	if err != nil {
		return ErrInvalidModel
	}
	for _, item := range []struct {
		prepared *StatePreparedFile
		hash     string
	}{{record.PreparedRuntime, contentDigest(raw)}, {record.PreparedInstallation, contentDigest(installationRaw)}} {
		if item.prepared != nil && (item.prepared.Validate() != nil || item.prepared.Proof.SHA256 != item.hash) {
			return ErrInvalidModel
		}
	}
	if record.PreparedInstallation != nil && record.PreparedRuntime == nil {
		return ErrInvalidModel
	}
	if record.PreparedRuntime != nil && record.PreparedInstallation != nil && (record.PreparedRuntime.Name == record.PreparedInstallation.Name || record.PreparedRuntime.Proof.Identity == record.PreparedInstallation.Proof.Identity) {
		return ErrInvalidModel
	}
	if record.Phase != EffectIntent && record.Phase != EffectCommitted {
		return ErrInvalidModel
	}
	if record.Phase == EffectCommitted && (record.PreparedRuntime == nil || record.PreparedInstallation == nil) {
		return ErrInvalidModel
	}
	return nil
}

func readInitialPublication(directory StateDirectory, platform Platform) (InitialPublication, FileStamp, error) {
	file, err := directory.Read(initialPublicationFile)
	if err != nil {
		return InitialPublication{}, FileStamp{}, err
	}
	native, ok := directory.(CheckpointStateDirectory)
	if !ok {
		return InitialPublication{}, FileStamp{}, ErrUnsupportedPlatform
	}
	proof, err := native.ReadProof(initialPublicationFile)
	if err != nil || !proof.Exists || proof.Identity != file.Stamp.Identity || proof.SHA256 != file.Stamp.SHA256 {
		return InitialPublication{}, FileStamp{}, ErrStateCorrupt
	}
	var record InitialPublication
	if decode(bytes.NewReader(file.Data), &record) != nil || record.Validate(platform) != nil {
		return InitialPublication{}, FileStamp{}, ErrStateCorrupt
	}
	if err := validateNativeAnchorSelection(directory, platform, record); err != nil {
		return InitialPublication{}, FileStamp{}, err
	}
	return record, file.Stamp, nil
}

// InitializeJournalled is the managed first-publication path. Legacy Initialize
// remains compatible. After the first intent write, the installation ID cannot
// be regenerated by retry; explicit private recovery uses this same record.
func (state *PrivateState) InitializeJournalled(runtime RuntimeConfig, now time.Time) (Snapshot, error) {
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
	directory, ok := state.directory.(CheckpointStateDirectory)
	if !ok {
		return Snapshot{}, ErrUnsupportedPlatform
	}
	if runtime.ValidatePlatform(state.platform) != nil || runtime.Generation != 1 || !timestamp(now) {
		return Snapshot{}, ErrInvalidModel
	}
	names, err := directory.Names()
	if err != nil {
		return Snapshot{}, err
	}
	if len(names) != 1 || names[0] != lockFile {
		return Snapshot{}, ErrStateConflict
	}
	runtimeRaw, _ := json.Marshal(runtime)
	installation := Installation{Version: ModelVersion, InstallationID: runtime.InstallationID, Generation: 1, RuntimeSHA256: contentDigest(runtimeRaw), State: StateConfigured, CreatedAt: now, UpdatedAt: now, Resources: []OwnedResource{}}
	record := InitialPublication{Version: ModelVersion, Runtime: runtime, Installation: installation, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
	if record.Validate(state.platform) != nil {
		return Snapshot{}, ErrInvalidModel
	}
	raw, _ := json.Marshal(record)
	state.fresh = false
	if err := directory.Publish(initialPublicationFile, raw, nil); err != nil {
		return Snapshot{}, err
	}
	return state.finishInitialPublication(directory, now)
}

// OpenInitialPublicationRecovery acquires only an existing private root/lock.
// It never creates state, adopts a manual installation or opens auth/recovery
// keys. Callers must explicitly approve resuming the recorded initial setup.
func OpenInitialPublicationRecovery(platform Platform, backend StateBackend) (*PrivateState, error) {
	return openPrivatePairRecovery(platform, backend, true)
}

func openPrivatePairRecovery(platform Platform, backend StateBackend, initialOnly bool) (*PrivateState, error) {
	if platform.Validate() != nil {
		return nil, ErrInvalidModel
	}
	if backend == nil {
		backend = LocalStateBackend{}
	}
	directory, err := backend.OpenPrivateDirectory(path.Join(platform.ConfigDir, "excel-live-mcp"), platform.UserID, false)
	if err != nil {
		return nil, err
	}
	failed := true
	defer func() {
		if failed {
			_ = directory.Close()
		}
	}()
	if err := directory.Lock(false); err != nil {
		return nil, err
	}
	names, err := directory.Names()
	if err != nil {
		return nil, err
	}
	record, _, err := readInitialPublication(directory, platform)
	if err != nil {
		return nil, err
	}
	if initialOnly && record.Runtime.Generation != 1 {
		return nil, ErrStateConflict
	}
	tlsNames := map[string]bool{}
	removalOwned := false
	erasureOwned := false
	if !initialOnly && record.Before != nil {
		state := &PrivateState{directory: directory, platform: platform}
		tlsNames, err = ownedTLSRecoveryNames(state, record)
		if err != nil {
			return nil, err
		}
		_, _, removalErr := boundSSLTrustRemovalLocked(state, record)
		if removalErr != nil && !errors.Is(removalErr, ErrStateMissing) {
			return nil, removalErr
		}
		removalOwned = removalErr == nil
		_, _, erasureErr := boundRecoveryErasureLocked(state, record)
		if erasureErr != nil && !errors.Is(erasureErr, ErrStateMissing) {
			return nil, erasureErr
		}
		erasureOwned = erasureErr == nil
	}
	for _, name := range names {
		allowedInstalled := !initialOnly && record.Before != nil && (name == "auth" || name == "recovery" || name == "tls" || name == "operations" || name == "sessions" || name == "setup" || name == "backups" || name == "serve.lock" || name == initialListenerFile || windowsStateName(platform, name))
		if name != lockFile && name != runtimeFile && name != installationFile && name != initialPublicationFile && !statePreparedName(name) && !allowedInstalled && !tlsNames[name] && !(name == sslTrustRemovalFile && removalOwned) && !(name == recoveryErasureFile && erasureOwned) {
			return nil, ErrUnmanagedState
		}
	}
	if _, ok := directory.(CheckpointStateDirectory); !ok {
		return nil, ErrUnsupportedPlatform
	}
	failed = false
	return &PrivateState{directory: directory, platform: platform}, nil
}

func statePreparedName(name string) bool {
	const prefix = ".setup-publish-"
	return len(name) == len(prefix)+32 && name[:len(prefix)] == prefix && lowerHex(name[len(prefix):], 32)
}

// InitialPublicationStatus is read-only classification under the existing lock.
// No hash-only matches are adopted; the prepared inode/native metadata must
// match exactly. Missing record/checkpoint or substituted files fail closed.
func (state *PrivateState) InitialPublicationStatus() (InitialPublication, FileEffectDecision, FileEffectDecision, error) {
	if state == nil {
		return InitialPublication{}, FileEffectDecision{}, FileEffectDecision{}, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.directory == nil {
		return InitialPublication{}, FileEffectDecision{}, FileEffectDecision{}, ErrStateClosed
	}
	directory, ok := state.directory.(CheckpointStateDirectory)
	if !ok {
		return InitialPublication{}, FileEffectDecision{}, FileEffectDecision{}, ErrUnsupportedPlatform
	}
	record, _, err := readInitialPublication(directory, state.platform)
	if err != nil {
		return record, FileEffectDecision{}, FileEffectDecision{}, err
	}
	if record.Phase == EffectCommitted {
		var observed [2]FileProof
		for index, name := range []string{runtimeFile, installationFile} {
			observed[index], err = directory.ReadProof(name)
			if err != nil {
				return record, FileEffectDecision{}, FileEffectDecision{}, err
			}
		}
		if !matchesCommittedPrivatePair(state.platform, record, observed) {
			conflict := FileEffectDecision{Phase: EffectConflict}
			return record, conflict, conflict, ErrStateConflict
		}
		committed := FileEffectDecision{Phase: EffectCommitted}
		return record, committed, committed, nil
	}
	rt, err := privatePairFileDecision(directory, runtimeFile, record.PreparedRuntime, record.beforeProof(runtimeFile))
	if err != nil {
		return record, rt, FileEffectDecision{}, err
	}
	install, err := privatePairFileDecision(directory, installationFile, record.PreparedInstallation, record.beforeProof(installationFile))
	return record, rt, install, err
}

// Darwin can renumber a mounted volume. Recognize the two already committed,
// owner-checked files only when both move together and both inodes, byte
// digests and file metadata still match. Keep exact proofs for pending
// publications, native effects and compare-before-write checks.
func matchesCommittedPrivatePair(platform Platform, record InitialPublication, observed [2]FileProof) bool {
	if record.Phase != EffectCommitted || record.PreparedRuntime == nil || record.PreparedInstallation == nil {
		return false
	}
	expected := [2]FileProof{record.PreparedRuntime.Proof, record.PreparedInstallation.Proof}
	if expected == observed {
		return true
	}
	if platform.OS != "darwin" {
		return false
	}
	var oldDevices, newDevices [2]string
	for index, current := range observed {
		oldDev, oldInode, oldOK := splitPrivateFileIdentity(expected[index].Identity)
		newDev, newInode, newOK := splitPrivateFileIdentity(current.Identity)
		if !oldOK || !newOK || oldInode != newInode {
			return false
		}
		oldDevices[index], newDevices[index] = oldDev, newDev
		current.Identity = expected[index].Identity
		if current != expected[index] {
			return false
		}
	}
	return oldDevices[0] == oldDevices[1] && newDevices[0] == newDevices[1] && oldDevices[0] != newDevices[0]
}

func splitPrivateFileIdentity(identity string) (device, inode string, valid bool) {
	device, inode, found := strings.Cut(identity, ":")
	if !found {
		return "", "", false
	}
	dev, devErr := strconv.ParseUint(device, 10, 64)
	ino, inoErr := strconv.ParseUint(inode, 10, 64)
	return device, inode, devErr == nil && inoErr == nil && ino > 0 &&
		strconv.FormatUint(dev, 10) == device && strconv.FormatUint(ino, 10) == inode
}

// A verified device-number change is scoped to one recorded and one current
// device. Live stamps remain unchanged for concurrent-update checks.
type deviceRenumbering struct{ recorded, current string }

func observedDeviceRenumbering(platformOS, recorded, current string) deviceRenumbering {
	old, oldInode, oldOK := splitPrivateFileIdentity(recorded)
	new, newInode, newOK := splitPrivateFileIdentity(current)
	if platformOS == "darwin" && oldOK && newOK && oldInode == newInode && old != new {
		return deviceRenumbering{recorded: old, current: new}
	}
	return deviceRenumbering{}
}

func (change deviceRenumbering) matches(recorded, current string) bool {
	if recorded == current {
		return true
	}
	return change.renumbers(recorded, current)
}

func (change deviceRenumbering) renumbers(recorded, current string) bool {
	old, oldInode, oldOK := splitPrivateFileIdentity(recorded)
	new, newInode, newOK := splitPrivateFileIdentity(current)
	return change.recorded != "" && oldOK && newOK && old == change.recorded && new == change.current && oldInode == newInode
}

func (change deviceRenumbering) matchesFile(recorded, current FileProof) bool {
	if !change.matches(recorded.Identity, current.Identity) {
		return false
	}
	current.Identity = recorded.Identity
	return recorded == current
}

// Each committed receipt is written under whatever number the volume had at
// that moment, so receipts of one installation can legitimately name different
// devices. Compare every receipt on its own; never infer one shared old number.
// Inode, content digest and all file metadata must still match exactly.
func matchesRecordedFile(recorded, current FileProof) bool {
	return observedDeviceRenumbering(goruntime.GOOS, recorded.Identity, current.Identity).matchesFile(recorded, current)
}

func matchesRecordedResource(recorded, current ResourceStamp) bool {
	return recorded.Path == current.Path && recorded.SHA256 == current.SHA256 &&
		observedDeviceRenumbering(goruntime.GOOS, recorded.Identity, current.Identity).matches(recorded.Identity, current.Identity)
}

func initialFileDecision(directory CheckpointStateDirectory, name string, prepared *StatePreparedFile) (FileEffectDecision, error) {
	return privatePairFileDecision(directory, name, prepared, FileProof{})
}

func privatePairFileDecision(directory CheckpointStateDirectory, name string, prepared *StatePreparedFile, before FileProof) (FileEffectDecision, error) {
	current, err := directory.ReadProof(name)
	if err != nil {
		return FileEffectDecision{}, err
	}
	if current == before {
		return FileEffectDecision{Phase: EffectNotApplied, RetrySafe: true}, nil
	}
	if prepared != nil && current == prepared.Proof {
		return FileEffectDecision{Phase: EffectCommitted}, nil
	}
	return FileEffectDecision{Phase: EffectConflict}, ErrStateConflict
}

// ResumeInitialPublication completes only the recorded generation-1 private
// pair, retaining ID/origin/model bytes. It neither replays workbook operations
// nor regenerates credentials. Only absent files may be newly published.
func (state *PrivateState) ResumeInitialPublication(now time.Time) (Snapshot, error) {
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
	record, _, err := readInitialPublication(directory, state.platform)
	if err != nil {
		return Snapshot{}, err
	}
	if record.Runtime.Generation != 1 {
		return Snapshot{}, ErrStateConflict
	}
	return state.finishInitialPublication(directory, now)
}

func (state *PrivateState) finishInitialPublication(directory CheckpointStateDirectory, now time.Time) (Snapshot, error) {
	return state.finishInitialPublicationWithCheckpoint(directory, now, nil)
}

func (state *PrivateState) finishInitialPublicationWithCheckpoint(directory CheckpointStateDirectory, now time.Time, checkpoint func(string) error) (Snapshot, error) {
	return state.finishPrivatePair(directory, now, checkpoint, nil)
}

// Package-private authority supplied only by the distinct native anchor
// coordinator. Public generic resume and same-CA publication never obtain it.
type privateAnchorPairAuthority struct {
	guard      func() error
	didPublish func(InitialPublication, FileStamp)
	preparing  func(StatePreparedFile) func()
}

type preparedAnchorPairPublisher interface {
	publishPreparedAnchorPair(string, StatePreparedFile, FileProof, func() error) error
}

func (state *PrivateState) finishPrivatePair(directory CheckpointStateDirectory, now time.Time, checkpoint func(string) error, anchor *privateAnchorPairAuthority) (Snapshot, error) {
	check := func(point string) error {
		if checkpoint != nil && checkpoint("pair:"+point) != nil {
			return ErrStateDurability
		}
		if anchor != nil {
			if anchor.guard == nil || anchor.didPublish == nil || anchor.preparing == nil {
				return ErrTLSPublication
			}
			return anchor.guard()
		}
		return nil
	}
	record, stamp, err := readInitialPublication(directory, state.platform)
	if err != nil {
		return Snapshot{}, err
	}
	if !timestamp(now) || now.Before(record.UpdatedAt) {
		return Snapshot{}, ErrInvalidModel
	}
	if anchor != nil {
		if record.Before == nil || !validAnchorPairShape(record.Before.Runtime, record.Before.Installation, record.Runtime, record.Installation) {
			return Snapshot{}, ErrTLSPublication
		}
		if err := check("begin"); err != nil {
			return Snapshot{}, err
		}
	}
	if record.Phase == EffectIntent && record.Before != nil && record.Before.Runtime.TLS != record.Runtime.TLS {
		if record.Before.Runtime.TLS.AnchorGeneration != record.Runtime.TLS.AnchorGeneration {
			// Root recovery additionally needs fresh SSL/unloaded-service checks.
			// The generic leaf/private resume capability cannot grant them.
			if anchor == nil {
				return Snapshot{}, ErrTLSPublication
			}
		} else {
			before := Snapshot{Runtime: record.Before.Runtime, Installation: record.Before.Installation,
				RuntimeFile:      FileStamp{Identity: record.Before.RuntimeProof.Identity, SHA256: record.Before.RuntimeProof.SHA256},
				InstallationFile: FileStamp{Identity: record.Before.InstallationProof.Identity, SHA256: record.Before.InstallationProof.SHA256}}
			if err := validateTLSLeafPublication(state, before, record.Runtime, now); err != nil {
				return Snapshot{}, err
			}
		}
	}
	// Validate both targets before doing anything, not just the first one.
	for _, item := range []struct {
		name     string
		prepared *StatePreparedFile
	}{{runtimeFile, record.PreparedRuntime}, {installationFile, record.PreparedInstallation}} {
		if _, err := privatePairFileDecision(directory, item.name, item.prepared, record.beforeProof(item.name)); err != nil {
			return Snapshot{}, err
		}
	}
	persist := func() error {
		if anchor != nil {
			if err := check("publication:before"); err != nil {
				return err
			}
		}
		record.UpdatedAt = now
		if record.Validate(state.platform) != nil {
			return ErrInvalidModel
		}
		raw, err := json.Marshal(record)
		if err != nil || len(raw) > MaxDocumentBytes {
			return ErrInvalidModel
		}
		publish := func() error { return directory.Publish(initialPublicationFile, raw, &stamp) }
		if anchor != nil {
			publish = func() error {
				return directory.PublishCheckpoint(initialPublicationFile, raw, &stamp, func(prepared StatePreparedFile) error {
					end := anchor.preparing(prepared)
					defer end()
					return check("publication:prepared")
				})
			}
		}
		if err := publish(); err != nil {
			return err
		}
		observed, newStamp, err := readInitialPublication(directory, state.platform)
		if err != nil {
			return err
		}
		observedRaw, _ := json.Marshal(observed)
		if !bytes.Equal(raw, observedRaw) {
			return ErrStateDurability
		}
		stamp = newStamp
		if anchor != nil {
			anchor.didPublish(observed, newStamp)
			return check("publication:after")
		}
		return nil
	}
	for _, name := range []string{runtimeFile, installationFile} {
		prepared := record.PreparedRuntime
		var raw []byte
		if name == runtimeFile {
			raw, _ = json.Marshal(record.Runtime)
		} else {
			prepared = record.PreparedInstallation
			raw, _ = json.Marshal(record.Installation)
		}
		beforeProof := record.beforeProof(name)
		decision, err := privatePairFileDecision(directory, name, prepared, beforeProof)
		if err != nil {
			return Snapshot{}, err
		}
		if decision.Phase == EffectCommitted {
			continue
		}
		if record.Phase == EffectCommitted {
			return Snapshot{}, ErrStateConflict
		}
		if anchor != nil && prepared != nil {
			proof, err := directory.ReadProof(prepared.Name)
			if err != nil || proof.Exists && proof != prepared.Proof {
				return Snapshot{}, ErrStateConflict
			}
			if proof.Exists {
				publisher, ok := directory.(preparedAnchorPairPublisher)
				if !ok {
					return Snapshot{}, ErrUnsupportedPlatform
				}
				if err := check(name + ":before"); err != nil {
					return Snapshot{}, err
				}
				if err := publisher.publishPreparedAnchorPair(name, *prepared, beforeProof, func() error { return check(name + ":prepared") }); err != nil {
					return Snapshot{}, err
				}
				if err := check(name + ":after"); err != nil {
					return Snapshot{}, err
				}
				continue
			}
		}
		if prepared != nil {
			if err := directory.CleanupPrepared(*prepared); err != nil {
				return Snapshot{}, err
			}
		}
		var beforeStamp *FileStamp
		if beforeProof.Exists {
			stamp := FileStamp{Identity: beforeProof.Identity, SHA256: beforeProof.SHA256}
			beforeStamp = &stamp
		}
		if err := check(name + ":before"); err != nil {
			return Snapshot{}, err
		}
		if err := directory.PublishCheckpoint(name, raw, beforeStamp, func(next StatePreparedFile) error {
			if anchor != nil {
				end := anchor.preparing(next)
				defer end()
			}
			if name == runtimeFile {
				record.PreparedRuntime = &next
			} else {
				record.PreparedInstallation = &next
			}
			if err := persist(); err != nil {
				return err
			}
			current, err := directory.ReadProof(name)
			if err != nil || current != beforeProof {
				return ErrStateConflict
			}
			return check(name + ":prepared")
		}); err != nil {
			return Snapshot{}, err
		}
		if err := check(name + ":after"); err != nil {
			return Snapshot{}, err
		}
	}
	if record.Phase != EffectCommitted {
		if err := check("commit:before"); err != nil {
			return Snapshot{}, err
		}
		record.Phase = EffectCommitted
		if err := persist(); err != nil {
			return Snapshot{}, err
		}
		if err := check("commit:after"); err != nil {
			return Snapshot{}, err
		}
	}
	for _, prepared := range []*StatePreparedFile{record.PreparedRuntime, record.PreparedInstallation} {
		if err := directory.CleanupPrepared(*prepared); err != nil && !errors.Is(err, ErrStateMissing) {
			return Snapshot{}, err
		}
	}
	return state.load()
}
