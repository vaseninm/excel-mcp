package setup

import (
	"context"
	"errors"
	"path"
	"reflect"
	"strings"
	"time"
)

var ErrClientDirectoryOutcome = errors.New("client directory creation outcome needs reconciliation; do not retry blindly")

// Only metadata of the existing anchor, never directory contents or ownership
// of an existing shared profile. It is captured by read-only discovery.
type clientDirectoryAnchor struct {
	Path     string
	Identity string
	Mode     uint32
	Group    uint32
}

type ClientDirectoryEffect struct {
	ID            string          `json:"id"`
	Generation    uint64          `json:"generation"`
	RuntimeSHA256 string          `json:"runtime_sha256"`
	Client        Client          `json:"client"`
	ConfigPath    string          `json:"config_path"`
	Path          string          `json:"path"`
	Parent        DirectoryProof  `json:"parent"`
	After         *DirectoryProof `json:"after,omitempty"`
	Phase         EffectPhase     `json:"phase"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

func clientDirectoryPath(target ClientTarget, directory string) bool {
	return target.Validate() == nil && absolutePath(directory) && directory != "/" &&
		(directory == path.Dir(target.Path) || strings.HasPrefix(path.Dir(target.Path), directory+"/"))
}

func (effect ClientDirectoryEffect) Validate() error {
	if !effectIdentity(effect.ID) || effect.Generation == 0 || !digest(effect.RuntimeSHA256) ||
		!clientDirectoryPath(ClientTarget{Client: effect.Client, Path: effect.ConfigPath}, effect.Path) ||
		!effect.Parent.Exists || !effect.Parent.valid() || effect.Parent.Mode&0o200 == 0 ||
		!timestamp(effect.CreatedAt) || !timestamp(effect.UpdatedAt) || effect.UpdatedAt.Before(effect.CreatedAt) {
		return ErrInvalidModel
	}
	if effect.After != nil && (!effect.After.Exists || !effect.After.valid() || effect.After.Mode != 0o700) {
		return ErrInvalidModel
	}
	switch effect.Phase {
	case EffectCommitted:
		if effect.After == nil {
			return ErrInvalidModel
		}
	case EffectIntent, EffectNotApplied, EffectUnknown:
		if effect.After != nil {
			return ErrInvalidModel
		}
	case EffectConflict:
	default:
		return ErrInvalidModel
	}
	return nil
}

func pendingClientDirectory(effect ClientDirectoryEffect) bool {
	return effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict
}

func validClientDirectoryAdvance(old, current ClientDirectoryEffect) bool {
	if old.Validate() != nil || current.Validate() != nil || current.UpdatedAt.Before(old.UpdatedAt) || old.Phase == EffectNotApplied {
		return false
	}
	a, b := old, current
	a.Phase, b.Phase, a.After, b.After = "", "", nil, nil
	a.UpdatedAt, b.UpdatedAt = old.CreatedAt, old.CreatedAt
	return reflect.DeepEqual(a, b) && !(old.Phase != EffectIntent && current.Phase == EffectIntent) &&
		(old.After == nil || reflect.DeepEqual(old.After, current.After) && (current.Phase == EffectCommitted || current.Phase == EffectConflict)) &&
		!(old.After == nil && current.After != nil && current.Phase != EffectCommitted)
}

func clientDirectoryEffectsBound(journal FileEffectJournal, runtime RuntimeConfig, history map[uint64]string) bool {
	for _, effect := range journal.Directories {
		expected, ok := effectRuntimeDigest(runtime, effect.Generation, history)
		if !ok || expected != effect.RuntimeSHA256 {
			return false
		}
	}
	return true
}

type clientDirectoryCheckpoints struct {
	Intent func(DirectoryProof) error
	Check  func() error // Revalidate consent/cancellation after durable intent, before mkdir.
	Commit func(DirectoryProof) error
}

// Retains the installation lock, records intent before mkdir and exact receipt
// after fsync. No chmod, removal, adoption or automatic replay occurs here.
func applyJournalledClientDirectory(ctx context.Context, files *LocalClientFiles, store *PrivateFileEffectJournal, runtime RuntimeConfig,
	target ClientTarget, directory, id string, clock func() time.Time, revalidate func() error) (ClientDirectoryEffect, error) {
	var effect ClientDirectoryEffect
	if ctx == nil || ctx.Err() != nil || files == nil || store == nil || clock == nil || revalidate == nil || !effectIdentity(id) || !clientDirectoryPath(target, directory) {
		return effect, ErrInvalidModel
	}
	runtimeHash, valid := effectRuntimeDigest(runtime, runtime.Generation)
	if !valid {
		return effect, ErrInvalidModel
	}
	var receipt *FileEffectJournalSnapshot
	_, err := files.prepareClientDirectory(target, directory, clientDirectoryCheckpoints{
		Check: func() error {
			if ctx.Err() != nil {
				return ErrSetupApproval
			}
			return revalidate()
		},
		Intent: func(parent DirectoryProof) error {
			if ctx.Err() != nil || revalidate() != nil {
				return ErrSetupApproval
			}
			now := clock()
			effect = ClientDirectoryEffect{ID: id, Generation: runtime.Generation, RuntimeSHA256: runtimeHash, Client: target.Client, ConfigPath: target.Path, Path: directory, Parent: parent, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
			loaded, err := store.Load()
			var before *FileEffectJournalSnapshot
			next := FileEffectJournal{Version: ModelVersion, InstallationID: runtime.InstallationID, Generation: runtime.Generation, Sequence: 1, UpdatedAt: now, Effects: []FileEffect{}, Directories: []ClientDirectoryEffect{effect}}
			if err == nil {
				before = &loaded
				next = loaded.Journal
				next.Generation, next.Sequence, next.UpdatedAt = runtime.Generation, next.Sequence+1, now
				next.Directories = append(append([]ClientDirectoryEffect(nil), next.Directories...), effect)
			} else if !errors.Is(err, ErrStateMissing) {
				return err
			}
			published, err := store.Publish(before, next)
			if err == nil {
				receipt = &published
			}
			return err
		},
		Commit: func(after DirectoryProof) error {
			if receipt == nil {
				return ErrClientDirectoryOutcome
			}
			next := receipt.Journal
			next.Sequence++
			next.UpdatedAt = clock()
			next.Directories = append([]ClientDirectoryEffect(nil), next.Directories...)
			index := len(next.Directories) - 1
			next.Directories[index].After, next.Directories[index].Phase, next.Directories[index].UpdatedAt = &after, EffectCommitted, next.UpdatedAt
			published, err := store.Publish(receipt, next)
			if err == nil {
				receipt, effect = &published, next.Directories[index]
			}
			return err
		},
	})
	return effect, err
}

// Classification only. Missing before receipt => not-applied; an existing
// directory without its exact commit receipt remains unknown. Never remove it
// or adopt matching mode, and never interpret classification as mkdir consent.
func ReconcileJournalledClientDirectory(files *LocalClientFiles, store *PrivateFileEffectJournal, id string, now time.Time) (FileEffectJournalSnapshot, FileEffectDecision, error) {
	if files == nil || store == nil || !effectIdentity(id) || !timestamp(now) {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, ErrInvalidModel
	}
	loaded, err := store.Load()
	if err != nil {
		return loaded, FileEffectDecision{}, err
	}
	index := -1
	for i, effect := range loaded.Journal.Directories {
		if effect.ID == id {
			index = i
		}
	}
	if index < 0 {
		return loaded, FileEffectDecision{}, ErrInvalidModel
	}
	effect := loaded.Journal.Directories[index]
	for _, later := range loaded.Journal.Directories[index+1:] {
		if later.Path == effect.Path {
			return loaded, FileEffectDecision{}, ErrStateConflict
		}
	}
	parent, current, err := files.readClientDirectory(ClientTarget{Client: effect.Client, Path: effect.ConfigPath}, effect.Path)
	if err != nil {
		return loaded, FileEffectDecision{}, err
	}
	decision := FileEffectDecision{Phase: EffectConflict}
	if parent == effect.Parent {
		if effect.After != nil {
			if current == *effect.After {
				decision.Phase = EffectCommitted
			}
		} else if !current.Exists {
			decision.Phase, decision.RetrySafe = EffectNotApplied, true
		} else {
			decision.Phase = EffectUnknown
		}
	}
	if decision.Phase == effect.Phase {
		return loaded, decision, nil
	}
	if effect.Phase == EffectNotApplied {
		return loaded, decision, ErrStateConflict
	}
	next := loaded.Journal
	next.Generation, err = store.currentGeneration()
	if err != nil {
		return loaded, decision, err
	}
	next.Sequence++
	next.UpdatedAt = now
	next.Directories = append([]ClientDirectoryEffect(nil), next.Directories...)
	next.Directories[index].Phase, next.Directories[index].UpdatedAt = decision.Phase, now
	published, err := store.Publish(&loaded, next)
	return published, decision, err
}
