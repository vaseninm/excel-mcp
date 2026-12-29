package setup

import (
	"context"
	"errors"
	"path"
	"reflect"
	"strings"
	"time"
)

// Typed creation of only Excel's final WEF directory. Existing Office parent
// directories are read-only prerequisites, never created/owned/cleaned here.
type ManifestDirectoryEffect struct {
	ID             string          `json:"id"`
	InstallationID string          `json:"installation_id"`
	Generation     uint64          `json:"generation"`
	RuntimeSHA256  string          `json:"runtime_sha256"`
	Origin         string          `json:"origin"`
	Path           string          `json:"path"`
	Parent         DirectoryProof  `json:"parent"`
	After          *DirectoryProof `json:"after,omitempty"`
	Phase          EffectPhase     `json:"phase"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

func (effect ManifestDirectoryEffect) Validate() error {
	if !effectIdentity(effect.ID) || !identity(effect.InstallationID) || effect.Generation == 0 || !digest(effect.RuntimeSHA256) || !validServiceOrigin(effect.Origin) ||
		!absolutePath(effect.Path) || !strings.HasSuffix(effect.Path, "/Library/Containers/com.microsoft.Excel/Data/Documents/wef") ||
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

func pendingManifestDirectory(effect ManifestDirectoryEffect) bool {
	return effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict
}

func validManifestDirectoryAdvance(old, current ManifestDirectoryEffect) bool {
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

func manifestDirectoryEffectsBound(journal FileEffectJournal, runtime RuntimeConfig, platform Platform, history map[uint64]string) bool {
	target, err := ManagedManifest(runtime, platform)
	if err != nil {
		return false
	}
	for _, effect := range journal.ManifestDirectories {
		expected, ok := effectRuntimeDigest(runtime, effect.Generation, history)
		if !ok || effect.RuntimeSHA256 != expected || effect.InstallationID != runtime.InstallationID || effect.Origin != runtime.Origin || effect.Path != path.Dir(target.Path) {
			return false
		}
	}
	return true
}

// Caller holds the installation lock and revalidates the actual owner consent.
// Unknown mkdir is never adopted from mode/name and never automatically retried.
func prepareJournalledManifestDirectory(ctx context.Context, state *PrivateState, files *LocalManifestFiles, id string, clock func() time.Time, revalidate func() error) (ManifestDirectoryEffect, error) {
	var effect ManifestDirectoryEffect
	if ctx == nil || ctx.Err() != nil || state == nil || files == nil || !effectIdentity(id) || clock == nil || revalidate == nil {
		return effect, ErrInvalidModel
	}
	snapshot, err := state.Load()
	if err != nil {
		return effect, err
	}
	target, err := ManagedManifest(snapshot.Runtime, state.platform)
	if err != nil || target != files.Target() {
		return effect, ErrManifestConflict
	}
	parent, before, err := files.readDirectoryEvidence()
	if err != nil || before.Exists {
		return effect, err // A healthy shared directory creates no receipt/ownership.
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return effect, err
	}
	var receipt *FileEffectJournalSnapshot
	_, err = files.PrepareDirectoryCheckpoint(ManifestDirectoryCheckpoints{
		Intent: func(actual DirectoryProof) error {
			if actual != before || ctx.Err() != nil || revalidate() != nil {
				return ErrSetupApproval
			}
			freshParent, freshBefore, err := files.readDirectoryEvidence()
			if err != nil || freshParent != parent || freshBefore != before {
				return ErrManifestConflict
			}
			now := clock()
			effect = ManifestDirectoryEffect{ID: id, InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation,
				RuntimeSHA256: snapshot.Installation.RuntimeSHA256, Origin: snapshot.Runtime.Origin, Path: path.Dir(target.Path), Parent: parent,
				Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
			loaded, err := store.Load()
			var previous *FileEffectJournalSnapshot
			next := FileEffectJournal{Version: ModelVersion, InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation,
				Sequence: 1, UpdatedAt: now, Effects: []FileEffect{}, ManifestDirectories: []ManifestDirectoryEffect{effect}}
			if err == nil {
				previous = &loaded
				next = loaded.Journal
				next.Generation, next.Sequence, next.UpdatedAt = snapshot.Runtime.Generation, next.Sequence+1, now
				next.ManifestDirectories = append(append([]ManifestDirectoryEffect(nil), next.ManifestDirectories...), effect)
			} else if !errors.Is(err, ErrStateMissing) {
				return err
			}
			published, err := store.Publish(previous, next)
			if err != nil {
				return err
			}
			receipt = &published
			return nil
		},
		Check: func() error {
			freshParent, current, err := files.readDirectoryEvidence()
			if ctx.Err() != nil || revalidate() != nil || err != nil || freshParent != parent || current != before {
				return ErrSetupApproval
			}
			return nil
		},
		Commit: func(after DirectoryProof) error {
			if receipt == nil || ctx.Err() != nil || revalidate() != nil {
				return ErrManifestOutcome
			}
			next := receipt.Journal
			next.Sequence++
			next.UpdatedAt = clock()
			next.ManifestDirectories = append([]ManifestDirectoryEffect(nil), next.ManifestDirectories...)
			index := len(next.ManifestDirectories) - 1
			next.ManifestDirectories[index].After, next.ManifestDirectories[index].Phase, next.ManifestDirectories[index].UpdatedAt = &after, EffectCommitted, next.UpdatedAt
			published, err := store.Publish(receipt, next)
			if err == nil {
				receipt, effect = &published, next.ManifestDirectories[index]
			}
			return err
		},
	})
	return effect, err
}

// Observation-only classification after the original writer has stopped. It
// cannot mkdir/delete or transform matching mode into ownership or replay.
func ReconcileJournalledManifestDirectory(state *PrivateState, files *LocalManifestFiles, id string, now time.Time) (FileEffectJournalSnapshot, FileEffectDecision, error) {
	if state == nil || files == nil || !effectIdentity(id) || !timestamp(now) {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, ErrInvalidModel
	}
	snapshot, err := state.Load()
	if err != nil {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, err
	}
	target, err := ManagedManifest(snapshot.Runtime, state.platform)
	if err != nil || target != files.Target() {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, ErrManifestConflict
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, err
	}
	loaded, err := store.Load()
	if err != nil {
		return loaded, FileEffectDecision{}, err
	}
	index := -1
	for i, effect := range loaded.Journal.ManifestDirectories {
		if effect.ID == id {
			index = i
		}
	}
	if index < 0 {
		return loaded, FileEffectDecision{}, ErrInvalidModel
	}
	effect := loaded.Journal.ManifestDirectories[index]
	if now.Before(effect.UpdatedAt) || now.Before(loaded.Journal.UpdatedAt) {
		return loaded, FileEffectDecision{}, ErrInvalidModel
	}
	for _, later := range loaded.Journal.ManifestDirectories[index+1:] {
		if later.Path == effect.Path {
			return loaded, FileEffectDecision{}, ErrStateConflict
		}
	}
	parent, current, err := files.readDirectoryEvidence()
	if err != nil {
		return loaded, FileEffectDecision{}, ErrManifestConflict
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
	next.Generation, next.Sequence, next.UpdatedAt = snapshot.Runtime.Generation, next.Sequence+1, now
	next.ManifestDirectories = append([]ManifestDirectoryEffect(nil), next.ManifestDirectories...)
	next.ManifestDirectories[index].Phase, next.ManifestDirectories[index].UpdatedAt = decision.Phase, now
	published, err := store.Publish(&loaded, next)
	return published, decision, err
}
