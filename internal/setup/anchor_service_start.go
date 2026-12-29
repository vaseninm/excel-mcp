//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"path"
	"reflect"
	"strings"
	"sync"
	"time"

	"excel-mcp/internal/auth"
)

type AnchorServicePreview struct {
	Version        int       `json:"version"`
	Scope          string    `json:"scope"`
	PlanID         string    `json:"plan_id"`
	InstallationID string    `json:"installation_id"`
	Generation     uint64    `json:"generation"`
	Origin         string    `json:"origin"`
	Fingerprint    string    `json:"fingerprint"`
	CreatedAt      time.Time `json:"created_at"`
	ExpiresAt      time.Time `json:"expires_at"`
}

func (preview AnchorServicePreview) validate() error {
	if version(preview.Version) != nil || (preview.Scope != "selected-anchor-owned-service-cold-start-only" && preview.Scope != "owned-selected-anchor-service-cold-start-only" && preview.Scope != "owned-initial-root-service-cold-start-only") || !identity(preview.PlanID) ||
		!identity(preview.InstallationID) || preview.Generation < 2 || (EndpointCandidate{Listen: strings.TrimPrefix(preview.Origin, "https://"), Origin: preview.Origin}).Validate() != nil || !digest(preview.Fingerprint) ||
		!timestamp(preview.CreatedAt) || preview.ExpiresAt != preview.CreatedAt.Add(15*time.Minute) {
		return ErrSetupApproval
	}
	return nil
}

type AnchorServiceChoice struct {
	Version       int    `json:"version"`
	Action        string `json:"action"`
	PlanID        string `json:"plan_id"`
	PreviewSHA256 string `json:"preview_sha256"`
	Fingerprint   string `json:"fingerprint"`
	ApproveStart  bool   `json:"approve_start"`
}

type AnchorServiceStartResult struct {
	Cancelled        bool
	Snapshot         Snapshot
	Status           LaunchAgentStatus
	HandoffPending   bool
	ListenerConsumed bool
	ServicePending   bool
	StartCommitted   bool
	ServiceReady     bool
}

type AnchorServiceSession struct{ native *anchorServiceState }
type anchorServiceBoundary struct {
	launchd    LaunchdAdapter
	verifier   RelayIdentityVerifier
	run        func(context.Context, string, []byte, bool) ([]byte, error)
	checkpoint func(string) error
}
type anchorServiceState struct {
	mu              sync.Mutex
	platform        Platform
	snapshot        Snapshot
	pair            InitialPublication
	pairStamp       FileStamp
	selection       tlsAnchorSelection
	bundle          tlsAnchorPublication
	ssl             tlsAnchorSSLTrustRecord
	initialProof    *FileProof
	initialTrust    *TrustEffect
	bootstrapAbsent *DirectoryProof
	proofs          tlsAnchorSelectionPrerequisites
	journal         FileEffectJournalSnapshot
	preview         AnchorServicePreview
	digest          string
	id              string
	clock           func() time.Time
	observedAt      time.Time
	boundary        anchorServiceBoundary
	agent           LaunchAgent
	files           *LocalLaunchAgentFiles
	intent          FileEffectJournal
	consumed        bool
	record          *anchorListenerRecord
	preparing       *StatePreparedFile
	general         bool
}

func (AnchorServiceSession) String() string           { return "selected anchor service session [INTERNAL]" }
func (session AnchorServiceSession) GoString() string { return session.String() }
func (session AnchorServiceSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *AnchorServiceSession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.consumed = true
	}
	return nil
}

// A fresh, read-only start preview AFTER root selection committed. It cannot
// authorize SSL, a live cross-CA reload, bootout, a new origin or new keys.
// Subsequent repair of an uncertain attempt is classification, not this API.
func BeginSelectedAnchorService(ctx context.Context, platform Platform, clock func() time.Time, random io.Reader) (*AnchorServiceSession, AnchorServicePreview, string, error) {
	return beginSelectedAnchorService(ctx, platform, clock, random, anchorServiceBoundary{})
}

// Fresh current-scope cold start after later-root selection, same-root leaf
// renewal or resource ownership repair. It cannot retry an existing attempt.
func BeginOwnedSelectedAnchorService(ctx context.Context, platform Platform, clock func() time.Time, random io.Reader) (*AnchorServiceSession, AnchorServicePreview, string, error) {
	return beginOwnedSelectedAnchorService(ctx, platform, clock, random, anchorServiceBoundary{})
}

func beginOwnedSelectedAnchorService(ctx context.Context, platform Platform, clock func() time.Time, random io.Reader, boundary anchorServiceBoundary) (*AnchorServiceSession, AnchorServicePreview, string, error) {
	var public AnchorServicePreview
	if ctx == nil || ctx.Err() != nil || clock == nil || platform.OS != "darwin" {
		return nil, public, "", ErrSetupApproval
	}
	created := clock()
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		return nil, public, "", err
	}
	defer state.Close()
	snapshot, err := state.Load()
	pair, stamp, pairErr := readInitialPublication(state.directory, platform)
	if err != nil || pairErr != nil || pair.Phase != EffectCommitted || !timestamp(created) || created.Before(pair.UpdatedAt) {
		return nil, public, "", ErrResourceReceipt
	}
	var selection tlsAnchorSelection
	var bundle tlsAnchorPublication
	var ssl tlsAnchorSSLTrustRecord
	if snapshot.Runtime.TLS.AnchorGeneration != 0 {
		selection, bundle, ssl, err = nativeAnchorSelection(state.directory, platform, pair)
		if err != nil {
			return nil, public, "", err
		}
	}
	agent, files, _, err := anchorSelectionService(state, snapshot.Runtime, boundary.launchd)
	if err != nil {
		return nil, public, "", err
	}
	helper, err := macTrustHelperStamp(path.Join(snapshot.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName), platform.UserID)
	if err != nil {
		return nil, public, "", err
	}
	proofs, absent, err := captureOwnedServicePrerequisites(state, snapshot.Runtime, helper, files, agent)
	if err != nil {
		return nil, public, "", err
	}
	journal, err := anchorStartReadJournalLocked(state, snapshot)
	if err != nil || unresolvedUninstallJournal(journal.Journal) {
		return nil, public, "", ErrResourceReceipt
	}
	id, err := NewIdentity(random)
	if err != nil || id == selection.PlanID || id == ssl.PlanID {
		return nil, public, "", ErrSetupApproval
	}
	native := &anchorServiceState{platform: platform, snapshot: snapshot, pair: pair, pairStamp: stamp, selection: selection, bundle: bundle, ssl: ssl, proofs: proofs, journal: journal,
		clock: clock, observedAt: created, boundary: boundary, agent: agent, files: files, general: true, bootstrapAbsent: absent}
	scope, fingerprint := "owned-selected-anchor-service-cold-start-only", bundle.Info.CAFingerprint
	if snapshot.Runtime.TLS.AnchorGeneration == 0 {
		proof, trust, err := ownedInitialServiceTrust(state, snapshot, journal, created)
		if err != nil {
			return nil, public, "", err
		}
		native.initialProof, native.initialTrust = &proof, &trust
		scope, fingerprint = "owned-initial-root-service-cold-start-only", trust.Target.Fingerprint
	}
	if native.boundary.launchd == nil {
		native.boundary.launchd, err = NewLocalLaunchd(snapshot.Runtime, platform)
	}
	if err != nil {
		return nil, public, "", err
	}
	if native.boundary.verifier == nil {
		native.boundary.verifier = LocalRelayIdentityVerifier{Platform: platform}
	}
	if native.boundary.run == nil {
		native.boundary.run = runMacTrustHelper
	}
	public = AnchorServicePreview{Version: ModelVersion, Scope: scope, PlanID: id, InstallationID: snapshot.Runtime.InstallationID,
		Generation: snapshot.Runtime.Generation, Origin: snapshot.Runtime.Origin, Fingerprint: fingerprint, CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}
	raw, _ := json.Marshal(public)
	native.preview, native.digest = public, contentDigest(raw)
	native.id, err = newClientAdditionEffectID(random)
	if err != nil || native.preflight() != nil || native.guardLocked(ctx, state) != nil {
		return nil, AnchorServicePreview{}, "", ErrServiceConflict
	}
	return &AnchorServiceSession{native: native}, public, native.digest, nil
}

func (native *anchorServiceState) listenerName() string {
	if !native.general {
		return anchorListenerName(native.bundle)
	}
	return ownedAnchorListenerName(native.snapshot.Runtime)
}

func beginSelectedAnchorService(ctx context.Context, platform Platform, clock func() time.Time, random io.Reader, boundary anchorServiceBoundary) (*AnchorServiceSession, AnchorServicePreview, string, error) {
	var preview AnchorServicePreview
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		return nil, preview, "", err
	}
	defer state.Close()
	base, sourcePreview, _, err := BeginExpiredAnchorSelectionContinuation(ctx, state, boundary.launchd, clock, random)
	if err != nil {
		return nil, preview, "", err
	}
	defer base.Close()
	source := base.native
	if source.pair.Phase != EffectCommitted || source.pair.Runtime != source.record.Runtime {
		return nil, preview, "", ErrStateConflict
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, preview, "", err
	}
	journal, err := store.Load()
	if err != nil {
		return nil, preview, "", err
	}
	snapshot, err := state.Load()
	if err != nil {
		return nil, preview, "", err
	}
	native := &anchorServiceState{platform: platform, snapshot: snapshot,
		pair: source.pair, pairStamp: source.pairStamp, selection: *source.record, bundle: source.observer.publication.record,
		ssl: source.ssl, proofs: source.proofs, journal: journal, clock: clock, observedAt: sourcePreview.CreatedAt,
		boundary: boundary, agent: source.agent, files: source.files}
	if native.boundary.launchd == nil {
		native.boundary.launchd, err = NewLocalLaunchd(native.snapshot.Runtime, platform)
	}
	if err != nil || native.boundary.launchd == nil {
		return nil, preview, "", ErrServiceUnavailable
	}
	if native.boundary.verifier == nil {
		native.boundary.verifier = LocalRelayIdentityVerifier{Platform: platform}
	}
	if native.boundary.run == nil {
		native.boundary.run = runMacTrustHelper
	}
	preview = AnchorServicePreview{Version: ModelVersion, Scope: "selected-anchor-owned-service-cold-start-only", PlanID: sourcePreview.PlanID,
		InstallationID: sourcePreview.InstallationID, Generation: sourcePreview.SelectedGeneration, Origin: sourcePreview.Origin,
		Fingerprint: sourcePreview.SelectedFingerprint, CreatedAt: sourcePreview.CreatedAt, ExpiresAt: sourcePreview.ExpiresAt}
	raw, _ := json.Marshal(preview)
	native.preview, native.digest = preview, contentDigest(raw)
	// IDs, capacity, exact complete intent and commit-size headroom precede the
	// listener receipt. Nothing is written while planning or drawing entropy.
	native.id, err = newClientAdditionEffectID(random)
	if err != nil || native.preflight() != nil {
		return nil, AnchorServicePreview{}, "", ErrServiceConflict
	}
	state.mu.Lock()
	err = native.guardLocked(ctx, state)
	state.mu.Unlock()
	if err != nil {
		return nil, AnchorServicePreview{}, "", err
	}
	return &AnchorServiceSession{native: native}, preview, native.digest, nil
}

func (native *anchorServiceState) preflight() error {
	next := native.journal.Journal
	if next.effectCount() >= MaxFileEffects || next.Sequence >= ^uint64(0)-1 || native.preview.CreatedAt.Before(next.UpdatedAt) {
		return ErrServiceConflict
	}
	next.Generation, next.Sequence, next.UpdatedAt = native.snapshot.Runtime.Generation, next.Sequence+1, native.preview.CreatedAt
	before := ServiceObservation{}
	effect := ServiceEffect{ID: native.id, Generation: next.Generation, Agent: native.agent, Action: ServiceStart, RuntimeSHA256: native.snapshot.Installation.RuntimeSHA256,
		Origin: native.snapshot.Runtime.Origin, BeforeFile: &native.proofs.Agent, BeforeService: &before, Phase: EffectIntent, CreatedAt: next.UpdatedAt, UpdatedAt: next.UpdatedAt}
	next.Services = append(append([]ServiceEffect(nil), next.Services...), effect)
	raw, err := json.Marshal(next)
	if err != nil || next.Validate() != nil || len(raw)+8192 > MaxDocumentBytes {
		return ErrServiceConflict
	}
	native.intent = next
	return nil
}

func (native *anchorServiceState) consent(ctx context.Context) error {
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

// The selected root receipt remains immutable, whereas only this exact new
// service effect may advance the generic journal. Old effects keep old scope.
// Each call owns a fresh installation lock; none is kept during TLS or IPC.
func (native *anchorServiceState) guardLocked(ctx context.Context, state *PrivateState) error {
	if native.consent(ctx) != nil {
		return ErrSetupApproval
	}
	current, err := state.load()
	pair, stamp, pairErr := readInitialPublication(state.directory, state.platform)
	if err != nil || pairErr != nil || !reflect.DeepEqual(current, native.snapshot) || stamp != native.pairStamp || !reflect.DeepEqual(pair, native.pair) {
		return ErrStateConflict
	}
	if native.initialTrust != nil {
		proof, trust, err := ownedInitialServiceTrust(state, current, native.journal, native.clock())
		if err != nil || native.initialProof == nil || proof != *native.initialProof || !reflect.DeepEqual(trust, *native.initialTrust) {
			return ErrTrustConflict
		}
	} else {
		selection, bundle, ssl, err := nativeAnchorSelection(state.directory, state.platform, pair)
		if err != nil || !reflect.DeepEqual(selection, native.selection) || !reflect.DeepEqual(bundle, native.bundle) || !reflect.DeepEqual(ssl, native.ssl) {
			return ErrTrustConflict
		}
	}
	helper, err := macTrustHelperStamp(native.proofs.Helper.Path, state.platform.UserID)
	if err != nil || helper != native.proofs.Helper {
		return ErrTrustConflict
	}
	file, err := native.files.Read(native.agent)
	if err != nil || file.Proof != native.proofs.Agent || ownedAgentFile(current, native.agent, file) != nil {
		return ErrServiceConflict
	}
	proofs, absent, err := captureOwnedServicePrerequisites(state, current.Runtime, helper, native.files, native.agent)
	if err != nil || proofs != native.proofs || !reflect.DeepEqual(absent, native.bootstrapAbsent) {
		return ErrResourceReceipt
	}
	credential, err := auth.LoadPairingCredential(auth.PairingConfig{Directory: path.Join(current.Runtime.StateDir, "auth")})
	if err != nil {
		return ErrResourceReceipt
	}
	credential.Close()
	proofs, absent, err = captureOwnedServicePrerequisites(state, current.Runtime, helper, native.files, native.agent)
	if err != nil || proofs != native.proofs || !reflect.DeepEqual(absent, native.bootstrapAbsent) {
		return ErrResourceReceipt
	}
	if native.bootstrapAbsent == nil {
		if _, err := readRepairEnrollmentLocked(state, current.Runtime); err != nil {
			return ErrEnrollment
		}
	}
	journal, err := anchorStartReadJournalLocked(state, current)
	if err != nil || !reflect.DeepEqual(journal, native.journal) {
		return ErrResourceReceipt
	}
	names, err := state.directory.Names()
	if err != nil {
		return err
	}
	for _, name := range names {
		if statePreparedName(name) {
			proof, err := state.directory.(CheckpointStateDirectory).ReadProof(name)
			if native.preparing == nil || native.preparing.Name != name || err != nil || proof != native.preparing.Proof {
				return ErrResourceReceipt
			}
		}
	}
	if native.record == nil {
		if _, err := state.directory.Read(native.listenerName()); !errors.Is(err, ErrStateMissing) {
			return ErrInitialListener
		}
	} else {
		record, _, err := readAnchorListenerNamed(state, pair, native.listenerName())
		wanted := *native.record
		wanted.Listener.Phase, wanted.Listener.ConsumerPID = record.Listener.Phase, record.Listener.ConsumerPID
		if err != nil || !reflect.DeepEqual(wanted, record) {
			return ErrInitialListener
		}
	}
	_, _, err = native.publicBundleLocked(state)
	return err
}

// Caller already holds the installation lock (and may hold state.mu). Never
// invoke the public store constructor/Load here, which would retake state.mu.
func anchorStartReadJournalLocked(state *PrivateState, snapshot Snapshot) (FileEffectJournalSnapshot, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(snapshot.Runtime.StateDir, "setup"), state.platform.UserID, false)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	defer directory.Close()
	if err := lockEffectJournal(directory, false); err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	return readEffectJournal(directory, state, snapshot)
}

func (native *anchorServiceState) publicBundleLocked(state *PrivateState) ([]byte, []byte, error) {
	if native.general {
		anchor, err := initialTLSAnchor(state, native.snapshot)
		if err != nil {
			return nil, nil, err
		}
		defer clearTLSMaterial(anchor)
		material := anchor
		if native.snapshot.Runtime.TLS.LeafGeneration != 0 {
			material, err = loadSelectedTLSLeaf(state, native.snapshot, anchor, native.clock())
			if err != nil {
				return nil, nil, err
			}
			defer clearTLSMaterial(material)
		}
		info, err := ValidateTLSMaterial(material, native.clock())
		ca, ok := tlsSinglePEM(material.caPEM, "CERTIFICATE")
		leaf, _ := pem.Decode(material.chainPEM)
		if err != nil || !ok || leaf == nil || leaf.Type != "CERTIFICATE" || info.CAFingerprint != native.preview.Fingerprint {
			return nil, nil, ErrTLSMaterial
		}
		return ca, leaf.Bytes, nil
	}
	root, ok := state.directory.(*localStateDirectory)
	if !ok {
		return nil, nil, ErrUnsupportedPlatform
	}
	observer := &expiredAnchorTrustReviewState{target: anchorSSLTarget(native.bundle, state.platform), publication: &expiredAnchorPublicationState{
		record: native.bundle, candidate: &expiredAnchorCandidateState{state: state, clock: native.clock},
		files: &localTLSMaterialFiles{root: root, installedName: tlsAnchorDirectoryName(native.bundle.Generation), stageName: anchorBundleStageName(native.bundle)}}}
	return observer.publicBundleLocked()
}

func (native *anchorServiceState) guard(ctx context.Context) error {
	state, err := OpenPrivateState(native.platform, nil, false)
	if err != nil {
		return err
	}
	defer state.Close()
	state.mu.Lock()
	defer state.mu.Unlock()
	return native.guardLocked(ctx, state)
}

func (native *anchorServiceState) observeSSL(ctx context.Context) error {
	state, err := OpenPrivateState(native.platform, nil, false)
	if err != nil {
		return err
	}
	if native.guardLocked(ctx, state) != nil {
		_ = state.Close()
		return ErrTrustConflict
	}
	ca, leaf, err := native.publicBundleLocked(state)
	if err != nil || state.Close() != nil {
		return ErrTrustConflict
	}
	target := native.trustTarget()
	raw, _ := json.Marshal(macTrustRequest{Version: ModelVersion, Action: "observe", Target: target, CA: ca, Leaf: leaf})
	reply, err := native.boundary.run(ctx, native.proofs.Helper.Path, raw, false)
	if err != nil || native.guard(ctx) != nil {
		return ErrTrustUnavailable
	}
	observation, err := decodeMacTrustResponse(reply, target)
	proof, proofErr := macSSLTrustProof(target, observation)
	if err != nil || proofErr != nil || !proof.NarrowSSL || proof != native.trustProof() {
		return ErrTrustConflict
	}
	return nil
}

// Native pre-rename check, using the already-held installation lock. The fixed
// helper only observes public DER/system trust and never opens setup state.
func (native *anchorServiceState) beforeListenerRename(ctx context.Context, state *PrivateState) error {
	if native.boundary.checkpoint != nil && native.boundary.checkpoint("anchor-start:handoff-prepared") != nil || native.guardLocked(ctx, state) != nil {
		return ErrServiceConflict
	}
	ca, leaf, err := native.publicBundleLocked(state)
	if err != nil {
		return err
	}
	target := native.trustTarget()
	raw, _ := json.Marshal(macTrustRequest{Version: ModelVersion, Action: "observe", Target: target, CA: ca, Leaf: leaf})
	reply, err := native.boundary.run(ctx, native.proofs.Helper.Path, raw, false)
	observation, decodeErr := decodeMacTrustResponse(reply, target)
	proof, proofErr := macSSLTrustProof(target, observation)
	if err != nil || decodeErr != nil || proofErr != nil || !proof.NarrowSSL || proof != native.trustProof() || native.guardLocked(ctx, state) != nil {
		return ErrTrustConflict
	}
	for i := 0; i < 2; i++ {
		service, err := native.boundary.launchd.Inspect(ctx, native.agent)
		if err != nil || !service.valid() || service.Loaded || native.guardLocked(ctx, state) != nil {
			return ErrServiceRepair
		}
	}
	return nil
}

func (native *anchorServiceState) check(ctx context.Context, point string) error {
	if native.boundary.checkpoint != nil && native.boundary.checkpoint(point) != nil {
		return ErrServiceOutcome
	}
	return native.guard(ctx)
}

func (native *anchorServiceState) unloaded(ctx context.Context) error {
	for i := 0; i < 2; i++ {
		status, err := native.boundary.launchd.Inspect(ctx, native.agent)
		if err != nil || !status.valid() || native.guard(ctx) != nil {
			return ErrServiceUnavailable
		}
		if status.Loaded {
			return ErrServiceRepair
		}
	}
	return nil
}

func StartApprovedSelectedAnchorService(ctx context.Context, session *AnchorServiceSession, choice AnchorServiceChoice) (result AnchorServiceStartResult, resultErr error) {
	if session == nil || session.native == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed {
		return result, ErrSetupApproval
	}
	native.consumed = true
	if native.consent(ctx) != nil || version(choice.Version) != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest || choice.Fingerprint != native.preview.Fingerprint ||
		(choice.Action != "start-service" && choice.Action != "cancel") || (choice.Action == "start-service" && !choice.ApproveStart) || (choice.Action == "cancel" && choice.ApproveStart) {
		return result, ErrSetupApproval
	}
	result.Snapshot = native.snapshot
	if choice.Action == "cancel" {
		result.Cancelled = true
		return result, nil
	}
	approved := native.clock()
	remaining := native.preview.ExpiresAt.Sub(native.clock())
	if remaining > MaxInitialListenerLifetime {
		remaining = MaxInitialListenerLifetime
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	if native.check(ctx, "anchor-start:before-reservation") != nil || native.observeSSL(ctx) != nil {
		return result, ErrServiceConflict
	}
	if err := native.unloaded(ctx); err != nil {
		return result, err // No bootout, including PID zero.
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp4", native.snapshot.Runtime.Listen)
	if err != nil {
		return result, ErrEndpointRepair
	}
	lease := &EndpointLease{listener: listener, endpoint: EndpointCandidate{Listen: native.snapshot.Runtime.Listen, Origin: native.snapshot.Runtime.Origin}}
	defer lease.Close()
	if native.check(ctx, "anchor-start:reserved") != nil || native.observeSSL(ctx) != nil {
		return result, ErrServiceConflict
	}
	state, err := OpenPrivateState(native.platform, nil, false)
	if err != nil {
		return result, err
	}
	if native.guardLocked(ctx, state) != nil {
		_ = state.Close()
		return result, ErrServiceConflict
	}
	transport, err := newInitialListenerNative(lease, native.snapshot.Runtime, native.clock())
	if err != nil {
		_ = state.Close()
		return result, err
	}
	handoff := &InitialListenerHandoff{native: transport}
	defer handoff.Close()
	selectionProof := native.initialProof
	if selectionProof == nil {
		selectionProof = native.pair.AnchorSelection
	}
	if selectionProof == nil {
		_ = state.Close()
		return result, ErrInitialListener
	}
	record := anchorListenerRecord{Version: ModelVersion, Selection: *selectionProof, Agent: native.proofs.Agent, EffectID: native.id,
		Preview: native.preview, PreviewSHA256: native.digest, ApprovedAt: approved, Listener: transport.Record()}
	if native.general {
		config := native.snapshot.Runtime
		record.Runtime = &config
	}
	raw, _ := json.Marshal(record)
	validRecord := record.validate(native.selection, native.pair)
	if native.initialProof != nil {
		validRecord = record.validateOwnedInitial(native.pair, *native.initialProof, native.preview.Fingerprint)
	}
	if validRecord != nil || native.consent(ctx) != nil || len(raw) > MaxDocumentBytes {
		_ = state.Close()
		return result, ErrSetupApproval
	}
	result.HandoffPending = true
	if err := state.directory.(CheckpointStateDirectory).PublishCheckpoint(native.listenerName(), raw, nil, func(prepared StatePreparedFile) error {
		native.preparing = &prepared
		defer func() { native.preparing = nil }()
		return native.beforeListenerRename(ctx, state)
	}); err != nil {
		_ = state.Close()
		return result, ErrServiceOutcome
	}
	native.record = &record
	if state.Close() != nil || native.check(ctx, "anchor-start:handoff-published") != nil {
		return result, ErrServiceOutcome
	}
	handoffCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- handoff.Serve(handoffCtx) }()
	joined := false
	defer func() {
		stop()
		if !joined {
			<-done
		}
	}()
	journal := anchorStartJournal{native: native, ctx: ctx}
	launchd := firstStartLaunchd{LaunchdAdapter: native.boundary.launchd, beforeBootstrap: func() error {
		if native.check(ctx, "anchor-start:before-bootstrap") != nil || native.observeSSL(ctx) != nil {
			return ErrServiceConflict
		}
		return native.unloaded(ctx)
	}}
	result.ServicePending = true
	publication, err := StartJournalledLaunchAgent(ctx, native.snapshot, native.platform, native.files, launchd, native.boundary.verifier, journal, native.id, native.clock)
	result.Status, result.ServiceReady = publication.Status, publication.Status.Ready
	if publication.Journal != nil {
		for _, effect := range publication.Journal.Journal.Services {
			if effect.ID == native.id {
				result.StartCommitted = effect.Phase == EffectCommitted
				result.ServicePending = !result.StartCommitted
			}
		}
	}
	state, openErr := OpenPrivateState(native.platform, nil, false)
	if openErr == nil {
		actual, _, readErr := readAnchorListenerNamed(state, native.pair, native.listenerName())
		if readErr == nil && actual.Listener.Phase == EffectCommitted {
			result.ListenerConsumed, result.HandoffPending = true, false
			if actual.Listener.ConsumerPID != result.Status.Service.ProcessID {
				err = ErrServiceOutcome
			}
		}
		_ = state.Close()
	}
	if err != nil || openErr != nil || !result.StartCommitted || !result.ServiceReady || !result.ListenerConsumed || native.check(ctx, "anchor-start:committed") != nil || native.observeSSL(ctx) != nil {
		return result, ErrServiceOutcome
	}
	select {
	case err := <-done:
		joined = true
		if err != nil {
			return result, ErrServiceOutcome
		}
	case <-ctx.Done():
		return result, ErrServiceOutcome
	}
	if handoff.Close() != nil || native.guard(ctx) != nil {
		return result, ErrServiceOutcome
	}
	return result, nil
}

// Only one append and its exact start commit, under a fresh native lock. No
// arbitrary caller-provided journal edits or lock held across HTTPS are exposed.
type anchorStartJournal struct {
	native *anchorServiceState
	ctx    context.Context
}

func (journal anchorStartJournal) Snapshot() (Snapshot, error) {
	if err := journal.native.guard(journal.ctx); err != nil {
		return Snapshot{}, err
	}
	return journal.native.snapshot, nil
}
func (journal anchorStartJournal) Load() (FileEffectJournalSnapshot, error) {
	if err := journal.native.guard(journal.ctx); err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	return journal.native.journal, nil
}
func (journal anchorStartJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	native := journal.native
	if before == nil || !reflect.DeepEqual(*before, native.journal) || next.Validate() != nil {
		return FileEffectJournalSnapshot{}, ErrServiceConflict
	}
	expected := native.intent
	if len(next.Services) == len(before.Journal.Services)+1 {
		// The first durable effect's timestamps are fresh, not the preview time.
		expected.UpdatedAt = next.UpdatedAt
		expected.Services = append([]ServiceEffect(nil), expected.Services...)
		expected.Services[len(expected.Services)-1].CreatedAt, expected.Services[len(expected.Services)-1].UpdatedAt = next.UpdatedAt, next.UpdatedAt
	} else {
		expected = before.Journal
		expected.Sequence, expected.UpdatedAt = next.Sequence, next.UpdatedAt
		expected.Services = append([]ServiceEffect(nil), expected.Services...)
		last := &expected.Services[len(expected.Services)-1]
		if last.ID != native.id || last.Phase != EffectIntent || len(next.Services) != len(expected.Services) {
			return FileEffectJournalSnapshot{}, ErrServiceConflict
		}
		last.Phase, last.AfterService, last.UpdatedAt = EffectCommitted, next.Services[len(next.Services)-1].AfterService, next.UpdatedAt
		if last.AfterService == nil || last.AfterService.File != native.proofs.Agent || !last.AfterService.Service.Loaded || last.AfterService.Service.ProcessID == 0 {
			return FileEffectJournalSnapshot{}, ErrServiceConflict
		}
	}
	if !reflect.DeepEqual(expected, next) {
		return FileEffectJournalSnapshot{}, ErrServiceConflict
	}
	state, err := OpenPrivateState(native.platform, nil, false)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	defer state.Close()
	if native.guardLocked(journal.ctx, state) != nil {
		return FileEffectJournalSnapshot{}, ErrServiceConflict
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	after, err := store.Publish(before, next)
	if err != nil {
		return after, err
	}
	native.journal = after
	native.proofs.Journal, err = anchorSelectionJournalProof(state, native.snapshot.Runtime)
	return after, err
}
