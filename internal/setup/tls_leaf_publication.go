package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path"
	"reflect"
	"time"
)

const (
	tlsLeafPublicationFile = "tls-leaf-publication.json"
	MaxTLSLeafHistory      = 16
)

type tlsLeafStamp struct {
	Identity string `json:"identity"`
	SHA256   string `json:"sha256"`
}

type tlsLeafBefore struct {
	Runtime          RuntimeConfig `json:"runtime"`
	Installation     Installation  `json:"installation"`
	RuntimeFile      tlsLeafStamp  `json:"runtime_file"`
	InstallationFile tlsLeafStamp  `json:"installation_file"`
}

func tlsLeafBeforeSnapshot(snapshot Snapshot) tlsLeafBefore {
	return tlsLeafBefore{Runtime: snapshot.Runtime, Installation: snapshot.Installation,
		RuntimeFile:      tlsLeafStamp{Identity: snapshot.RuntimeFile.Identity, SHA256: snapshot.RuntimeFile.SHA256},
		InstallationFile: tlsLeafStamp{Identity: snapshot.InstallationFile.Identity, SHA256: snapshot.InstallationFile.SHA256}}
}

func (before tlsLeafBefore) snapshot() Snapshot {
	return Snapshot{Runtime: before.Runtime, Installation: before.Installation,
		RuntimeFile:      FileStamp{Identity: before.RuntimeFile.Identity, SHA256: before.RuntimeFile.SHA256},
		InstallationFile: FileStamp{Identity: before.InstallationFile.Identity, SHA256: before.InstallationFile.SHA256}}
}

type tlsLeafPublication struct {
	Version   int                      `json:"version"`
	Before    tlsLeafBefore            `json:"before"`
	Leaf      tlsLeafDirectoryRecord   `json:"leaf"`
	History   []tlsLeafDirectoryRecord `json:"history,omitempty"`
	Phase     EffectPhase              `json:"phase"`
	CreatedAt time.Time                `json:"created_at"`
	UpdatedAt time.Time                `json:"updated_at"`
}

func (record tlsLeafPublication) candidate() (RuntimeConfig, Installation) {
	runtime := record.Before.Runtime
	runtime.Generation = record.Leaf.Generation
	runtime.TLS.LeafGeneration = record.Leaf.Generation
	directory := path.Join(runtime.StateDir, tlsLeafDirectoryName(record.Leaf.Generation))
	runtime.TLS.Certificate = path.Join(directory, "server-chain.pem")
	runtime.TLS.PrivateKey = path.Join(directory, "server-key.pem")
	installation := record.Before.Installation
	installation.Generation = runtime.Generation
	installation.UpdatedAt = record.CreatedAt
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	return runtime, installation
}

func validTLSLeafInfo(info TLSMaterialInfo) bool {
	return info.Version == ModelVersion && identity(info.InstallationID) && digest(info.CAFingerprint) && digest(info.LeafFingerprint) &&
		timestamp(info.CANotBefore) && timestamp(info.CANotAfter) && timestamp(info.LeafNotBefore) && timestamp(info.LeafNotAfter) &&
		info.CANotAfter.After(info.CANotBefore) && info.LeafNotAfter.After(info.LeafNotBefore) && info.LeafNotAfter.Sub(info.LeafNotBefore) <= TLSLeafValidity &&
		!info.LeafNotBefore.Before(info.CANotBefore) && !info.LeafNotAfter.After(info.CANotAfter)
}

func (record tlsLeafPublication) Validate(platform Platform) error {
	before := record.Before
	runtimeRaw, _ := json.Marshal(before.Runtime)
	installationRaw, _ := json.Marshal(before.Installation)
	if version(record.Version) != nil || before.Runtime.ValidatePlatform(platform) != nil || before.Installation.Validate() != nil ||
		before.Runtime.InstallationID != before.Installation.InstallationID || before.Runtime.Generation != before.Installation.Generation ||
		before.Installation.RuntimeSHA256 != contentDigest(runtimeRaw) || before.Runtime.Generation == ^uint64(0) ||
		!safeLabel(before.RuntimeFile.Identity) || before.RuntimeFile.SHA256 != contentDigest(runtimeRaw) ||
		!safeLabel(before.InstallationFile.Identity) || before.InstallationFile.SHA256 != contentDigest(installationRaw) ||
		!timestamp(record.CreatedAt) || !timestamp(record.UpdatedAt) || record.CreatedAt.Before(before.Installation.UpdatedAt) || record.UpdatedAt.Before(record.CreatedAt) ||
		record.Leaf.Version != ModelVersion || record.Leaf.InstallationID != before.Runtime.InstallationID || record.Leaf.Generation != before.Runtime.Generation+1 ||
		!validTLSLeafInfo(record.Leaf.Info) || record.Leaf.Info.InstallationID != before.Runtime.InstallationID || len(record.History) > MaxTLSLeafHistory {
		return ErrInvalidModel
	}
	var previous uint64
	for _, leaf := range record.History {
		if leaf.Validate() != nil || leaf.InstallationID != record.Leaf.InstallationID || leaf.Generation <= previous || leaf.Generation >= record.Leaf.Generation ||
			leaf.Info.CAFingerprint != record.Leaf.Info.CAFingerprint {
			return ErrInvalidModel
		}
		previous = leaf.Generation
	}
	if before.Runtime.TLS.LeafGeneration != previous {
		return ErrInvalidModel
	}
	switch record.Phase {
	case EffectIntent:
		if record.Leaf.Files != nil || (record.Leaf.Directory != (DirectoryProof{}) &&
			(!record.Leaf.Directory.valid() || !record.Leaf.Directory.Exists || record.Leaf.Directory.Mode != 0o700)) {
			return ErrInvalidModel
		}
	case tlsPreparedPhase, EffectCommitted:
		if record.Leaf.Validate() != nil {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	runtime, installation := record.candidate()
	if runtime.ValidatePlatform(platform) != nil || installation.Validate() != nil || !validPrivatePairUpdate(before.Runtime, before.Installation, runtime, installation) {
		return ErrInvalidModel
	}
	return nil
}

func readTLSLeafPublication(state *PrivateState) (tlsLeafPublication, FileStamp, error) {
	file, err := state.directory.Read(runtimeFile)
	if err != nil {
		return tlsLeafPublication{}, FileStamp{}, err
	}
	runtime, err := ReadRuntime(bytes.NewReader(file.Data))
	if err != nil {
		return tlsLeafPublication{}, FileStamp{}, err
	}
	return readTLSLeafPublicationFor(state, runtime)
}

func readTLSLeafPublicationFor(state *PrivateState, runtime RuntimeConfig) (tlsLeafPublication, FileStamp, error) {
	file, err := state.directory.Read(tlsLeafJournalName(runtime))
	if err != nil {
		return tlsLeafPublication{}, FileStamp{}, err
	}
	var record tlsLeafPublication
	if decode(bytes.NewReader(file.Data), &record) != nil || record.Validate(state.platform) != nil ||
		record.Before.Runtime.TLS.AnchorGeneration != runtime.TLS.AnchorGeneration || record.Before.Runtime.TLS.CA != runtime.TLS.CA {
		return tlsLeafPublication{}, FileStamp{}, ErrTLSMaterial
	}
	return record, file.Stamp, nil
}

func initialTLSAnchor(state *PrivateState, snapshot Snapshot) (*TLSMaterial, error) {
	if snapshot.Runtime.TLS.AnchorGeneration != 0 {
		return selectedTLSAnchor(state, snapshot)
	}
	files, err := newTLSMaterialFiles(state)
	if err != nil {
		return nil, err
	}
	store := &PrivateTLSMaterial{state: state, files: files}
	record, _, err := store.ownedRecord(snapshot)
	if err != nil || record.Phase != EffectCommitted {
		return nil, ErrTLSMaterial
	}
	installed, staged, err := files.presence()
	if err != nil || !installed || staged {
		return nil, ErrTLSMaterial
	}
	return files.verify(record, false)
}

// Recovery's root allowlist derives leaf names only from this installation's
// strict receipts. A matching basename is not ownership, and unknown/staging
// data is neither deleted nor adopted by opening the read-only capability.
func ownedTLSRecoveryNames(state *PrivateState, pair InitialPublication) (map[string]bool, error) {
	names := map[string]bool{}
	if pair.Runtime.TLS.AnchorGeneration != 0 {
		var err error
		names, err = anchorRecoveryNames(state, pair)
		if err != nil {
			return nil, err
		}
	} else {
		var err error
		names, err = ownedInitialServiceRecoveryNames(state, pair)
		if err != nil {
			return nil, err
		}
	}
	initial, err := state.directory.Read(tlsInitialFile)
	if errors.Is(err, ErrStateMissing) {
		if pair.Runtime.TLS.LeafGeneration != 0 {
			return nil, ErrTLSMaterial
		}
		return names, nil
	}
	initialRecord, parseErr := ReadTLSInitialPublication(bytes.NewReader(initial.Data))
	if err != nil || parseErr != nil || initialRecord.Phase != EffectCommitted || initialRecord.InstallationID != pair.Runtime.InstallationID {
		return nil, ErrTLSMaterial
	}
	anchor, err := initialTLSAnchor(state, Snapshot{Runtime: pair.Runtime})
	if err != nil {
		return nil, err
	}
	names[tlsInitialFile] = true
	// A pending root pair can still have the OLD runtime inode visible. Derive
	// the new root's leaf journal from its proved pair, never that partial JSON.
	leaf, _, err := readTLSLeafPublicationFor(state, pair.Runtime)
	if errors.Is(err, ErrStateMissing) && pair.Runtime.TLS.LeafGeneration == 0 {
		return names, nil
	}
	if err != nil {
		return nil, err
	}
	candidate, installation := leaf.candidate()
	if pair.Runtime.TLS.LeafGeneration == leaf.Leaf.Generation {
		candidate.Generation = pair.Runtime.Generation
		if candidate != pair.Runtime || (leaf.Phase != EffectCommitted && !reflect.DeepEqual(installation, pair.Installation)) {
			return nil, ErrStateConflict
		}
	} else if leaf.Phase == EffectCommitted || pair.Phase != EffectCommitted || leaf.Before.Runtime != pair.Runtime ||
		!reflect.DeepEqual(leaf.Before.Installation, pair.Installation) {
		return nil, ErrStateConflict
	}
	info, err := ValidateTLSMaterial(anchor, leaf.Leaf.Info.CANotBefore)
	if err != nil || info.CAFingerprint != leaf.Leaf.Info.CAFingerprint {
		return nil, ErrTLSMaterial
	}
	names[tlsLeafJournalName(pair.Runtime)] = true
	names[tlsLeafDirectoryName(leaf.Leaf.Generation)] = true
	for _, previous := range leaf.History {
		names[tlsLeafDirectoryName(previous.Generation)] = true
	}
	if leaf.Phase != EffectCommitted {
		names[tlsLeafStageDirectory] = true
	}
	return names, nil
}

func loadSelectedTLSLeaf(state *PrivateState, snapshot Snapshot, anchor *TLSMaterial, now time.Time) (*TLSMaterial, error) {
	record, _, err := readTLSLeafPublication(state)
	if err != nil {
		return nil, err
	}
	var selected tlsLeafDirectoryRecord
	if snapshot.Runtime.TLS.LeafGeneration == record.Leaf.Generation {
		if record.Phase != EffectCommitted {
			return nil, ErrTLSPublication
		}
		candidate, _ := record.candidate()
		candidate.Generation = snapshot.Runtime.Generation
		if candidate != snapshot.Runtime {
			return nil, ErrStateConflict
		}
		selected = record.Leaf
	} else if record.Phase != EffectCommitted && reflect.DeepEqual(record.Before.snapshot(), snapshot) && len(record.History) > 0 {
		selected = record.History[len(record.History)-1]
	} else {
		return nil, ErrStateConflict
	}
	if selected.Generation != snapshot.Runtime.TLS.LeafGeneration {
		return nil, ErrStateConflict
	}
	files, err := tlsLeafFilesForRecord(state, selected)
	if err != nil {
		return nil, err
	}
	return files.verify(selected, false, anchor, now)
}

func validateTLSLeafPublication(state *PrivateState, before Snapshot, runtime RuntimeConfig, now time.Time) error {
	record, _, err := readTLSLeafPublication(state)
	if err != nil || record.Phase != tlsPreparedPhase || !reflect.DeepEqual(record.Before.snapshot(), before) {
		return ErrTLSPublication
	}
	candidate, _ := record.candidate()
	if candidate != runtime {
		return ErrStateConflict
	}
	anchor, err := initialTLSAnchor(state, before)
	if err != nil {
		return err
	}
	files, err := tlsLeafFilesForRecord(state, record.Leaf)
	if err != nil {
		return err
	}
	_, err = files.verify(record.Leaf, false, anchor, now)
	return err
}

type PrivateTLSLeafStore struct {
	state      *PrivateState
	checkpoint func(string) error
}

func NewPrivateTLSLeafStore(state *PrivateState) (*PrivateTLSLeafStore, error) {
	if state == nil {
		return nil, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.directory == nil {
		return nil, ErrStateClosed
	}
	return &PrivateTLSLeafStore{state: state}, nil
}

func (store *PrivateTLSLeafStore) check(point string) error {
	if store.checkpoint != nil && store.checkpoint(point) != nil {
		return ErrStateDurability
	}
	return nil
}

func (store *PrivateTLSLeafStore) publishRecord(record tlsLeafPublication, before *FileStamp) (FileStamp, error) {
	if record.Validate(store.state.platform) != nil {
		return FileStamp{}, ErrInvalidModel
	}
	current, err := store.state.load()
	if err != nil {
		return FileStamp{}, err
	}
	if record.Phase == EffectCommitted {
		runtime, installation := record.candidate()
		if current.Runtime != runtime || !reflect.DeepEqual(current.Installation, installation) {
			return FileStamp{}, ErrStateConflict
		}
	} else if !reflect.DeepEqual(current, record.Before.snapshot()) {
		return FileStamp{}, ErrStateConflict
	}
	raw, err := json.Marshal(record)
	if err != nil || len(raw) > MaxDocumentBytes {
		return FileStamp{}, ErrInvalidModel
	}
	if err := store.state.directory.Publish(tlsLeafJournalName(record.Before.Runtime), raw, before); err != nil {
		return FileStamp{}, err
	}
	actual, stamp, err := readTLSLeafPublication(store.state)
	if err != nil || !reflect.DeepEqual(actual, record) {
		return FileStamp{}, ErrStateDurability
	}
	return stamp, nil
}

func (store *PrivateTLSLeafStore) rawMaterial(snapshot Snapshot, now time.Time) (*TLSMaterial, error) {
	anchor, err := initialTLSAnchor(store.state, snapshot)
	if err != nil {
		return nil, err
	}
	if snapshot.Runtime.TLS.LeafGeneration == 0 {
		return anchor, nil
	}
	// An expired, otherwise valid leaf can be a renewal source. Directory and
	// receipt verification use its recorded not-before; policy checks use now.
	record, _, err := readTLSLeafPublication(store.state)
	if err != nil {
		return nil, err
	}
	verifyAt := now
	if !now.Before(record.Leaf.Info.LeafNotAfter) {
		verifyAt = record.Leaf.Info.LeafNotBefore
	}
	return loadSelectedTLSLeaf(store.state, snapshot, anchor, verifyAt)
}

func (store *PrivateTLSLeafStore) Material(now time.Time) (*TLSMaterial, error) {
	if store == nil || store.state == nil {
		return nil, ErrStateClosed
	}
	store.state.mu.Lock()
	defer store.state.mu.Unlock()
	snapshot, err := store.state.load()
	if err != nil {
		return nil, err
	}
	material, err := store.rawMaterial(snapshot, now)
	if err != nil {
		return nil, err
	}
	if _, err := ValidateTLSMaterial(material, now); err != nil {
		return nil, err
	}
	return material, nil
}

func (store *PrivateTLSLeafStore) Renew(now time.Time, serialEntropy io.Reader) (*TLSMaterial, error) {
	if store == nil || store.state == nil {
		return nil, ErrStateClosed
	}
	store.state.mu.Lock()
	defer store.state.mu.Unlock()
	snapshot, err := store.state.load()
	if err != nil {
		return nil, err
	}
	previous, stamp, previousErr := readTLSLeafPublication(store.state)
	if previousErr != nil && !errors.Is(previousErr, ErrStateMissing) {
		return nil, previousErr
	}
	if previousErr == nil && previous.Phase != EffectCommitted {
		return nil, ErrTLSPublication
	}
	material, err := store.rawMaterial(snapshot, now)
	if err != nil {
		return nil, err
	}
	info, due, err := TLSLeafRenewalDue(material, now)
	if err != nil {
		return nil, err
	}
	if !due {
		return material, nil
	}
	// Refuse capacity/manual/private-pair conflicts before key generation or
	// any leaf write. A valid legacy fixed-path installation is not migrated.
	directory, ok := store.state.directory.(CheckpointStateDirectory)
	if !ok {
		return nil, ErrUnsupportedPlatform
	}
	pair, _, err := readInitialPublication(directory, store.state.platform)
	if err != nil || pair.Phase != EffectCommitted || len(pair.History) >= MaxPrivatePairHistory || len(previous.History) >= MaxTLSLeafHistory ||
		!timestamp(now) || now.Before(snapshot.Installation.UpdatedAt) {
		return nil, ErrStateConflict
	}
	next, err := RenewTLSMaterial(material, now, serialEntropy)
	if err != nil {
		return nil, err
	}
	updated, err := ValidateTLSMaterial(next, now)
	if err != nil || updated.CAFingerprint != info.CAFingerprint {
		return nil, ErrTLSMaterial
	}
	files, err := newTLSLeafFilesLocked(store.state, snapshot)
	if err != nil {
		return nil, err
	}
	history := append([]tlsLeafDirectoryRecord(nil), previous.History...)
	var before *FileStamp
	if previousErr == nil {
		history = append(history, previous.Leaf)
		before = &stamp
	}
	record := tlsLeafPublication{Version: ModelVersion, Before: tlsLeafBeforeSnapshot(snapshot), History: history, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now,
		Leaf: tlsLeafDirectoryRecord{Version: ModelVersion, InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation + 1, Info: updated}}
	stamp, err = store.publishRecord(record, before)
	if err != nil {
		return nil, err
	}
	if err := store.check("intent"); err != nil {
		return nil, err
	}
	record.Leaf.Directory, err = files.createStage()
	if err != nil {
		return nil, err
	}
	if err := store.check("mkdir"); err != nil {
		return nil, err
	}
	stamp, err = store.publishRecord(record, &stamp)
	if err != nil {
		return nil, err
	}
	record.Leaf.Files, err = files.writeStage(next, store.check)
	if err != nil {
		return nil, err
	}
	record.Phase = tlsPreparedPhase
	stamp, err = store.publishRecord(record, &stamp)
	if err != nil {
		return nil, err
	}
	if err := store.check("prepared"); err != nil {
		return nil, err
	}
	return store.finish(record, stamp, now)
}

func (store *PrivateTLSLeafStore) finish(record tlsLeafPublication, stamp FileStamp, now time.Time) (*TLSMaterial, error) {
	if !timestamp(now) || now.Before(record.UpdatedAt) {
		return nil, ErrInvalidModel
	}
	actual, actualStamp, err := readTLSLeafPublication(store.state)
	if err != nil || actualStamp != stamp || !reflect.DeepEqual(actual, record) {
		return nil, ErrStateConflict
	}
	anchor, err := initialTLSAnchor(store.state, record.Before.snapshot())
	if err != nil {
		return nil, err
	}
	files, err := tlsLeafFilesForRecord(store.state, record.Leaf)
	if err != nil {
		return nil, err
	}
	staged, stageErr := files.verify(record.Leaf, true, anchor, now)
	published, publishedErr := files.verify(record.Leaf, false, anchor, now)
	if stageErr == nil && errors.Is(publishedErr, ErrStateMissing) {
		if err := files.publish(record.Leaf, anchor, now); err != nil {
			return nil, err
		}
		published = staged
		if err := store.check("published"); err != nil {
			return nil, err
		}
	} else if publishedErr != nil || !errors.Is(stageErr, ErrStateMissing) {
		return nil, ErrStateConflict
	}
	runtime, installation := record.candidate()
	current, err := store.state.load()
	if err != nil {
		return nil, err
	}
	if reflect.DeepEqual(current, record.Before.snapshot()) {
		if _, err := store.state.publishJournalledWithCheckpoint(record.Before.snapshot(), runtime, installation, now, store.check); err != nil {
			return nil, err
		}
	} else if current.Runtime != runtime || !reflect.DeepEqual(current.Installation, installation) {
		return nil, ErrStateConflict
	}
	if err := store.check("runtime"); err != nil {
		return nil, err
	}
	record.Phase, record.UpdatedAt = EffectCommitted, now
	if _, err := store.publishRecord(record, &stamp); err != nil {
		return nil, err
	}
	if err := store.check("committed"); err != nil {
		return nil, err
	}
	return published, nil
}

// Explicit recovery never generates another pair or deletes partial stages.
// It finishes only the exact prepared/published generation and, if necessary,
// its matching already-journalled private pair publication.
func (store *PrivateTLSLeafStore) Recover(now time.Time) (*TLSMaterial, error) {
	if store == nil || store.state == nil {
		return nil, ErrStateClosed
	}
	store.state.mu.Lock()
	defer store.state.mu.Unlock()
	record, stamp, err := readTLSLeafPublication(store.state)
	if err != nil {
		return nil, err
	}
	if record.Phase == EffectCommitted {
		snapshot, err := store.state.load()
		if err != nil {
			return nil, err
		}
		material, err := store.rawMaterial(snapshot, now)
		if err != nil {
			return nil, err
		}
		if _, err := ValidateTLSMaterial(material, now); err != nil {
			return nil, err
		}
		return material, nil
	}
	if record.Phase != tlsPreparedPhase {
		return nil, ErrTLSPublication
	}
	if _, err := store.state.load(); err != nil {
		directory, ok := store.state.directory.(CheckpointStateDirectory)
		if !ok {
			return nil, ErrUnsupportedPlatform
		}
		pair, _, err := readInitialPublication(directory, store.state.platform)
		runtime, installation := record.candidate()
		if err != nil || pair.Phase != EffectIntent || pair.Runtime != runtime || !reflect.DeepEqual(pair.Installation, installation) {
			return nil, ErrStateConflict
		}
		anchor, err := initialTLSAnchor(store.state, record.Before.snapshot())
		if err != nil {
			return nil, err
		}
		files, err := tlsLeafFilesForRecord(store.state, record.Leaf)
		if err != nil {
			return nil, err
		}
		if _, err := files.verify(record.Leaf, false, anchor, now); err != nil {
			return nil, err
		}
		if _, err := store.state.finishInitialPublication(directory, now); err != nil {
			return nil, err
		}
	}
	return store.finish(record, stamp, now)
}
