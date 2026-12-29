//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"time"
)

// MissingManifestRepair is a distinct native capability, not a synthetic
// first-install snapshot. The old ownership and native history remain intact.
type MissingManifestRepairPreview struct {
	Version                   int       `json:"version"`
	Scope                     string    `json:"scope"`
	PlanID                    string    `json:"plan_id"`
	InstallationID            string    `json:"installation_id"`
	Generation                uint64    `json:"generation"`
	ManifestPath              string    `json:"manifest_path"`
	Origin                    string    `json:"origin"`
	Revision                  uint16    `json:"revision"`
	CreatedAt                 time.Time `json:"created_at"`
	ExpiresAt                 time.Time `json:"expires_at"`
	InvitationLifetimeSeconds int       `json:"invitation_lifetime_seconds"`
	PreserveActiveCredentials bool      `json:"preserve_active_credentials"`
}

type MissingManifestRepairResult struct {
	Cancelled        bool
	PairingPending   bool
	InvitationIssued bool
	InvitationExpiry *time.Time
	ManifestPending  bool
	FileCommitted    bool
	OwnershipPending bool
	Snapshot         Snapshot
}

type MissingManifestRepairSession struct{ native *missingManifestRepairState }
type missingManifestRepairState struct {
	mu          sync.Mutex
	environment DiscoveryEnvironment
	before      Snapshot
	directory   DirectoryProof
	enrollment  EnrollmentDocument
	journal     FileEffectJournalSnapshot
	source      ResourceRepairSource
	preview     MissingManifestRepairPreview
	digest      string
	effectID    string
	observedAt  time.Time
	consumed    bool
	checkpoint  func(string) error // Private fixture-only interruption hook.
	early       *earlyManifestContinuationFacts
}

func (MissingManifestRepairSession) String() string {
	return "missing manifest repair session [INTERNAL]"
}
func (session MissingManifestRepairSession) GoString() string { return session.String() }
func (session MissingManifestRepairSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *MissingManifestRepairSession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.consumed = true
	}
	return nil
}

// Canonical installation starts at revision one and every successful XML
// publication advances once. Prove the complete native receipt chain; counting
// arbitrary matching hashes or trusting a private resource stamp is insufficient.
func missingManifestRevision(journal FileEffectJournal, source ResourceRepairSource) (uint16, error) {
	var previous FileProof
	var revision uint16
	for _, effect := range journal.Effects {
		if effect.Kind != ResourceManifest || effect.Path != source.Resource.Stamp.Path {
			continue
		}
		if effect.Phase == EffectNotApplied {
			continue
		}
		if effect.Phase != EffectCommitted || !effect.Desired.Exists || effect.Prepared == nil || effect.After == nil ||
			effect.Prepared.Proof != *effect.After || revision == ^uint16(0) {
			return 0, ErrResourceReceipt
		}
		if effect.Repair == nil {
			if effect.Before != previous {
				return 0, ErrResourceReceipt
			}
		} else if revision == 0 || effect.Before.Exists || effect.Repair.Resource.Stamp !=
			(ResourceStamp{Path: effect.Path, Identity: previous.Identity, SHA256: previous.SHA256}) {
			return 0, ErrResourceReceipt
		}
		revision++
		previous = *effect.After
	}
	if revision == 0 || revision == ^uint16(0) || source.Resource.Stamp !=
		(ResourceStamp{Path: source.Resource.Stamp.Path, Identity: previous.Identity, SHA256: previous.SHA256}) {
		return 0, ErrResourceReceipt
	}
	return revision + 1, nil
}

func BeginMissingManifestRepair(ctx context.Context, environment DiscoveryEnvironment) (session *MissingManifestRepairSession,
	preview MissingManifestRepairPreview, previewDigest string, resultErr error) {
	if ctx == nil || ctx.Err() != nil || environment.Platform.OS != "darwin" {
		return nil, preview, "", ErrSetupApproval
	}
	if environment.Clock == nil {
		environment.Clock = func() time.Time { return time.Now().UTC() }
	}
	created := environment.Clock() // Entropy/native work must not extend this deadline.
	state, err := OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return nil, preview, "", ErrResourceReceipt
	}
	defer func() {
		if state.Close() != nil {
			session, preview, previewDigest, resultErr = nil, MissingManifestRepairPreview{}, "", ErrResourceReceipt
		}
	}()
	before, err := state.Load()
	if err != nil || !timestamp(created) || created.Before(before.Installation.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	files, err := NewLocalManifestFiles(before.Runtime, environment.Platform)
	if err != nil {
		return nil, preview, "", err
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, preview, "", err
	}
	journal, err := store.Load()
	if err != nil || unresolvedUninstallJournal(journal.Journal) || journal.Journal.effectCount() >= MaxFileEffects || created.Before(journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	state.mu.Lock()
	pair, _, pairErr := readInitialPublication(state.directory, state.platform)
	state.mu.Unlock()
	if pairErr != nil || pair.Phase != EffectCommitted || pair.PreparedRuntime == nil || pair.PreparedInstallation == nil ||
		len(pair.History) >= MaxPrivatePairHistory || pair.Runtime != before.Runtime || !reflect.DeepEqual(pair.Installation, before.Installation) || created.Before(pair.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	var resource OwnedResource
	for _, owned := range before.Installation.Resources {
		if owned.Kind == ResourceManifest {
			resource = owned
		}
	}
	source := ResourceRepairSource{Before: PrivatePairBefore{Runtime: before.Runtime, Installation: before.Installation,
		RuntimeProof: pair.PreparedRuntime.Proof, InstallationProof: pair.PreparedInstallation.Proof}, Resource: resource}
	if !source.valid(ResourceManifest, "", files.Target().Path, before.Runtime.Generation) {
		return nil, preview, "", ErrResourceReceipt
	}
	revision, err := missingManifestRevision(journal.Journal, source)
	if err != nil {
		return nil, preview, "", err
	}
	directory, err := files.ReadDirectory()
	if err != nil || !directory.Exists || !directory.valid() {
		return nil, preview, "", ErrManifestUnavailable
	}
	enrollment, err := readManifestEnrollment(state)
	if err != nil || enrollment.ClosedAt != nil || created.Before(enrollment.UpdatedAt) || len(enrollment.Invitations) >= MaxInvitationRecords ||
		len(enrollment.Credentials) >= MaxEnrollmentRecords {
		return nil, preview, "", ErrEnrollment
	}
	id, err := NewIdentity(environment.Random)
	if err != nil {
		return nil, preview, "", err
	}
	effectID, err := newClientAdditionEffectID(environment.Random)
	if err != nil || uninstallJournalIDs(journal.Journal)[effectID] {
		return nil, preview, "", ErrResourceReceipt
	}
	preview = MissingManifestRepairPreview{Version: ModelVersion, Scope: "missing-owned-manifest-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, ManifestPath: files.Target().Path,
		Origin: before.Runtime.Origin, Revision: revision, CreatedAt: created, ExpiresAt: created.Add(MaxInvitationLifetime),
		InvitationLifetimeSeconds: int(MaxInvitationLifetime / time.Second), PreserveActiveCredentials: true}
	native := &missingManifestRepairState{environment: environment, before: before, directory: directory, enrollment: enrollment,
		journal: journal, source: source, preview: preview, effectID: effectID, observedAt: created}
	if native.guard(ctx, state, FileProof{}, true) != nil {
		return nil, MissingManifestRepairPreview{}, "", ErrResourceReceipt
	}
	probe := journal.Journal
	probe.Effects = append(append([]FileEffect(nil), probe.Effects...), native.intent(FileProof{Exists: true, SHA256: strings.Repeat("a", 64), Mode: 0o600}, created))
	raw, err := json.Marshal(probe)
	if err != nil || len(raw)+2048 > MaxDocumentBytes {
		return nil, MissingManifestRepairPreview{}, "", ErrResourceReceipt
	}
	raw, _ = json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &MissingManifestRepairSession{native: native}, preview, native.digest, nil
}

func (native *missingManifestRepairState) consent(ctx context.Context) error {
	now := native.environment.Clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.observedAt = now
	return nil
}

func (native *missingManifestRepairState) nativeGuard(ctx context.Context, expected FileProof) error {
	if native.consent(ctx) != nil {
		return ErrSetupApproval
	}
	files, err := NewLocalManifestFiles(native.before.Runtime, native.environment.Platform)
	if err != nil {
		return ErrResourceReceipt
	}
	directory, directoryErr := files.ReadDirectory()
	if directoryErr != nil || directory != native.directory {
		return ErrResourceReceipt
	}
	if directory.Exists {
		actual, err := files.Read(files.Target())
		if err != nil || actual.Proof != expected {
			return ErrResourceReceipt
		}
	} else if native.early == nil || expected.Exists {
		return ErrResourceReceipt
	}
	if native.early != nil && native.early.nativePaths(native, ctx) != nil {
		return ErrResourceReceipt
	}
	return native.consent(ctx)
}

func (native *missingManifestRepairState) guard(ctx context.Context, state *PrivateState, expected FileProof, checkEnrollment bool) error {
	if native.nativeGuard(ctx, expected) != nil {
		return ErrResourceReceipt
	}
	current, err := state.Load()
	store, storeErr := NewPrivateFileEffectJournal(state)
	if err != nil || storeErr != nil || !reflect.DeepEqual(current, native.before) {
		return ErrResourceReceipt
	}
	journal, err := store.Load()
	if err != nil || !reflect.DeepEqual(journal, native.journal) {
		return ErrResourceReceipt
	}
	if checkEnrollment {
		if native.early != nil && native.early.bootstrapAbsent != nil {
			parent, err := absentEarlyBootstrap(state)
			if err != nil || parent != *native.early.bootstrapAbsent {
				return ErrResourceReceipt
			}
			return native.nativeGuard(ctx, expected)
		}
		enrollment, err := readManifestEnrollment(state)
		if err != nil || !reflect.DeepEqual(enrollment, native.enrollment) {
			return ErrResourceReceipt
		}
	}
	return native.nativeGuard(ctx, expected)
}

func (native *missingManifestRepairState) intent(desired FileProof, now time.Time) FileEffect {
	if native.early != nil {
		return FileEffect{ID: native.effectID, Generation: native.before.Runtime.Generation, Kind: ResourceManifest, Path: native.preview.ManifestPath,
			Desired: desired, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
	}
	return FileEffect{ID: native.effectID, Generation: native.before.Runtime.Generation, Kind: ResourceManifest, Path: native.preview.ManifestPath,
		Repair: &native.source, Desired: desired, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
}

// Verify exactly one issuance from the captured ledger. A concurrent redeem,
// revoke or additional issue is not absorbed into the approved native write.
func (native *missingManifestRepairState) acceptIssuedLedger(ledger EnrollmentDocument, invitation EnrollmentSecret) (*time.Time, error) {
	if ledger.Validate() != nil || len(ledger.Invitations) != len(native.enrollment.Invitations)+1 {
		return nil, ErrEnrollment
	}
	issued := ledger.Invitations[len(ledger.Invitations)-1]
	if issued.Phase != InvitationPending || issued.Digest != enrollmentDigest(native.before.Runtime.InstallationID, native.before.Runtime.Origin, invitation) ||
		issued.ExpiresAt != issued.CreatedAt.Add(MaxInvitationLifetime) || issued.CreatedAt.Before(native.preview.CreatedAt) || !issued.CreatedAt.Before(native.preview.ExpiresAt) {
		return nil, ErrEnrollment
	}
	expected := cloneEnrollment(native.enrollment)
	expected.Sequence++
	expected.UpdatedAt = issued.CreatedAt
	for index, record := range expected.Invitations {
		if record.Phase == InvitationPending {
			expected.Invitations[index].Phase, expected.Invitations[index].UpdatedAt = InvitationCancelled, issued.CreatedAt
		}
	}
	expected.Invitations = append(expected.Invitations, issued)
	if !reflect.DeepEqual(expected, ledger) {
		return nil, ErrEnrollment
	}
	native.enrollment = cloneEnrollment(ledger)
	expiry := issued.ExpiresAt
	return &expiry, nil
}

func (session *MissingManifestRepairSession) Apply(ctx context.Context, choice SetupApplyChoice) (result MissingManifestRepairResult, resultErr error) {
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
	if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	if native.consent(ctx) != nil {
		return result, ErrSetupApproval
	}
	ctx, cancel := context.WithTimeout(ctx, native.preview.ExpiresAt.Sub(native.environment.Clock()))
	defer cancel()
	checkpoint := func(point string) error {
		if native.checkpoint != nil && native.checkpoint(point) != nil {
			return ErrStateDurability
		}
		return native.consent(ctx)
	}
	if native.early != nil {
		if err := native.early.prepare(ctx, native); err != nil {
			return result, err
		}
	}
	// The store reacquires the installation lock for both load and publish.
	// Holding an outer lock here would deadlock and cannot authorize issuance.
	store := PrivateEnrollmentStore{Platform: native.environment.Platform, Backend: native.environment.StateBackend, Expected: native.before.Runtime,
		setupGuard: func(state *PrivateState, _ Snapshot) error { return native.guard(ctx, state, FileProof{}, true) }}
	registry, err := NewEnrollmentRegistry(store, native.before.Runtime, native.environment.Clock, native.environment.Random)
	if err != nil || checkpoint("before-issue") != nil {
		return result, ErrResourceReceipt
	}
	result.PairingPending = true
	invitation, err := registry.Issue(ctx, MaxInvitationLifetime)
	if err != nil {
		return result, ErrEnrollmentOutcome
	}
	result.InvitationIssued, result.PairingPending = true, false
	state, err := OpenPrivateState(native.environment.Platform, native.environment.StateBackend, false)
	if err != nil {
		return result, ErrResourceReceipt
	}
	defer func() {
		if state.Close() != nil {
			resultErr = ErrResourceReceipt
		}
	}()
	if native.guard(ctx, state, FileProof{}, false) != nil {
		return result, ErrResourceReceipt
	}
	ledger, err := readManifestEnrollment(state)
	if err != nil {
		return result, ErrEnrollment
	}
	result.InvitationExpiry, err = native.acceptIssuedLedger(ledger, invitation)
	if err != nil || checkpoint("invitation-committed") != nil {
		return result, ErrEnrollmentOutcome
	}
	files, err := NewLocalManifestFiles(native.before.Runtime, native.environment.Platform)
	if err != nil {
		return result, err
	}
	material, err := generateManifest(files.Target(), native.preview.Revision, invitation)
	if err != nil {
		return result, err
	}
	desired := FileProof{Exists: true, SHA256: contentDigest(material.data), Mode: 0o600}
	if native.guard(ctx, state, FileProof{}, true) != nil || checkpoint("before-intent") != nil {
		return result, ErrResourceReceipt
	}
	journalStore, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	now := native.environment.Clock()
	if native.consent(ctx) != nil {
		return result, ErrSetupApproval
	}
	next := native.journal.Journal
	next.Generation, next.Sequence, next.UpdatedAt = native.before.Runtime.Generation, next.Sequence+1, now
	next.Effects = append(append([]FileEffect(nil), next.Effects...), native.intent(desired, now))
	published, err := journalStore.Publish(&native.journal, next)
	if err != nil {
		return result, err
	}
	native.journal = published
	index := len(next.Effects) - 1
	advance := func(change func(*FileEffect)) error {
		next := native.journal.Journal
		next.Sequence++
		next.UpdatedAt = native.environment.Clock()
		next.Effects = append([]FileEffect(nil), next.Effects...)
		change(&next.Effects[index])
		next.Effects[index].UpdatedAt = next.UpdatedAt
		published, err := journalStore.Publish(&native.journal, next)
		if err == nil {
			native.journal = published
		}
		return err
	}
	result.ManifestPending = true
	if checkpoint("intent") != nil || native.guard(ctx, state, FileProof{}, true) != nil {
		return result, ErrResourceReceipt
	}
	publication, err := files.files.PublishCheckpoint(ClientFileSnapshot{Target: ClientTarget{Path: files.Target().Path}}, material.data,
		func(prepared ClientPreparedFile) error {
			if native.guard(ctx, state, FileProof{}, true) != nil || !manifestInvitationValid(files.Target(), native.enrollment, invitation, native.environment.Clock()) ||
				advance(func(effect *FileEffect) { effect.Prepared = &prepared }) != nil || checkpoint("prepared") != nil {
				return ErrResourceReceipt
			}
			return native.guard(ctx, state, FileProof{}, true)
		})
	if err != nil {
		return result, ErrManifestOutcome
	}
	proof, err := nativeFileProof(publication)
	if err != nil || checkpoint("native-published") != nil || native.guard(ctx, state, proof, true) != nil {
		return result, ErrManifestOutcome
	}
	if err := advance(func(effect *FileEffect) { effect.After, effect.Phase = &proof, EffectCommitted }); err != nil {
		return result, err
	}
	result.FileCommitted, result.ManifestPending, result.OwnershipPending = true, false, true
	if checkpoint("file-committed") != nil {
		return result, ErrResourceReceipt
	}
	after, err := finishMissingManifestOwnership(ctx, state, native, proof)
	if err != nil {
		return result, err
	}
	result.Snapshot, result.OwnershipPending = after, false
	return result, nil
}

func finishMissingManifestOwnership(ctx context.Context, state *PrivateState, native *missingManifestRepairState, proof FileProof) (Snapshot, error) {
	if native.guard(ctx, state, proof, true) != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	effect := native.journal.Journal.Effects[len(native.journal.Journal.Effects)-1]
	if native.early != nil {
		if effect.ID != native.effectID || effect.Repair != nil || effect.Phase != EffectCommitted || effect.Prepared == nil || effect.After == nil || *effect.After != proof || effect.Prepared.Proof != proof {
			return Snapshot{}, ErrResourceReceipt
		}
		return finishEarlyManifestOwnership(ctx, state, native, proof)
	}
	if effect.ID != native.effectID || effect.Kind != ResourceManifest || effect.Phase != EffectCommitted || effect.Prepared == nil || effect.After == nil ||
		*effect.After != proof || effect.Prepared.Proof != proof || !reflect.DeepEqual(effect.Repair, &native.source) {
		return Snapshot{}, ErrResourceReceipt
	}
	runtime, installation := native.before.Runtime, native.before.Installation
	installation.Resources = append([]OwnedResource(nil), installation.Resources...)
	changed := 0
	for index, resource := range installation.Resources {
		if resource == native.source.Resource {
			installation.Resources[index].Stamp = ResourceStamp{Path: resource.Stamp.Path, Identity: proof.Identity, SHA256: proof.SHA256}
			changed++
		}
	}
	if changed != 1 || runtime.Generation == ^uint64(0) {
		return Snapshot{}, ErrResourceReceipt
	}
	runtime.Generation++
	now := native.environment.Clock()
	installation.Generation, installation.UpdatedAt = runtime.Generation, now
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	guard := func(point string) error {
		if native.checkpoint != nil && native.checkpoint("ownership:"+point) != nil {
			return ErrStateDurability
		}
		if native.nativeGuard(ctx, proof) != nil || quarantineOwnershipJournalUnchangedLocked(state, native.journal) != nil {
			return ErrResourceReceipt
		}
		ledger, err := readRepairEnrollmentLocked(state, native.before.Runtime)
		if err != nil || !reflect.DeepEqual(ledger, native.enrollment) {
			return ErrResourceReceipt
		}
		return native.consent(ctx)
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if guard("before-publication") != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	after, err := state.publishJournalledWithCheckpoint(native.before, runtime, installation, now, guard)
	if err != nil {
		return Snapshot{}, err
	}
	if guard("committed") != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	return after, nil
}
