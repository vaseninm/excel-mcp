package setup

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"time"
)

var ErrResourceReceipt = errors.New("setup resource receipt is incomplete or changed; reconcile before continuing")

// Internal locally selected capabilities, not JSON targets or write authority.
// This boundary publishes only private ownership metadata; it never rewrites a
// target, replays its effect, starts/stops a job or changes native trust.
type ResourceFileEvidence struct {
	Clients  ClientFileAccess
	Backups  VerifiedClientBackups
	Manifest *LocalManifestFiles
	Service  *LocalLaunchAgentFiles
}

type provenResource struct {
	resource OwnedResource
	before   ResourceStamp
}

// PublishCommittedFileResources closes the gap between an external durable
// receipt and private resource ownership. The caller retains the installation
// lock and has locally derived the approved effects. Each latest receipt must
// have an exact prepared native identity AND a fresh matching target proof.
// A hash/command match without that receipt never adopts a manual resource.
func PublishCommittedFileResources(ctx context.Context, state *PrivateState, before Snapshot, ids []string, evidence ResourceFileEvidence, now time.Time) (Snapshot, error) {
	store, loaded, err := resourceOwnershipJournal(ctx, state, before, ids, now)
	if err != nil {
		return Snapshot{}, err
	}
	resources := make([]provenResource, 0, len(ids))
	for _, id := range ids {
		if ctx.Err() != nil {
			return Snapshot{}, ErrResourceReceipt
		}
		var receipt *FileEffect
		var service *ServiceEffect
		for index := range loaded.Journal.Effects {
			if loaded.Journal.Effects[index].ID == id {
				receipt = &loaded.Journal.Effects[index]
				for _, later := range loaded.Journal.Effects[index+1:] {
					if later.Path == receipt.Path {
						return Snapshot{}, ErrResourceReceipt
					}
				}
			}
		}
		for index := range loaded.Journal.Services {
			if loaded.Journal.Services[index].ID == id {
				service = &loaded.Journal.Services[index]
				for _, later := range loaded.Journal.Services[index+1:] {
					if later.Action == ServiceFile && later.Agent.Path == service.Agent.Path {
						return Snapshot{}, ErrResourceReceipt
					}
				}
			}
		}
		var resource OwnedResource
		var prior, desired FileProof
		if receipt != nil {
			if receipt.Phase != EffectCommitted || receipt.After == nil || !receipt.After.Exists || receipt.Prepared == nil || receipt.Prepared.Proof != *receipt.After {
				return Snapshot{}, ErrResourceReceipt
			}
			prior, desired = receipt.Before, *receipt.After
			resource.Kind, resource.Client = receipt.Kind, receipt.Client
			var actual FileProof
			switch receipt.Kind {
			case ResourceClient:
				if evidence.Clients == nil || evidence.Backups == nil || receipt.Backup == nil || evidence.Backups.Verify(*receipt.Backup, receipt.Before) != nil {
					return Snapshot{}, ErrResourceReceipt
				}
				file, err := evidence.Clients.Read(ClientTarget{Client: receipt.Client, Path: receipt.Path})
				if err != nil {
					return Snapshot{}, ErrResourceReceipt
				}
				actual, err = ClientFileProof(file)
				if err != nil {
					return Snapshot{}, ErrResourceReceipt
				}
			case ResourceManifest:
				if evidence.Manifest == nil || evidence.Manifest.Target().Path != receipt.Path {
					return Snapshot{}, ErrResourceReceipt
				}
				file, err := evidence.Manifest.Read(evidence.Manifest.Target())
				if err != nil {
					return Snapshot{}, ErrResourceReceipt
				}
				actual = file.Proof
			default:
				return Snapshot{}, ErrResourceReceipt
			}
			if actual != desired {
				return Snapshot{}, ErrResourceReceipt
			}
			resource.Stamp.Path = receipt.Path
		} else if service != nil {
			if service.Action != ServiceFile || service.Phase != EffectCommitted || service.BeforeFile == nil || service.AfterFile == nil || service.Prepared == nil || service.Prepared.Proof != *service.AfterFile || evidence.Service == nil || evidence.Service.Agent() != service.Agent {
				return Snapshot{}, ErrResourceReceipt
			}
			file, err := evidence.Service.Read(service.Agent)
			if err != nil || file.Proof != *service.AfterFile {
				return Snapshot{}, ErrResourceReceipt
			}
			resource.Kind, resource.Stamp.Path = ResourceService, service.Agent.Path
			prior, desired = *service.BeforeFile, *service.AfterFile
		} else {
			return Snapshot{}, ErrResourceReceipt
		}
		resource.Stamp.Identity, resource.Stamp.SHA256 = desired.Identity, desired.SHA256
		previous := ResourceStamp{}
		if prior.Exists {
			previous = ResourceStamp{Path: resource.Stamp.Path, Identity: prior.Identity, SHA256: prior.SHA256}
		}
		resources = append(resources, provenResource{resource: resource, before: previous})
	}
	return publishProvenResources(ctx, state, before, store, loaded, resources, now)
}

// Trust ownership requires the exact committed target/receipt plus fresh native
// narrow-SSL observation. Import, current desired settings or an unowned no-op
// cannot substitute for a durable receipt. No authorisation/write occurs here.
func PublishCommittedTrustResource(ctx context.Context, state *PrivateState, before Snapshot, id string, adapter TrustEffectAdapter, now time.Time) (Snapshot, error) {
	store, loaded, err := resourceOwnershipJournal(ctx, state, before, []string{id}, now)
	if err != nil || adapter == nil {
		return Snapshot{}, ErrResourceReceipt
	}
	for index, effect := range loaded.Journal.Trusts {
		if effect.ID != id {
			continue
		}
		if effect.Phase != EffectCommitted || effect.After == nil {
			return Snapshot{}, ErrResourceReceipt
		}
		for _, later := range loaded.Journal.Trusts[index+1:] {
			if later.Target.Certificate.Path == effect.Target.Certificate.Path {
				return Snapshot{}, ErrResourceReceipt
			}
		}
		target, err := LoadManagedTrustTarget(state.platform, nil, before, now)
		if err != nil || target != effect.Target || adapter.Target() != target {
			return Snapshot{}, ErrResourceReceipt
		}
		var current TrustProof
		if observer, ok := adapter.(interface {
			observeTrustOwnership(context.Context, *PrivateState) (TrustProof, error)
		}); ok {
			current, err = observer.observeTrustOwnership(ctx, state)
		} else {
			current, err = adapter.Observe(ctx)
		}
		if err != nil || current != *effect.After || !current.NarrowSSL || ctx.Err() != nil {
			return Snapshot{}, ErrResourceReceipt
		}
		resource := OwnedResource{Kind: ResourceTrust, Stamp: ResourceStamp{Path: target.Certificate.Path, Identity: current.RecordIdentity, SHA256: current.RecordSHA256}}
		return publishProvenResources(ctx, state, before, store, loaded, []provenResource{{resource: resource}}, now)
	}
	return Snapshot{}, ErrResourceReceipt
}

func resourceOwnershipJournal(ctx context.Context, state *PrivateState, before Snapshot, ids []string, now time.Time) (*PrivateFileEffectJournal, FileEffectJournalSnapshot, error) {
	if ctx == nil || ctx.Err() != nil || state == nil || len(ids) == 0 || len(ids) > maxResources || !timestamp(now) || now.Before(before.Installation.UpdatedAt) {
		return nil, FileEffectJournalSnapshot{}, ErrInvalidModel
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !effectIdentity(id) || seen[id] {
			return nil, FileEffectJournalSnapshot{}, ErrInvalidModel
		}
		seen[id] = true
	}
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, before) {
		return nil, FileEffectJournalSnapshot{}, ErrStateConflict
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, FileEffectJournalSnapshot{}, err
	}
	loaded, err := store.Load()
	if err != nil || now.Before(loaded.Journal.UpdatedAt) {
		return nil, FileEffectJournalSnapshot{}, ErrResourceReceipt
	}
	return store, loaded, nil
}

func publishProvenResources(ctx context.Context, state *PrivateState, before Snapshot, store *PrivateFileEffectJournal, journal FileEffectJournalSnapshot, receipts []provenResource, now time.Time) (Snapshot, error) {
	installation := before.Installation
	installation.Resources = append([]OwnedResource(nil), installation.Resources...)
	changed, seen := false, map[string]bool{}
	for _, receipt := range receipts {
		resource := receipt.resource
		if resource.Validate() != nil {
			return Snapshot{}, ErrResourceReceipt
		}
		key := string(resource.Kind) + ":" + string(resource.Client)
		if seen[key] {
			return Snapshot{}, ErrResourceReceipt
		}
		seen[key] = true
		found := false
		for index, old := range installation.Resources {
			if old.Kind != resource.Kind || old.Client != resource.Client {
				continue
			}
			found = true
			if old == resource {
				break // Fresh evidence was still checked before this healthy no-op.
			}
			if old.Stamp != receipt.before {
				return Snapshot{}, ErrResourceReceipt
			}
			installation.Resources[index], changed = resource, true
		}
		if !found {
			installation.Resources = append(installation.Resources, resource)
			changed = true
		}
	}
	current, err := store.Load()
	if err != nil || !reflect.DeepEqual(current, journal) || ctx.Err() != nil {
		return Snapshot{}, ErrResourceReceipt
	}
	if !changed {
		return before, nil
	}
	runtime := before.Runtime
	if runtime.Generation == ^uint64(0) {
		return Snapshot{}, ErrResourceReceipt
	}
	runtime.Generation++
	installation.Generation, installation.UpdatedAt = runtime.Generation, now
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	// A failed private pair publication keeps native effect/backup receipts.
	// Explicit recovery classifies that pair; this function never replays it.
	return state.PublishJournalled(before, runtime, installation, now)
}
