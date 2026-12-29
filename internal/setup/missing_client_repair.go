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

type MissingClientRepairPreview struct {
	Version        int       `json:"version"`
	Scope          string    `json:"scope"`
	PlanID         string    `json:"plan_id"`
	InstallationID string    `json:"installation_id"`
	Generation     uint64    `json:"generation"`
	Client         Client    `json:"client"`
	Path           string    `json:"path"`
	State          string    `json:"state"`
	CreatedAt      time.Time `json:"created_at"`
	ExpiresAt      time.Time `json:"expires_at"`
}

type MissingClientRepairResult struct {
	Cancelled        bool
	FilePending      bool
	FileCommitted    bool
	OwnershipPending bool
	Snapshot         Snapshot
}

type MissingClientRepairSession struct{ native *missingClientRepairState }
type missingClientRepairState struct {
	mu               sync.Mutex
	state            *PrivateState
	before           Snapshot
	files            *LocalClientFiles
	file             ClientFileSnapshot
	expected         ClientFileSnapshot
	parent           DirectoryProof
	directory        DirectoryProof
	backups          *PrivateClientBackups
	owned            OwnedClientEntry
	historicalBackup repairClientBackupEvidence
	committedBackup  *repairClientBackupEvidence
	edit             ClientEdit
	policyFiles      ReadOnlyFS
	profile          repairClientProfile
	enrollment       EnrollmentDocument
	journal          FileEffectJournalSnapshot
	source           ResourceRepairSource
	preview          MissingClientRepairPreview
	digest           string
	effectID         string
	clock            func() time.Time
	observedAt       time.Time
	consumed         bool
	checkpoint       func(string) error
}

func (MissingClientRepairSession) String() string {
	return "missing client entry repair session [INTERNAL]"
}
func (session MissingClientRepairSession) GoString() string { return session.String() }
func (session MissingClientRepairSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *MissingClientRepairSession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.consumed = true
	}
	return nil
}

// The caller retains the installation lock. The client enum only selects an
// existing proven resource; neither a path nor an old config is accepted from
// public input. Current unrelated settings are the write's native before-image.
func BeginMissingClientRepair(ctx context.Context, state *PrivateState, client Client, policyFiles ReadOnlyFS, clock func() time.Time,
	random io.Reader) (*MissingClientRepairSession, MissingClientRepairPreview, string, error) {
	var preview MissingClientRepairPreview
	if ctx == nil || ctx.Err() != nil || state == nil || state.platform.OS != "darwin" || !client.valid() || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	before, err := state.Load()
	if err != nil || !timestamp(created) || created.Before(before.Installation.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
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
	for _, owned := range before.Installation.Resources {
		if owned.Kind == ResourceClient && owned.Client == client {
			resource = owned
		}
	}
	state.mu.Lock()
	pair, _, pairErr := readInitialPublication(state.directory, state.platform)
	state.mu.Unlock()
	if pairErr != nil || pair.Phase != EffectCommitted || pair.PreparedRuntime == nil || pair.PreparedInstallation == nil || len(pair.History) >= MaxPrivatePairHistory ||
		pair.Runtime != before.Runtime || !reflect.DeepEqual(pair.Installation, before.Installation) || created.Before(pair.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	source := ResourceRepairSource{Before: PrivatePairBefore{Runtime: before.Runtime, Installation: before.Installation,
		RuntimeProof: pair.PreparedRuntime.Proof, InstallationProof: pair.PreparedInstallation.Proof}, Resource: resource}
	if !source.valid(ResourceClient, client, resource.Stamp.Path, before.Runtime.Generation) {
		return nil, preview, "", ErrResourceReceipt
	}
	var receipt *FileEffect
	for index := range journal.Journal.Effects {
		if journal.Journal.Effects[index].Path == resource.Stamp.Path && journal.Journal.Effects[index].Phase != EffectNotApplied {
			receipt = &journal.Journal.Effects[index]
		}
	}
	if receipt == nil || receipt.Kind != ResourceClient || receipt.Client != client || receipt.Phase != EffectCommitted || receipt.After == nil || receipt.Backup == nil ||
		receipt.Prepared == nil || receipt.Prepared.Proof != *receipt.After || resource.Stamp != (ResourceStamp{Path: receipt.Path, Identity: receipt.After.Identity, SHA256: receipt.After.SHA256}) {
		return nil, preview, "", ErrResourceReceipt
	}
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		return nil, preview, "", err
	}
	owned, err := deriveRecordedClientEntry(state, before, journal.Journal, backups, resource)
	if err != nil || preflightMissingClientBackup(state, before.Runtime) != nil {
		return nil, preview, "", ErrResourceReceipt
	}
	historicalBackup, err := readRepairClientBackupEvidence(state.platform, before.Runtime, *receipt.Backup, receipt.Before)
	if err != nil {
		return nil, preview, "", ErrResourceReceipt
	}
	target := ClientTarget{Client: client, Path: resource.Stamp.Path}
	files, err := NewLocalClientFiles(state.platform.UserID, []ClientTarget{target})
	if err != nil {
		return nil, preview, "", err
	}
	file, err := files.Read(target)
	if err != nil || file.Exists && file.Mode&0o200 == 0 {
		return nil, preview, "", ErrClientFileConflict
	}
	_, present, err := discoveryEntry(client, file.Data)
	if err != nil || present {
		return nil, preview, "", ErrClientOwnership
	}
	parent, directory, err := files.readClientDirectory(target, path.Dir(target.Path))
	if err != nil || !directory.Exists || !directory.valid() || !parent.Exists || !parent.valid() {
		return nil, preview, "", ErrClientFileConflict
	}
	if policyFiles == nil {
		policyFiles = LocalReadOnlyFS{}
	}
	profile, err := missingClientProfile(state.platform, client, target.Path, policyFiles)
	if err != nil {
		return nil, preview, "", err
	}
	edit, err := uninstallClientEdit(file.Data, before.Runtime, state.platform, target, nil, false)
	// An absent entry is not permission to reset a historical disabled/custom
	// choice. Only the exact previously recorded managed entry can be recreated.
	if err != nil || !edit.Changed || edit.EntrySHA256 != owned.EntrySHA256 {
		return nil, preview, "", ErrClientOwnership
	}
	enrollment, err := readManifestEnrollment(state)
	if err != nil || enrollment.ClosedAt != nil || created.Before(enrollment.UpdatedAt) {
		return nil, preview, "", ErrEnrollment
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	effectID, err := newClientAdditionEffectID(random)
	if err != nil || uninstallJournalIDs(journal.Journal)[effectID] {
		return nil, preview, "", ErrResourceReceipt
	}
	missing := "entry-missing"
	if !file.Exists {
		missing = "file-missing"
	}
	preview = MissingClientRepairPreview{Version: ModelVersion, Scope: "missing-owned-client-entry-only", PlanID: id, InstallationID: before.Runtime.InstallationID,
		Generation: before.Runtime.Generation, Client: client, Path: target.Path, State: missing, CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}
	native := &missingClientRepairState{state: state, before: before, files: files, file: file, expected: file, parent: parent, directory: directory,
		backups: backups, owned: owned, historicalBackup: historicalBackup, edit: edit, policyFiles: policyFiles, profile: profile, enrollment: enrollment, journal: journal,
		source: source, preview: preview, effectID: effectID, clock: clock, observedAt: created}
	if native.guard(ctx) != nil {
		return nil, MissingClientRepairPreview{}, "", ErrResourceReceipt
	}
	proof, err := ClientFileProof(file)
	if err != nil {
		return nil, preview, "", err
	}
	desired := proof
	desired.Exists, desired.Identity, desired.SHA256 = true, "", clientDigest(edit.After)
	if !proof.Exists {
		desired.Mode = 0o600
	}
	probe := journal.Journal
	probe.Effects = append(append([]FileEffect(nil), probe.Effects...), FileEffect{ID: effectID, Generation: before.Runtime.Generation, Kind: ResourceClient,
		Client: client, Path: target.Path, Repair: &source, Before: proof, Desired: desired, Phase: EffectIntent, CreatedAt: created, UpdatedAt: created})
	raw, err := json.Marshal(probe)
	if err != nil || len(raw)+2048 > MaxDocumentBytes {
		return nil, MissingClientRepairPreview{}, "", ErrResourceReceipt
	}
	raw, _ = json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &MissingClientRepairSession{native: native}, preview, native.digest, nil
}

type repairClientProfile struct {
	claude ClaudeCodeProfile
	google GoogleClientProfile
}

func missingClientProfile(platform Platform, client Client, target string, files ReadOnlyFS) (repairClientProfile, error) {
	if googleClient(client) {
		request := GoogleProfileRequest{ConfirmedConfigFile: target}
		if client == ClientGeminiCLI && target != path.Join(platform.HomeDir, ".gemini/settings.json") {
			request.OverrideHome = path.Dir(path.Dir(target))
		}
		profile, err := DiscoverGoogleClientProfile(platform, files, client, request)
		if err != nil || profile.ConfigFile != target {
			return repairClientProfile{}, ErrClientRestricted
		}
		return repairClientProfile{google: profile}, nil
	}
	if client != ClientClaudeCode {
		return repairClientProfile{}, nil
	}
	request := ClaudeCodeProfileRequest{ConfirmedConfigFile: target}
	if target != path.Join(platform.HomeDir, ".claude.json") {
		request.OverrideHome = path.Dir(target)
	}
	profile, err := DiscoverClaudeCodeProfile(platform, files, request)
	if err != nil || profile.ConfigFile != target || profile.ExclusiveManagedMCP {
		return repairClientProfile{}, ErrClientRestricted
	}
	return repairClientProfile{claude: profile}, nil
}

func preflightMissingClientBackup(state *PrivateState, runtime RuntimeConfig) (resultErr error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(runtime.StateDir, "backups/clients"), state.platform.UserID, false)
	if err != nil {
		return ErrResourceReceipt
	}
	defer func() {
		if directory.Close() != nil {
			resultErr = ErrResourceReceipt
		}
	}()
	names, err := directory.Names()
	if err != nil || len(names) >= MaxClientBackups {
		return ErrClientBackupFull
	}
	for _, name := range names {
		if !backupIdentity(name) {
			return ErrResourceReceipt
		}
		if _, err := readPrivateClientBackup(path.Join(runtime.StateDir, "backups/clients", name), state.platform.UserID, runtime.InstallationID); err != nil {
			return ErrResourceReceipt
		}
	}
	return nil
}

func (native *missingClientRepairState) consent(ctx context.Context) error {
	now := native.clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.observedAt = now
	return nil
}
func (native *missingClientRepairState) nativeGuard(ctx context.Context) error {
	if native.consent(ctx) != nil {
		return ErrSetupApproval
	}
	actual, err := native.files.Read(native.file.Target)
	parent, directory, directoryErr := native.files.readClientDirectory(native.file.Target, path.Dir(native.file.Target.Path))
	profile, profileErr := missingClientProfile(native.state.platform, native.file.Target.Client, native.file.Target.Path, native.policyFiles)
	if err != nil || directoryErr != nil || profileErr != nil || !sameClientFile(actual, native.expected) || parent != native.parent || directory != native.directory || profile != native.profile {
		return ErrClientFileConflict
	}
	for _, expected := range []*repairClientBackupEvidence{&native.historicalBackup, native.committedBackup} {
		if expected == nil {
			continue
		}
		actual, err := readRepairClientBackupEvidence(native.state.platform, native.before.Runtime, expected.ref, expected.before)
		if err != nil || !reflect.DeepEqual(actual, *expected) {
			return ErrResourceReceipt
		}
	}
	return native.consent(ctx)
}
func (native *missingClientRepairState) guard(ctx context.Context) error {
	if native.nativeGuard(ctx) != nil {
		return ErrResourceReceipt
	}
	current, err := native.state.Load()
	store, storeErr := NewPrivateFileEffectJournal(native.state)
	if err != nil || storeErr != nil || !reflect.DeepEqual(current, native.before) {
		return ErrResourceReceipt
	}
	journal, err := store.Load()
	enrollment, enrollmentErr := readManifestEnrollment(native.state)
	owned, ownedErr := deriveRecordedClientEntry(native.state, current, native.journal.Journal, native.backups, native.source.Resource)
	if err != nil || enrollmentErr != nil || ownedErr != nil || owned != native.owned || !reflect.DeepEqual(journal, native.journal) || !reflect.DeepEqual(enrollment, native.enrollment) {
		return ErrResourceReceipt
	}
	return native.nativeGuard(ctx)
}

func RepairApprovedMissingClient(ctx context.Context, state *PrivateState, session *MissingClientRepairSession, choice SetupApplyChoice) (result MissingClientRepairResult, resultErr error) {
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
	if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	if native.guard(ctx) != nil || preflightMissingClientBackup(state, native.before.Runtime) != nil {
		return result, ErrResourceReceipt
	}
	ctx, cancel := context.WithTimeout(ctx, native.preview.ExpiresAt.Sub(native.clock()))
	defer cancel()
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	journal := &missingClientRepairJournal{native: native, store: store, ctx: ctx}
	files := &missingClientRepairFiles{native: native, ctx: ctx}
	publication, err := ApplyJournalledClientEdit(files, native.backups, journal, native.before.Runtime, native.file, native.edit, native.effectID, native.clock)
	result.FilePending = journal.dispatched
	// A fixture fault or late consent failure may lose only the acknowledgement
	// AFTER the journal publisher returned an exact durable commit. Preserve
	// that known boundary in the result; do not label it an unknown file write.
	if len(native.journal.Journal.Effects) != 0 {
		effect := native.journal.Journal.Effects[len(native.journal.Journal.Effects)-1]
		if effect.ID == native.effectID && effect.Phase == EffectCommitted && effect.Prepared != nil && effect.After != nil &&
			effect.Prepared.Proof == *effect.After && reflect.DeepEqual(effect.Repair, &native.source) {
			result.FilePending, result.FileCommitted, result.OwnershipPending = false, true, true
		}
	}
	if err != nil {
		return result, err
	}
	if publication.Journal == nil || len(publication.Journal.Journal.Effects) == 0 {
		return result, ErrResourceReceipt
	}
	effect := publication.Journal.Journal.Effects[len(publication.Journal.Journal.Effects)-1]
	if effect.ID != native.effectID || effect.Phase != EffectCommitted || effect.After == nil || effect.Prepared == nil || effect.Prepared.Proof != *effect.After {
		return result, ErrResourceReceipt
	}
	result.FilePending, result.FileCommitted, result.OwnershipPending = false, true, true
	after, err := finishMissingClientOwnership(ctx, native, *effect.After)
	if err != nil {
		return result, err
	}
	result.Snapshot, result.OwnershipPending = after, false
	return result, nil
}

type missingClientRepairJournal struct {
	native     *missingClientRepairState
	store      *PrivateFileEffectJournal
	ctx        context.Context
	dispatched bool
}

func (journal *missingClientRepairJournal) Load() (FileEffectJournalSnapshot, error) {
	if journal.native.guard(journal.ctx) != nil {
		return FileEffectJournalSnapshot{}, ErrResourceReceipt
	}
	return journal.store.Load()
}
func (journal *missingClientRepairJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	native := journal.native
	if before == nil || !reflect.DeepEqual(*before, native.journal) || len(next.Effects) == 0 || native.guard(journal.ctx) != nil {
		return FileEffectJournalSnapshot{}, ErrResourceReceipt
	}
	index := len(next.Effects) - 1
	effect := next.Effects[index]
	if effect.ID != native.effectID || effect.Client != native.preview.Client || effect.Path != native.preview.Path || effect.Kind != ResourceClient {
		return FileEffectJournalSnapshot{}, ErrResourceReceipt
	}
	point := "intent"
	if len(next.Effects) == len(native.journal.Journal.Effects)+1 {
		proof, _ := ClientFileProof(native.file)
		if effect.Repair != nil || effect.Before != proof || effect.Desired.SHA256 != clientDigest(native.edit.After) || effect.Phase != EffectIntent {
			return FileEffectJournalSnapshot{}, ErrResourceReceipt
		}
		next.Effects = append([]FileEffect(nil), next.Effects...)
		next.Effects[index].Repair = &native.source
	} else {
		switch {
		case effect.Phase == EffectCommitted:
			point = "commit"
		case effect.Prepared != nil:
			point = "prepared"
		case effect.Backup != nil:
			point = "backup"
		}
	}
	if native.checkpoint != nil && native.checkpoint("before-journal-"+point) != nil || native.guard(journal.ctx) != nil {
		return FileEffectJournalSnapshot{}, ErrResourceReceipt
	}
	journal.dispatched = true
	published, err := journal.store.Publish(before, next)
	if err != nil {
		return published, err
	}
	native.journal = published
	if native.checkpoint != nil && native.checkpoint("after-journal-"+point) != nil {
		return published, ErrResourceReceipt
	}
	return published, native.guard(journal.ctx)
}

type missingClientRepairFiles struct {
	native *missingClientRepairState
	ctx    context.Context
}

func (files *missingClientRepairFiles) Read(target ClientTarget) (ClientFileSnapshot, error) {
	if target != files.native.file.Target || files.native.guard(files.ctx) != nil {
		return ClientFileSnapshot{}, ErrResourceReceipt
	}
	return files.native.files.Read(target)
}
func (files *missingClientRepairFiles) Publish(before ClientFileSnapshot, data []byte) (ClientFileSnapshot, error) {
	return files.PublishCheckpoint(before, data, nil)
}
func (files *missingClientRepairFiles) PublishCheckpoint(before ClientFileSnapshot, data []byte, checkpoint ClientFileCheckpoint) (ClientFileSnapshot, error) {
	native := files.native
	if !sameClientFile(before, native.file) || clientDigest(data) != clientDigest(native.edit.After) || native.guard(files.ctx) != nil {
		return ClientFileSnapshot{}, ErrResourceReceipt
	}
	after, err := native.files.PublishCheckpoint(before, data, func(prepared ClientPreparedFile) error {
		if native.guard(files.ctx) != nil {
			return ErrResourceReceipt
		}
		if checkpoint != nil && checkpoint(prepared) != nil {
			return ErrResourceReceipt
		}
		if native.checkpoint != nil && native.checkpoint("before-file-publish") != nil {
			return ErrResourceReceipt
		}
		return native.guard(files.ctx)
	})
	if err != nil {
		return after, err
	}
	native.expected = after
	if native.checkpoint != nil && native.checkpoint("after-file-publish") != nil {
		return after, ErrResourceReceipt
	}
	return after, native.guard(files.ctx)
}

func finishMissingClientOwnership(ctx context.Context, native *missingClientRepairState, proof FileProof) (Snapshot, error) {
	if native.guard(ctx) != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	var receipt *FileEffect
	for index := range native.journal.Journal.Effects {
		candidate := &native.journal.Journal.Effects[index]
		if candidate.ID == native.effectID {
			receipt = candidate
		}
		if receipt != nil && candidate.ID != native.effectID && candidate.Path == receipt.Path {
			return Snapshot{}, ErrResourceReceipt
		}
	}
	if receipt == nil {
		return Snapshot{}, ErrResourceReceipt
	}
	effect := *receipt
	if effect.ID != native.effectID || effect.Kind != ResourceClient || effect.Phase != EffectCommitted || effect.Prepared == nil || effect.After == nil ||
		*effect.After != proof || effect.Prepared.Proof != proof || effect.Backup == nil || native.backups.Verify(*effect.Backup, effect.Before) != nil || !reflect.DeepEqual(effect.Repair, &native.source) {
		return Snapshot{}, ErrResourceReceipt
	}
	backup, err := readRepairClientBackupEvidence(native.state.platform, native.before.Runtime, *effect.Backup, effect.Before)
	if err != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	native.committedBackup = &backup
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
	now := native.clock()
	installation.Generation, installation.UpdatedAt = runtime.Generation, now
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	guard := func(point string) error {
		if native.checkpoint != nil && native.checkpoint("ownership:"+point) != nil {
			return ErrStateDurability
		}
		if native.nativeGuard(ctx) != nil || quarantineOwnershipJournalUnchangedLocked(native.state, native.journal) != nil {
			return ErrResourceReceipt
		}
		ledger, err := readRepairEnrollmentLocked(native.state, native.before.Runtime)
		if err != nil || !reflect.DeepEqual(ledger, native.enrollment) {
			return ErrResourceReceipt
		}
		return native.consent(ctx)
	}
	native.state.mu.Lock()
	defer native.state.mu.Unlock()
	if guard("before-publication") != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	after, err := native.state.publishJournalledWithCheckpoint(native.before, runtime, installation, now, guard)
	if err != nil {
		return Snapshot{}, err
	}
	if guard("committed") != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	return after, nil
}

// Read only exact private backup targets derived from durable references. Full
// native proofs are retained across consent checkpoints, including callbacks
// holding state.mu. Byte-identical replacement is not the original preview.
type repairClientBackupEvidence struct {
	ref       ClientBackupRef
	before    FileProof
	record    ClientFileSnapshot
	data      ClientFileSnapshot
	parent    DirectoryProof
	directory DirectoryProof
}

func readRepairClientBackupEvidence(platform Platform, runtime RuntimeConfig, ref ClientBackupRef, before FileProof) (repairClientBackupEvidence, error) {
	var result repairClientBackupEvidence
	if !backupIdentity(ref.ID) || ref.InstallationID != runtime.InstallationID || ref.Generation > runtime.Generation || before.validate(true) != nil {
		return result, ErrResourceReceipt
	}
	directory := path.Join(runtime.StateDir, "backups/clients", ref.ID)
	record, err := readPrivateClientBackup(directory, platform.UserID, runtime.InstallationID)
	if err != nil || backupReference(record) != ref || record.BeforeExists != before.Exists || record.BeforeIdentity != before.Identity ||
		record.BeforeMode != before.Mode || record.BeforeGroup != before.Group || record.MetadataSHA256 != before.MetadataSHA256 || before.Exists && record.BeforeSHA256 != before.SHA256 {
		return result, ErrResourceReceipt
	}
	recordTarget, dataTarget := ClientTarget{Path: path.Join(directory, "record.json")}, ClientTarget{Path: path.Join(directory, "before.conf")}
	files := &LocalClientFiles{userID: platform.UserID, targets: map[ClientTarget]bool{recordTarget: true, dataTarget: true}}
	result.record, err = files.Read(recordTarget)
	if err != nil || !result.record.Exists || result.record.Mode != 0o600 || len(result.record.Data) > MaxDocumentBytes {
		return repairClientBackupEvidence{}, ErrResourceReceipt
	}
	result.data, err = files.Read(dataTarget)
	if err != nil || result.data.Exists != before.Exists || before.Exists && (result.data.Mode != 0o600 || clientDigest(result.data.Data) != before.SHA256 || result.data.MetadataSHA256 != record.copyMetadata()) {
		return repairClientBackupEvidence{}, ErrResourceReceipt
	}
	probe := ClientTarget{Path: path.Join(path.Dir(directory), ".excel-mcp-backup-probe")}
	files.targets[probe] = true
	for _, item := range []struct {
		target ClientTarget
		proof  *DirectoryProof
	}{{recordTarget, &result.directory}, {probe, &result.parent}} {
		native, err := files.openParent(item.target)
		if err != nil {
			return repairClientBackupEvidence{}, ErrResourceReceipt
		}
		proof, proofErr := readNativeClientDirectory(int(native.Fd()), platform.UserID)
		parentErr := files.validateParent(native, item.target)
		closeErr := native.Close()
		if proofErr != nil || parentErr != nil || closeErr != nil || !proof.Exists || proof.Mode != 0o700 {
			return repairClientBackupEvidence{}, ErrResourceReceipt
		}
		*item.proof = proof
	}
	result.ref, result.before = ref, before
	return result, nil
}
