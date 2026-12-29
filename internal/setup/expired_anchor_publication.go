//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"sync"
	"time"
)

const tlsAnchorStageDirectory = "tls-anchor-prepared"

func anchorBundleReceiptName(bundle tlsAnchorPublication, kind string) string {
	return anchorReceiptName(kind, bundle.Generation, bundle.Source.Runtime.TLS.AnchorGeneration != 0)
}

func anchorStageName(generation uint64, source RuntimeConfig) string {
	if source.TLS.AnchorGeneration == 0 {
		return tlsAnchorStageDirectory
	}
	return tlsAnchorDirectoryName(generation) + "-prepared"
}

func anchorBundleStageName(bundle tlsAnchorPublication) string {
	return anchorStageName(bundle.Generation, bundle.Source.Runtime)
}

// A committed record proves an immutable bundle, NOT selected TLS or SSL trust.
// Current runtime/private-pair/trust/recovery consumers deliberately do not
// accept this record as selection authority. The old anchor is never replaced.
type tlsAnchorPublication struct {
	Version      int                   `json:"version"`
	Source       InitialPublication    `json:"source"`
	SourceStamp  tlsLeafStamp          `json:"source_stamp"`
	Initial      TLSInitialPublication `json:"initial"`
	InitialStamp tlsLeafStamp          `json:"initial_stamp"`
	Previous     TrustTarget           `json:"previous"`
	Generation   uint64                `json:"generation"`
	Info         TLSMaterialInfo       `json:"info"`
	Desired      map[string]string     `json:"desired"`
	Directory    *DirectoryProof       `json:"directory,omitempty"`
	Files        map[string]FileProof  `json:"files,omitempty"`
	Phase        EffectPhase           `json:"phase"`
	CreatedAt    time.Time             `json:"created_at"`
	UpdatedAt    time.Time             `json:"updated_at"`
}

func (record tlsAnchorPublication) Validate(platform Platform) error {
	source, initial := record.Source, record.Initial
	sourceRaw, _ := json.Marshal(source)
	initialRaw, _ := json.Marshal(initial)
	if version(record.Version) != nil || source.Validate(platform) != nil || source.Phase != EffectCommitted || source.Runtime.Generation == ^uint64(0) ||
		record.Generation != source.Runtime.Generation+1 || !safeLabel(record.SourceStamp.Identity) || record.SourceStamp.SHA256 != contentDigest(sourceRaw) ||
		initial.Validate() != nil || initial.Phase != EffectCommitted || initial.Directory == nil || initial.InstallationID != source.Runtime.InstallationID ||
		initial.Generation > source.Runtime.Generation || !safeLabel(record.InitialStamp.Identity) || record.InitialStamp.SHA256 != contentDigest(initialRaw) ||
		!timestamp(record.CreatedAt) || !timestamp(record.UpdatedAt) || record.CreatedAt.Before(source.UpdatedAt) || record.CreatedAt.Before(initial.UpdatedAt) ||
		record.UpdatedAt.Before(record.CreatedAt) || !validTLSLeafInfo(record.Info) || record.Info.InstallationID != source.Runtime.InstallationID ||
		record.Previous.Validate() != nil || record.Previous.UserID != platform.UserID || record.Previous.InstallationID != source.Runtime.InstallationID || record.Previous.Certificate.Path != source.Runtime.TLS.CA ||
		source.Runtime.TLS.AnchorGeneration == 0 && (record.Previous.Certificate.Identity != initial.Files["ca.pem"].Identity || record.Previous.Certificate.SHA256 != initial.Files["ca.pem"].SHA256) ||
		record.CreatedAt.Before(record.Previous.NotAfter) || record.Info.CAFingerprint == record.Previous.Fingerprint || len(record.Desired) != len(tlsMaterialNames) {
		return ErrInvalidModel
	}
	// Preserve original installation provenance for every replacement. The
	// predecessor selected root additionally needs recursive native proofs;
	// these structural checks alone never grant publication or selection.
	normalized := source.Runtime
	normalized.Generation = initial.Generation
	normalized.TLS = TLSPaths{CA: path.Join(normalized.StateDir, "tls/ca.pem"), Certificate: path.Join(normalized.StateDir, "tls/server-chain.pem"), PrivateKey: path.Join(normalized.StateDir, "tls/server-key.pem")}
	raw, _ := json.Marshal(normalized)
	if initial.RuntimeSHA256 != contentDigest(raw) || source.Runtime.TLS.AnchorGeneration == 0 && source.Runtime.TLS.CA != normalized.TLS.CA ||
		source.Runtime.TLS.AnchorGeneration != 0 && (source.AnchorSelection == nil || source.Runtime.TLS.AnchorGeneration >= record.Generation) {
		return ErrInvalidModel
	}
	if record.Directory != nil && (!record.Directory.valid() || !record.Directory.Exists || record.Directory.Mode != 0o700) {
		return ErrInvalidModel
	}
	seen := map[string]bool{}
	missing := false
	for _, name := range tlsMaterialNames {
		if !digest(record.Desired[name]) {
			return ErrInvalidModel
		}
		proof, exists := record.Files[name]
		if exists && (missing || record.Directory == nil || proof.validate(true) != nil || !proof.Exists || proof.Mode != 0o600 ||
			proof.SHA256 != record.Desired[name] || seen[proof.Identity]) {
			return ErrInvalidModel
		}
		if exists {
			seen[proof.Identity] = true
		} else {
			missing = true
		}
	}
	for name := range record.Files {
		if _, exists := record.Desired[name]; !exists {
			return ErrInvalidModel
		}
	}
	switch record.Phase {
	case EffectIntent:
	case tlsPreparedPhase, EffectCommitted:
		if len(record.Files) != len(tlsMaterialNames) || record.Directory == nil {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	return nil
}

func readTLSAnchorPublication(state *PrivateState) (tlsAnchorPublication, FileStamp, error) {
	bundle, stamp, err := readPendingTLSAnchorPublication(state)
	if !errors.Is(err, ErrStateMissing) {
		return bundle, stamp, err
	}
	pair, _, pairErr := readInitialPublication(state.directory, state.platform)
	if pairErr != nil || pair.Runtime.TLS.AnchorGeneration == 0 {
		return bundle, stamp, err
	}
	_, bundle, _, err = nativeAnchorSelection(state.directory, state.platform, pair)
	if err != nil {
		return bundle, FileStamp{}, err
	}
	return readTLSAnchorPublicationNamed(state, anchorBundleReceiptName(bundle, "publication"))
}

// Mutation/continuation planners need only a pending next generation. The
// selected predecessor's record must never collide with a new publication.
func readPendingTLSAnchorPublication(state *PrivateState) (tlsAnchorPublication, FileStamp, error) {
	pair, _, err := readInitialPublication(state.directory, state.platform)
	if err != nil {
		return tlsAnchorPublication{}, FileStamp{}, err
	}
	return readTLSAnchorPublicationNamed(state, anchorReceiptName("publication", pair.Runtime.Generation+1, pair.Runtime.TLS.AnchorGeneration != 0))
}

func readTLSAnchorPublicationNamed(state *PrivateState, name string) (tlsAnchorPublication, FileStamp, error) {
	file, err := state.directory.Read(name)
	if err != nil {
		return tlsAnchorPublication{}, FileStamp{}, err
	}
	var record tlsAnchorPublication
	if decode(bytes.NewReader(file.Data), &record) != nil || record.Validate(state.platform) != nil {
		return tlsAnchorPublication{}, FileStamp{}, ErrTLSMaterial
	}
	return record, file.Stamp, nil
}

type ExpiredAnchorPublicationPreview struct {
	Version        int             `json:"version"`
	Scope          string          `json:"scope"`
	PlanID         string          `json:"plan_id"`
	InstallationID string          `json:"installation_id"`
	Generation     uint64          `json:"generation"`
	Origin         string          `json:"origin"`
	Previous       TrustTarget     `json:"previous"`
	Candidate      TLSMaterialInfo `json:"candidate"`
	CandidatePath  string          `json:"candidate_path"`
	CreatedAt      time.Time       `json:"created_at"`
	ExpiresAt      time.Time       `json:"expires_at"`
}
type ExpiredAnchorPublicationResult struct {
	Cancelled       bool
	BundlePending   bool
	BundleCommitted bool
}
type ExpiredAnchorPublicationSession struct {
	native *expiredAnchorPublicationState
}
type expiredAnchorPublicationState struct {
	mu         sync.Mutex
	candidate  *expiredAnchorCandidateState
	preview    ExpiredAnchorPublicationPreview
	digest     string
	record     tlsAnchorPublication
	persisted  *tlsAnchorPublication
	stamp      *FileStamp
	files      *localTLSMaterialFiles
	enrollment EnrollmentDocument
	journal    *FileEffectJournalSnapshot
	consumed   bool
	checkpoint func(string) error
}

func (ExpiredAnchorPublicationSession) String() string {
	return "expired anchor publication session [PRIVATE KEYS REDACTED]"
}
func (session ExpiredAnchorPublicationSession) GoString() string { return session.String() }
func (session ExpiredAnchorPublicationSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *ExpiredAnchorPublicationSession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.consumed = true
		return (&ExpiredAnchorCandidateSession{native: session.native.candidate}).Close()
	}
	return nil
}

// Transfer the in-memory keys into a distinct, read-only preview. Approval of
// the candidate's in-memory-only digest can never authorize a bundle write.
// The original candidate deadline is retained, not refreshed by this factory.
func BeginExpiredAnchorPublication(ctx context.Context, state *PrivateState, candidate *ExpiredAnchorCandidateSession) (*ExpiredAnchorPublicationSession,
	ExpiredAnchorPublicationPreview, string, error) {
	var preview ExpiredAnchorPublicationPreview
	if state == nil || candidate == nil || candidate.native == nil {
		return nil, preview, "", ErrSetupApproval
	}
	native := candidate.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.state != state || native.material == nil || native.clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	root, ok := state.directory.(*localStateDirectory)
	if !ok {
		return nil, preview, "", ErrUnsupportedPlatform
	}
	publication := &expiredAnchorPublicationState{candidate: native, files: &localTLSMaterialFiles{root: root,
		installedName: tlsAnchorDirectoryName(native.before.Runtime.Generation + 1), stageName: anchorStageName(native.before.Runtime.Generation+1, native.before.Runtime)}}
	enrollment, err := readRepairEnrollmentLocked(state, native.before.Runtime)
	if err != nil || native.preview.CreatedAt.Before(enrollment.UpdatedAt) {
		return nil, preview, "", ErrEnrollment
	}
	publication.enrollment = enrollment
	publication.journal, err = readAnchorEffectJournalLocked(state, native.before)
	if err != nil || publication.journal != nil && (unresolvedUninstallJournal(publication.journal.Journal) || native.preview.CreatedAt.Before(publication.journal.Journal.UpdatedAt)) {
		return nil, preview, "", ErrResourceReceipt
	}
	leaf, _, err := readTLSLeafPublicationFor(state, native.before.Runtime)
	if err != nil && !errors.Is(err, ErrStateMissing) || err == nil && leaf.Phase != EffectCommitted {
		return nil, preview, "", ErrTLSPublication
	}
	publication.record = tlsAnchorPublication{Version: ModelVersion, Source: native.pair,
		SourceStamp: tlsLeafStamp{Identity: native.pairStamp.Identity, SHA256: native.pairStamp.SHA256}, Initial: native.initial,
		InitialStamp: tlsLeafStamp{Identity: native.tlsStamp.Identity, SHA256: native.tlsStamp.SHA256}, Previous: native.preview.Previous,
		Generation: native.before.Runtime.Generation + 1, Info: native.preview.Candidate, Desired: map[string]string{}, Phase: EffectIntent,
		CreatedAt: native.preview.CreatedAt, UpdatedAt: native.preview.CreatedAt}
	for name, raw := range native.material.files() {
		publication.record.Desired[name] = contentDigest(raw)
	}
	raw, err := json.Marshal(publication.record)
	if err != nil || len(raw)+8192 > MaxDocumentBytes || publication.record.Validate(state.platform) != nil {
		return nil, preview, "", ErrInvalidModel
	}
	if publication.guardLocked(ctx) != nil {
		return nil, preview, "", ErrResourceReceipt
	}
	preview = ExpiredAnchorPublicationPreview{Version: ModelVersion, Scope: "expired-initial-anchor-immutable-bundle-only", PlanID: native.preview.PlanID,
		InstallationID: native.preview.InstallationID, Generation: native.preview.Generation, Origin: native.preview.Origin, Previous: native.preview.Previous,
		Candidate: native.preview.Candidate, CandidatePath: native.preview.CandidatePath, CreatedAt: native.preview.CreatedAt, ExpiresAt: native.preview.ExpiresAt}
	if native.before.Runtime.TLS.AnchorGeneration != 0 {
		preview.Scope = "expired-selected-anchor-immutable-bundle-only"
	}
	raw, _ = json.Marshal(preview)
	publication.preview, publication.digest = preview, contentDigest(raw)
	// An old alias may be closed safely without erasing the transferred keys.
	publication.candidate = &expiredAnchorCandidateState{state: native.state, before: native.before, pair: native.pair,
		pairStamp: native.pairStamp, initial: native.initial, tlsStamp: native.tlsStamp, directory: native.directory, caProof: native.caProof,
		material: native.material, preview: native.preview, digest: native.digest, clock: native.clock, observedAt: native.observedAt}
	native.material, native.consumed = nil, true
	return &ExpiredAnchorPublicationSession{native: publication}, preview, publication.digest, nil
}

func readAnchorEffectJournalLocked(state *PrivateState, before Snapshot) (*FileEffectJournalSnapshot, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(before.Runtime.StateDir, "setup"), state.platform.UserID, false)
	if errors.Is(err, ErrStateMissing) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	if lockEffectJournal(directory, false) != nil {
		return nil, ErrResourceReceipt
	}
	journal, err := readEffectJournal(directory, state, before)
	return &journal, err
}

func (native *expiredAnchorPublicationState) consent(ctx context.Context) error {
	candidate := native.candidate
	now := candidate.clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(candidate.observedAt) || !now.Before(candidate.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	candidate.observedAt = now
	return nil
}

// Caller owns state.mu. Observation never reacquires the installation lock,
// initializes bootstrap/auth, opens owner/recovery keys or changes trust.
func (native *expiredAnchorPublicationState) guardSourceLocked(ctx context.Context) error {
	if native.consent(ctx) != nil {
		return ErrSetupApproval
	}
	candidate, state := native.candidate, native.candidate.state
	current, err := state.load()
	if err != nil {
		return err
	}
	pair, pairStamp, pairErr := readInitialPublication(state.directory, state.platform)
	initial, tlsStamp, tlsErr := (&PrivateTLSMaterial{state: state}).ownedRecord(candidate.before)
	directory, caProof, caErr := expiredAnchorPublicProof(state, candidate.before)
	target, targetErr := LoadManagedTrustTarget(state.platform, nil, candidate.before, candidate.preview.Previous.NotBefore)
	enrollment, enrollmentErr := readRepairEnrollmentLocked(state, candidate.before.Runtime)
	journal, journalErr := readAnchorEffectJournalLocked(state, candidate.before)
	if err != nil || pairErr != nil || tlsErr != nil || caErr != nil || targetErr != nil || enrollmentErr != nil || journalErr != nil ||
		!reflect.DeepEqual(current, candidate.before) || !reflect.DeepEqual(pair, candidate.pair) || pairStamp != candidate.pairStamp ||
		!reflect.DeepEqual(initial, candidate.initial) || tlsStamp != candidate.tlsStamp || directory != candidate.directory || caProof != candidate.caProof ||
		target != candidate.preview.Previous || !reflect.DeepEqual(enrollment, native.enrollment) || !reflect.DeepEqual(journal, native.journal) {
		return ErrResourceReceipt
	}
	record, stamp, recordErr := readPendingTLSAnchorPublication(state)
	if native.stamp == nil {
		if !errors.Is(recordErr, ErrStateMissing) {
			return ErrResourceReceipt
		}
	} else if recordErr != nil || stamp != *native.stamp || native.persisted == nil || !reflect.DeepEqual(record, *native.persisted) {
		return ErrResourceReceipt
	}
	return native.consent(ctx)
}

func (native *expiredAnchorPublicationState) guardLocked(ctx context.Context) error {
	if err := native.guardSourceLocked(ctx); err != nil {
		return err
	}
	if err := native.verifyPresenceLocked(); err != nil {
		return err
	}
	return native.consent(ctx)
}

func (native *expiredAnchorPublicationState) verifyPresenceLocked() error {
	installed, staged, err := native.files.presence()
	if err != nil {
		return err
	}
	if native.record.Directory == nil {
		if installed || staged {
			return ErrResourceReceipt
		}
		return nil
	}
	if installed == staged {
		return ErrResourceReceipt
	}
	if native.record.Phase == EffectCommitted && !installed {
		return ErrResourceReceipt
	}
	if native.record.Phase == EffectIntent && installed {
		return ErrResourceReceipt
	}
	directory, err := native.files.open(staged)
	if err != nil {
		return err
	}
	defer directory.Close()
	proof, err := tlsDirectoryProof(directory)
	names, namesErr := directory.Names()
	if err != nil || namesErr != nil || proof != *native.record.Directory || len(names) != len(native.record.Files) {
		return ErrResourceReceipt
	}
	for _, name := range names {
		observed, err := directory.readProofAt(name)
		if err != nil || observed != native.record.Files[name] {
			return ErrResourceReceipt
		}
	}
	check, err := tlsDirectoryProof(directory)
	if err != nil || check != proof {
		return ErrResourceReceipt
	}
	return nil
}

func (native *expiredAnchorPublicationState) publishLocked(ctx context.Context) error {
	if native.guardLocked(ctx) != nil || native.record.Validate(native.candidate.state.platform) != nil {
		return ErrResourceReceipt
	}
	native.record.UpdatedAt = native.candidate.observedAt
	raw, err := json.Marshal(native.record)
	if err != nil || len(raw) > MaxDocumentBytes {
		return ErrInvalidModel
	}
	if err := native.files.root.PublishCheckpoint(anchorReceiptName("publication", native.record.Generation, native.record.Source.Runtime.TLS.AnchorGeneration != 0), raw, native.stamp, func(StatePreparedFile) error {
		if native.checkpoint != nil && native.checkpoint("receipt-prepared") != nil {
			return ErrStateDurability
		}
		return native.guardLocked(ctx)
	}); err != nil {
		return err
	}
	actual, stamp, err := readPendingTLSAnchorPublication(native.candidate.state)
	if err != nil || !reflect.DeepEqual(actual, native.record) {
		return ErrStateDurability
	}
	native.stamp = &stamp
	native.persisted = &actual
	return nil
}

func StageApprovedExpiredAnchor(ctx context.Context, state *PrivateState, session *ExpiredAnchorPublicationSession, choice SetupApplyChoice) (result ExpiredAnchorPublicationResult, resultErr error) {
	if state == nil || session == nil || session.native == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.candidate.state != state {
		return result, ErrSetupApproval
	}
	native.consumed = true
	defer func() { _ = (&ExpiredAnchorCandidateSession{native: native.candidate}).Close() }()
	expectedScope := "expired-initial-anchor-immutable-bundle-only"
	if native.candidate.before.Runtime.TLS.AnchorGeneration != 0 {
		expectedScope = "expired-selected-anchor-immutable-bundle-only"
	}
	if native.preview.Scope != expectedScope || native.candidate.material == nil {
		return result, ErrSetupApproval
	}
	if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	checkpoint := func(point string) error {
		if native.checkpoint != nil && native.checkpoint(point) != nil {
			return ErrStateDurability
		}
		return native.guardLocked(ctx)
	}
	if checkpoint("before-intent") != nil {
		return result, ErrResourceReceipt
	}
	result.BundlePending = true
	if err := native.publishLocked(ctx); err != nil {
		return result, err
	}
	if checkpoint("intent") != nil {
		return result, ErrResourceReceipt
	}
	native.files.beforeCreate = func() error { return checkpoint("before-native-mkdir") }
	directory, err := native.files.createStage()
	if err != nil {
		return result, err
	}
	native.record.Directory = &directory
	if native.checkpoint != nil && native.checkpoint("native-mkdir") != nil {
		return result, ErrStateDurability
	}
	// The intent's exact CAS is checked before acknowledging native mkdir.
	if err := native.publishLocked(ctx); err != nil {
		return result, err
	}
	if checkpoint("mkdir") != nil {
		return result, ErrResourceReceipt
	}
	native.files.beforeWrite = func() error { return checkpoint("before-file") }
	_, err = native.files.writeStage(native.candidate.material, func(point string) error {
		name := point[len("file:"):]
		directory, err := native.files.open(true)
		if err != nil {
			return err
		}
		proof, proofErr := directory.readProofAt(name)
		closeErr := directory.Close()
		if proofErr != nil || closeErr != nil || proof.SHA256 != native.record.Desired[name] {
			return ErrResourceReceipt
		}
		if native.record.Files == nil {
			native.record.Files = map[string]FileProof{}
		}
		native.record.Files[name] = proof
		if native.checkpoint != nil && native.checkpoint("native-"+point) != nil {
			return ErrStateDurability
		}
		if err := native.publishLocked(ctx); err != nil {
			return err
		}
		return checkpoint(point)
	})
	if err != nil {
		return result, err
	}
	native.record.Phase, native.record.UpdatedAt = tlsPreparedPhase, native.candidate.clock()
	if err := native.publishLocked(ctx); err != nil {
		return result, err
	}
	if checkpoint("prepared") != nil {
		return result, ErrResourceReceipt
	}
	return finishExpiredAnchorBundleLocked(ctx, native, checkpoint, result)
}

func finishExpiredAnchorBundleLocked(ctx context.Context, native *expiredAnchorPublicationState, checkpoint func(string) error,
	result ExpiredAnchorPublicationResult) (ExpiredAnchorPublicationResult, error) {
	installed, staged, err := native.files.presence()
	if err != nil || installed == staged {
		return result, ErrResourceReceipt
	}
	verified := TLSInitialPublication{Version: ModelVersion, InstallationID: native.preview.InstallationID, Generation: native.record.Generation,
		RuntimeSHA256: native.candidate.before.Installation.RuntimeSHA256, Directory: native.record.Directory, Files: native.record.Files,
		Phase: tlsPreparedPhase, CreatedAt: native.record.CreatedAt, UpdatedAt: native.record.UpdatedAt}
	material, err := native.files.verify(verified, staged)
	if err != nil {
		return result, err
	}
	info, err := ValidateTLSMaterial(material, native.candidate.clock())
	for _, raw := range material.files() {
		clear(raw)
	}
	if err != nil || info != native.record.Info || checkpoint("before-publish") != nil {
		return result, ErrTLSMaterial
	}
	if staged {
		native.files.beforePublish = func() error { return checkpoint("before-native-publish") }
		if err := native.files.publish(verified); err != nil {
			return result, err
		}
	}
	if checkpoint("published") != nil {
		return result, ErrResourceReceipt
	}
	native.record.Phase, native.record.UpdatedAt = EffectCommitted, native.candidate.clock()
	if err := native.publishLocked(ctx); err != nil {
		return result, err
	}
	result.BundleCommitted, result.BundlePending = true, false
	if checkpoint("committed") != nil {
		return result, ErrResourceReceipt
	}
	return result, nil
}
