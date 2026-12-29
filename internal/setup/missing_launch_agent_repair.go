//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"io"
	"path"
	"reflect"
	"sync"
	"time"
)

// This is a bounded native scope for recreating one historically owned absent
// plist. It does not start/stop a service, change trust, issue invitations or
// claim full installation repair. Ordinary install remains unchanged.
type MissingLaunchAgentRepairPreview struct {
	Version        int       `json:"version"`
	Scope          string    `json:"scope"`
	PlanID         string    `json:"plan_id"`
	InstallationID string    `json:"installation_id"`
	Generation     uint64    `json:"generation"`
	Path           string    `json:"path"`
	CreatedAt      time.Time `json:"created_at"`
	ExpiresAt      time.Time `json:"expires_at"`
}

type MissingLaunchAgentRepairResult struct {
	FileCommitted    bool
	OwnershipPending bool
	Cancelled        bool
	Snapshot         Snapshot
}

type MissingLaunchAgentRepairSession struct {
	native *missingLaunchAgentRepairState
}

func (MissingLaunchAgentRepairSession) String() string {
	return "missing LaunchAgent repair session [INTERNAL]"
}
func (session MissingLaunchAgentRepairSession) GoString() string { return session.String() }
func (session MissingLaunchAgentRepairSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *MissingLaunchAgentRepairSession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.consumed = true
	}
	return nil
}

type missingLaunchAgentRepairState struct {
	mu         sync.Mutex
	state      *PrivateState
	before     Snapshot
	files      *LocalLaunchAgentFiles
	observer   UninstallServiceObserver
	directory  DirectoryProof
	enrollment EnrollmentDocument
	journal    FileEffectJournalSnapshot
	source     ResourceRepairSource
	preview    MissingLaunchAgentRepairPreview
	digest     string
	effectID   string
	clock      func() time.Time
	observedAt time.Time
	consumed   bool
	// Internal test-only interruption point, never part of public IPC.
	checkpoint func(string) error
}

func BeginMissingLaunchAgentRepair(ctx context.Context, state *PrivateState, observer UninstallServiceObserver,
	clock func() time.Time, random io.Reader) (*MissingLaunchAgentRepairSession, MissingLaunchAgentRepairPreview, string, error) {
	var preview MissingLaunchAgentRepairPreview
	if ctx == nil || ctx.Err() != nil || state == nil || clock == nil || state.platform.OS != "darwin" {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	before, err := state.Load()
	if err != nil || !timestamp(created) || created.Before(before.Installation.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	files, err := NewLocalLaunchAgentFiles(before.Runtime, state.platform)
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
	var resource OwnedResource
	for _, current := range before.Installation.Resources {
		if current.Kind == ResourceService {
			resource = current
		}
	}
	if resource.Stamp.Path != files.Agent().Path {
		return nil, preview, "", ErrServiceRepair
	}
	// A private resource stamp alone does not replace the older exact native
	// install receipt. Matching manual/plist bytes are not installation proof.
	var receipt *ServiceEffect
	for index := range journal.Journal.Services {
		candidate := &journal.Journal.Services[index]
		if candidate.Action == ServiceFile && candidate.Agent == files.Agent() && candidate.Phase != EffectNotApplied {
			receipt = candidate
		}
	}
	if receipt == nil || receipt.Phase != EffectCommitted || receipt.AfterFile == nil || receipt.Prepared == nil ||
		receipt.Prepared.Proof != *receipt.AfterFile || resource.Stamp != (ResourceStamp{Path: files.Agent().Path, Identity: receipt.AfterFile.Identity, SHA256: receipt.AfterFile.SHA256}) {
		return nil, preview, "", ErrResourceReceipt
	}
	state.mu.Lock()
	pair, _, pairErr := readInitialPublication(state.directory, state.platform)
	state.mu.Unlock()
	if pairErr != nil || pair.Phase != EffectCommitted || pair.Runtime != before.Runtime || !reflect.DeepEqual(pair.Installation, before.Installation) ||
		pair.PreparedRuntime == nil || pair.PreparedInstallation == nil || len(pair.History) >= MaxPrivatePairHistory || created.Before(pair.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	source := ResourceRepairSource{Before: PrivatePairBefore{Runtime: before.Runtime, Installation: before.Installation,
		RuntimeProof: pair.PreparedRuntime.Proof, InstallationProof: pair.PreparedInstallation.Proof}, Resource: resource}
	if !source.valid(ResourceService, "", files.Agent().Path, before.Runtime.Generation) {
		return nil, preview, "", ErrResourceReceipt
	}
	directory, err := files.ReadDirectory()
	if err != nil || !directory.Exists || !directory.valid() {
		return nil, preview, "", ErrServiceRepair
	}
	enrollment, err := readManifestEnrollment(state)
	if err != nil || enrollment.ClosedAt != nil || created.Before(enrollment.UpdatedAt) {
		return nil, preview, "", ErrEnrollment
	}
	if observer == nil {
		observer, err = NewLocalLaunchd(before.Runtime, state.platform)
		if err != nil {
			return nil, preview, "", err
		}
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	effectID, err := newClientAdditionEffectID(random)
	if err != nil || uninstallJournalIDs(journal.Journal)[effectID] {
		return nil, preview, "", ErrResourceReceipt
	}
	preview = MissingLaunchAgentRepairPreview{Version: ModelVersion, Scope: "missing-owned-plist-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, Path: files.Agent().Path,
		CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}
	native := &missingLaunchAgentRepairState{state: state, before: before, files: files, observer: observer, directory: directory,
		enrollment: enrollment, journal: journal, source: source, preview: preview, effectID: effectID, clock: clock, observedAt: created}
	if native.guard(ctx, FileProof{}) != nil {
		return nil, MissingLaunchAgentRepairPreview{}, "", ErrResourceReceipt
	}
	// Include bounded prepared/commit overhead before any native effect. The
	// journal's own exact byte budget still applies to every publication.
	probe := journal.Journal
	probe.Services = append(append([]ServiceEffect(nil), probe.Services...), native.intent(created))
	raw, err := json.Marshal(probe)
	if err != nil || len(raw)+2048 > MaxDocumentBytes {
		return nil, MissingLaunchAgentRepairPreview{}, "", ErrResourceReceipt
	}
	raw, _ = json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &MissingLaunchAgentRepairSession{native: native}, preview, native.digest, nil
}

func (native *missingLaunchAgentRepairState) consent(ctx context.Context) error {
	now := native.clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.observedAt = now
	return nil
}

func (native *missingLaunchAgentRepairState) nativeGuard(ctx context.Context, expected FileProof) error {
	if native.consent(ctx) != nil {
		return ErrSetupApproval
	}
	file, err := native.files.Read(native.files.Agent())
	directory, directoryErr := native.files.ReadDirectory()
	job, jobErr := native.observer.Inspect(ctx, native.files.Agent())
	if err != nil || directoryErr != nil || jobErr != nil || file.Proof != expected || directory != native.directory ||
		!job.valid() || job != (ServiceObservation{}) {
		return ErrServiceRepair
	}
	return native.consent(ctx)
}

func (native *missingLaunchAgentRepairState) guard(ctx context.Context, expected FileProof) error {
	if native.nativeGuard(ctx, expected) != nil {
		return ErrResourceReceipt
	}
	current, err := native.state.Load()
	store, storeErr := NewPrivateFileEffectJournal(native.state)
	if err != nil || storeErr != nil || !reflect.DeepEqual(current, native.before) {
		return ErrResourceReceipt
	}
	journal, err := store.Load()
	enrollment, enrollmentErr := readManifestEnrollment(native.state)
	if err != nil || enrollmentErr != nil || !reflect.DeepEqual(journal, native.journal) || !reflect.DeepEqual(enrollment, native.enrollment) {
		return ErrResourceReceipt
	}
	return native.nativeGuard(ctx, expected)
}

func (native *missingLaunchAgentRepairState) intent(now time.Time) ServiceEffect {
	missing := FileProof{}
	return ServiceEffect{ID: native.effectID, Generation: native.before.Runtime.Generation, RuntimeSHA256: native.before.Installation.RuntimeSHA256,
		Origin: native.before.Runtime.Origin, Agent: native.files.Agent(), Action: ServiceFile, Repair: &native.source,
		BeforeFile: &missing, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
}

func RepairApprovedMissingLaunchAgent(ctx context.Context, state *PrivateState, session *MissingLaunchAgentRepairSession,
	choice SetupApplyChoice) (result MissingLaunchAgentRepairResult, resultErr error) {
	if session == nil || session.native == nil || state == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.state != state {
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
	if native.guard(ctx, FileProof{}) != nil {
		return result, ErrResourceReceipt
	}
	ctx, cancel := context.WithTimeout(ctx, native.preview.ExpiresAt.Sub(native.clock()))
	defer cancel()
	checkpoint := func(point string, expected FileProof) error {
		if native.checkpoint != nil && native.checkpoint(point) != nil {
			return ErrStateDurability
		}
		return native.guard(ctx, expected)
	}
	if checkpoint("before-intent", FileProof{}) != nil {
		return result, ErrResourceReceipt
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	now := native.clock()
	if native.consent(ctx) != nil {
		return result, ErrSetupApproval
	}
	next := native.journal.Journal
	next.Generation, next.Sequence, next.UpdatedAt = native.before.Runtime.Generation, next.Sequence+1, now
	next.Services = append(append([]ServiceEffect(nil), next.Services...), native.intent(now))
	published, err := store.Publish(&native.journal, next)
	if err != nil {
		return result, err
	}
	native.journal = published
	index := len(published.Journal.Services) - 1
	advance := func(change func(*ServiceEffect)) error {
		next := native.journal.Journal
		next.Sequence++
		next.UpdatedAt = native.clock()
		next.Services = append([]ServiceEffect(nil), next.Services...)
		change(&next.Services[index])
		next.Services[index].UpdatedAt = next.UpdatedAt
		published, err := store.Publish(&native.journal, next)
		if err == nil {
			native.journal = published
		}
		return err
	}
	if checkpoint("intent", FileProof{}) != nil {
		return result, ErrResourceReceipt
	}
	data, err := LaunchAgentPlist(native.files.Agent())
	if err != nil {
		return result, err
	}
	publication, err := native.files.files.PublishCheckpoint(ClientFileSnapshot{Target: ClientTarget{Path: native.files.Agent().Path}}, data,
		func(prepared ClientPreparedFile) error {
			if native.guard(ctx, FileProof{}) != nil || advance(func(effect *ServiceEffect) { effect.Prepared = &prepared }) != nil {
				return ErrResourceReceipt
			}
			return checkpoint("prepared", FileProof{})
		})
	if err != nil {
		return result, ErrServiceOutcome
	}
	proof, err := nativeFileProof(publication)
	if err != nil || checkpoint("native-published", proof) != nil {
		return result, ErrServiceOutcome
	}
	if err := advance(func(effect *ServiceEffect) { effect.AfterFile, effect.Phase = &proof, EffectCommitted }); err != nil {
		return result, err
	}
	result.FileCommitted, result.OwnershipPending = true, true
	if checkpoint("file-committed", proof) != nil {
		return result, ErrResourceReceipt
	}
	after, err := finishMissingLaunchAgentOwnership(ctx, native, proof)
	if err != nil {
		return result, err
	}
	result.Snapshot, result.OwnershipPending = after, false
	return result, nil
}

func finishMissingLaunchAgentOwnership(ctx context.Context, native *missingLaunchAgentRepairState, proof FileProof) (Snapshot, error) {
	if native.guard(ctx, proof) != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	effect := native.journal.Journal.Services[len(native.journal.Journal.Services)-1]
	if effect.ID != native.effectID || effect.Phase != EffectCommitted || effect.Prepared == nil || effect.AfterFile == nil ||
		effect.Prepared.Proof != proof || *effect.AfterFile != proof || effect.Repair == nil || !reflect.DeepEqual(*effect.Repair, native.source) {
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
	created := native.clock()
	installation.Generation, installation.UpdatedAt = runtime.Generation, created
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	// The pair publisher holds state.mu. Its callback observes the external
	// proofs and bootstrap directly, never recursively state.Load/store.Load.
	guard := func(point string) error {
		if native.checkpoint != nil && native.checkpoint("ownership:"+point) != nil {
			return ErrStateDurability
		}
		if native.nativeGuard(ctx, proof) != nil || quarantineOwnershipJournalUnchangedLocked(native.state, native.journal) != nil {
			return ErrResourceReceipt
		}
		enrollment, err := readRepairEnrollmentLocked(native.state, native.before.Runtime)
		if err != nil || !reflect.DeepEqual(enrollment, native.enrollment) {
			return ErrResourceReceipt
		}
		return native.consent(ctx)
	}
	native.state.mu.Lock()
	defer native.state.mu.Unlock()
	if guard("before-publication") != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	after, err := native.state.publishJournalledWithCheckpoint(native.before, runtime, installation, created, guard)
	if err != nil {
		return Snapshot{}, err
	}
	if guard("committed") != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	return after, nil
}

// Observation of the original auth scope while a private pair is pending.
// This opens only an existing bootstrap directory and verifies its native
// committed proofs. It creates/reconciles/initializes nothing and reads no keys.
func readRepairEnrollmentLocked(state *PrivateState, runtime RuntimeConfig) (result EnrollmentDocument, resultErr error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(runtime.StateDir, "auth/bootstrap"), state.platform.UserID, false)
	if err != nil {
		return EnrollmentDocument{}, ErrEnrollment
	}
	defer func() {
		if directory.Close() != nil {
			result, resultErr = EnrollmentDocument{}, ErrEnrollment
		}
	}()
	native, ok := directory.(CheckpointStateDirectory)
	names, err := directory.Names()
	if !ok || err != nil {
		return EnrollmentDocument{}, ErrEnrollment
	}
	for _, name := range names {
		if name != lockFile && name != enrollmentFile && name != enrollmentPublicationFile && !statePreparedName(name) {
			return EnrollmentDocument{}, ErrEnrollment
		}
	}
	if directory.Lock(false) != nil {
		return EnrollmentDocument{}, ErrEnrollment
	}
	loaded, _, _, err := readCommittedEnrollment(native, runtime)
	if err != nil || loaded.Document.ClosedAt != nil {
		return EnrollmentDocument{}, ErrEnrollment
	}
	return loaded.Document, nil
}
