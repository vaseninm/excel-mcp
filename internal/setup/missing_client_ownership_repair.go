//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"io"
	"path"
	"reflect"
	"time"
)

// No file, backup or invitation publisher is present in this fresh capability.
type MissingClientOwnershipSession struct{ native *missingClientRepairState }

func (MissingClientOwnershipSession) String() string {
	return "repaired client ownership session [INTERNAL]"
}
func (session MissingClientOwnershipSession) GoString() string { return session.String() }
func (session MissingClientOwnershipSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *MissingClientOwnershipSession) Close() error {
	if session == nil {
		return nil
	}
	return (&MissingClientRepairSession{native: session.native}).Close()
}

func BeginMissingClientOwnership(ctx context.Context, state *PrivateState, client Client, policyFiles ReadOnlyFS, clock func() time.Time,
	random io.Reader) (*MissingClientOwnershipSession, MissingClientRepairPreview, string, error) {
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
	if err != nil || unresolvedUninstallJournal(journal.Journal) || len(journal.Journal.Effects) == 0 || created.Before(journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	var effect *FileEffect
	for index := range journal.Journal.Effects {
		if journal.Journal.Effects[index].Kind == ResourceClient && journal.Journal.Effects[index].Client == client {
			effect = &journal.Journal.Effects[index]
		}
	}
	if effect == nil || effect.Repair == nil || effect.Phase != EffectCommitted || effect.Prepared == nil || effect.After == nil || effect.Backup == nil ||
		effect.Prepared.Proof != *effect.After {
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
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		return nil, preview, "", err
	}
	owned, err := deriveRecordedClientEntry(state, before, journal.Journal, backups, effect.Repair.Resource)
	if err != nil {
		return nil, preview, "", err
	}
	var historical *FileEffect
	for index := range journal.Journal.Effects {
		candidate := &journal.Journal.Effects[index]
		if candidate.After != nil && candidate.Kind == ResourceClient && candidate.Client == client &&
			effect.Repair.Resource.Stamp == (ResourceStamp{Path: candidate.Path, Identity: candidate.After.Identity, SHA256: candidate.After.SHA256}) {
			historical = candidate
		}
	}
	if historical == nil || historical.Backup == nil {
		return nil, preview, "", ErrResourceReceipt
	}
	historicalBackup, err := readRepairClientBackupEvidence(state.platform, before.Runtime, *historical.Backup, historical.Before)
	if err != nil {
		return nil, preview, "", err
	}
	committedBackup, err := readRepairClientBackupEvidence(state.platform, before.Runtime, *effect.Backup, effect.Before)
	if err != nil {
		return nil, preview, "", err
	}
	target := ClientTarget{Client: client, Path: effect.Path}
	_, present, err := discoveryEntry(client, committedBackup.data.Data)
	if err != nil || present {
		return nil, preview, "", ErrResourceReceipt
	}
	edit, err := uninstallClientEdit(committedBackup.data.Data, before.Runtime, state.platform, target, nil, false)
	if err != nil || !edit.Changed || edit.EntrySHA256 != owned.EntrySHA256 || clientDigest(edit.After) != effect.Desired.SHA256 {
		return nil, preview, "", ErrResourceReceipt
	}
	files, err := NewLocalClientFiles(state.platform.UserID, []ClientTarget{target})
	if err != nil {
		return nil, preview, "", err
	}
	file, err := files.Read(target)
	proof, proofErr := ClientFileProof(file)
	if err != nil || proofErr != nil || proof != *effect.After || clientDigest(file.Data) != clientDigest(edit.After) {
		return nil, preview, "", ErrResourceReceipt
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
	enrollment, err := readManifestEnrollment(state)
	if err != nil || enrollment.ClosedAt != nil || created.Before(enrollment.UpdatedAt) {
		return nil, preview, "", ErrEnrollment
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = MissingClientRepairPreview{Version: ModelVersion, Scope: "committed-repaired-client-ownership-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, Client: client, Path: target.Path,
		State: "committed-repair-receipt", CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}
	native := &missingClientRepairState{state: state, before: before, files: files, file: file, expected: file, parent: parent, directory: directory,
		backups: backups, owned: owned, historicalBackup: historicalBackup, committedBackup: &committedBackup, edit: edit, policyFiles: policyFiles,
		profile: profile, enrollment: enrollment, journal: journal, source: *effect.Repair, preview: preview, effectID: effect.ID, clock: clock, observedAt: created}
	if native.guard(ctx) != nil {
		return nil, MissingClientRepairPreview{}, "", ErrResourceReceipt
	}
	raw, _ := json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &MissingClientOwnershipSession{native: native}, preview, native.digest, nil
}

func CompleteApprovedMissingClientOwnership(ctx context.Context, state *PrivateState, session *MissingClientOwnershipSession, choice SetupApplyChoice) (result MissingClientRepairResult, resultErr error) {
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
	if native.guard(ctx) != nil {
		return result, ErrResourceReceipt
	}
	ctx, cancel := context.WithTimeout(ctx, native.preview.ExpiresAt.Sub(native.clock()))
	defer cancel()
	var effect *FileEffect
	for index := range native.journal.Journal.Effects {
		if native.journal.Journal.Effects[index].ID == native.effectID {
			effect = &native.journal.Journal.Effects[index]
		}
	}
	if effect == nil || effect.After == nil || !reflect.DeepEqual(effect.Repair, &native.source) {
		return result, ErrResourceReceipt
	}
	result.FileCommitted, result.OwnershipPending = true, true
	after, err := finishMissingClientOwnership(ctx, native, *effect.After)
	if err != nil {
		return result, err
	}
	result.Snapshot, result.OwnershipPending = after, false
	return result, nil
}
