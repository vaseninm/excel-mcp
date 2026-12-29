//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"reflect"
	"time"
)

// This continuation has no invitation issuer or native file writer. Approval
// authorizes only private ownership of the exact committed repair inode.
type MissingManifestOwnershipSession struct{ native *missingManifestRepairState }

func (MissingManifestOwnershipSession) String() string {
	return "repaired manifest ownership session [INTERNAL]"
}
func (session MissingManifestOwnershipSession) GoString() string { return session.String() }
func (session MissingManifestOwnershipSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *MissingManifestOwnershipSession) Close() error {
	if session == nil {
		return nil
	}
	return (&MissingManifestRepairSession{native: session.native}).Close()
}

func BeginMissingManifestOwnership(ctx context.Context, environment DiscoveryEnvironment) (session *MissingManifestOwnershipSession,
	preview MissingManifestRepairPreview, previewDigest string, resultErr error) {
	if ctx == nil || ctx.Err() != nil || environment.Platform.OS != "darwin" {
		return nil, preview, "", ErrSetupApproval
	}
	if environment.Clock == nil {
		environment.Clock = func() time.Time { return time.Now().UTC() }
	}
	created := environment.Clock()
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
	if err != nil || unresolvedUninstallJournal(journal.Journal) || len(journal.Journal.Effects) == 0 || created.Before(journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	effect := journal.Journal.Effects[len(journal.Journal.Effects)-1]
	if effect.Kind != ResourceManifest || effect.Path != files.Target().Path || effect.Repair == nil || effect.Phase != EffectCommitted ||
		effect.Prepared == nil || effect.After == nil || effect.Prepared.Proof != *effect.After {
		return nil, preview, "", ErrResourceReceipt
	}
	found := false
	for _, resource := range before.Installation.Resources {
		found = found || resource == effect.Repair.Resource
	}
	if !found {
		return nil, preview, "", ErrResourceReceipt
	}
	state.mu.Lock()
	pair, _, pairErr := readInitialPublication(state.directory, state.platform)
	state.mu.Unlock()
	if pairErr != nil || pair.Phase != EffectCommitted || len(pair.History) >= MaxPrivatePairHistory || created.Before(pair.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	prior := journal.Journal
	prior.Effects = prior.Effects[:len(prior.Effects)-1]
	revision, err := missingManifestRevision(prior, *effect.Repair)
	if err != nil {
		return nil, preview, "", err
	}
	actual, err := files.Read(files.Target())
	actualRevision, _, parseErr := parseOwnedManifest(files.Target(), actual.XML)
	if err != nil || actual.Proof != *effect.After || parseErr != nil || actualRevision != revision {
		return nil, preview, "", ErrResourceReceipt
	}
	directory, err := files.ReadDirectory()
	if err != nil || !directory.Exists || !directory.valid() {
		return nil, preview, "", ErrResourceReceipt
	}
	enrollment, err := readManifestEnrollment(state)
	if err != nil || enrollment.ClosedAt != nil || created.Before(enrollment.UpdatedAt) {
		return nil, preview, "", ErrEnrollment
	}
	id, err := NewIdentity(environment.Random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = MissingManifestRepairPreview{Version: ModelVersion, Scope: "committed-repaired-manifest-ownership-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, ManifestPath: files.Target().Path,
		Origin: before.Runtime.Origin, Revision: revision, CreatedAt: created, ExpiresAt: created.Add(MaxInvitationLifetime), PreserveActiveCredentials: true}
	native := &missingManifestRepairState{environment: environment, before: before, directory: directory, enrollment: enrollment,
		journal: journal, source: *effect.Repair, preview: preview, effectID: effect.ID, observedAt: created}
	if native.guard(ctx, state, *effect.After, true) != nil {
		return nil, MissingManifestRepairPreview{}, "", ErrResourceReceipt
	}
	raw, _ := json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &MissingManifestOwnershipSession{native: native}, preview, native.digest, nil
}

func (session *MissingManifestOwnershipSession) Apply(ctx context.Context, choice SetupApplyChoice) (result MissingManifestRepairResult, resultErr error) {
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
	state, err := OpenPrivateState(native.environment.Platform, native.environment.StateBackend, false)
	if err != nil {
		return result, ErrResourceReceipt
	}
	defer func() {
		if state.Close() != nil {
			resultErr = ErrResourceReceipt
		}
	}()
	effect := native.journal.Journal.Effects[len(native.journal.Journal.Effects)-1]
	if effect.After == nil || !reflect.DeepEqual(effect.Repair, &native.source) || native.guard(ctx, state, *effect.After, true) != nil {
		return result, ErrResourceReceipt
	}
	result.FileCommitted, result.OwnershipPending = true, true
	after, err := finishMissingManifestOwnership(ctx, state, native, *effect.After)
	if err != nil {
		return result, err
	}
	result.Snapshot, result.OwnershipPending = after, false
	return result, nil
}
