//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path"
	"reflect"
	"runtime"
	"sync"
	"time"

	"excel-mcp/internal/auth"
)

// This choice cannot approve SSL, remove old trust, stop/start a service or
// switch an arbitrary CA. Only the opaque native session supplies the target.
type ExpiredAnchorSelectionChoice struct {
	Version          int    `json:"version"`
	Action           string `json:"action"`
	PlanID           string `json:"plan_id"`
	PreviewSHA256    string `json:"preview_sha256"`
	Fingerprint      string `json:"fingerprint"`
	ApproveSelection bool   `json:"approve_selection"`
}

func (choice ExpiredAnchorSelectionChoice) validate() error {
	if version(choice.Version) != nil || !identity(choice.PlanID) || !digest(choice.PreviewSHA256) || !digest(choice.Fingerprint) ||
		(choice.Action != "select-anchor" && choice.Action != "cancel") || (choice.Action == "cancel" && choice.ApproveSelection) {
		return ErrSetupApproval
	}
	return nil
}

type ExpiredAnchorSelectionResult struct {
	Cancelled          bool
	SelectionPending   bool
	SelectionCommitted bool
	WaitingRestart     bool
	Snapshot           Snapshot
}

type ExpiredAnchorSelectionSession struct{ native *expiredAnchorSelectionState }
type expiredAnchorSelectionState struct {
	mu             sync.Mutex
	state          *PrivateState
	observer       *expiredAnchorTrustReviewState
	ssl            tlsAnchorSSLTrustRecord
	sslProof       FileProof
	proofs         tlsAnchorSelectionPrerequisites
	agent          LaunchAgent
	files          *LocalLaunchAgentFiles
	service        UninstallServiceObserver
	preview        ExpiredAnchorSelectionPreview
	digest         string
	pair           InitialPublication
	pairStamp      FileStamp
	record         *tlsAnchorSelection
	selectionProof *FileProof
	clock          func() time.Time
	observedAt     time.Time
	lease          *EndpointLease
	consumed       bool
	checkpoint     func(string) error
	inFlight       map[string]StatePreparedFile
}

func (ExpiredAnchorSelectionSession) String() string {
	return "expired anchor selection session [INTERNAL]"
}
func (session ExpiredAnchorSelectionSession) GoString() string { return session.String() }
func (session ExpiredAnchorSelectionSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *ExpiredAnchorSelectionSession) Close() error {
	if session == nil || session.native == nil {
		return nil
	}
	session.native.mu.Lock()
	defer session.native.mu.Unlock()
	session.native.consumed = true
	return session.native.lease.Close()
}

// Read-only preparation. Endpoint reservation starts only after this distinct
// exact-fingerprint selection approval. No helper writes or service mutations
// are available through this capability, even during crash continuation.
func BeginExpiredAnchorSelection(ctx context.Context, state *PrivateState, service UninstallServiceObserver, clock func() time.Time, random io.Reader) (*ExpiredAnchorSelectionSession, ExpiredAnchorSelectionPreview, string, error) {
	var preview ExpiredAnchorSelectionPreview
	ssl, _, _, err := BeginExpiredAnchorSSLTrustReconciliation(ctx, state, clock, random)
	if err != nil {
		return nil, preview, "", err
	}
	defer ssl.Close()
	state.mu.Lock()
	defer state.mu.Unlock()
	source := ssl.native
	if source.record == nil || source.record.Effect.Phase != EffectCommitted || source.record.Effect.After == nil || source.record.AcknowledgedAt == nil || source.guardLocked(ctx) != nil {
		return nil, preview, "", ErrTrustConflict
	}
	bundle := source.observer.publication.record
	if len(bundle.Source.History) >= MaxPrivatePairHistory {
		return nil, preview, "", ErrStateConflict
	}
	if _, err := state.directory.Read(anchorBundleReceiptName(bundle, "selection")); !errors.Is(err, ErrStateMissing) {
		return nil, preview, "", ErrTLSPublication
	}
	agent, files, service, err := anchorSelectionService(state, bundle.Source.Runtime, service)
	if err != nil {
		return nil, preview, "", err
	}
	proofs, err := captureAnchorSelectionPrerequisites(state, bundle.Source.Runtime, source.observer.helper, files, agent)
	if err != nil {
		return nil, preview, "", err
	}
	sslProof, err := state.directory.(CheckpointStateDirectory).ReadProof(anchorBundleReceiptName(bundle, "ssl-trust"))
	if err != nil || source.stamp == nil || sslProof.Identity != source.stamp.Identity || sslProof.SHA256 != source.stamp.SHA256 {
		return nil, preview, "", ErrTrustConflict
	}
	id, err := NewIdentity(random)
	if err != nil || id == source.record.PlanID {
		return nil, preview, "", ErrSetupApproval
	}
	created := source.preview.CreatedAt // Clock started before every entropy read.
	native := &expiredAnchorSelectionState{state: state, observer: source.observer, ssl: *source.record, sslProof: sslProof, proofs: proofs,
		agent: agent, files: files, service: service, pair: bundle.Source,
		pairStamp: FileStamp{Identity: bundle.SourceStamp.Identity, SHA256: bundle.SourceStamp.SHA256}, clock: clock, observedAt: created}
	preview = (tlsAnchorSelection{PlanID: id, CreatedAt: created, ExpiresAt: source.preview.ExpiresAt}).preview(bundle)
	raw, _ := json.Marshal(preview)
	native.preview, native.digest = preview, contentDigest(raw)
	// Includes existing-only crypto validation, but performs no native helper
	// dispatch during preview. Native SSL/service facts are refreshed on apply.
	if err := native.guardLocked(ctx); err != nil {
		return nil, ExpiredAnchorSelectionPreview{}, "", err
	}
	return &ExpiredAnchorSelectionSession{native: native}, preview, native.digest, nil
}

// Fresh consent can finish only this already recorded desired generation.
// It cannot regenerate a key, repeat SSL authorization or adopt equal bytes
// from a different inode. A missing prerequisite receipt is manual review.
func BeginExpiredAnchorSelectionContinuation(ctx context.Context, state *PrivateState, service UninstallServiceObserver, clock func() time.Time, random io.Reader) (*ExpiredAnchorSelectionSession, ExpiredAnchorSelectionPreview, string, error) {
	var preview ExpiredAnchorSelectionPreview
	if state == nil || ctx == nil || ctx.Err() != nil || clock == nil || state.platform.OS != "darwin" {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.directory == nil {
		return nil, preview, "", ErrStateClosed
	}
	directory, ok := state.directory.(CheckpointStateDirectory)
	root, local := state.directory.(*localStateDirectory)
	if !ok || !local {
		return nil, preview, "", ErrUnsupportedPlatform
	}
	bundle, _, err := readTLSAnchorPublication(state)
	if errors.Is(err, ErrStateMissing) {
		pair, _, pairErr := readInitialPublication(state.directory, state.platform)
		if pairErr == nil && pair.Runtime.TLS.AnchorGeneration != 0 {
			_, bundle, _, err = nativeAnchorSelection(state.directory, state.platform, pair)
		}
	}
	if err != nil {
		return nil, preview, "", err
	}
	ssl, _, err := readAnchorSSLTrustRecord(state, bundle)
	if err != nil {
		return nil, preview, "", err
	}
	file, err := directory.Read(anchorBundleReceiptName(bundle, "selection"))
	proof, proofErr := directory.ReadProof(anchorBundleReceiptName(bundle, "selection"))
	var record tlsAnchorSelection
	if err != nil || proofErr != nil || !proof.Exists || proof.Identity != file.Stamp.Identity || proof.SHA256 != file.Stamp.SHA256 ||
		decode(bytes.NewReader(file.Data), &record) != nil || record.Validate(bundle, ssl, state.platform) != nil || record.Prerequisites == nil ||
		!timestamp(created) || created.Before(record.ApprovedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	pair, stamp, err := readInitialPublication(state.directory, state.platform)
	if err != nil {
		return nil, preview, "", err
	}
	if pair.Runtime == bundle.Source.Runtime {
		if !reflect.DeepEqual(pair, bundle.Source) || stamp != (FileStamp{Identity: bundle.SourceStamp.Identity, SHA256: bundle.SourceStamp.SHA256}) {
			return nil, preview, "", ErrStateConflict
		}
	} else if pair.Runtime != record.Runtime || !reflect.DeepEqual(pair.Installation, record.Installation) || pair.AnchorSelection == nil || *pair.AnchorSelection != proof {
		return nil, preview, "", ErrStateConflict
	}
	if created.Before(pair.UpdatedAt) {
		return nil, preview, "", ErrSetupApproval
	}
	agent, files, service, err := anchorSelectionService(state, bundle.Source.Runtime, service)
	if err != nil {
		return nil, preview, "", err
	}
	observer := &expiredAnchorTrustReviewState{helper: record.Prerequisites.Helper, target: anchorSSLTarget(bundle, state.platform), run: runMacTrustHelper,
		publication: &expiredAnchorPublicationState{record: bundle, candidate: &expiredAnchorCandidateState{state: state, clock: clock},
			files: &localTLSMaterialFiles{root: root, installedName: tlsAnchorDirectoryName(bundle.Generation), stageName: anchorBundleStageName(bundle)}}}
	native := &expiredAnchorSelectionState{state: state, observer: observer, ssl: ssl, sslProof: record.SSL, proofs: *record.Prerequisites,
		agent: agent, files: files, service: service, pair: pair, pairStamp: stamp, record: &record, selectionProof: &proof, clock: clock, observedAt: created}
	// Guard before and after entropy; the fresh classification/continuation
	// clock cannot amend the original immutable selection/SSL acknowledgements.
	preview = record.preview(bundle)
	preview.Scope, preview.CreatedAt, preview.ExpiresAt = "recorded-expired-anchor-runtime-selection-continuation-only", created, created.Add(15*time.Minute)
	native.preview = preview
	if err := native.guardLocked(ctx); err != nil {
		return nil, ExpiredAnchorSelectionPreview{}, "", err
	}
	id, err := NewIdentity(random)
	if err != nil || id == record.PlanID || id == ssl.PlanID {
		return nil, ExpiredAnchorSelectionPreview{}, "", ErrSetupApproval
	}
	preview.PlanID = id
	raw, _ := json.Marshal(preview)
	native.preview, native.digest = preview, contentDigest(raw)
	if err := native.guardLocked(ctx); err != nil {
		return nil, ExpiredAnchorSelectionPreview{}, "", err
	}
	return &ExpiredAnchorSelectionSession{native: native}, preview, native.digest, nil
}

func anchorSelectionService(state *PrivateState, config RuntimeConfig, service UninstallServiceObserver) (LaunchAgent, *LocalLaunchAgentFiles, UninstallServiceObserver, error) {
	agent, err := ManagedLaunchAgent(config, state.platform)
	if err != nil {
		return agent, nil, nil, err
	}
	files, err := NewLocalLaunchAgentFiles(config, state.platform)
	if err != nil {
		return agent, nil, nil, err
	}
	if service == nil {
		service, err = NewLocalLaunchd(config, state.platform)
	}
	if err != nil || service == nil {
		return agent, nil, nil, ErrServiceUnavailable
	}
	return agent, files, service, nil
}

// Derived exact paths only; data buffers are cleared, never saved in receipts.
func anchorPrivateProof(state *PrivateState, relative string) (FileProof, error) {
	target := ClientTarget{Path: path.Join(state.platform.ConfigDir, "excel-live-mcp", relative)}
	files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{target: true}}
	file, err := files.Read(target)
	defer clear(file.Data)
	if err != nil {
		return FileProof{}, err
	}
	proof, err := nativeFileProof(file)
	if err != nil || !proof.Exists || proof.Mode != 0o600 || proof.validate(true) != nil {
		return FileProof{}, ErrResourceReceipt
	}
	if relative == "recovery/signing-keyring.json" && auth.ValidateRecoveryKeyringForErase(file.Data) != nil {
		// Reuse only the strict read-only format validator, NOT an erase or
		// startup constructor: it cannot mkdir a disappeared keyring directory.
		return FileProof{}, ErrResourceReceipt
	}
	return proof, nil
}

func captureAnchorSelectionPrerequisites(state *PrivateState, config RuntimeConfig, helper ResourceStamp, files *LocalLaunchAgentFiles, agent LaunchAgent) (tlsAnchorSelectionPrerequisites, error) {
	proofs := tlsAnchorSelectionPrerequisites{Helper: helper}
	file, err := files.Read(agent)
	if err != nil {
		return proofs, ErrServiceConflict
	}
	proofs.Agent = file.Proof
	for name, destination := range map[string]*FileProof{"auth/pairing.json": &proofs.Owner, "recovery/signing-keyring.json": &proofs.Keyring,
		"auth/bootstrap/" + enrollmentFile: &proofs.Enrollment, "auth/bootstrap/" + enrollmentPublicationFile: &proofs.EnrollmentPublication} {
		proof, err := anchorPrivateProof(state, name)
		if err != nil {
			return proofs, err
		}
		*destination = proof
	}
	proofs.Journal, err = anchorSelectionJournalProof(state, config)
	if err != nil {
		return proofs, err
	}
	if proofs.validate(config) != nil {
		return proofs, ErrResourceReceipt
	}
	return proofs, nil
}

func anchorSelectionJournalProof(state *PrivateState, config RuntimeConfig) (FileProof, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(config.StateDir, "setup"), state.platform.UserID, false)
	if errors.Is(err, ErrStateMissing) {
		return FileProof{}, nil
	}
	if err != nil {
		return FileProof{}, ErrResourceReceipt
	}
	native, ok := directory.(CheckpointStateDirectory)
	if !ok {
		_ = directory.Close()
		return FileProof{}, ErrUnsupportedPlatform
	}
	proof, err := native.ReadProof(journalFile)
	closeErr := directory.Close()
	if err != nil || closeErr != nil || !proof.Exists || proof.Mode != 0o600 {
		return FileProof{}, ErrResourceReceipt
	}
	return proof, nil
}

func (native *expiredAnchorSelectionState) consent(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || native.clock == nil {
		return ErrSetupApproval
	}
	now := native.clock()
	if !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.observedAt = now
	return nil
}

// Caller owns state.mu. Unlike the old-source observer guard, this authority
// explicitly supports ONLY its exact pending root pair and prepared inodes.
// It never weakens ordinary runtime/enrollment or generic recovery reads.
func (native *expiredAnchorSelectionState) guardLocked(ctx context.Context) error {
	if native.consent(ctx) != nil || native.state.directory == nil {
		return ErrSetupApproval
	}
	state, bundle := native.state, native.observer.publication.record
	if runtime.GOOS != "darwin" || state.platform.UserID != os.Getuid() {
		return ErrUnsupportedPlatform
	}
	pair, stamp, err := readInitialPublication(state.directory, state.platform)
	if err != nil || stamp != native.pairStamp || !reflect.DeepEqual(pair, native.pair) {
		return ErrStateConflict
	}
	directory := state.directory.(CheckpointStateDirectory)
	names, namesErr := directory.Names()
	if namesErr != nil {
		return namesErr
	}
	for _, name := range names {
		if !statePreparedName(name) {
			continue
		}
		var expected *StatePreparedFile
		for _, prepared := range []*StatePreparedFile{pair.PreparedRuntime, pair.PreparedInstallation} {
			if prepared != nil && prepared.Name == name {
				expected = prepared
			}
		}
		if prepared, ok := native.inFlight[name]; ok {
			expected = &prepared
		}
		proof, err := directory.ReadProof(name)
		if expected == nil || err != nil || proof != expected.Proof {
			return ErrResourceReceipt
		}
	}
	for _, item := range []struct {
		name     string
		prepared *StatePreparedFile
	}{{runtimeFile, pair.PreparedRuntime}, {installationFile, pair.PreparedInstallation}} {
		before := pair.beforeProof(item.name)
		if pair.Runtime == bundle.Source.Runtime {
			expected := bundle.Source.PreparedRuntime.Proof
			if item.name == installationFile {
				expected = bundle.Source.PreparedInstallation.Proof
			}
			actual, err := directory.ReadProof(item.name)
			if err != nil || actual != expected {
				return ErrStateConflict
			}
			continue
		}
		decision, err := privatePairFileDecision(directory, item.name, item.prepared, before)
		if err != nil || pair.Phase == EffectCommitted && decision.Phase != EffectCommitted {
			return ErrStateConflict
		}
	}
	if native.selectionProof == nil {
		if _, err := directory.Read(anchorBundleReceiptName(bundle, "selection")); !errors.Is(err, ErrStateMissing) {
			return ErrStateConflict
		}
		if native.observer.guardLocked(ctx) != nil {
			return ErrTrustConflict
		}
	} else {
		selectionPair := native.selectionPair()
		selection, actualBundle, actualSSL, err := nativeAnchorSelection(state.directory, state.platform, selectionPair)
		if err != nil || native.record == nil || !reflect.DeepEqual(selection, *native.record) || !reflect.DeepEqual(actualBundle, bundle) || !reflect.DeepEqual(actualSSL, native.ssl) {
			return ErrTrustConflict
		}
	}
	ssl, _, err := readAnchorSSLTrustRecord(state, bundle)
	sslProof, proofErr := directory.ReadProof(anchorBundleReceiptName(bundle, "ssl-trust"))
	if err != nil || proofErr != nil || sslProof != native.sslProof || !reflect.DeepEqual(ssl, native.ssl) {
		return ErrTrustConflict
	}
	helper, err := macTrustHelperStamp(native.proofs.Helper.Path, state.platform.UserID)
	if err != nil || helper != native.proofs.Helper {
		return ErrTrustConflict
	}
	file, err := native.files.Read(native.agent)
	before := Snapshot{Runtime: bundle.Source.Runtime, Installation: bundle.Source.Installation}
	if err != nil || file.Proof != native.proofs.Agent || ownedAgentFile(before, native.agent, file) != nil {
		return ErrServiceConflict
	}
	proofs, err := captureAnchorSelectionPrerequisites(state, before.Runtime, helper, native.files, native.agent)
	if err != nil || proofs != native.proofs {
		return ErrResourceReceipt
	}
	// Native proof equality must surround format validation of existing keys.
	owner, err := auth.LoadPairingCredential(auth.PairingConfig{Directory: path.Join(before.Runtime.StateDir, "auth")})
	if err != nil {
		return ErrResourceReceipt
	}
	owner.Close()
	proofs, err = captureAnchorSelectionPrerequisites(state, before.Runtime, helper, native.files, native.agent)
	if err != nil || proofs != native.proofs {
		return ErrResourceReceipt
	}
	if _, err := readRepairEnrollmentLocked(state, before.Runtime); err != nil {
		return ErrEnrollment
	}
	// Do not rebind an old journal through the pending/new root. Exact archived
	// native identity + bytes suffice here; its models were validated at source.
	journalProof, journalErr := anchorSelectionJournalProof(state, before.Runtime)
	if journalErr != nil || journalProof != native.proofs.Journal {
		return ErrResourceReceipt
	}
	if native.ssl.PreviousJournal == nil && journalProof.Exists || native.ssl.PreviousJournal != nil &&
		(!journalProof.Exists || journalProof.Identity != native.ssl.PreviousJournal.Stamp.Identity || journalProof.SHA256 != native.ssl.PreviousJournal.Stamp.SHA256) {
		return ErrResourceReceipt
	}
	if native.lease != nil {
		native.lease.mu.Lock()
		valid := native.lease.listener != nil && native.lease.listener.Addr() != nil && native.lease.listener.Addr().String() == before.Runtime.Listen && native.lease.endpoint == (EndpointCandidate{Listen: before.Runtime.Listen, Origin: before.Runtime.Origin})
		native.lease.mu.Unlock()
		if !valid {
			return ErrEndpointProbe
		}
	}
	_, _, err = native.observer.publicBundleLocked()
	if err != nil {
		return ErrTLSMaterial
	}
	return native.consent(ctx)
}

func (native *expiredAnchorSelectionState) selectionPair() InitialPublication {
	source, record := native.observer.publication.record.Source, native.record
	return InitialPublication{Version: ModelVersion, Runtime: record.Runtime, Installation: record.Installation, AnchorSelection: native.selectionProof,
		Before:  &PrivatePairBefore{Runtime: source.Runtime, Installation: source.Installation, RuntimeProof: source.PreparedRuntime.Proof, InstallationProof: source.PreparedInstallation.Proof},
		History: append(append([]PrivatePairCommit(nil), source.History...), PrivatePairCommit{Generation: source.Runtime.Generation, Runtime: source.PreparedRuntime.Proof, Installation: source.PreparedInstallation.Proof, CommittedAt: source.UpdatedAt}),
		Phase:   EffectIntent, CreatedAt: record.ApprovedAt, UpdatedAt: record.ApprovedAt}
}

func (native *expiredAnchorSelectionState) observeLocked(ctx context.Context) error {
	if err := native.guardLocked(ctx); err != nil {
		return err
	}
	remaining := native.preview.ExpiresAt.Sub(native.clock())
	if remaining <= 0 {
		return ErrSetupApproval
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	ca, leaf, err := native.observer.publicBundleLocked()
	if err != nil || native.observer.run == nil {
		return ErrTrustUnavailable
	}
	target := anchorSSLTarget(native.observer.publication.record, native.state.platform)
	raw, err := json.Marshal(macTrustRequest{Version: ModelVersion, Action: "observe", Target: target, CA: ca, Leaf: leaf})
	if err != nil || len(raw) > MaxDocumentBytes {
		return ErrTrustUnavailable
	}
	reply, err := native.observer.run(ctx, native.proofs.Helper.Path, raw, false)
	if err != nil {
		return ErrTrustUnavailable
	}
	if err := native.guardLocked(ctx); err != nil {
		return err
	}
	observation, err := decodeMacTrustResponse(reply, target)
	if err != nil {
		return ErrTrustUnavailable
	}
	proof, err := macSSLTrustProof(target, observation)
	if err != nil || !proof.NarrowSSL || proof != *native.ssl.Effect.After {
		return ErrTrustConflict
	}
	for i := 0; i < 2; i++ {
		service, err := native.service.Inspect(ctx, native.agent)
		if err != nil || !service.valid() {
			return ErrServiceUnavailable
		}
		if err := native.guardLocked(ctx); err != nil {
			return err
		}
		if service.Loaded {
			return ErrServiceRepair
		} // Never bootout unverifiable expired TLS.
	}
	return native.guardLocked(ctx)
}

func (native *expiredAnchorSelectionState) checkLocked(ctx context.Context, point string) error {
	if native.checkpoint != nil && native.checkpoint(point) != nil {
		return ErrStateDurability
	}
	return native.observeLocked(ctx)
}

func (native *expiredAnchorSelectionState) preparing(prepared StatePreparedFile) func() {
	if native.inFlight == nil {
		native.inFlight = make(map[string]StatePreparedFile)
	}
	native.inFlight[prepared.Name] = prepared
	return func() { delete(native.inFlight, prepared.Name) }
}

func ApplyApprovedExpiredAnchorSelection(ctx context.Context, state *PrivateState, session *ExpiredAnchorSelectionSession, choice ExpiredAnchorSelectionChoice) (result ExpiredAnchorSelectionResult, resultErr error) {
	if state == nil || session == nil || session.native == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.state != state {
		return result, ErrSetupApproval
	}
	native.consumed = true
	defer func() {
		if err := native.lease.Close(); err != nil && resultErr == nil {
			resultErr = err
		}
	}()
	if choice.validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest || choice.Fingerprint != native.preview.SelectedFingerprint || ctx == nil || ctx.Err() != nil {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveSelection {
		result.Cancelled = true
		return result, nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if err := native.checkLocked(ctx, "selection:before-reservation"); err != nil {
		return result, err
	}
	// Installed endpoints never fall back to a new port. Retain the real bind
	// through every private publication; no process is stopped to acquire it.
	config := native.observer.publication.record.Source.Runtime
	var listen net.ListenConfig
	listener, err := listen.Listen(ctx, "tcp4", config.Listen)
	if err != nil {
		return result, ErrEndpointRepair
	}
	native.lease = &EndpointLease{listener: listener, endpoint: EndpointCandidate{Listen: config.Listen, Origin: config.Origin}}
	if err := native.checkLocked(ctx, "selection:reserved"); err != nil {
		return result, err
	}
	if native.record == nil {
		approved := native.clock()
		bundle := native.observer.publication.record
		runtime, installation := anchorSelectionCandidate(bundle, native.ssl, approved)
		record := tlsAnchorSelection{Version: ModelVersion, Bundle: native.ssl.Publication, SSL: native.sslProof, Runtime: runtime, Installation: installation,
			PlanID: native.preview.PlanID, PreviewSHA256: native.digest, CreatedAt: native.preview.CreatedAt, ExpiresAt: native.preview.ExpiresAt, ApprovedAt: approved, Prerequisites: &native.proofs}
		if record.Validate(bundle, native.ssl, state.platform) != nil {
			return result, ErrInvalidModel
		}
		raw, _ := json.Marshal(record)
		var decoded tlsAnchorSelection
		if len(raw)+8192 > MaxDocumentBytes || decode(bytes.NewReader(raw), &decoded) != nil || !reflect.DeepEqual(decoded, record) {
			return result, ErrInvalidModel
		}
		// Preflight the full desired private record before publishing any intent.
		native.record = &record
		pair := native.selectionPair()
		pair.AnchorSelection = &FileProof{Exists: true, Identity: "preflight:native-selection", SHA256: contentDigest(raw), Mode: 0o600, MetadataSHA256: contentDigest(nil)}
		pairRaw, _ := json.Marshal(pair)
		var decodedPair InitialPublication
		if pair.Validate(state.platform) != nil || len(pairRaw)+8192 > MaxDocumentBytes || decode(bytes.NewReader(pairRaw), &decodedPair) != nil {
			native.record = nil
			return result, ErrInvalidModel
		}
		result.SelectionPending = true // Publication/sync may return an unknown outcome.
		if err := state.directory.(CheckpointStateDirectory).PublishCheckpoint(anchorBundleReceiptName(bundle, "selection"), raw, nil, func(prepared StatePreparedFile) error {
			end := native.preparing(prepared)
			defer end()
			return native.checkLocked(ctx, "selection:receipt-prepared")
		}); err != nil {
			return result, err
		}
		proof, err := state.directory.(CheckpointStateDirectory).ReadProof(anchorBundleReceiptName(bundle, "selection"))
		if err != nil {
			return result, err
		}
		native.selectionProof = &proof
	}
	result.SelectionPending = true
	if err := native.checkLocked(ctx, "selection:receipt-published"); err != nil {
		return result, err
	}
	if native.pair.Runtime == native.observer.publication.record.Source.Runtime {
		pair := native.selectionPair()
		raw, _ := json.Marshal(pair)
		if err := state.directory.(CheckpointStateDirectory).PublishCheckpoint(initialPublicationFile, raw, &native.pairStamp, func(prepared StatePreparedFile) error {
			end := native.preparing(prepared)
			defer end()
			return native.checkLocked(ctx, "selection:pair-intent-prepared")
		}); err != nil {
			return result, err
		}
		loaded, stamp, err := readInitialPublication(state.directory, state.platform)
		if err != nil || !reflect.DeepEqual(pair, loaded) {
			return result, ErrStateDurability
		}
		native.pair, native.pairStamp = loaded, stamp
	}
	if err := native.checkLocked(ctx, "selection:pair-intent"); err != nil {
		return result, err
	}
	anchor := &privateAnchorPairAuthority{guard: func() error { return native.observeLocked(ctx) }, didPublish: func(pair InitialPublication, stamp FileStamp) { native.pair, native.pairStamp = pair, stamp }, preparing: native.preparing}
	after, err := state.finishPrivatePair(state.directory.(CheckpointStateDirectory), native.clock(), func(point string) error {
		if native.checkpoint != nil {
			return native.checkpoint(point)
		}
		return nil
	}, anchor)
	if err != nil {
		return result, err
	}
	result.Snapshot, result.SelectionCommitted, result.WaitingRestart, result.SelectionPending = after, true, true, false
	return result, nil
}
