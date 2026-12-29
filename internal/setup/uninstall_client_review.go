package setup

import (
	"context"
	"encoding/json"
	"path"
	"reflect"
	"slices"
)

// Only metadata crosses a future uninstall preview. Neither these states nor
// a JSON round-trip grants removal authority. The native before-images and
// reconstructed subtree proofs remain private in the read-only review.
type UninstallClientItem struct {
	Client Client `json:"client"`
	Path   string `json:"path"`
	State  string `json:"state"`
}

type UninstallClientReview struct {
	items      []UninstallClientItem
	snapshot   Snapshot
	journal    FileEffectJournalSnapshot
	candidates []uninstallClientCandidate
	derived    bool
}

type uninstallClientCandidate struct {
	resource OwnedResource
	before   ClientFileSnapshot
	owned    OwnedClientEntry
	edit     ClientEdit
}

func (UninstallClientReview) String() string                      { return "uninstall client review [INTERNAL]" }
func (UninstallClientReview) GoString() string                    { return "uninstall client review [INTERNAL]" }
func (review UninstallClientReview) MarshalJSON() ([]byte, error) { return json.Marshal(review.items) }
func (review UninstallClientReview) Items() []UninstallClientItem { return slices.Clone(review.items) }

// ObserveUninstallClients has no write, cleanup, service, trust, auth or recovery
// capability. It derives every target from protected installation ownership,
// not from checkbox deselection, environment overrides or supplied JSON paths.
// Missing/edited/unsafe resources are visible, never restored or adopted.
func ObserveUninstallClients(ctx context.Context, state *PrivateState) (UninstallClientReview, error) {
	var review UninstallClientReview
	if ctx == nil || ctx.Err() != nil || state == nil {
		return review, ErrInvalidModel
	}
	before, err := state.Load()
	if err != nil {
		return review, err
	}
	resources := []OwnedResource{}
	for _, resource := range before.Installation.Resources {
		if resource.Kind == ResourceClient {
			resources = append(resources, resource)
		}
	}
	review.items, review.snapshot = []UninstallClientItem{}, before
	if len(resources) == 0 {
		review.derived = true
		return review, nil
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return review, err
	}
	loaded, err := store.Load()
	if err != nil {
		return review, err
	}
	if unresolvedUninstallJournal(loaded.Journal) {
		return review, ErrResourceReceipt
	}
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		return review, err
	}
	review.journal = loaded
	for _, resource := range resources {
		if ctx.Err() != nil {
			return UninstallClientReview{}, ErrSetupApproval
		}
		item := UninstallClientItem{Client: resource.Client, Path: resource.Stamp.Path, State: "review-required"}
		owned, err := deriveRecordedClientEntry(state, before, loaded.Journal, backups, resource)
		if err != nil {
			review.items = append(review.items, item)
			continue
		}
		target := ClientTarget{Client: resource.Client, Path: resource.Stamp.Path}
		files, err := NewLocalClientFiles(state.platform.UserID, []ClientTarget{target})
		if err != nil {
			review.items = append(review.items, item)
			continue
		}
		current, err := files.Read(target)
		if err != nil {
			review.items = append(review.items, item)
			continue
		}
		if !current.Exists {
			item.State = "file-missing"
		} else {
			_, present, err := discoveryEntry(resource.Client, current.Data)
			if err != nil {
				review.items = append(review.items, item)
				continue
			}
			if !present {
				item.State = "entry-missing"
			} else {
				edit, err := uninstallClientEdit(current.Data, before.Runtime, state.platform, target, &owned, true)
				if err != nil {
					review.items = append(review.items, item)
					continue
				}
				item.State = "owned-entry"
				review.candidates = append(review.candidates, uninstallClientCandidate{resource: resource, before: current, owned: owned, edit: edit})
			}
		}
		check, err := files.Read(target)
		if err != nil || !sameClientFile(current, check) {
			return UninstallClientReview{}, ErrClientFileConflict
		}
		review.items = append(review.items, item)
	}
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, before) {
		return UninstallClientReview{}, ErrStateConflict
	}
	head, err := store.Load()
	if err != nil || !reflect.DeepEqual(head, loaded) {
		return UninstallClientReview{}, ErrStateConflict
	}
	review.derived = true
	return review, nil
}

// A historical prepared/committed receipt must match the protected resource
// stamp. Rebuild its exact after-image from the verified private before-image
// using the pure adapter, then require the recorded whole-file digest. Thus an
// unchanged managed subtree can be proved despite later unrelated user edits,
// without accepting a matching manual command as ownership or restoring bytes.
func deriveRecordedClientEntry(state *PrivateState, snapshot Snapshot, journal FileEffectJournal, backups *PrivateClientBackups, resource OwnedResource) (OwnedClientEntry, error) {
	if resource.Kind != ResourceClient || resource.Validate() != nil || state == nil || backups == nil || journal.InstallationID != snapshot.Runtime.InstallationID {
		return OwnedClientEntry{}, ErrResourceReceipt
	}
	var receipt *FileEffect
	for index := range journal.Effects {
		effect := &journal.Effects[index]
		if effect.Kind == ResourceClient && effect.Client == resource.Client && effect.Path == resource.Stamp.Path && effect.After != nil &&
			effect.After.Identity == resource.Stamp.Identity && effect.After.SHA256 == resource.Stamp.SHA256 {
			if receipt != nil {
				return OwnedClientEntry{}, ErrResourceReceipt
			}
			receipt = effect
		}
	}
	if receipt == nil || receipt.Phase != EffectCommitted || receipt.Backup == nil || receipt.Prepared == nil || receipt.Prepared.Proof != *receipt.After {
		return OwnedClientEntry{}, ErrResourceReceipt
	}
	data, err := backups.readVerifiedSource(*receipt.Backup, receipt.Before)
	if err != nil {
		return OwnedClientEntry{}, ErrResourceReceipt
	}
	var prior *OwnedClientEntry
	sha, present, err := discoveryEntry(resource.Client, data)
	if err != nil {
		return OwnedClientEntry{}, ErrResourceReceipt
	}
	if present {
		prior = &OwnedClientEntry{InstallationID: snapshot.Runtime.InstallationID, Client: resource.Client, EntrySHA256: sha}
	}
	target := ClientTarget{Client: resource.Client, Path: resource.Stamp.Path}
	edit, err := uninstallClientEdit(data, snapshot.Runtime, state.platform, target, prior, false)
	if err != nil || !digest(edit.EntrySHA256) || clientDigest(edit.After) != receipt.Desired.SHA256 || !receipt.Desired.Exists ||
		edit.BeforeExists != receipt.Before.Exists {
		return OwnedClientEntry{}, ErrResourceReceipt
	}
	return OwnedClientEntry{InstallationID: snapshot.Runtime.InstallationID, Client: resource.Client, EntrySHA256: edit.EntrySHA256}, nil
}

func uninstallClientEdit(data []byte, runtime RuntimeConfig, platform Platform, target ClientTarget, owned *OwnedClientEntry, remove bool) (ClientEdit, error) {
	switch target.Client {
	case ClientCodex:
		return EditCodex(data, runtime, owned, remove)
	case ClientClaudeDesktop:
		return EditClaudeDesktop(data, runtime, owned, remove)
	case ClientClaudeCode:
		// The profile is the proven recorded resource, not ambient discovery.
		profile := ClaudeCodeProfile{UserHome: platform.HomeDir, ConfigHome: path.Dir(target.Path), ConfigFile: target.Path, Confirmed: true}
		return EditClaudeCode(data, runtime, profile, owned, remove)
	case ClientGeminiCLI:
		return EditGeminiCLI(data, runtime, owned, remove)
	case ClientAntigravity:
		return EditAntigravity(data, runtime, owned, remove)
	}
	return ClientEdit{}, ErrInvalidModel
}

func unresolvedUninstallJournal(journal FileEffectJournal) bool {
	for _, effect := range journal.Quarantines {
		if pendingOwnedFileQuarantine(effect) {
			return true
		}
	}
	for _, effect := range journal.Effects {
		if effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict {
			return true
		}
	}
	for _, effect := range journal.Services {
		if pendingService(effect) {
			return true
		}
	}
	for _, effect := range journal.Trusts {
		if pendingTrust(effect) {
			return true
		}
	}
	for _, effect := range journal.Directories {
		if pendingClientDirectory(effect) {
			return true
		}
	}
	for _, effect := range journal.ManifestDirectories {
		if pendingManifestDirectory(effect) {
			return true
		}
	}
	return false
}
