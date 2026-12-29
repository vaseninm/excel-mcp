package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"time"
)

const (
	enrollmentFile            = "enrollments.json"
	enrollmentPublicationFile = "enrollment-publication.json"
)

type EnrollmentPublicationBefore struct {
	Document EnrollmentDocument `json:"document"`
	Proof    FileProof          `json:"proof"`
}

type EnrollmentPublication struct {
	Version   int                          `json:"version"`
	Document  EnrollmentDocument           `json:"document"`
	Before    *EnrollmentPublicationBefore `json:"before,omitempty"`
	Prepared  *StatePreparedFile           `json:"prepared,omitempty"`
	Phase     EffectPhase                  `json:"phase"`
	CreatedAt time.Time                    `json:"created_at"`
}

func (record EnrollmentPublication) Validate() error {
	if version(record.Version) != nil || record.Document.Validate() != nil || !timestamp(record.CreatedAt) || record.Document.UpdatedAt != record.CreatedAt ||
		(record.Phase != EffectIntent && record.Phase != EffectCommitted) {
		return ErrEnrollment
	}
	if record.Before == nil {
		if record.Document.Sequence != 1 || record.Document.ClosedAt != nil || len(record.Document.Invitations) != 0 || len(record.Document.Credentials) != 0 || len(record.Document.Sessions) != 0 {
			return ErrEnrollment
		}
	} else {
		raw, _ := json.Marshal(record.Before.Document)
		if record.Before.Proof.validate(true) != nil || !record.Before.Proof.Exists || record.Before.Proof.Mode != 0o600 ||
			record.Before.Proof.SHA256 != contentDigest(raw) || !validEnrollmentAdvance(record.Before.Document, record.Document) {
			return ErrEnrollment
		}
	}
	if record.Prepared != nil {
		raw, _ := json.Marshal(record.Document)
		if record.Prepared.Validate() != nil || record.Prepared.Proof.SHA256 != contentDigest(raw) {
			return ErrEnrollment
		}
	} else if record.Phase == EffectCommitted {
		return ErrEnrollment
	}
	return nil
}

// The ledger is durable before authority bytes are published. Ordinary reads
// refuse every unresolved enrollment intent, even if desired bytes are visible.
// Thus a rename/sync/lost-receipt failure cannot silently enable a credential
// in another registry object. Explicit repair/reconciliation remains task 7.5.
type PrivateEnrollmentStore struct {
	Platform Platform
	Backend  StateBackend
	Expected RuntimeConfig
	// A local setup child may bind issuance to an exact native preview. This
	// private capability runs under the installation lock on BOTH load and
	// publish; JSON requests and ordinary relay stores cannot supply it.
	setupGuard func(*PrivateState, Snapshot) error
}

func (store PrivateEnrollmentStore) open(ctx context.Context, create bool) (*PrivateState, CheckpointStateDirectory, RuntimeConfig, error) {
	if ctx == nil || ctx.Err() != nil || store.Expected.ValidatePlatform(store.Platform) != nil {
		return nil, nil, RuntimeConfig{}, ErrEnrollment
	}
	state, runtime, err := store.installationView()
	if err != nil {
		return nil, nil, RuntimeConfig{}, ErrEnrollment
	}
	failed := true
	defer func() {
		if failed {
			_ = state.Close()
		}
	}()
	backend := store.Backend
	if backend == nil {
		backend = LocalStateBackend{}
	}
	// Enrollment initialization creates only its final private directory. An
	// existing private auth parent is a prerequisite; never create owner keys
	// or adopt a missing/manual auth tree as a side effect of registry access.
	auth, err := backend.OpenPrivateDirectory(path.Join(runtime.StateDir, "auth"), store.Platform.UserID, false)
	if err != nil {
		return nil, nil, RuntimeConfig{}, ErrEnrollment
	}
	if err := auth.Close(); err != nil {
		return nil, nil, RuntimeConfig{}, ErrEnrollment
	}
	directory, err := backend.OpenPrivateDirectory(path.Join(runtime.StateDir, "auth/bootstrap"), store.Platform.UserID, create)
	if err != nil {
		return nil, nil, RuntimeConfig{}, ErrEnrollment
	}
	native, ok := directory.(CheckpointStateDirectory)
	if !ok {
		_ = directory.Close()
		return nil, nil, RuntimeConfig{}, ErrEnrollment
	}
	names, err := directory.Names()
	if err != nil {
		_ = directory.Close()
		return nil, nil, RuntimeConfig{}, ErrEnrollment
	}
	fresh := len(names) == 0
	if create && !fresh {
		_ = directory.Close()
		return nil, nil, RuntimeConfig{}, ErrEnrollmentConflict
	}
	if fresh && !create {
		_ = directory.Close()
		return nil, nil, RuntimeConfig{}, ErrEnrollment
	}
	for _, name := range names {
		if name != lockFile && name != enrollmentFile && name != enrollmentPublicationFile && !statePreparedName(name) {
			_ = directory.Close()
			return nil, nil, RuntimeConfig{}, ErrEnrollment
		}
	}
	if err := directory.Lock(fresh && create); err != nil {
		_ = directory.Close()
		return nil, nil, RuntimeConfig{}, ErrEnrollment
	}
	if ctx.Err() != nil {
		_ = directory.Close()
		return nil, nil, RuntimeConfig{}, ErrEnrollment
	}
	failed = false
	return state, native, runtime, nil
}

func readEnrollmentPublication(directory CheckpointStateDirectory, runtime RuntimeConfig) (EnrollmentPublication, FileStamp, error) {
	stored, err := directory.Read(enrollmentPublicationFile)
	if err != nil {
		return EnrollmentPublication{}, FileStamp{}, err
	}
	proof, err := directory.ReadProof(enrollmentPublicationFile)
	var record EnrollmentPublication
	if err != nil || !proof.Exists || proof.Mode != 0o600 || proof.Identity != stored.Stamp.Identity || proof.SHA256 != stored.Stamp.SHA256 ||
		decode(bytes.NewReader(stored.Data), &record) != nil || record.Validate() != nil || record.Document.InstallationID != runtime.InstallationID || record.Document.Origin != runtime.Origin {
		return EnrollmentPublication{}, FileStamp{}, ErrEnrollment
	}
	return record, stored.Stamp, nil
}

func readCommittedEnrollment(directory CheckpointStateDirectory, runtime RuntimeConfig) (EnrollmentSnapshot, EnrollmentPublication, FileStamp, error) {
	record, stamp, err := readEnrollmentPublication(directory, runtime)
	if err != nil {
		return EnrollmentSnapshot{}, record, stamp, ErrEnrollment
	}
	if record.Phase != EffectCommitted {
		return EnrollmentSnapshot{}, record, stamp, ErrEnrollmentOutcome
	}
	stored, err := directory.Read(enrollmentFile)
	if err != nil {
		return EnrollmentSnapshot{}, record, stamp, ErrEnrollment
	}
	proof, err := directory.ReadProof(enrollmentFile)
	document, documentErr := ReadEnrollmentDocument(bytes.NewReader(stored.Data))
	if err != nil || documentErr != nil || !matchesRecordedFile(record.Prepared.Proof, proof) || proof.Identity != stored.Stamp.Identity || proof.SHA256 != stored.Stamp.SHA256 ||
		!reflect.DeepEqual(document, record.Document) {
		return EnrollmentSnapshot{}, record, stamp, ErrEnrollment
	}
	return EnrollmentSnapshot{Document: document, Stamp: stored.Stamp}, record, stamp, nil
}

func (store PrivateEnrollmentStore) Load(ctx context.Context) (result EnrollmentSnapshot, resultErr error) {
	state, directory, runtime, err := store.open(ctx, false)
	if err != nil {
		return result, err
	}
	defer func() {
		directoryErr, stateErr := directory.Close(), state.Close()
		if directoryErr != nil || stateErr != nil {
			result, resultErr = EnrollmentSnapshot{}, ErrEnrollment
		}
	}()
	result, _, _, resultErr = readCommittedEnrollment(directory, runtime)
	if ctx.Err() != nil {
		return EnrollmentSnapshot{}, ErrEnrollment
	}
	return result, resultErr
}

func (store PrivateEnrollmentStore) Publish(ctx context.Context, before *EnrollmentSnapshot, next EnrollmentDocument) (result EnrollmentSnapshot, resultErr error) {
	if next.Validate() != nil {
		return result, ErrEnrollment
	}
	state, directory, runtime, err := store.open(ctx, before == nil)
	if err != nil {
		return result, err
	}
	defer func() {
		directoryErr, stateErr := directory.Close(), state.Close()
		if directoryErr != nil || stateErr != nil {
			result, resultErr = EnrollmentSnapshot{}, ErrEnrollmentOutcome
		}
	}()
	if next.InstallationID != runtime.InstallationID || next.Origin != runtime.Origin {
		return result, ErrEnrollmentConflict
	}
	record := EnrollmentPublication{Version: ModelVersion, Document: cloneEnrollment(next), Phase: EffectIntent, CreatedAt: next.UpdatedAt}
	var publicationStamp, authorityStamp *FileStamp
	if before == nil {
		names, err := directory.Names()
		if err != nil || len(names) != 1 || names[0] != lockFile {
			return result, ErrEnrollmentConflict
		}
		if _, err := directory.Read(enrollmentFile); !errors.Is(err, ErrStateMissing) {
			return result, ErrEnrollmentConflict
		}
		if _, err := directory.Read(enrollmentPublicationFile); !errors.Is(err, ErrStateMissing) {
			return result, ErrEnrollmentConflict
		}
	} else {
		current, previous, stamp, err := readCommittedEnrollment(directory, runtime)
		if err != nil {
			return result, err
		}
		if current.Stamp != before.Stamp || !reflect.DeepEqual(current.Document, before.Document) || !validEnrollmentAdvance(current.Document, next) {
			return result, ErrEnrollmentConflict
		}
		previousProof := previous.Prepared.Proof
		previousProof.Identity = current.Stamp.Identity
		record.Before = &EnrollmentPublicationBefore{Document: cloneEnrollment(current.Document), Proof: previousProof}
		publicationStamp, authorityStamp = &stamp, &current.Stamp
	}
	if record.Validate() != nil {
		return result, ErrEnrollment
	}
	writeRecord := func() error {
		if ctx.Err() != nil {
			return ErrEnrollmentOutcome
		}
		raw, err := json.Marshal(record)
		if err != nil || len(raw) > MaxDocumentBytes {
			return ErrEnrollment
		}
		if err := directory.Publish(enrollmentPublicationFile, raw, publicationStamp); err != nil {
			return ErrEnrollmentOutcome
		}
		observed, stamp, err := readEnrollmentPublication(directory, runtime)
		if err != nil || !reflect.DeepEqual(observed, record) {
			return ErrEnrollmentOutcome
		}
		publicationStamp = &stamp
		return nil
	}
	// Validate both documents' bounds BEFORE a first intent can be written.
	authorityRaw, _ := json.Marshal(next)
	ledgerRaw, _ := json.Marshal(record)
	if len(authorityRaw) > MaxDocumentBytes || len(ledgerRaw) > MaxDocumentBytes-2048 {
		return result, ErrEnrollmentLimit
	}
	if err := writeRecord(); err != nil {
		return result, err
	}
	if err := directory.PublishCheckpoint(enrollmentFile, authorityRaw, authorityStamp, func(prepared StatePreparedFile) error {
		record.Prepared = &prepared
		return writeRecord()
	}); err != nil {
		return result, ErrEnrollmentOutcome
	}
	if ctx.Err() != nil {
		return result, ErrEnrollmentOutcome
	}
	proof, err := directory.ReadProof(enrollmentFile)
	if err != nil || record.Prepared == nil || proof != record.Prepared.Proof {
		return result, ErrEnrollmentOutcome
	}
	record.Phase = EffectCommitted
	if err := writeRecord(); err != nil {
		return result, ErrEnrollmentOutcome
	}
	result, _, _, err = readCommittedEnrollment(directory, runtime)
	if err != nil {
		return EnrollmentSnapshot{}, ErrEnrollmentOutcome
	}
	return result, nil
}
