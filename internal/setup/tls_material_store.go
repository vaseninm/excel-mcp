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
	tlsInitialFile                = "tls-initial.json"
	tlsStageDirectory             = "tls-prepared"
	tlsPreparedPhase  EffectPhase = "prepared"
)

var tlsMaterialNames = []string{"ca.pem", "ca-key.pem", "server-chain.pem", "server-key.pem"}

// Only digests/native identities enter this private receipt. The fixed sibling
// staging directory is bounded to one; interrupted/foreign data is retained,
// not discarded or adopted. This initial publication is not leaf renewal.
type TLSInitialPublication struct {
	Version        int                  `json:"version"`
	InstallationID string               `json:"installation_id"`
	Generation     uint64               `json:"generation"`
	RuntimeSHA256  string               `json:"runtime_sha256"`
	Directory      *DirectoryProof      `json:"directory,omitempty"`
	Files          map[string]FileProof `json:"files,omitempty"`
	Phase          EffectPhase          `json:"phase"`
	CreatedAt      time.Time            `json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

func (record TLSInitialPublication) Validate() error {
	if version(record.Version) != nil || !identity(record.InstallationID) || record.Generation == 0 || !digest(record.RuntimeSHA256) ||
		!timestamp(record.CreatedAt) || !timestamp(record.UpdatedAt) || record.UpdatedAt.Before(record.CreatedAt) {
		return ErrInvalidModel
	}
	if record.Directory != nil && (!record.Directory.valid() || !record.Directory.Exists || record.Directory.Mode != 0o700) {
		return ErrInvalidModel
	}
	if record.Files != nil {
		if record.Directory == nil || len(record.Files) != len(tlsMaterialNames) {
			return ErrInvalidModel
		}
		seen := map[string]bool{}
		for _, name := range tlsMaterialNames {
			proof, found := record.Files[name]
			if !found || proof.validate(true) != nil || !proof.Exists || proof.Mode != 0o600 || seen[proof.Identity] {
				return ErrInvalidModel
			}
			seen[proof.Identity] = true
		}
	}
	switch record.Phase {
	case EffectIntent:
		if record.Files != nil {
			return ErrInvalidModel
		}
	case tlsPreparedPhase, EffectCommitted:
		if record.Files == nil {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	return nil
}

func ReadTLSInitialPublication(reader io.Reader) (TLSInitialPublication, error) {
	var record TLSInitialPublication
	if decode(reader, &record) != nil || record.Validate() != nil {
		return TLSInitialPublication{}, ErrTLSMaterial
	}
	return record, nil
}

type tlsMaterialFiles interface {
	presence() (installed bool, staged bool, err error)
	createStage() (DirectoryProof, error)
	writeStage(*TLSMaterial, func(string) error) (map[string]FileProof, error)
	verify(TLSInitialPublication, bool) (*TLSMaterial, error)
	publish(TLSInitialPublication) error
}

type PrivateTLSMaterial struct {
	state *PrivateState
	files tlsMaterialFiles
	// Package-private fault/crash boundary. It is never selectable from CLI,
	// environment or JSON. Errors are redacted and partial data is retained.
	checkpoint func(string) error
}

func NewPrivateTLSMaterial(state *PrivateState) (*PrivateTLSMaterial, error) {
	if state == nil {
		return nil, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if _, err := state.load(); err != nil {
		return nil, err
	}
	files, err := newTLSMaterialFiles(state)
	if err != nil {
		return nil, err
	}
	return &PrivateTLSMaterial{state: state, files: files}, nil
}

func (store *PrivateTLSMaterial) check(point string) error {
	if store.checkpoint != nil && store.checkpoint(point) != nil {
		return ErrStateDurability
	}
	return nil
}

func (store *PrivateTLSMaterial) ownedRecord(snapshot Snapshot) (TLSInitialPublication, FileStamp, error) {
	file, err := store.state.directory.Read(tlsInitialFile)
	if err != nil {
		return TLSInitialPublication{}, FileStamp{}, err
	}
	record, err := ReadTLSInitialPublication(bytes.NewReader(file.Data))
	if err != nil || record.InstallationID != snapshot.Runtime.InstallationID || record.Generation > snapshot.Runtime.Generation {
		return TLSInitialPublication{}, FileStamp{}, ErrTLSMaterial
	}
	runtime := snapshot.Runtime
	runtime.Generation = record.Generation
	// Leaf selection never changes the original CA/key bundle. Its receipt
	// remains bound to the initial fixed paths and native proofs.
	runtime.TLS.LeafGeneration = 0
	runtime.TLS.AnchorGeneration = 0
	runtime.TLS.CA = path.Join(runtime.StateDir, "tls/ca.pem")
	runtime.TLS.Certificate = path.Join(runtime.StateDir, "tls/server-chain.pem")
	runtime.TLS.PrivateKey = path.Join(runtime.StateDir, "tls/server-key.pem")
	raw, _ := json.Marshal(runtime)
	if record.RuntimeSHA256 != contentDigest(raw) {
		return TLSInitialPublication{}, FileStamp{}, ErrStateConflict
	}
	return record, file.Stamp, nil
}

func (store *PrivateTLSMaterial) publishRecord(before *FileStamp, record TLSInitialPublication, snapshot Snapshot) (FileStamp, error) {
	if record.Validate() != nil {
		return FileStamp{}, ErrInvalidModel
	}
	current, err := store.state.load()
	if err != nil {
		return FileStamp{}, err
	}
	if !reflect.DeepEqual(current, snapshot) {
		return FileStamp{}, ErrStateConflict
	}
	raw, err := json.Marshal(record)
	if err != nil || len(raw) > MaxDocumentBytes {
		return FileStamp{}, ErrInvalidModel
	}
	if err = store.state.directory.Publish(tlsInitialFile, raw, before); err != nil {
		return FileStamp{}, err
	}
	actual, stamp, err := store.ownedRecord(snapshot)
	if err != nil || !reflect.DeepEqual(actual, record) {
		return FileStamp{}, ErrStateDurability
	}
	return stamp, nil
}

func (store *PrivateTLSMaterial) Load(now time.Time) (TLSMaterialInfo, error) {
	if store == nil || store.state == nil {
		return TLSMaterialInfo{}, ErrStateClosed
	}
	store.state.mu.Lock()
	defer store.state.mu.Unlock()
	return store.load(now)
}

func (store *PrivateTLSMaterial) load(now time.Time) (TLSMaterialInfo, error) {
	if !timestamp(now) {
		return TLSMaterialInfo{}, ErrInvalidModel
	}
	snapshot, err := store.state.load()
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if snapshot.Runtime.TLS.AnchorGeneration != 0 {
		material, err := initialTLSAnchor(store.state, snapshot)
		if err != nil {
			return TLSMaterialInfo{}, err
		}
		if snapshot.Runtime.TLS.LeafGeneration != 0 {
			material, err = loadSelectedTLSLeaf(store.state, snapshot, material, now)
			if err != nil {
				return TLSMaterialInfo{}, err
			}
		}
		return ValidateTLSMaterial(material, now)
	}
	record, _, err := store.ownedRecord(snapshot)
	installed, staged, presenceErr := store.files.presence()
	if presenceErr != nil {
		return TLSMaterialInfo{}, presenceErr
	}
	if errors.Is(err, ErrStateMissing) && !installed && !staged {
		return TLSMaterialInfo{}, ErrStateMissing
	}
	if err != nil {
		if errors.Is(err, ErrStateMissing) {
			err = ErrTLSMaterial
		}
		return TLSMaterialInfo{}, err
	}
	if record.Phase != EffectCommitted {
		return TLSMaterialInfo{}, ErrTLSPublication
	}
	if !installed || staged {
		return TLSMaterialInfo{}, ErrStateConflict
	}
	material, err := store.files.verify(record, false)
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if snapshot.Runtime.TLS.LeafGeneration != 0 {
		material, err = loadSelectedTLSLeaf(store.state, snapshot, material, now)
		if err != nil {
			return TLSMaterialInfo{}, err
		}
	}
	info, err := ValidateTLSMaterial(material, now)
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	current, err := store.state.load()
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if !reflect.DeepEqual(current, snapshot) {
		return TLSMaterialInfo{}, ErrStateConflict
	}
	return info, nil
}

// Initialise once under the existing installation lock. Valid existing TLS is
// reused without consuming entropy; corrupt/missing/expired state is never
// replaced. No trust, pairing/recovery, client or service effect is performed.
func (store *PrivateTLSMaterial) Initialize(now time.Time, serialEntropy io.Reader) (TLSMaterialInfo, error) {
	if store == nil || store.state == nil {
		return TLSMaterialInfo{}, ErrStateClosed
	}
	store.state.mu.Lock()
	defer store.state.mu.Unlock()
	info, err := store.load(now)
	if err == nil {
		return info, nil
	}
	if !errors.Is(err, ErrStateMissing) {
		return TLSMaterialInfo{}, err
	}
	snapshot, err := store.state.load()
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	material, err := GenerateTLSMaterial(snapshot.Runtime.InstallationID, now, serialEntropy)
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	record := TLSInitialPublication{Version: ModelVersion, InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation,
		RuntimeSHA256: snapshot.Installation.RuntimeSHA256, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
	stamp, err := store.publishRecord(nil, record, snapshot)
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if err = store.check("intent"); err != nil {
		return TLSMaterialInfo{}, err
	}
	directory, err := store.files.createStage()
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if err = store.check("mkdir"); err != nil {
		return TLSMaterialInfo{}, err
	}
	record.Directory = &directory
	stamp, err = store.publishRecord(&stamp, record, snapshot)
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	proofs, err := store.files.writeStage(material, store.check)
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	record.Files, record.Phase = proofs, tlsPreparedPhase
	stamp, err = store.publishRecord(&stamp, record, snapshot)
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if err = store.check("prepared"); err != nil {
		return TLSMaterialInfo{}, err
	}
	return store.finish(record, stamp, snapshot, now)
}

// Explicit recovery only completes an already prepared, identity/hash-bound
// bundle. Partial staging/missing recorded files needs review; no regeneration,
// deletion, adoption or rollback is attempted. Leaf renewal is task 3.3.
func (store *PrivateTLSMaterial) Recover(now time.Time) (TLSMaterialInfo, error) {
	if store == nil || store.state == nil {
		return TLSMaterialInfo{}, ErrStateClosed
	}
	store.state.mu.Lock()
	defer store.state.mu.Unlock()
	if !timestamp(now) {
		return TLSMaterialInfo{}, ErrInvalidModel
	}
	snapshot, err := store.state.load()
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	record, stamp, err := store.ownedRecord(snapshot)
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if record.Phase == EffectCommitted {
		return store.load(now)
	}
	if record.Phase != tlsPreparedPhase {
		return TLSMaterialInfo{}, ErrTLSPublication
	}
	return store.finish(record, stamp, snapshot, now)
}

func (store *PrivateTLSMaterial) finish(record TLSInitialPublication, stamp FileStamp, snapshot Snapshot, now time.Time) (TLSMaterialInfo, error) {
	if now.Before(record.UpdatedAt) {
		return TLSMaterialInfo{}, ErrInvalidModel
	}
	currentSnapshot, err := store.state.load()
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if !reflect.DeepEqual(currentSnapshot, snapshot) {
		return TLSMaterialInfo{}, ErrStateConflict
	}
	currentRecord, currentStamp, err := store.ownedRecord(snapshot)
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if currentStamp != stamp || !reflect.DeepEqual(currentRecord, record) {
		return TLSMaterialInfo{}, ErrStateConflict
	}
	installed, staged, err := store.files.presence()
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if installed == staged {
		return TLSMaterialInfo{}, ErrStateConflict
	}
	material, err := store.files.verify(record, staged)
	if err != nil {
		return TLSMaterialInfo{}, err
	}
	if _, err = ValidateTLSMaterial(material, now); err != nil {
		return TLSMaterialInfo{}, err
	}
	if staged {
		if err = store.files.publish(record); err != nil {
			return TLSMaterialInfo{}, err
		}
		if err = store.check("published"); err != nil {
			return TLSMaterialInfo{}, err
		}
	}
	record.Phase, record.UpdatedAt = EffectCommitted, now
	if _, err = store.publishRecord(&stamp, record, snapshot); err != nil {
		return TLSMaterialInfo{}, err
	}
	if err = store.check("committed"); err != nil {
		return TLSMaterialInfo{}, err
	}
	return store.load(now)
}
