package setup

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"slices"
	"sync"
	"time"
)

// This is a client-only workflow phase, not completion of uninstall. The
// enclosing uninstall workflow still owns bootstrap revocation, graceful
// service handling and separately approved trust removal. It has no recovery
// erase, process execution, directory removal or whole-config restore ability.
type UninstallClientRemovalPreview struct {
	Version        int                   `json:"version"`
	Scope          string                `json:"scope"`
	PlanID         string                `json:"plan_id"`
	InstallationID string                `json:"installation_id"`
	Generation     uint64                `json:"generation"`
	CreatedAt      time.Time             `json:"created_at"`
	ExpiresAt      time.Time             `json:"expires_at"`
	Items          []UninstallClientItem `json:"items"`
}

type UninstallClientRemovalResult struct {
	Removed          []Client              `json:"removed_clients"`
	Retained         []UninstallClientItem `json:"retained_items"`
	Pending          bool                  `json:"effect_pending"`
	OwnershipPending bool                  `json:"ownership_pending"`
	Cancelled        bool                  `json:"cancelled"`
}

type UninstallClientRemovalSession struct{ native *uninstallClientRemovalState }
type uninstallClientRemovalState struct {
	mu              sync.Mutex
	state           *PrivateState
	review          UninstallClientReview
	preview         UninstallClientRemovalPreview
	digest          string
	consumed        bool
	repairOnly      bool
	repairEffectIDs []string
	// A fixture-only fault boundary, never part of a JSON request.
	checkpoint func(string) error
}

func (UninstallClientRemovalSession) String() string   { return "uninstall client session [INTERNAL]" }
func (UninstallClientRemovalSession) GoString() string { return "uninstall client session [INTERNAL]" }
func (UninstallClientRemovalSession) MarshalJSON() ([]byte, error) {
	return []byte(`"uninstall client session [INTERNAL]"`), nil
}

// The owner receives metadata only and must approve this exact preview. The
// original lifetime starts before discovery/entropy, never at approval or retry.
// The caller retains the installation lock for this native phase.
func BeginUninstallClientRemoval(ctx context.Context, state *PrivateState, clock func() time.Time, random io.Reader) (*UninstallClientRemovalSession, UninstallClientRemovalPreview, string, error) {
	var preview UninstallClientRemovalPreview
	if ctx == nil || ctx.Err() != nil || state == nil || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	if !timestamp(created) {
		return nil, preview, "", ErrSetupApproval
	}
	review, err := ObserveUninstallClients(ctx, state)
	if err != nil || created.Before(review.snapshot.Installation.UpdatedAt) || review.journal.Journal.Sequence != 0 && created.Before(review.journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = UninstallClientRemovalPreview{Version: ModelVersion, Scope: "client-entries-only", PlanID: id,
		InstallationID: review.snapshot.Runtime.InstallationID, Generation: review.snapshot.Runtime.Generation,
		CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute), Items: review.Items()}
	now := clock()
	fresh, err := ObserveUninstallClients(ctx, state)
	if err != nil || !reflect.DeepEqual(fresh, review) || !timestamp(now) || now.Before(created) || !now.Before(preview.ExpiresAt) || ctx.Err() != nil {
		return nil, UninstallClientRemovalPreview{}, "", ErrSetupApproval
	}
	raw, _ := json.Marshal(preview)
	native := &uninstallClientRemovalState{state: state, review: review, preview: preview, digest: contentDigest(raw)}
	preview.Items = slices.Clone(preview.Items)
	return &UninstallClientRemovalSession{native: native}, preview, native.digest, nil
}

// A choice is only correlation within the native owner session. Neither a
// public preview, matching command nor unmarshalled JSON constructs the session.
// Every attempt consumes it, including failure; uncertain effects need explicit
// reconciliation, not another invocation of the old approval.
func ApplyApprovedUninstallClients(ctx context.Context, state *PrivateState, session *UninstallClientRemovalSession, choice SetupApplyChoice, clock func() time.Time, random io.Reader) (UninstallClientRemovalResult, error) {
	result := UninstallClientRemovalResult{Removed: []Client{}, Retained: []UninstallClientItem{}}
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
	if native.repairOnly {
		return result, ErrSetupApproval
	}
	if choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest || ctx.Err() != nil {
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
	if consent() != nil {
		return result, ErrSetupApproval
	}
	fresh, err := ObserveUninstallClients(ctx, state)
	if err != nil || !reflect.DeepEqual(fresh, native.review) {
		return result, ErrClientFileConflict
	}
	for _, item := range native.review.items {
		if item.State != "owned-entry" {
			result.Retained = append(result.Retained, item)
		}
	}
	if len(native.review.candidates) == 0 {
		return result, consent() // Missing/edited targets are not recreated or forgotten.
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		return result, err
	}
	if native.review.journal.Journal.effectCount()+len(native.review.candidates) > MaxFileEffects {
		return result, ErrClientBackupFull
	}
	targets := []ClientTarget{}
	expected := map[Client]ClientFileSnapshot{}
	for _, candidate := range native.review.candidates {
		targets = append(targets, candidate.before.Target)
		expected[candidate.resource.Client] = candidate.before
	}
	files, err := NewLocalClientFiles(state.platform.UserID, targets)
	if err != nil {
		return result, err
	}
	guard := func() error {
		if err := consent(); err != nil {
			return err
		}
		current, err := state.Load()
		if err != nil || !reflect.DeepEqual(current, native.review.snapshot) {
			return ErrStateConflict
		}
		for _, candidate := range native.review.candidates {
			owned, err := deriveRecordedClientEntry(state, current, native.review.journal.Journal, backups, candidate.resource)
			if err != nil || owned != candidate.owned {
				return ErrResourceReceipt
			}
			actual, err := files.Read(candidate.before.Target)
			if err != nil || !sameClientFile(actual, expected[candidate.resource.Client]) {
				return ErrClientFileConflict
			}
		}
		return consent()
	}
	// Allocate every effect ID before any effect and revalidate afterwards.
	// ID collisions across all typed namespaces fail without a private backup
	// or external write; slow/cancelled entropy cannot extend owner consent.
	ids := make([]string, len(targets))
	seen := uninstallJournalIDs(native.review.journal.Journal)
	for index := range ids {
		ids[index], err = newClientAdditionEffectID(random)
		if err != nil || seen[ids[index]] {
			return result, ErrResourceReceipt
		}
		seen[ids[index]] = true
		if err := guard(); err != nil {
			return result, err
		}
	}
	guardedStore := &uninstallClientJournalGuard{store: store, guard: guard, expected: native.review.journal}
	guardedFiles := &uninstallClientFilesGuard{files: files, guard: guard, expected: expected, written: map[Client]bool{}, checkpoint: native.checkpoint}
	for index, candidate := range native.review.candidates {
		if err := guard(); err != nil {
			return result, err
		}
		// A failed durable publication can lose its acknowledgement. Conservatively
		// retain a reconciliation requirement even if it returned no new receipt.
		result.Pending = true
		publication, err := ApplyJournalledClientEdit(guardedFiles, backups, guardedStore, native.review.snapshot.Runtime, candidate.before, candidate.edit, ids[index], clock)
		if guardedFiles.written[candidate.resource.Client] {
			result.Removed = append(result.Removed, candidate.resource.Client)
			result.OwnershipPending = true
		}
		if publication.Journal != nil && publication.Journal.Journal.Effects[len(publication.Journal.Journal.Effects)-1].Phase == EffectCommitted {
			result.Pending = false
		}
		if err != nil {
			return result, err // No rollback, replay, adopted result or removal claim.
		}
	}
	if err := guard(); err != nil {
		return result, err
	}
	if native.checkpoint != nil {
		if err := native.checkpoint("before-ownership"); err != nil {
			return result, err
		}
	}
	// Private-pair checkpoints run with state.mu held. Check consent and live
	// client proofs there, but never reacquire state/journal/backup locks.
	publicationGuard := func(point string) error {
		if native.checkpoint != nil {
			if err := native.checkpoint("ownership:" + point); err != nil {
				return err
			}
		}
		if err := consent(); err != nil {
			return err
		}
		for _, candidate := range native.review.candidates {
			actual, err := files.Read(candidate.before.Target)
			if err != nil || !sameClientFile(actual, expected[candidate.resource.Client]) {
				return ErrClientFileConflict
			}
		}
		return consent()
	}
	if err := forgetRemovedClientResources(ctx, state, native.review, guardedStore, backups, files, ids, guard, publicationGuard, clock); err != nil {
		return result, err
	}
	result.OwnershipPending = false
	return result, nil
}

type uninstallClientJournalGuard struct {
	store    ClientEffectJournalAccess
	guard    func() error
	expected FileEffectJournalSnapshot
}

func (store *uninstallClientJournalGuard) Load() (FileEffectJournalSnapshot, error) {
	if err := store.guard(); err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	loaded, err := store.store.Load()
	if err != nil || !reflect.DeepEqual(loaded, store.expected) {
		return FileEffectJournalSnapshot{}, ErrStateConflict
	}
	return loaded, nil
}
func (store *uninstallClientJournalGuard) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	if err := store.guard(); err != nil {
		return FileEffectJournalSnapshot{}, err
	}
	if before == nil || !reflect.DeepEqual(*before, store.expected) {
		return FileEffectJournalSnapshot{}, ErrStateConflict
	}
	loaded, err := store.store.Publish(before, next)
	if err == nil {
		store.expected = loaded
	}
	return loaded, err
}

type uninstallClientFilesGuard struct {
	files      *LocalClientFiles
	guard      func() error
	expected   map[Client]ClientFileSnapshot
	written    map[Client]bool
	checkpoint func(string) error
}

func (files *uninstallClientFilesGuard) Read(target ClientTarget) (ClientFileSnapshot, error) {
	if err := files.guard(); err != nil {
		return ClientFileSnapshot{}, err
	}
	return files.files.Read(target)
}
func (files *uninstallClientFilesGuard) Publish(before ClientFileSnapshot, data []byte) (ClientFileSnapshot, error) {
	return files.PublishCheckpoint(before, data, nil)
}
func (files *uninstallClientFilesGuard) PublishCheckpoint(before ClientFileSnapshot, data []byte, checkpoint ClientFileCheckpoint) (ClientFileSnapshot, error) {
	if err := files.guard(); err != nil {
		return ClientFileSnapshot{}, err
	}
	after, err := files.files.PublishCheckpoint(before, data, func(prepared ClientPreparedFile) error {
		if files.checkpoint != nil {
			if err := files.checkpoint("before-file-publish"); err != nil {
				return err
			}
		}
		if err := files.guard(); err != nil {
			return err
		}
		if checkpoint != nil {
			if err := checkpoint(prepared); err != nil {
				return err
			}
		}
		return files.guard()
	})
	if err == nil {
		files.expected[before.Target.Client] = after
		files.written[before.Target.Client] = true
		if files.checkpoint != nil {
			err = files.checkpoint("after-file-publish")
		}
	}
	return after, err
}

func uninstallJournalIDs(journal FileEffectJournal) map[string]bool {
	seen := map[string]bool{}
	for _, effect := range journal.Effects {
		seen[effect.ID] = true
	}
	for _, effect := range journal.Services {
		seen[effect.ID] = true
	}
	for _, effect := range journal.Trusts {
		seen[effect.ID] = true
	}
	for _, effect := range journal.Directories {
		seen[effect.ID] = true
	}
	for _, effect := range journal.ManifestDirectories {
		seen[effect.ID] = true
	}
	for _, effect := range journal.Quarantines {
		seen[effect.ID] = true
	}
	return seen
}

// Forget only the ownership of precisely proven removed subtrees. The user
// config remains an ordinary file, never an owned resource to unlink. An
// interrupted private pair leaves the completed external receipts for repair.
func forgetRemovedClientResources(ctx context.Context, state *PrivateState, review UninstallClientReview, store ClientEffectJournalAccess, backups *PrivateClientBackups, files *LocalClientFiles, ids []string, guard func() error, publicationGuard func(string) error, clock func() time.Time) error {
	if len(ids) != len(review.candidates) || guard() != nil {
		return ErrResourceReceipt
	}
	loaded, err := store.Load()
	if err != nil || unresolvedUninstallJournal(loaded.Journal) {
		return ErrResourceReceipt
	}
	removed := map[OwnedResource]bool{}
	for index, candidate := range review.candidates {
		var receipt *FileEffect
		for i := range loaded.Journal.Effects {
			if loaded.Journal.Effects[i].ID == ids[index] {
				receipt = &loaded.Journal.Effects[i]
				for _, later := range loaded.Journal.Effects[i+1:] {
					if later.Path == receipt.Path {
						return ErrResourceReceipt
					}
				}
			}
		}
		before, err := ClientFileProof(candidate.before)
		if err != nil || receipt == nil || receipt.Kind != ResourceClient || receipt.Client != candidate.resource.Client || receipt.Path != candidate.resource.Stamp.Path ||
			receipt.Phase != EffectCommitted || receipt.Prepared == nil || receipt.After == nil || receipt.Prepared.Proof != *receipt.After ||
			receipt.Before != before || receipt.Desired.SHA256 != clientDigest(candidate.edit.After) || receipt.Backup == nil || backups.Verify(*receipt.Backup, before) != nil {
			return ErrResourceReceipt
		}
		actual, err := files.Read(candidate.before.Target)
		if err != nil {
			return ErrResourceReceipt
		}
		proof, err := ClientFileProof(actual)
		if err != nil || proof != *receipt.After {
			return ErrResourceReceipt
		}
		_, present, err := discoveryEntry(candidate.resource.Client, actual.Data)
		if err != nil || present {
			return ErrResourceReceipt
		}
		removed[candidate.resource] = true
	}
	installation := review.snapshot.Installation
	installation.Resources = []OwnedResource{}
	for _, resource := range review.snapshot.Installation.Resources {
		if !removed[resource] {
			installation.Resources = append(installation.Resources, resource)
		}
	}
	if len(review.snapshot.Installation.Resources)-len(installation.Resources) != len(ids) || review.snapshot.Runtime.Generation == ^uint64(0) {
		return ErrResourceReceipt
	}
	current, err := store.Load()
	if err != nil || !reflect.DeepEqual(current, loaded) || guard() != nil || ctx.Err() != nil {
		return ErrResourceReceipt
	}
	runtime := review.snapshot.Runtime
	runtime.Generation++
	installation.Generation, installation.UpdatedAt = runtime.Generation, clock()
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	if guard() != nil {
		return ErrSetupApproval
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	_, err = state.publishJournalledWithCheckpoint(review.snapshot, runtime, installation, installation.UpdatedAt, publicationGuard)
	return err
}
