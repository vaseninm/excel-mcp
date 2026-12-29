package setup

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"slices"
	"time"
)

type UninstallClientRepairResult struct {
	Confirmed        []Client              `json:"confirmed_removals"`
	Retained         []UninstallClientItem `json:"retained_items"`
	OwnershipPending bool                  `json:"ownership_pending"`
	Cancelled        bool                  `json:"cancelled"`
}

// This separate owner-approved repair phase can only complete private ownership
// metadata for an already committed, exact client-removal receipt. It has no
// client file writer, backup writer, directory cleanup, service or trust effect.
// Pending/lost external receipts must be classified explicitly first.
func BeginUninstallClientOwnershipRepair(ctx context.Context, state *PrivateState, clock func() time.Time, random io.Reader) (*UninstallClientRemovalSession, UninstallClientRemovalPreview, string, error) {
	var preview UninstallClientRemovalPreview
	if ctx == nil || ctx.Err() != nil || state == nil || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	if !timestamp(created) {
		return nil, preview, "", ErrSetupApproval
	}
	review, ids, err := observeUninstallClientOwnershipRepair(ctx, state)
	if err != nil || created.Before(review.snapshot.Installation.UpdatedAt) || review.journal.Journal.Sequence != 0 && created.Before(review.journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = UninstallClientRemovalPreview{Version: ModelVersion, Scope: "client-removal-receipts-only", PlanID: id,
		InstallationID: review.snapshot.Runtime.InstallationID, Generation: review.snapshot.Runtime.Generation,
		CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute), Items: review.Items()}
	now := clock()
	fresh, freshIDs, err := observeUninstallClientOwnershipRepair(ctx, state)
	if err != nil || !reflect.DeepEqual(fresh, review) || !slices.Equal(ids, freshIDs) || ctx.Err() != nil || !timestamp(now) || now.Before(created) || !now.Before(preview.ExpiresAt) {
		return nil, UninstallClientRemovalPreview{}, "", ErrSetupApproval
	}
	raw, _ := json.Marshal(preview)
	native := &uninstallClientRemovalState{state: state, review: review, preview: preview, digest: contentDigest(raw), repairOnly: true, repairEffectIDs: slices.Clone(ids)}
	preview.Items = slices.Clone(preview.Items)
	return &UninstallClientRemovalSession{native: native}, preview, native.digest, nil
}

func RepairApprovedUninstallClientOwnership(ctx context.Context, state *PrivateState, session *UninstallClientRemovalSession, choice SetupApplyChoice, clock func() time.Time) (UninstallClientRepairResult, error) {
	result := UninstallClientRepairResult{Confirmed: []Client{}, Retained: []UninstallClientItem{}}
	if session == nil || session.native == nil || state == nil || clock == nil || ctx == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.state != state {
		return result, ErrSetupApproval
	}
	native.consumed = true
	if !native.repairOnly || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest || ctx.Err() != nil {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	last := native.preview.CreatedAt
	consent := func() error {
		now := clock()
		if ctx.Err() != nil || !timestamp(now) || now.Before(last) || !now.Before(native.preview.ExpiresAt) {
			return ErrSetupApproval
		}
		last = now
		return nil
	}
	guard := func() error {
		if err := consent(); err != nil {
			return err
		}
		fresh, ids, err := observeUninstallClientOwnershipRepair(ctx, state)
		if err != nil || !reflect.DeepEqual(fresh, native.review) || !slices.Equal(ids, native.repairEffectIDs) {
			return ErrResourceReceipt
		}
		return consent()
	}
	if err := guard(); err != nil {
		return result, err
	}
	for _, item := range native.review.items {
		if item.State != "removal-receipt" {
			result.Retained = append(result.Retained, item)
		}
	}
	if len(native.review.candidates) == 0 {
		return result, consent()
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		return result, err
	}
	targets := []ClientTarget{}
	expected := map[Client]ClientFileSnapshot{}
	for _, candidate := range native.review.candidates {
		targets = append(targets, candidate.before.Target)
	}
	files, err := NewLocalClientFiles(state.platform.UserID, targets)
	if err != nil {
		return result, err
	}
	for _, target := range targets {
		actual, err := files.Read(target)
		if err != nil {
			return result, ErrResourceReceipt
		}
		expected[target.Client] = actual
	}
	// With the private-pair lock held, avoid recursively reading state/journal.
	// The native pair publisher performs its own exact before/prepared CAS.
	publicationGuard := func(point string) error {
		if native.checkpoint != nil {
			if err := native.checkpoint("ownership:" + point); err != nil {
				return err
			}
		}
		if err := consent(); err != nil {
			return err
		}
		for _, target := range targets {
			actual, err := files.Read(target)
			if err != nil || !sameClientFile(actual, expected[target.Client]) {
				return ErrClientFileConflict
			}
		}
		return consent()
	}
	guarded := &uninstallClientJournalGuard{store: store, guard: guard, expected: native.review.journal}
	result.OwnershipPending = true
	if err := forgetRemovedClientResources(ctx, state, native.review, guarded, backups, files, native.repairEffectIDs, guard, publicationGuard, clock); err != nil {
		return result, err
	}
	result.OwnershipPending = false
	for _, candidate := range native.review.candidates {
		result.Confirmed = append(result.Confirmed, candidate.resource.Client)
	}
	return result, nil
}

// An entry's absence is not proof of a completed setup removal. Reconstruct the
// latest committed removal from its verified before-image and the older exact
// installation-owned entry, then require the complete observed after proof.
// No bytes are restored, no matching manual command adopted, and no current
// unrelated edit is overwritten or used to invent a receipt.
func observeUninstallClientOwnershipRepair(ctx context.Context, state *PrivateState) (UninstallClientReview, []string, error) {
	var review UninstallClientReview
	ids := []string{}
	if ctx == nil || ctx.Err() != nil || state == nil {
		return review, ids, ErrSetupApproval
	}
	before, err := state.Load()
	if err != nil {
		return review, ids, err
	}
	review.snapshot, review.items = before, []UninstallClientItem{}
	resources := []OwnedResource{}
	for _, resource := range before.Installation.Resources {
		if resource.Kind == ResourceClient {
			resources = append(resources, resource)
		}
	}
	if len(resources) == 0 {
		review.derived = true
		return review, ids, nil
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return review, ids, err
	}
	loaded, err := store.Load()
	if err != nil || unresolvedUninstallJournal(loaded.Journal) {
		return review, ids, ErrResourceReceipt
	}
	review.journal = loaded
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		return review, ids, err
	}
	for _, resource := range resources {
		if ctx.Err() != nil {
			return UninstallClientReview{}, nil, ErrSetupApproval
		}
		item := UninstallClientItem{Client: resource.Client, Path: resource.Stamp.Path, State: "review-required"}
		candidate, id, err := provenUninstallClientRemoval(state, before, loaded.Journal, backups, resource)
		if err == nil {
			item.State = "removal-receipt"
			review.candidates = append(review.candidates, candidate)
			ids = append(ids, id)
		}
		review.items = append(review.items, item)
	}
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, before) {
		return UninstallClientReview{}, nil, ErrStateConflict
	}
	head, err := store.Load()
	if err != nil || !reflect.DeepEqual(head, loaded) {
		return UninstallClientReview{}, nil, ErrStateConflict
	}
	review.derived = true
	return review, ids, nil
}

func provenUninstallClientRemoval(state *PrivateState, snapshot Snapshot, journal FileEffectJournal, backups *PrivateClientBackups, resource OwnedResource) (uninstallClientCandidate, string, error) {
	var empty uninstallClientCandidate
	owned, err := deriveRecordedClientEntry(state, snapshot, journal, backups, resource)
	if err != nil {
		return empty, "", ErrResourceReceipt
	}
	var receipt *FileEffect
	for index := range journal.Effects {
		if journal.Effects[index].Path == resource.Stamp.Path {
			receipt = &journal.Effects[index]
		}
	}
	if receipt == nil || receipt.Kind != ResourceClient || receipt.Client != resource.Client || receipt.Phase != EffectCommitted ||
		receipt.Before.Exists == false || receipt.Backup == nil || receipt.After == nil || receipt.Prepared == nil || receipt.Prepared.Proof != *receipt.After || !receipt.After.Exists {
		return empty, "", ErrResourceReceipt
	}
	data, err := backups.readVerifiedSource(*receipt.Backup, receipt.Before)
	if err != nil {
		return empty, "", ErrResourceReceipt
	}
	target := ClientTarget{Client: resource.Client, Path: resource.Stamp.Path}
	edit, err := uninstallClientEdit(data, snapshot.Runtime, state.platform, target, &owned, true)
	if err != nil || !edit.Changed || clientDigest(edit.After) != receipt.Desired.SHA256 {
		return empty, "", ErrResourceReceipt
	}
	files, err := NewLocalClientFiles(state.platform.UserID, []ClientTarget{target})
	if err != nil {
		return empty, "", ErrResourceReceipt
	}
	current, err := files.Read(target)
	if err != nil {
		return empty, "", ErrResourceReceipt
	}
	proof, err := ClientFileProof(current)
	if err != nil || proof != *receipt.After {
		return empty, "", ErrResourceReceipt
	}
	_, present, err := discoveryEntry(resource.Client, current.Data)
	if err != nil || present {
		return empty, "", ErrResourceReceipt
	}
	source := ClientFileSnapshot{Target: target, Exists: true,
		Stamp: FileStamp{Identity: receipt.Before.Identity, SHA256: receipt.Before.SHA256}, Mode: receipt.Before.Mode, Group: receipt.Before.Group,
		MetadataSHA256: receipt.Before.MetadataSHA256, Data: data}
	return uninstallClientCandidate{resource: resource, before: source, owned: owned, edit: edit}, receipt.ID, nil
}
