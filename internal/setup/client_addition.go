package setup

import (
	"context"
	"errors"
	"io"
	"path"
	"reflect"
	"strings"
	"time"
)

type ClientAdditionResult struct {
	Snapshot            Snapshot
	Changed             []Client
	OwnershipPending    bool     // Written file effects are retained after a later failure.
	PreparedDirectories []string // Completed mkdirs have exact durable receipts; never removed on failure.
	DirectoryPending    bool     // A dispatched mkdir without a commit needs explicit classification.
}

// Additive selected-client phase only. Caller retains the installation lock;
// first install and prerequisite/repair effects belong to the full workflow.
// No TLS, pairing, enrollment, manifest, trust or service capability is present.
// Only the explicitly previewed missing profile components are prepared, one
// typed durable checkpoint at a time. Existing directories are never owned,
// chmodded or removed. Interrupted directory/file effects are never replayed.
func ApplyApprovedAdditionalClients(ctx context.Context, state *PrivateState, approval *ApprovedSetupPreview, clock func() time.Time, random io.Reader) (ClientAdditionResult, error) {
	return applyApprovedAdditionalClients(ctx, state, approval, clock, random, nil)
}

// checkpoint is a private fixture fault boundary, not an IPC effect capability.
func applyApprovedAdditionalClients(ctx context.Context, state *PrivateState, approval *ApprovedSetupPreview, clock func() time.Time, random io.Reader, checkpoint func(string) error) (ClientAdditionResult, error) {
	var result ClientAdditionResult
	if state == nil || clock == nil || approval == nil {
		return result, ErrSetupApproval
	}
	last := approval.approvedAt
	consent := func() error {
		now := clock()
		if now.Before(last) || approval.validate(ctx, state.platform, now) != nil {
			return ErrSetupApproval
		}
		last = now
		return nil
	}
	if consent() != nil {
		return result, ErrSetupApproval
	}
	preview := approval.preview
	if preview.Discovery.snapshot == nil {
		return result, ErrSetupApproval
	}
	for _, effect := range preview.Plan.Effects {
		if effect.Kind != EffectPrivateState && effect.Kind != EffectClient {
			return result, ErrSetupApproval
		}
	}
	before, err := state.Load()
	if err != nil || !reflect.DeepEqual(before, *preview.Discovery.snapshot) {
		return result, ErrStateConflict
	}
	return applyApprovedSelectedClients(ctx, state, before, approval, clock, random, checkpoint, consent)
}

// Shared native client-file phase. Both callers retain the installation lock
// and supply their own original, sealed approval and fresh prerequisite guard.
// This is not an existing-install approval factory or a public plan executor.
func applyApprovedSelectedClients(ctx context.Context, state *PrivateState, before Snapshot, approval *ApprovedSetupPreview, clock func() time.Time, random io.Reader, checkpoint func(string) error, consent func() error) (ClientAdditionResult, error) {
	result := ClientAdditionResult{Snapshot: before}
	preview := approval.preview
	if err := consent(); err != nil {
		return result, err
	}
	if len(preview.Discovery.Clients) == 0 {
		return result, nil // Unchecking never removes existing managed clients.
	}
	targets := make([]ClientTarget, 0, len(preview.Discovery.Clients))
	for _, client := range preview.Discovery.Clients {
		targets = append(targets, ClientTarget{Client: client.Client, Path: client.ConfigPath})
	}
	files, err := NewLocalClientFiles(state.platform.UserID, targets)
	if err != nil {
		return result, err
	}
	// Check every selected before-image before dispatching any file effect.
	// Each publisher additionally repeats native CAS just before its own write.
	for _, client := range preview.Discovery.Clients {
		if err := recheckAdditionProfile(approval, client); err != nil {
			return result, err
		}
		if client.NeedsDirectory {
			if err := recheckAdditionDirectories(client, nil, state.platform.UserID); err != nil {
				return result, err
			}
			continue
		}
		actual, err := files.Read(ClientTarget{Client: client.Client, Path: client.ConfigPath})
		if err != nil || !sameClientFile(actual, client.file) {
			return result, ErrClientFileConflict
		}
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		return result, err
	}
	// Refuse an overfull workflow before the first mkdir/config write. Every
	// unique directory and changed file needs its own retained journal entry.
	newPaths := map[string]bool{}
	for _, client := range preview.Discovery.Clients {
		for _, directory := range client.Directories {
			newPaths[directory] = true
		}
		if preview.edits[client.Client].Changed {
			newPaths[client.ConfigPath] = true
		}
	}
	loaded, loadErr := store.Load()
	if loadErr != nil && !errors.Is(loadErr, ErrStateMissing) {
		return result, loadErr
	}
	for _, effect := range loaded.Journal.Effects {
		if effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict {
			return result, ErrResourceReceipt
		}
	}
	for _, effect := range loaded.Journal.Services {
		if pendingService(effect) {
			return result, ErrResourceReceipt
		}
	}
	for _, effect := range loaded.Journal.Trusts {
		if pendingTrust(effect) {
			return result, ErrResourceReceipt
		}
	}
	for _, effect := range loaded.Journal.Directories {
		if pendingClientDirectory(effect) {
			return result, ErrResourceReceipt
		}
	}
	for _, effect := range loaded.Journal.ManifestDirectories {
		if pendingManifestDirectory(effect) {
			return result, ErrResourceReceipt
		}
	}
	existingCount := loaded.Journal.effectCount()
	if len(newPaths)+existingCount > MaxFileEffects {
		return result, ErrClientBackupFull
	}
	created := map[string]DirectoryProof{}
	for _, client := range preview.Discovery.Clients {
		for _, directory := range client.Directories {
			if consent() != nil {
				return result, ErrSetupApproval
			}
			if err := recheckAdditionProfile(approval, client); err != nil {
				return result, err
			}
			if err := recheckAdditionDirectories(client, created, state.platform.UserID); err != nil {
				return result, err
			}
			target := ClientTarget{Client: client.Client, Path: client.ConfigPath}
			if proof, alreadyCreated := created[directory]; alreadyCreated {
				_, actual, err := files.readClientDirectory(target, directory)
				if err != nil || actual != proof {
					return result, ErrClientFileConflict
				}
				continue
			}
			id, err := newClientAdditionEffectID(random)
			if err != nil {
				return result, err
			}
			effect, err := applyJournalledClientDirectory(ctx, files, store, before.Runtime, target, directory, id, clock, func() error {
				if err := consent(); err != nil {
					return err
				}
				if err := recheckAdditionProfile(approval, client); err != nil {
					return err
				}
				return recheckAdditionDirectories(client, created, state.platform.UserID)
			})
			if effect.Phase == EffectIntent {
				result.DirectoryPending = true
			}
			if err != nil {
				return result, err
			}
			if effect.After == nil || effect.Phase != EffectCommitted {
				return result, ErrClientDirectoryOutcome
			}
			created[directory] = *effect.After
			result.PreparedDirectories = append(result.PreparedDirectories, directory)
		}
	}
	// Directory work may have taken time. Check all selected source files and
	// policies again before the first configuration publication.
	for _, client := range preview.Discovery.Clients {
		if consent() != nil {
			return result, ErrSetupApproval
		}
		if err := recheckAdditionProfile(approval, client); err != nil {
			return result, err
		}
		actual, err := files.Read(ClientTarget{Client: client.Client, Path: client.ConfigPath})
		if err != nil || !sameClientFile(actual, client.file) {
			return result, ErrClientFileConflict
		}
	}
	ids := make([]string, 0, len(targets))
	for _, client := range preview.Discovery.Clients {
		if consent() != nil {
			return result, ErrSetupApproval
		}
		if err := recheckAdditionProfile(approval, client); err != nil {
			return result, err
		}
		if client.NeedsDirectory {
			if err := recheckAdditionDirectories(client, created, state.platform.UserID); err != nil {
				return result, err
			}
		}
		edit := preview.edits[client.Client]
		if !edit.Changed {
			continue
		}
		id, err := newClientAdditionEffectID(random)
		if err != nil {
			return result, err
		}
		// Entropy, backups, staging and durable receipts can take time. Keep
		// consent live across those boundaries, especially after the prepared
		// receipt and immediately before the native target publication.
		guard := func() error {
			if err := consent(); err != nil {
				return err
			}
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, before) {
				return ErrStateConflict
			}
			if err := recheckAdditionProfile(approval, client); err != nil {
				return err
			}
			if client.NeedsDirectory {
				if err := recheckAdditionDirectories(client, created, state.platform.UserID); err != nil {
					return err
				}
			}
			return consent()
		}
		if err := guard(); err != nil {
			return result, err
		}
		guardedFiles := &additionClientFilesGuard{files: files, guard: guard, checkpoint: checkpoint}
		guardedStore := &additionClientJournalGuard{store: store, guard: guard, checkpoint: checkpoint}
		_, err = ApplyJournalledClientEdit(guardedFiles, backups, guardedStore, before.Runtime, client.file, edit, id, clock)
		if guardedFiles.written {
			result.Changed = append(result.Changed, client.Client)
			result.OwnershipPending = true
		}
		if err != nil {
			return result, err // Durable effects are retained, never rolled back/replayed here.
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return result, nil // Healthy reselection doesn't rewrite private metadata.
	}
	if consent() != nil {
		return result, ErrSetupApproval
	}
	result.Snapshot, err = PublishCommittedFileResources(ctx, state, before, ids, ResourceFileEvidence{Clients: files, Backups: backups}, clock())
	if err == nil {
		result.OwnershipPending = false
	} else {
		result.Snapshot = before // The error never fabricates a newly committed pair.
	}
	return result, err
}

func newClientAdditionEffectID(random io.Reader) (string, error) {
	identity, err := NewIdentity(random)
	return "effect-v1." + strings.TrimPrefix(identity, "install-v1."), err
}

func recheckAdditionDirectories(client ClientDiscovery, created map[string]DirectoryProof, userID int) error {
	if !client.NeedsDirectory || len(client.Directories) == 0 || client.file.Exists {
		return ErrClientProfile
	}
	remaining := make([]string, 0, len(client.Directories))
	expectedAnchor := client.directoryAnchor
	for _, directory := range client.Directories {
		if proof, found := created[directory]; found {
			expectedAnchor = clientDirectoryAnchor{Path: directory, Identity: proof.Identity, Mode: proof.Mode, Group: proof.Group}
		} else {
			remaining = append(remaining, directory)
		}
	}
	actual, anchor, err := discoverClientDirectories(LocalReadOnlyFS{}, path.Dir(client.ConfigPath), userID)
	if err != nil || !reflect.DeepEqual(actual, remaining) && !(len(actual) == 0 && len(remaining) == 0) {
		return ErrClientFileConflict
	}
	if len(remaining) != 0 && anchor != expectedAnchor {
		return ErrClientFileConflict
	}
	if len(created) != 0 {
		target := ClientTarget{Client: client.Client, Path: client.ConfigPath}
		files, err := NewLocalClientFiles(userID, []ClientTarget{target})
		if err != nil {
			return err
		}
		for _, directory := range client.Directories {
			if proof, found := created[directory]; found {
				parent, actual, err := files.readClientDirectory(target, directory)
				if err != nil || actual != proof {
					return ErrClientFileConflict
				}
				if directory == client.Directories[0] && (parent.Identity != client.directoryAnchor.Identity || parent.Mode != client.directoryAnchor.Mode || parent.Group != client.directoryAnchor.Group) {
					return ErrClientFileConflict
				}
			}
		}
	}
	return nil
}

func recheckAdditionProfile(approval *ApprovedSetupPreview, client ClientDiscovery) error {
	if googleClient(client.Client) {
		request := approval.preview.discoveryRequest.GeminiCLI
		if client.Client == ClientAntigravity {
			request = approval.preview.discoveryRequest.Antigravity
		}
		profile, err := DiscoverGoogleClientProfile(approval.platform, approval.preview.discoveryFiles, client.Client, request)
		if err != nil {
			return err
		}
		if profile != client.googleProfile || profile.ConfigFile != client.ConfigPath {
			return ErrClientProfile
		}
		return nil
	}
	if client.Client != ClientClaudeCode {
		return nil
	}
	if approval.preview.discoveryFiles == nil {
		return ErrClientProfile
	}
	profile, err := DiscoverClaudeCodeProfile(approval.platform, approval.preview.discoveryFiles, approval.preview.discoveryRequest.ClaudeCode)
	if err != nil {
		return ErrClientProfile
	}
	if profile.ExclusiveManagedMCP {
		return ErrClientRestricted
	}
	if profile != client.profile || profile.ConfigFile != client.ConfigPath {
		return ErrClientProfile
	}
	return nil
}
