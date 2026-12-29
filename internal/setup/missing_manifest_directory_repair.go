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

// Only the final WEF directory is writable. Office container/Documents parents
// remain read-only prerequisites; this capability cannot clean or recreate them.
type MissingManifestDirectoryPreview struct {
	Version        int       `json:"version"`
	Scope          string    `json:"scope"`
	PlanID         string    `json:"plan_id"`
	InstallationID string    `json:"installation_id"`
	Generation     uint64    `json:"generation"`
	Path           string    `json:"path"`
	CreatedAt      time.Time `json:"created_at"`
	ExpiresAt      time.Time `json:"expires_at"`
}
type MissingManifestDirectoryResult struct {
	Cancelled          bool
	DirectoryPending   bool
	DirectoryCommitted bool
}
type MissingManifestDirectorySession struct {
	native *missingManifestDirectoryState
}
type missingManifestDirectoryState struct {
	mu         sync.Mutex
	state      *PrivateState
	before     Snapshot
	files      *LocalManifestFiles
	parent     DirectoryProof
	directory  DirectoryProof
	journal    FileEffectJournalSnapshot
	enrollment EnrollmentDocument
	preview    MissingManifestDirectoryPreview
	digest     string
	effectID   string
	clock      func() time.Time
	observedAt time.Time
	consumed   bool
	checkpoint func(string) error
}

func (MissingManifestDirectorySession) String() string {
	return "missing manifest directory session [INTERNAL]"
}
func (session MissingManifestDirectorySession) GoString() string { return session.String() }
func (session MissingManifestDirectorySession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *MissingManifestDirectorySession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.consumed = true
	}
	return nil
}

func BeginMissingManifestDirectory(ctx context.Context, state *PrivateState, clock func() time.Time, random io.Reader) (*MissingManifestDirectorySession,
	MissingManifestDirectoryPreview, string, error) {
	var preview MissingManifestDirectoryPreview
	if ctx == nil || ctx.Err() != nil || state == nil || state.platform.OS != "darwin" || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	before, err := state.Load()
	if err != nil || !timestamp(created) || created.Before(before.Installation.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	files, err := NewLocalManifestFiles(before.Runtime, state.platform)
	if err != nil {
		return nil, preview, "", err
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, preview, "", err
	}
	journal, err := store.Load()
	// Reserve both mkdir and the subsequent manifest repair, not just this one
	// receipt. This scope still never issues an invitation or writes the file.
	if err != nil || unresolvedUninstallJournal(journal.Journal) || journal.Journal.effectCount()+2 > MaxFileEffects || created.Before(journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	state.mu.Lock()
	pair, _, pairErr := readInitialPublication(state.directory, state.platform)
	state.mu.Unlock()
	if pairErr != nil || pair.Phase != EffectCommitted || pair.PreparedRuntime == nil || pair.PreparedInstallation == nil || len(pair.History) >= MaxPrivatePairHistory ||
		pair.Runtime != before.Runtime || !reflect.DeepEqual(pair.Installation, before.Installation) || created.Before(pair.UpdatedAt) {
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
	if _, err := missingManifestRevision(journal.Journal, source); err != nil {
		return nil, preview, "", err
	}
	parent, directory, err := files.readDirectoryEvidence()
	if err != nil || directory.Exists || !parent.Exists || !parent.valid() || parent.Mode&0o200 == 0 {
		return nil, preview, "", ErrManifestUnavailable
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
	preview = MissingManifestDirectoryPreview{Version: ModelVersion, Scope: "missing-manifest-parent-directory-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, Path: path.Dir(files.Target().Path), CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}
	native := &missingManifestDirectoryState{state: state, before: before, files: files, parent: parent, directory: directory,
		journal: journal, enrollment: enrollment, preview: preview, effectID: effectID, clock: clock, observedAt: created}
	if native.guard(ctx) != nil {
		return nil, MissingManifestDirectoryPreview{}, "", ErrResourceReceipt
	}
	probe := journal.Journal
	probe.ManifestDirectories = append(append([]ManifestDirectoryEffect(nil), probe.ManifestDirectories...), native.intent(created))
	raw, err := json.Marshal(probe)
	if err != nil || len(raw)+1024 > MaxDocumentBytes {
		return nil, MissingManifestDirectoryPreview{}, "", ErrResourceReceipt
	}
	raw, _ = json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &MissingManifestDirectorySession{native: native}, preview, native.digest, nil
}

func (native *missingManifestDirectoryState) intent(now time.Time) ManifestDirectoryEffect {
	return ManifestDirectoryEffect{ID: native.effectID, InstallationID: native.before.Runtime.InstallationID, Generation: native.before.Runtime.Generation,
		RuntimeSHA256: native.before.Installation.RuntimeSHA256, Origin: native.before.Runtime.Origin, Path: native.preview.Path, Parent: native.parent,
		Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
}
func (native *missingManifestDirectoryState) consent(ctx context.Context) error {
	now := native.clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.observedAt = now
	return nil
}
func (native *missingManifestDirectoryState) guard(ctx context.Context) error {
	if native.consent(ctx) != nil {
		return ErrSetupApproval
	}
	before, err := native.state.Load()
	store, storeErr := NewPrivateFileEffectJournal(native.state)
	if err != nil || storeErr != nil || !reflect.DeepEqual(before, native.before) {
		return ErrResourceReceipt
	}
	journal, err := store.Load()
	enrollment, enrollmentErr := readManifestEnrollment(native.state)
	parent, directory, directoryErr := native.files.readDirectoryEvidence()
	if err != nil || enrollmentErr != nil || directoryErr != nil || !reflect.DeepEqual(journal, native.journal) || !reflect.DeepEqual(enrollment, native.enrollment) ||
		parent != native.parent || directory != native.directory {
		return ErrResourceReceipt
	}
	return native.consent(ctx)
}

func RepairApprovedMissingManifestDirectory(ctx context.Context, state *PrivateState, session *MissingManifestDirectorySession,
	choice SetupApplyChoice) (result MissingManifestDirectoryResult, resultErr error) {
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
	_, err = native.files.PrepareDirectoryCheckpoint(ManifestDirectoryCheckpoints{
		Intent: func(before DirectoryProof) error {
			if before != native.directory || checkpoint("before-intent") != nil {
				return ErrResourceReceipt
			}
			now := native.clock()
			if native.consent(ctx) != nil {
				return ErrSetupApproval
			}
			next := native.journal.Journal
			next.Generation, next.Sequence, next.UpdatedAt = native.before.Runtime.Generation, next.Sequence+1, now
			next.ManifestDirectories = append(append([]ManifestDirectoryEffect(nil), next.ManifestDirectories...), native.intent(now))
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
			if !after.Exists || after.Mode != 0o700 || !after.valid() {
				return ErrResourceReceipt
			}
			native.directory = after
			if checkpoint("native-created") != nil {
				return ErrResourceReceipt
			}
			next := native.journal.Journal
			next.Sequence++
			next.UpdatedAt = native.clock()
			next.ManifestDirectories = append([]ManifestDirectoryEffect(nil), next.ManifestDirectories...)
			index := len(next.ManifestDirectories) - 1
			next.ManifestDirectories[index].After, next.ManifestDirectories[index].Phase, next.ManifestDirectories[index].UpdatedAt = &after, EffectCommitted, next.UpdatedAt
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
		return result, ErrManifestOutcome
	}
	return result, nil
}
