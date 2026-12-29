//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"time"
)

// This fresh native capability has no file publisher. It only records new
// private ownership for a positively committed, still-exact repair receipt.
type MissingLaunchAgentOwnershipSession struct {
	native *missingLaunchAgentRepairState
}

func (MissingLaunchAgentOwnershipSession) String() string {
	return "repaired LaunchAgent ownership session [INTERNAL]"
}
func (session MissingLaunchAgentOwnershipSession) GoString() string { return session.String() }
func (session MissingLaunchAgentOwnershipSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *MissingLaunchAgentOwnershipSession) Close() error {
	if session == nil {
		return nil
	}
	return (&MissingLaunchAgentRepairSession{native: session.native}).Close()
}

func BeginMissingLaunchAgentOwnership(ctx context.Context, state *PrivateState, observer UninstallServiceObserver,
	clock func() time.Time, random io.Reader) (*MissingLaunchAgentOwnershipSession, MissingLaunchAgentRepairPreview, string, error) {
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
	if err != nil || unresolvedUninstallJournal(journal.Journal) || len(journal.Journal.Services) == 0 || created.Before(journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	// Only the exact latest receipt can authorize this single-resource scope.
	// The repair writer appends it as the last service record. A later service
	// effect requires its own workflow; it cannot be skipped here.
	effect := journal.Journal.Services[len(journal.Journal.Services)-1]
	if effect.Action != ServiceFile || effect.Agent != files.Agent() || effect.Repair == nil || effect.Phase != EffectCommitted ||
		effect.Prepared == nil || effect.AfterFile == nil || effect.Prepared.Proof != *effect.AfterFile {
		return nil, preview, "", ErrResourceReceipt
	}
	owned := false
	for _, resource := range before.Installation.Resources {
		owned = owned || resource == effect.Repair.Resource
	}
	if !owned {
		return nil, preview, "", ErrResourceReceipt
	}
	state.mu.Lock()
	pair, _, pairErr := readInitialPublication(state.directory, state.platform)
	state.mu.Unlock()
	if pairErr != nil || pair.Phase != EffectCommitted || len(pair.History) >= MaxPrivatePairHistory || created.Before(pair.UpdatedAt) {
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
	preview = MissingLaunchAgentRepairPreview{Version: ModelVersion, Scope: "committed-repaired-plist-ownership-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, Path: files.Agent().Path,
		CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}
	native := &missingLaunchAgentRepairState{state: state, before: before, files: files, observer: observer, directory: directory,
		enrollment: enrollment, journal: journal, source: *effect.Repair, preview: preview, effectID: effect.ID, clock: clock, observedAt: created}
	if native.guard(ctx, *effect.AfterFile) != nil {
		return nil, MissingLaunchAgentRepairPreview{}, "", ErrResourceReceipt
	}
	raw, _ := json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &MissingLaunchAgentOwnershipSession{native: native}, preview, native.digest, nil
}

func CompleteApprovedMissingLaunchAgentOwnership(ctx context.Context, state *PrivateState, session *MissingLaunchAgentOwnershipSession,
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
	effect := native.journal.Journal.Services[len(native.journal.Journal.Services)-1]
	if effect.AfterFile == nil || !reflect.DeepEqual(effect.Repair, &native.source) || native.guard(ctx, *effect.AfterFile) != nil {
		return result, ErrResourceReceipt
	}
	ctx, cancel := context.WithTimeout(ctx, native.preview.ExpiresAt.Sub(native.clock()))
	defer cancel()
	result.FileCommitted, result.OwnershipPending = true, true
	after, err := finishMissingLaunchAgentOwnership(ctx, native, *effect.AfterFile)
	if err != nil {
		return result, err
	}
	result.Snapshot, result.OwnershipPending = after, false
	return result, nil
}
