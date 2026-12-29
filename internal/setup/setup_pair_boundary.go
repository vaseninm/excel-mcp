package setup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"sync"
	"time"
)

var ErrSetupPair = errors.New("setup pairing requires review or explicit reconciliation; retained effects were not replayed")

// Only public metadata crosses local owner IPC. Neither the previous XML nor
// the new invitation, ledger digests, credentials or native proofs are shown.
type SetupPairPreview struct {
	Version                   int       `json:"version"`
	PlanID                    string    `json:"plan_id"`
	InstallationID            string    `json:"installation_id"`
	Generation                uint64    `json:"generation"`
	Origin                    string    `json:"origin"`
	ManifestPath              string    `json:"manifest_path"`
	CreatedAt                 time.Time `json:"created_at"`
	ExpiresAt                 time.Time `json:"expires_at"`
	InvitationLifetimeSeconds int       `json:"invitation_lifetime_seconds"`
	PreserveActiveCredentials bool      `json:"preserve_active_credentials"`
}

func (preview SetupPairPreview) Validate() error {
	if version(preview.Version) != nil || !identity(preview.PlanID) || !identity(preview.InstallationID) || preview.Generation == 0 ||
		!absolutePath(preview.ManifestPath) || !timestamp(preview.CreatedAt) || preview.ExpiresAt != preview.CreatedAt.Add(MaxInvitationLifetime) ||
		preview.InvitationLifetimeSeconds != int(MaxInvitationLifetime/time.Second) || !preview.PreserveActiveCredentials {
		return ErrInvalidModel
	}
	if !validServiceOrigin(preview.Origin) || preview.Generation == ^uint64(0) {
		return ErrInvalidModel
	}
	return nil
}

func setupPairDigest(preview SetupPairPreview) string {
	raw, err := json.Marshal(preview)
	if err != nil {
		return ""
	}
	return contentDigest(raw)
}

type SetupPairResponse struct {
	Version          int               `json:"version"`
	Action           string            `json:"action"`
	Stage            string            `json:"stage"`
	PlanID           string            `json:"plan_id,omitempty"`
	PreviewSHA256    string            `json:"preview_sha256,omitempty"`
	Preview          *SetupPairPreview `json:"preview,omitempty"`
	ErrorCode        string            `json:"error_code,omitempty"`
	InvitationIssued bool              `json:"invitation_issued,omitempty"`
	PairingPending   bool              `json:"pairing_pending,omitempty"`
	ManifestPending  bool              `json:"manifest_pending,omitempty"`
	OwnershipPending bool              `json:"ownership_pending,omitempty"`
	InvitationExpiry *time.Time        `json:"invitation_expires_at,omitempty"`
	NextAction       string            `json:"next_action,omitempty"`
}

type SetupPairSession struct{ state *setupPairState }
type setupPairState struct {
	mu          sync.Mutex
	preview     SetupPairPreview
	digest      string
	environment DiscoveryEnvironment
	before      Snapshot
	manifest    FileProof
	effectID    string
	unfinished  string
	consumed    bool
	// Private fixture-only fault boundaries; no IPC hook/command executor.
	checkpoint func(string) error
}

func (SetupPairSession) String() string   { return "setup pairing session [INTERNAL]" }
func (SetupPairSession) GoString() string { return "setup pairing session [INTERNAL]" }
func (SetupPairSession) MarshalJSON() ([]byte, error) {
	return []byte(`"setup pairing session [INTERNAL]"`), nil
}

func BeginSetupPair(ctx context.Context, environment DiscoveryEnvironment, request SetupReadRequest) (*SetupPairSession, SetupPairResponse, error) {
	response := SetupPairResponse{Version: ModelVersion, Action: "pair", Stage: "failed", ErrorCode: "PAIR_REVIEW_REQUIRED"}
	if ctx == nil || ctx.Err() != nil || request.Validate() != nil || request.ProbeCommand || len(request.Discovery.Clients) != 0 {
		return nil, response, ErrSetupPair
	}
	if environment.Clock == nil {
		environment.Clock = func() time.Time { return time.Now().UTC() }
	}
	discovery, err := DiscoverSetup(ctx, environment, request.Discovery)
	if err != nil || !discovery.readyToPair() || discovery.snapshot == nil {
		return nil, response, ErrSetupPair
	}
	before := *discovery.snapshot
	before.Installation.Resources = append([]OwnedResource(nil), before.Installation.Resources...)
	files, err := NewLocalManifestFiles(before.Runtime, environment.Platform)
	if err != nil {
		return nil, response, ErrSetupPair
	}
	file, err := files.Read(files.Target())
	if err != nil {
		return nil, response, ErrSetupPair
	}
	if _, _, err := ownedManifestFile(before, files.Target(), file); err != nil {
		return nil, response, ErrSetupPair
	}
	unfinished := ""
	if effect := discovery.unfinishedManifest; effect != nil {
		decision, err := ReconcileFileEffect(*effect, file.Proof, environment.Clock())
		if err != nil || decision.Phase != EffectNotApplied || effect.Path != files.Target().Path {
			return nil, response, ErrSetupPair
		}
		unfinished = effect.ID
	}
	id, err := NewIdentity(environment.Random)
	if err != nil {
		return nil, response, ErrSetupPair
	}
	now := environment.Clock()
	preview := SetupPairPreview{Version: ModelVersion, PlanID: id, InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation,
		Origin: before.Runtime.Origin, ManifestPath: files.Target().Path, CreatedAt: now, ExpiresAt: now.Add(MaxInvitationLifetime),
		InvitationLifetimeSeconds: int(MaxInvitationLifetime / time.Second), PreserveActiveCredentials: true}
	if preview.Validate() != nil {
		return nil, response, ErrSetupPair
	}
	native := &setupPairState{preview: preview, digest: setupPairDigest(preview), environment: environment, before: before, manifest: file.Proof, unfinished: unfinished}
	// Read the existing ledger and native prerequisites; no initialization,
	// invitation issuance or shared/native effect happens during preview.
	store := native.enrollmentStore(ctx)
	if _, err := store.Load(ctx); err != nil {
		return nil, response, ErrSetupPair
	}
	public := preview
	response = SetupPairResponse{Version: ModelVersion, Action: "pair", Stage: "preview", PlanID: id, PreviewSHA256: native.digest, Preview: &public}
	return &SetupPairSession{state: native}, response, nil
}

func (session *SetupPairSession) ExpiresAt() time.Time {
	if session == nil || session.state == nil {
		return time.Time{}
	}
	return session.state.preview.ExpiresAt
}

// Closes the one earlier manifest write that provably never happened: under the
// installation lock its target is still the exact file recorded before it. This
// only classifies that receipt; the new write has its own intent and approval.
func (native *setupPairState) settleUnfinished(ctx context.Context) (resultErr error) {
	if native.unfinished == "" {
		return nil
	}
	state, err := OpenPrivateState(native.environment.Platform, native.environment.StateBackend, false)
	if err != nil {
		return ErrSetupPair
	}
	defer func() {
		if state.Close() != nil {
			resultErr = ErrSetupPair
		}
	}()
	current, err := state.Load()
	if err != nil || native.consentCurrent(ctx) != nil || !reflect.DeepEqual(current, native.before) {
		return ErrSetupPair
	}
	files, err := NewLocalManifestFiles(current.Runtime, native.environment.Platform)
	if err != nil {
		return ErrSetupPair
	}
	journal, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return ErrSetupPair
	}
	loaded, err := journal.Load()
	if err != nil {
		return ErrSetupPair
	}
	effect := singleUnfinishedManifest(loaded.Journal)
	file, err := files.Read(files.Target())
	if err != nil || effect == nil || effect.ID != native.unfinished || file.Proof != native.manifest || file.Proof != effect.Before {
		return ErrSetupPair
	}
	_, decision, err := ReconcileJournalledManifestEffect(ctx, state, files, native.unfinished, native.environment.Clock())
	if err != nil || decision.Phase != EffectNotApplied {
		return ErrSetupPair
	}
	return nil
}

func (native *setupPairState) preflight(ctx context.Context, state *PrivateState, snapshot Snapshot) error {
	if native.consentCurrent(ctx) != nil || !reflect.DeepEqual(snapshot, native.before) {
		return ErrSetupPair
	}
	files, err := NewLocalManifestFiles(snapshot.Runtime, native.environment.Platform)
	if err != nil {
		return ErrSetupPair
	}
	actual, err := files.Read(files.Target())
	if err != nil || actual.Proof != native.manifest {
		return ErrSetupPair
	}
	if _, _, err := ownedManifestFile(snapshot, files.Target(), actual); err != nil {
		return ErrSetupPair
	}
	journal, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return ErrSetupPair
	}
	loaded, err := journal.Load()
	if err != nil && !errors.Is(err, ErrStateMissing) {
		return ErrSetupPair
	}
	if loaded.Journal.effectCount() >= MaxFileEffects {
		return ErrSetupPair
	}
	for _, effect := range loaded.Journal.Effects {
		if effect.ID == native.effectID {
			return ErrSetupPair
		}
		// A preview may look past the one write it proved unapplied. Once approval
		// is consumed, that receipt must already have been settled.
		if effect.ID == native.unfinished && !native.consumed && effect.Phase == EffectIntent {
			continue
		}
		if effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict {
			return ErrSetupPair
		}
	}
	for _, effect := range loaded.Journal.Services {
		if pendingService(effect) || effect.ID == native.effectID {
			return ErrSetupPair
		}
	}
	for _, effect := range loaded.Journal.Trusts {
		if pendingTrust(effect) || effect.ID == native.effectID {
			return ErrSetupPair
		}
	}
	for _, effect := range loaded.Journal.Directories {
		if pendingClientDirectory(effect) || effect.ID == native.effectID {
			return ErrSetupPair
		}
	}
	for _, effect := range loaded.Journal.ManifestDirectories {
		if pendingManifestDirectory(effect) || effect.ID == native.effectID {
			return ErrSetupPair
		}
	}
	return nil
}

func (native *setupPairState) consentCurrent(ctx context.Context) error {
	now := native.environment.Clock()
	if ctx == nil || ctx.Err() != nil || now.Before(native.preview.CreatedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupPair
	}
	return nil
}

func (native *setupPairState) enrollmentStore(ctx context.Context) PrivateEnrollmentStore {
	return PrivateEnrollmentStore{Platform: native.environment.Platform, Backend: native.environment.StateBackend, Expected: native.before.Runtime,
		setupGuard: func(state *PrivateState, snapshot Snapshot) error { return native.preflight(ctx, state, snapshot) }}
}

func (session *SetupPairSession) Apply(ctx context.Context, choice SetupApplyChoice) (SetupPairResponse, error) {
	response := SetupPairResponse{Version: ModelVersion, Action: "pair", Stage: "failed", ErrorCode: "PAIR_APPROVAL_REQUIRED"}
	if session == nil || session.state == nil {
		return response, ErrSetupPair
	}
	native := session.state
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed {
		return response, ErrSetupPair
	}
	native.consumed = true
	if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return response, ErrSetupPair
	}
	response.PlanID = native.preview.PlanID
	if choice.Action == "cancel" || !choice.ApproveEffects {
		response.Stage, response.ErrorCode = "cancelled", ""
		return response, nil
	}
	response.ErrorCode = "PAIR_RECONCILE_REQUIRED"
	checkpoint := func(stage string) error {
		if ctx.Err() != nil || native.checkpoint != nil && native.checkpoint(stage) != nil {
			return ErrSetupPair
		}
		return nil
	}
	// Allocate the effect correlation before issuing any invitation. No outer
	// installation lock is held when the ledger store acquires its own locks.
	effectID, err := newClientAdditionEffectID(native.environment.Random)
	if err != nil {
		return response, ErrSetupPair
	}
	native.effectID = effectID
	registry, err := NewEnrollmentRegistry(native.enrollmentStore(ctx), native.before.Runtime, native.environment.Clock, native.environment.Random)
	if err != nil || native.settleUnfinished(ctx) != nil || checkpoint("before-issue") != nil {
		return response, ErrSetupPair
	}
	response.PairingPending = true // A dispatched durable ledger write may be ambiguous.
	invitation, err := registry.Issue(ctx, MaxInvitationLifetime)
	if err != nil {
		return response, ErrSetupPair
	}
	response.InvitationIssued, response.PairingPending = true, false
	if checkpoint("invitation-committed") != nil {
		return response, ErrSetupPair
	}
	state, err := OpenPrivateState(native.environment.Platform, native.environment.StateBackend, false)
	if err != nil {
		return response, ErrSetupPair
	}
	defer state.Close()
	current, err := state.Load()
	if err != nil || native.preflight(ctx, state, current) != nil {
		return response, ErrSetupPair
	}
	files, err := NewLocalManifestFiles(current.Runtime, native.environment.Platform)
	if err != nil {
		return response, ErrSetupPair
	}
	ledger, err := readManifestEnrollment(state)
	if err != nil {
		return response, ErrSetupPair
	}
	invitationDigest := enrollmentDigest(current.Runtime.InstallationID, current.Runtime.Origin, invitation)
	for _, record := range ledger.Invitations {
		if record.Digest == invitationDigest && record.Phase == InvitationPending {
			expiry := record.ExpiresAt
			response.InvitationExpiry = &expiry
		}
	}
	if response.InvitationExpiry == nil || checkpoint("before-manifest") != nil {
		return response, ErrSetupPair
	}
	checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), effectID, native.environment.Clock)
	if err != nil {
		return response, ErrSetupPair
	}
	// Recheck consent through the manifest's existing pre-publish native
	// checkpoints too. The private installation lock stays held throughout;
	// a ledger-only capability never turns expired preview data into a write.
	authority, intent, prepared, commit := checkpoints.Authority, checkpoints.Intent, checkpoints.Prepared, checkpoints.Commit
	checkpoints.Authority = func() (EnrollmentDocument, error) {
		if native.consentCurrent(ctx) != nil {
			return EnrollmentDocument{}, ErrSetupPair
		}
		return authority()
	}
	checkpoints.Intent = func(target ManifestTarget, before, desired FileProof) error {
		if native.consentCurrent(ctx) != nil || intent(target, before, desired) != nil {
			return ErrSetupPair
		}
		return checkpoint("manifest-intent")
	}
	checkpoints.Prepared = func(target ManifestTarget, file ClientPreparedFile) error {
		if native.consentCurrent(ctx) != nil || prepared(target, file) != nil {
			return ErrSetupPair
		}
		return checkpoint("manifest-prepared")
	}
	checkpoints.Commit = func(file ManifestFile) error {
		if commit(file) != nil {
			return ErrSetupPair
		}
		return checkpoint("manifest-receipt")
	}
	response.ManifestPending = true
	if _, err := files.Install(ctx, current, invitation, native.environment.Clock, checkpoints); err != nil {
		return response, ErrSetupPair
	}
	response.ManifestPending, response.OwnershipPending = false, true
	if checkpoint("manifest-committed") != nil {
		return response, ErrSetupPair
	}
	if _, err := PublishCommittedFileResources(ctx, state, current, []string{effectID}, ResourceFileEvidence{Manifest: files}, native.environment.Clock()); err != nil {
		return response, ErrSetupPair
	}
	response.OwnershipPending = false
	if checkpoint("ownership-committed") != nil || native.consentCurrent(ctx) != nil || !native.environment.Clock().Before(*response.InvitationExpiry) || state.Close() != nil {
		return response, ErrSetupPair
	}
	response.Stage, response.ErrorCode, response.NextAction = "invitation-configured", "", "save-and-reload-excel-addin"
	return response, nil
}

func WriteSetupPairResponse(writer io.Writer, response SetupPairResponse) error {
	if writer == nil || version(response.Version) != nil || response.Action != "pair" || response.PlanID != "" && !identity(response.PlanID) ||
		response.InvitationExpiry != nil && (!timestamp(*response.InvitationExpiry) || !response.InvitationIssued) ||
		response.InvitationIssued && response.PairingPending || response.OwnershipPending && response.ManifestPending {
		return ErrInvalidModel
	}
	if (response.ManifestPending || response.OwnershipPending) && !response.InvitationIssued {
		return ErrInvalidModel
	}
	switch response.Stage {
	case "preview":
		if response.Preview == nil || response.Preview.Validate() != nil || response.PlanID != response.Preview.PlanID || response.PreviewSHA256 != setupPairDigest(*response.Preview) || response.ErrorCode != "" || response.NextAction != "" || response.InvitationIssued || response.PairingPending || response.ManifestPending || response.OwnershipPending || response.InvitationExpiry != nil {
			return ErrInvalidModel
		}
	case "invitation-configured":
		if !identity(response.PlanID) || response.Preview != nil || response.PreviewSHA256 != "" || response.ErrorCode != "" || !response.InvitationIssued || response.PairingPending || response.ManifestPending || response.OwnershipPending || response.InvitationExpiry == nil || response.NextAction != "save-and-reload-excel-addin" {
			return ErrInvalidModel
		}
	case "cancelled":
		if !identity(response.PlanID) || response.Preview != nil || response.PreviewSHA256 != "" || response.ErrorCode != "" || response.NextAction != "" || response.InvitationIssued || response.PairingPending || response.ManifestPending || response.OwnershipPending || response.InvitationExpiry != nil {
			return ErrInvalidModel
		}
	case "failed":
		if response.Preview != nil || response.PreviewSHA256 != "" || response.NextAction != "" ||
			response.ErrorCode != "PAIR_REVIEW_REQUIRED" && response.ErrorCode != "PAIR_APPROVAL_REQUIRED" && response.ErrorCode != "PAIR_RECONCILE_REQUIRED" ||
			(response.ErrorCode != "PAIR_RECONCILE_REQUIRED" && (response.InvitationIssued || response.PairingPending || response.ManifestPending || response.OwnershipPending || response.InvitationExpiry != nil)) {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	raw, err := json.Marshal(response)
	if err != nil || len(raw)+1 > MaxDocumentBytes {
		return ErrInvalidModel
	}
	n, err := writer.Write(append(raw, '\n'))
	if err != nil {
		return err
	}
	if n != len(raw)+1 {
		return io.ErrShortWrite
	}
	return nil
}
