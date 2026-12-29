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

// This capability creates one exact absent directory prerequisite, not a
// profile tree, configuration file, plist, invitation or service. Nested client
// paths require a fresh preview for each next component. Existing directories
// are shared and receive neither an ownership claim nor cleanup authority.
type MissingResourceDirectoryPreview struct {
	Version        int          `json:"version"`
	Scope          string       `json:"scope"`
	PlanID         string       `json:"plan_id"`
	InstallationID string       `json:"installation_id"`
	Generation     uint64       `json:"generation"`
	Kind           ResourceKind `json:"kind"`
	Client         Client       `json:"client,omitempty"`
	ResourcePath   string       `json:"resource_path"`
	Path           string       `json:"path"`
	CreatedAt      time.Time    `json:"created_at"`
	ExpiresAt      time.Time    `json:"expires_at"`
}
type MissingResourceDirectoryResult struct {
	Cancelled          bool
	DirectoryPending   bool
	DirectoryCommitted bool
}
type MissingResourceDirectorySession struct {
	native *missingResourceDirectoryState
}
type missingResourceDirectoryState struct {
	mu          sync.Mutex
	state       *PrivateState
	before      Snapshot
	pair        InitialPublication
	pairStamp   FileStamp
	source      ResourceRepairSource
	parent      DirectoryProof
	directory   DirectoryProof
	enrollment  EnrollmentDocument
	journal     FileEffectJournalSnapshot
	preview     MissingResourceDirectoryPreview
	digest      string
	effectID    string
	clock       func() time.Time
	observedAt  time.Time
	consumed    bool
	read        func() (DirectoryProof, DirectoryProof, error)
	prepare     func(clientDirectoryCheckpoints) (DirectoryProof, error)
	nativeCheck func(context.Context) error
	agent       LaunchAgent
	checkpoint  func(string) error
}

func (MissingResourceDirectorySession) String() string {
	return "missing resource directory session [INTERNAL]"
}
func (session MissingResourceDirectorySession) GoString() string { return session.String() }
func (session MissingResourceDirectorySession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *MissingResourceDirectorySession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.consumed = true
	}
	return nil
}

func BeginMissingLaunchAgentDirectory(ctx context.Context, state *PrivateState, observer UninstallServiceObserver, clock func() time.Time,
	random io.Reader) (*MissingResourceDirectorySession, MissingResourceDirectoryPreview, string, error) {
	native, err := beginMissingResourceDirectory(ctx, state, ResourceService, "", clock)
	if err != nil {
		return nil, MissingResourceDirectoryPreview{}, "", err
	}
	files, err := NewLocalLaunchAgentFiles(native.before.Runtime, state.platform)
	if err != nil || native.source.Resource.Stamp.Path != files.Agent().Path {
		return nil, MissingResourceDirectoryPreview{}, "", ErrResourceReceipt
	}
	var receipt *ServiceEffect
	for i := range native.journal.Journal.Services {
		effect := &native.journal.Journal.Services[i]
		if effect.Action == ServiceFile && effect.Agent == files.Agent() && effect.Phase != EffectNotApplied {
			receipt = effect
		}
	}
	if receipt == nil || receipt.Phase != EffectCommitted || receipt.Prepared == nil || receipt.AfterFile == nil || receipt.Prepared.Proof != *receipt.AfterFile ||
		native.source.Resource.Stamp != (ResourceStamp{Path: files.Agent().Path, Identity: receipt.AfterFile.Identity, SHA256: receipt.AfterFile.SHA256}) {
		return nil, MissingResourceDirectoryPreview{}, "", ErrResourceReceipt
	}
	if observer == nil {
		observer, err = NewLocalLaunchd(native.before.Runtime, state.platform)
		if err != nil {
			return nil, MissingResourceDirectoryPreview{}, "", err
		}
	}
	native.agent, native.preview.Path = files.Agent(), path.Dir(files.Agent().Path)
	native.read = files.readRepairDirectoryEvidence
	native.prepare = func(points clientDirectoryCheckpoints) (DirectoryProof, error) {
		return files.PrepareDirectoryCheckpoint(AgentDirectoryCheckpoints{
			Intent: func(DirectoryProof) error { return points.Intent(native.parent) }, Check: points.Check, Commit: points.Commit,
		})
	}
	native.nativeCheck = func(ctx context.Context) error {
		job, err := observer.Inspect(ctx, files.Agent())
		if err != nil || !job.valid() || job != (ServiceObservation{}) {
			return ErrServiceRepair
		}
		return nil
	}
	return native.finishPreview(ctx, random)
}

func BeginMissingClientDirectory(ctx context.Context, state *PrivateState, client Client, policyFiles ReadOnlyFS, clock func() time.Time,
	random io.Reader) (*MissingResourceDirectorySession, MissingResourceDirectoryPreview, string, error) {
	if !client.valid() {
		return nil, MissingResourceDirectoryPreview{}, "", ErrSetupApproval
	}
	native, err := beginMissingResourceDirectory(ctx, state, ResourceClient, client, clock)
	if err != nil {
		return nil, MissingResourceDirectoryPreview{}, "", err
	}
	target := ClientTarget{Client: client, Path: native.source.Resource.Stamp.Path}
	files, err := NewLocalClientFiles(state.platform.UserID, []ClientTarget{target})
	if err != nil {
		return nil, MissingResourceDirectoryPreview{}, "", err
	}
	var receipt *FileEffect
	for i := range native.journal.Journal.Effects {
		effect := &native.journal.Journal.Effects[i]
		if effect.Path == target.Path && effect.Phase != EffectNotApplied {
			receipt = effect
		}
	}
	if receipt == nil || receipt.Kind != ResourceClient || receipt.Client != client || receipt.Phase != EffectCommitted || receipt.Backup == nil ||
		receipt.Prepared == nil || receipt.After == nil || receipt.Prepared.Proof != *receipt.After ||
		native.source.Resource.Stamp != (ResourceStamp{Path: target.Path, Identity: receipt.After.Identity, SHA256: receipt.After.SHA256}) {
		return nil, MissingResourceDirectoryPreview{}, "", ErrResourceReceipt
	}
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		return nil, MissingResourceDirectoryPreview{}, "", err
	}
	if _, err := deriveRecordedClientEntry(state, native.before, native.journal.Journal, backups, native.source.Resource); err != nil {
		return nil, MissingResourceDirectoryPreview{}, "", err
	}
	evidence, err := readRepairClientBackupEvidence(state.platform, native.before.Runtime, *receipt.Backup, receipt.Before)
	if err != nil {
		return nil, MissingResourceDirectoryPreview{}, "", err
	}
	// Native read-only discovery, not public paths or a caller-supplied virtual
	// catalog, selects the oldest missing component of the recorded target.
	directories, _, err := discoverClientDirectories(LocalReadOnlyFS{}, path.Dir(target.Path), state.platform.UserID)
	if err != nil || len(directories) == 0 || len(directories) > MaxFileEffects || directories[0] == state.platform.HomeDir {
		return nil, MissingResourceDirectoryPreview{}, "", ErrClientProfile
	}
	// Reserve every remaining mkdir plus the file write before creating the
	// first component, while authorizing only this first component now.
	if native.journal.Journal.effectCount()+len(directories)+1 > MaxFileEffects {
		return nil, MissingResourceDirectoryPreview{}, "", ErrResourceReceipt
	}
	if policyFiles == nil {
		policyFiles = LocalReadOnlyFS{}
	}
	profile, err := missingClientProfile(state.platform, client, target.Path, policyFiles)
	if err != nil {
		return nil, MissingResourceDirectoryPreview{}, "", err
	}
	native.preview.Path = directories[0]
	native.read = func() (DirectoryProof, DirectoryProof, error) {
		return files.readClientDirectory(target, directories[0])
	}
	native.prepare = func(points clientDirectoryCheckpoints) (DirectoryProof, error) {
		return files.prepareClientDirectory(target, directories[0], points)
	}
	native.nativeCheck = func(context.Context) error {
		actual, err := readRepairClientBackupEvidence(state.platform, native.before.Runtime, evidence.ref, evidence.before)
		current, profileErr := missingClientProfile(state.platform, client, target.Path, policyFiles)
		if err != nil || profileErr != nil || !reflect.DeepEqual(actual, evidence) || current != profile {
			return ErrResourceReceipt
		}
		return nil
	}
	return native.finishPreview(ctx, random)
}

func beginMissingResourceDirectory(ctx context.Context, state *PrivateState, kind ResourceKind, client Client, clock func() time.Time) (*missingResourceDirectoryState, error) {
	if ctx == nil || ctx.Err() != nil || state == nil || state.platform.OS != "darwin" || clock == nil {
		return nil, ErrSetupApproval
	}
	created := clock()
	before, err := state.Load()
	if err != nil || !timestamp(created) || created.Before(before.Installation.UpdatedAt) {
		return nil, ErrResourceReceipt
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, err
	}
	journal, err := store.Load()
	if err != nil || unresolvedUninstallJournal(journal.Journal) || journal.Journal.effectCount()+2 > MaxFileEffects || created.Before(journal.Journal.UpdatedAt) {
		return nil, ErrResourceReceipt
	}
	state.mu.Lock()
	pair, pairStamp, pairErr := readInitialPublication(state.directory, state.platform)
	state.mu.Unlock()
	if pairErr != nil || pair.Phase != EffectCommitted || pair.PreparedRuntime == nil || pair.PreparedInstallation == nil || len(pair.History) >= MaxPrivatePairHistory ||
		pair.Runtime != before.Runtime || !reflect.DeepEqual(pair.Installation, before.Installation) || created.Before(pair.UpdatedAt) {
		return nil, ErrResourceReceipt
	}
	var resource OwnedResource
	for _, owned := range before.Installation.Resources {
		if owned.Kind == kind && owned.Client == client {
			resource = owned
		}
	}
	source := ResourceRepairSource{Before: PrivatePairBefore{Runtime: before.Runtime, Installation: before.Installation,
		RuntimeProof: pair.PreparedRuntime.Proof, InstallationProof: pair.PreparedInstallation.Proof}, Resource: resource}
	if !source.valid(kind, client, resource.Stamp.Path, before.Runtime.Generation) {
		return nil, ErrResourceReceipt
	}
	enrollment, err := readManifestEnrollment(state)
	if err != nil || enrollment.ClosedAt != nil || created.Before(enrollment.UpdatedAt) {
		return nil, ErrEnrollment
	}
	preview := MissingResourceDirectoryPreview{Version: ModelVersion, Scope: "missing-owned-resource-parent-directory-only", InstallationID: before.Runtime.InstallationID,
		Generation: before.Runtime.Generation, Kind: kind, Client: client, ResourcePath: resource.Stamp.Path, CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}
	return &missingResourceDirectoryState{state: state, before: before, pair: pair, pairStamp: pairStamp, source: source, journal: journal, enrollment: enrollment, preview: preview, clock: clock, observedAt: created}, nil
}

func (native *missingResourceDirectoryState) finishPreview(ctx context.Context, random io.Reader) (*MissingResourceDirectorySession, MissingResourceDirectoryPreview, string, error) {
	parent, directory, err := native.read()
	if err != nil || directory.Exists || !parent.Exists || !parent.valid() || parent.Mode&0o200 == 0 {
		return nil, MissingResourceDirectoryPreview{}, "", ErrUnsafePath
	}
	native.parent, native.directory = parent, directory
	id, err := NewIdentity(random)
	if err != nil {
		return nil, MissingResourceDirectoryPreview{}, "", err
	}
	effectID, err := newClientAdditionEffectID(random)
	if err != nil || uninstallJournalIDs(native.journal.Journal)[effectID] {
		return nil, MissingResourceDirectoryPreview{}, "", ErrResourceReceipt
	}
	native.preview.PlanID, native.effectID = id, effectID
	if native.guard(ctx) != nil {
		return nil, MissingResourceDirectoryPreview{}, "", ErrResourceReceipt
	}
	probe := native.appendIntent(native.preview.CreatedAt)
	raw, err := json.Marshal(probe)
	if err != nil || len(raw)+1024 > MaxDocumentBytes {
		return nil, MissingResourceDirectoryPreview{}, "", ErrResourceReceipt
	}
	raw, _ = json.Marshal(native.preview)
	native.digest = contentDigest(raw)
	return &MissingResourceDirectorySession{native: native}, native.preview, native.digest, nil
}

func (native *missingResourceDirectoryState) consent(ctx context.Context) error {
	now := native.clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.observedAt = now
	return nil
}
func (native *missingResourceDirectoryState) guard(ctx context.Context) error {
	if native.consent(ctx) != nil {
		return ErrSetupApproval
	}
	before, err := native.state.Load()
	store, storeErr := NewPrivateFileEffectJournal(native.state)
	if err != nil || storeErr != nil || !reflect.DeepEqual(before, native.before) {
		return ErrResourceReceipt
	}
	native.state.mu.Lock()
	pair, pairStamp, pairErr := readInitialPublication(native.state.directory, native.state.platform)
	native.state.mu.Unlock()
	if pairErr != nil || pairStamp != native.pairStamp || !reflect.DeepEqual(pair, native.pair) {
		return ErrResourceReceipt
	}
	journal, err := store.Load()
	enrollment, enrollmentErr := readManifestEnrollment(native.state)
	parent, directory, directoryErr := native.read()
	if err != nil || enrollmentErr != nil || directoryErr != nil || !reflect.DeepEqual(journal, native.journal) || !reflect.DeepEqual(enrollment, native.enrollment) ||
		parent != native.parent || directory != native.directory || native.nativeCheck(ctx) != nil {
		return ErrResourceReceipt
	}
	return native.consent(ctx)
}
func (native *missingResourceDirectoryState) appendIntent(now time.Time) FileEffectJournal {
	next := native.journal.Journal
	next.Generation, next.Sequence, next.UpdatedAt = native.before.Runtime.Generation, next.Sequence+1, now
	if native.preview.Kind == ResourceService {
		missing := DirectoryProof{}
		next.Services = append(append([]ServiceEffect(nil), next.Services...), ServiceEffect{ID: native.effectID, Generation: native.before.Runtime.Generation,
			RuntimeSHA256: native.before.Installation.RuntimeSHA256, Origin: native.before.Runtime.Origin, Agent: native.agent, Action: ServiceDirectory,
			BeforeDirectory: &missing, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now})
	} else {
		next.Directories = append(append([]ClientDirectoryEffect(nil), next.Directories...), ClientDirectoryEffect{ID: native.effectID, Generation: native.before.Runtime.Generation,
			RuntimeSHA256: native.before.Installation.RuntimeSHA256, Client: native.preview.Client, ConfigPath: native.preview.ResourcePath,
			Path: native.preview.Path, Parent: native.parent, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now})
	}
	return next
}

func RepairApprovedMissingResourceDirectory(ctx context.Context, state *PrivateState, session *MissingResourceDirectorySession, choice SetupApplyChoice) (result MissingResourceDirectoryResult, resultErr error) {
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
	if native.guard(ctx) != nil {
		return result, ErrResourceReceipt
	}
	ctx, cancel := context.WithTimeout(ctx, native.preview.ExpiresAt.Sub(native.clock()))
	defer cancel()
	checkpoint := func(point string) error {
		if native.checkpoint != nil && native.checkpoint(point) != nil {
			return ErrStateDurability
		}
		return native.guard(ctx)
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	_, err = native.prepare(clientDirectoryCheckpoints{
		Intent: func(parent DirectoryProof) error {
			if parent != native.parent || checkpoint("before-intent") != nil {
				return ErrResourceReceipt
			}
			now := native.clock()
			if native.consent(ctx) != nil {
				return ErrSetupApproval
			}
			next := native.appendIntent(now)
			result.DirectoryPending = true
			published, err := store.Publish(&native.journal, next)
			if err != nil {
				return err
			}
			native.journal = published
			return checkpoint("intent")
		},
		Check: func() error { return checkpoint("before-mkdir") },
		Commit: func(after DirectoryProof) error {
			if !after.Exists || !after.valid() || after.Mode != 0o700 {
				return ErrResourceReceipt
			}
			native.directory = after
			if checkpoint("native-created") != nil {
				return ErrResourceReceipt
			}
			next := native.journal.Journal
			next.Sequence++
			next.UpdatedAt = native.clock()
			if native.preview.Kind == ResourceService {
				next.Services = append([]ServiceEffect(nil), next.Services...)
				index := len(next.Services) - 1
				next.Services[index].AfterDirectory, next.Services[index].Phase, next.Services[index].UpdatedAt = &after, EffectCommitted, next.UpdatedAt
			} else {
				next.Directories = append([]ClientDirectoryEffect(nil), next.Directories...)
				index := len(next.Directories) - 1
				next.Directories[index].After, next.Directories[index].Phase, next.Directories[index].UpdatedAt = &after, EffectCommitted, next.UpdatedAt
			}
			published, err := store.Publish(&native.journal, next)
			if err != nil {
				return err
			}
			native.journal = published
			result.DirectoryCommitted, result.DirectoryPending = true, false
			return checkpoint("committed")
		},
	})
	if err != nil {
		return result, ErrClientDirectoryOutcome
	}
	return result, nil
}
