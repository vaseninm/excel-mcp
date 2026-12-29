package setup

import (
	"errors"
	"path"
	"reflect"
	"strings"
	"time"
)

var (
	ErrOwnedFileQuarantineConflict = errors.New("owned file changed or quarantine is occupied; retained for review")
	ErrOwnedFileQuarantineOutcome  = errors.New("owned file quarantine outcome is unknown; retain receipts and do not replay")
)

// A quarantine receipt is not deletion or restoration authority. Paths are
// derived from protected installation state; file contents never enter it.
type OwnedFileQuarantineEffect struct {
	ID            string          `json:"id"`
	Generation    uint64          `json:"generation"`
	RuntimeSHA256 string          `json:"runtime_sha256"`
	Kind          ResourceKind    `json:"kind"`
	Path          string          `json:"path"`
	Before        FileProof       `json:"before"`
	Parent        DirectoryProof  `json:"parent"`
	Prepared      *DirectoryProof `json:"prepared,omitempty"`
	After         *FileProof      `json:"after,omitempty"`
	Phase         EffectPhase     `json:"phase"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
}

func quarantineDirectory(source, id string) string {
	return path.Join(path.Dir(source), ".excel-mcp-quarantine-"+strings.TrimPrefix(id, "effect-v1."))
}

const quarantineRetainedName = "retained" // Not a sideloadable .xml or .plist.

func (effect OwnedFileQuarantineEffect) Validate() error {
	if !effectIdentity(effect.ID) || effect.Generation == 0 || !digest(effect.RuntimeSHA256) ||
		(effect.Kind != ResourceService && effect.Kind != ResourceManifest) || !absolutePath(effect.Path) ||
		!effect.Before.Exists || effect.Before.validate(true) != nil || effect.Before.Mode != 0o600 ||
		!effect.Parent.Exists || !effect.Parent.valid() || effect.Parent.Mode&0o200 == 0 || effect.Parent.Identity == effect.Before.Identity ||
		!timestamp(effect.CreatedAt) || !timestamp(effect.UpdatedAt) || effect.UpdatedAt.Before(effect.CreatedAt) {
		return ErrInvalidModel
	}
	if effect.Prepared != nil && (!effect.Prepared.Exists || !effect.Prepared.valid() || effect.Prepared.Mode != 0o700 || effect.Prepared.Identity == effect.Parent.Identity || effect.Prepared.Identity == effect.Before.Identity) {
		return ErrInvalidModel
	}
	if effect.After != nil && (effect.Prepared == nil || *effect.After != effect.Before) {
		return ErrInvalidModel
	}
	switch effect.Phase {
	case EffectCommitted:
		if effect.After == nil {
			return ErrInvalidModel
		}
	case EffectIntent, EffectUnknown, EffectNotApplied:
		if effect.After != nil {
			return ErrInvalidModel
		}
	case EffectConflict:
	default:
		return ErrInvalidModel
	}
	return nil
}

func pendingOwnedFileQuarantine(effect OwnedFileQuarantineEffect) bool {
	return effect.Phase != EffectCommitted && effect.Phase != EffectNotApplied
}

func validOwnedFileQuarantineAdvance(before, next OwnedFileQuarantineEffect) bool {
	if before.Validate() != nil || next.Validate() != nil || next.UpdatedAt.Before(before.UpdatedAt) {
		return false
	}
	if before.Phase == EffectNotApplied {
		return reflect.DeepEqual(before, next)
	}
	a, b := before, next
	a.Prepared, b.Prepared, a.After, b.After, a.Phase, b.Phase = nil, nil, nil, nil, "", ""
	a.UpdatedAt, b.UpdatedAt = a.CreatedAt, a.CreatedAt
	if !reflect.DeepEqual(a, b) || before.Prepared != nil && !reflect.DeepEqual(before.Prepared, next.Prepared) ||
		before.After != nil && (!reflect.DeepEqual(before.After, next.After) || next.Phase != EffectCommitted && next.Phase != EffectConflict) ||
		before.Phase != EffectIntent && next.Phase == EffectIntent {
		return false
	}
	if before.Prepared == nil && next.Prepared != nil {
		return before.Phase == EffectIntent && next.Phase == EffectIntent && next.After == nil
	}
	return before.After != nil || next.After == nil || before.Phase == EffectIntent && before.Prepared != nil && next.Phase == EffectCommitted
}

func managedQuarantineSource(runtime RuntimeConfig, platform Platform, kind ResourceKind) (string, error) {
	switch kind {
	case ResourceService:
		agent, err := ManagedLaunchAgent(runtime, platform)
		return agent.Path, err
	case ResourceManifest:
		manifest, err := ManagedManifest(runtime, platform)
		return manifest.Path, err
	default:
		return "", ErrInvalidModel
	}
}

// Every receipt remains bound to an exact committed native installation proof
// preceding its intent. Later reinstall generations do not rewrite history.
func ownedFileQuarantinesBound(journal FileEffectJournal, runtime RuntimeConfig, platform Platform, history map[uint64]string) bool {
	for _, effect := range journal.Quarantines {
		source, err := managedQuarantineSource(runtime, platform, effect.Kind)
		runtimeHash, bound := effectRuntimeDigest(runtime, effect.Generation, history)
		if err != nil || source != effect.Path || !bound || runtimeHash != effect.RuntimeSHA256 {
			return false
		}
		if !ownedFileQuarantineInstallReceipt(journal, effect) {
			return false
		}
	}
	return true
}

func ownedFileQuarantineInstallReceipt(journal FileEffectJournal, effect OwnedFileQuarantineEffect) bool {
	var proof *FileProof
	if effect.Kind == ResourceManifest {
		for index := range journal.Effects {
			install := &journal.Effects[index]
			if install.Kind == ResourceManifest && install.Path == effect.Path && !install.CreatedAt.After(effect.CreatedAt) {
				if install.Phase != EffectCommitted || install.After == nil || install.Prepared == nil ||
					install.Prepared.Proof != *install.After || install.UpdatedAt.After(effect.CreatedAt) || install.Generation > effect.Generation {
					return false
				}
				proof = install.After
			}
		}
	} else {
		for index := range journal.Services {
			install := &journal.Services[index]
			if install.Action == ServiceFile && install.Agent.Path == effect.Path && !install.CreatedAt.After(effect.CreatedAt) {
				if install.Phase != EffectCommitted || install.AfterFile == nil || install.Prepared == nil ||
					install.Prepared.Proof != *install.AfterFile || install.UpdatedAt.After(effect.CreatedAt) || install.Generation > effect.Generation {
					return false
				}
				proof = install.AfterFile
			}
		}
	}
	return proof != nil && *proof == effect.Before
}
