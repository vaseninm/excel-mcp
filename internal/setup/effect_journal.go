package setup

import (
	"io"
	"path"
	"strings"
	"time"
)

const MaxFileEffects = 32

type EffectPhase string

const (
	EffectIntent     EffectPhase = "intent"
	EffectCommitted  EffectPhase = "committed"
	EffectNotApplied EffectPhase = "not-applied"
	EffectUnknown    EffectPhase = "unknown"
	EffectConflict   EffectPhase = "conflict"
)

// FileProof intentionally contains no file bytes. Identity and native metadata
// are necessary: the desired digest alone cannot establish who published a
// replacement file after a crash. Missing files have exactly an empty proof.
type FileProof struct {
	Exists         bool   `json:"exists"`
	Identity       string `json:"identity"`
	SHA256         string `json:"sha256"`
	Mode           uint32 `json:"mode"`
	Group          uint32 `json:"group"`
	MetadataSHA256 string `json:"metadata_sha256"`
}

func (proof FileProof) validate(requireIdentity bool) error {
	if !proof.Exists {
		if proof != (FileProof{}) {
			return ErrInvalidModel
		}
		return nil
	}
	if (requireIdentity || proof.Identity != "") && !safeLabel(proof.Identity) {
		return ErrInvalidModel
	}
	if !digest(proof.SHA256) || !digest(proof.MetadataSHA256) || proof.Mode > 0o777 || proof.Mode&0o7111 != 0 || proof.Mode&0o022 != 0 {
		return ErrInvalidModel
	}
	return nil
}

func ClientFileProof(snapshot ClientFileSnapshot) (FileProof, error) {
	if snapshot.Target.Validate() != nil || len(snapshot.Data) > MaxClientConfigBytes {
		return FileProof{}, ErrInvalidModel
	}
	return nativeFileProof(snapshot)
}

// Shared internal native-file evidence; callers expose separate selected-client
// and installation-owned LaunchAgent capabilities, not arbitrary target paths.
func nativeFileProof(snapshot ClientFileSnapshot) (FileProof, error) {
	if len(snapshot.Data) > MaxClientConfigBytes {
		return FileProof{}, ErrInvalidModel
	}
	if !snapshot.Exists {
		if snapshot.Stamp != (FileStamp{}) || len(snapshot.Data) != 0 || snapshot.Mode != 0 || snapshot.Group != 0 || snapshot.MetadataSHA256 != "" {
			return FileProof{}, ErrInvalidModel
		}
		return FileProof{}, nil
	}
	proof := FileProof{Exists: true, Identity: snapshot.Stamp.Identity, SHA256: snapshot.Stamp.SHA256, Mode: snapshot.Mode, Group: snapshot.Group, MetadataSHA256: snapshot.MetadataSHA256}
	if proof.validate(true) != nil || proof.SHA256 != clientDigest(snapshot.Data) {
		return FileProof{}, ErrInvalidModel
	}
	return proof, nil
}

type FileEffect struct {
	ID         string                `json:"id"`
	Generation uint64                `json:"generation"`
	Kind       ResourceKind          `json:"kind"`
	Client     Client                `json:"client,omitempty"`
	Path       string                `json:"path"`
	Repair     *ResourceRepairSource `json:"repair_source,omitempty"`
	Before     FileProof             `json:"before"`
	Desired    FileProof             `json:"desired"`
	Backup     *ClientBackupRef      `json:"backup,omitempty"`
	Prepared   *ClientPreparedFile   `json:"prepared,omitempty"`
	After      *FileProof            `json:"after,omitempty"`
	Phase      EffectPhase           `json:"phase"`
	CreatedAt  time.Time             `json:"created_at"`
	UpdatedAt  time.Time             `json:"updated_at"`
}

func (effect FileEffect) Validate() error {
	if !effectIdentity(effect.ID) || effect.Generation == 0 || !absolutePath(effect.Path) || !timestamp(effect.CreatedAt) ||
		!timestamp(effect.UpdatedAt) || effect.UpdatedAt.Before(effect.CreatedAt) || effect.Before.validate(true) != nil || !effect.validDesired() {
		return ErrInvalidModel
	}
	// Native service/trust outcomes need their own evidence adapters, not a file
	// digest comparison or an inferred success from a plist/certificate file.
	if effect.Kind != ResourceClient && effect.Kind != ResourceManifest {
		return ErrInvalidModel
	}
	if effect.Repair != nil && (!effect.Repair.valid(effect.Kind, effect.Client, effect.Path, effect.Generation) ||
		effect.Before.Exists && effect.Kind == ResourceManifest) {
		return ErrInvalidModel
	}
	if effect.Kind == ResourceClient {
		if (ClientTarget{Client: effect.Client, Path: effect.Path}).Validate() != nil || !effect.Desired.Exists {
			return ErrInvalidModel
		}
	} else if effect.Client != "" {
		return ErrInvalidModel
	}
	if effect.Backup != nil {
		ref := *effect.Backup
		beforeHash := effect.Before.SHA256
		if !effect.Before.Exists {
			beforeHash = clientDigest(nil)
		}
		if effect.Kind != ResourceClient || !backupIdentity(ref.ID) || !identity(ref.InstallationID) || ref.Generation != effect.Generation ||
			ref.Client != effect.Client || ref.TargetPath != effect.Path || ref.BeforeExists != effect.Before.Exists || ref.BeforeSHA256 != beforeHash {
			return ErrInvalidModel
		}
	}
	if effect.Prepared != nil && ((effect.Kind == ResourceClient && effect.Backup == nil) ||
		(effect.Kind == ResourceManifest && (!effect.Desired.Exists || effect.Desired.Mode != 0o600 || effect.Prepared.Proof.Mode != 0o600)) ||
		effect.Prepared.Validate() != nil || !effect.accepts(effect.Prepared.Proof)) {
		return ErrInvalidModel
	}
	if sameProofContent(effect.Before, effect.Desired) {
		return ErrInvalidModel
	} // healthy no-op must not create an effect
	if effect.After != nil && (effect.After.validate(true) != nil || !effect.accepts(*effect.After) ||
		(effect.Desired.Identity != "" && effect.Desired.Identity != effect.After.Identity) ||
		(effect.Prepared != nil && effect.Prepared.Proof != *effect.After) ||
		(effect.Kind == ResourceManifest && effect.Desired.Exists && effect.Prepared == nil) ||
		(effect.Desired.MetadataSHA256 == "" && effect.Prepared == nil)) {
		return ErrInvalidModel
	}
	switch effect.Phase {
	case EffectCommitted:
		if effect.After == nil {
			return ErrInvalidModel
		}
	case EffectIntent, EffectNotApplied, EffectUnknown, EffectConflict:
		// Reconciliation retains a previously committed After even on conflict.
		if effect.Phase != EffectConflict && effect.After != nil {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	return nil
}

// New files have no pre-existing native metadata/group to preserve. Record
// that fact explicitly, then require a verified prepared inode before commit.
// An empty metadata digest is never accepted as an observation of a real file.
func (effect FileEffect) validDesired() bool {
	if effect.Desired.validate(false) == nil {
		return true
	}
	p := effect.Desired
	return (effect.Kind == ResourceClient || effect.Kind == ResourceManifest) && !effect.Before.Exists && p.Exists && p.Identity == "" && digest(p.SHA256) &&
		p.Mode == 0o600 && p.Group == 0 && p.MetadataSHA256 == ""
}

func (effect FileEffect) matchesDesired(proof FileProof) bool {
	if effect.Desired.MetadataSHA256 == "" && effect.Desired.Exists {
		return proof.Exists && proof.SHA256 == effect.Desired.SHA256 && proof.Mode == effect.Desired.Mode
	}
	return sameProofContent(proof, effect.Desired)
}

// The system stamps a new copy with its writer's origin, so the exact metadata
// of a replacement is known only once it is staged. Accept that difference just
// for the prepared inode whose receipt names the replaced file's metadata.
func (effect FileEffect) accepts(proof FileProof) bool {
	if effect.matchesDesired(proof) {
		return true
	}
	if effect.Prepared == nil || proof != effect.Prepared.Proof || !effect.Before.Exists || effect.Prepared.SourceMetadataSHA256 == "" ||
		effect.Prepared.SourceMetadataSHA256 != effect.Before.MetadataSHA256 {
		return false
	}
	proof.MetadataSHA256 = effect.Prepared.SourceMetadataSHA256
	return effect.matchesDesired(proof)
}

type FileEffectJournal struct {
	Version             int                         `json:"version"`
	InstallationID      string                      `json:"installation_id"`
	Generation          uint64                      `json:"generation"`
	Sequence            uint64                      `json:"sequence"`
	UpdatedAt           time.Time                   `json:"updated_at"`
	Effects             []FileEffect                `json:"effects"`
	Services            []ServiceEffect             `json:"service_effects,omitempty"`
	Trusts              []TrustEffect               `json:"trust_effects,omitempty"`
	Directories         []ClientDirectoryEffect     `json:"client_directory_effects,omitempty"`
	ManifestDirectories []ManifestDirectoryEffect   `json:"manifest_directory_effects,omitempty"`
	Quarantines         []OwnedFileQuarantineEffect `json:"owned_file_quarantines,omitempty"`
}

func (journal FileEffectJournal) effectCount() int {
	return len(journal.Effects) + len(journal.Services) + len(journal.Trusts) + len(journal.Directories) + len(journal.ManifestDirectories) + len(journal.Quarantines)
}

func (journal FileEffectJournal) Validate() error {
	if err := version(journal.Version); err != nil {
		return err
	}
	if !identity(journal.InstallationID) || journal.Generation == 0 || journal.Sequence == 0 || !timestamp(journal.UpdatedAt) ||
		journal.Effects == nil || journal.effectCount() > MaxFileEffects {
		return ErrInvalidModel
	}
	seen := make(map[string]bool)
	previous := make(map[string]FileEffect)
	for _, effect := range journal.Effects {
		if effect.Validate() != nil || seen[effect.ID] || effect.Generation > journal.Generation || effect.UpdatedAt.After(journal.UpdatedAt) {
			return ErrInvalidModel
		}
		seen[effect.ID] = true
		if effect.Backup != nil && effect.Backup.InstallationID != journal.InstallationID {
			return ErrInvalidModel
		}
		// A second effect may not race an unresolved predecessor at the same
		// target. Committed/not-applied history remains bounded and retained.
		if old, found := previous[effect.Path]; found {
			if old.Phase == EffectIntent || old.Phase == EffectUnknown || old.Phase == EffectConflict ||
				effect.CreatedAt.Before(old.UpdatedAt) || effect.Generation < old.Generation {
				return ErrInvalidModel
			}
		}
		previous[effect.Path] = effect
	}
	servicePrevious := make(map[string]ServiceEffect)
	for _, effect := range journal.Services {
		if effect.Validate() != nil || effect.Agent.InstallationID != journal.InstallationID || seen[effect.ID] || effect.Generation > journal.Generation || effect.UpdatedAt.After(journal.UpdatedAt) {
			return ErrInvalidModel
		}
		seen[effect.ID] = true
		// Services are a typed namespace, never a manifest/client file effect.
		for _, file := range journal.Effects {
			if file.Path == effect.Agent.Path || file.Path == path.Dir(effect.Agent.Path) {
				return ErrInvalidModel
			}
		}
		if old, found := servicePrevious[effect.Agent.Target()]; found && (pendingService(old) || effect.CreatedAt.Before(old.UpdatedAt) || effect.Generation < old.Generation) {
			return ErrInvalidModel
		}
		servicePrevious[effect.Agent.Target()] = effect
	}
	trustPrevious := make(map[string]TrustEffect)
	for _, effect := range journal.Trusts {
		if effect.Validate() != nil || effect.Target.InstallationID != journal.InstallationID || seen[effect.ID] ||
			effect.Generation > journal.Generation || effect.UpdatedAt.After(journal.UpdatedAt) {
			return ErrInvalidModel
		}
		seen[effect.ID] = true
		key := effect.Target.Certificate.Path
		if old, found := trustPrevious[key]; found && (pendingTrust(old) || effect.CreatedAt.Before(old.UpdatedAt) || effect.Generation < old.Generation) {
			return ErrInvalidModel
		}
		trustPrevious[key] = effect
	}
	directoryPrevious := make(map[string]ClientDirectoryEffect)
	for _, effect := range journal.Directories {
		if effect.Validate() != nil || seen[effect.ID] || effect.Generation > journal.Generation || effect.UpdatedAt.After(journal.UpdatedAt) {
			return ErrInvalidModel
		}
		seen[effect.ID] = true
		for _, file := range journal.Effects {
			if file.Path == effect.Path {
				return ErrInvalidModel
			}
		}
		for _, service := range journal.Services {
			if service.Agent.Path == effect.Path || path.Dir(service.Agent.Path) == effect.Path {
				return ErrInvalidModel
			}
		}
		if old, found := directoryPrevious[effect.Path]; found && (pendingClientDirectory(old) || effect.CreatedAt.Before(old.UpdatedAt) || effect.Generation < old.Generation) {
			return ErrInvalidModel
		}
		directoryPrevious[effect.Path] = effect
	}
	manifestPrevious := make(map[string]ManifestDirectoryEffect)
	for _, effect := range journal.ManifestDirectories {
		if effect.Validate() != nil || effect.InstallationID != journal.InstallationID || seen[effect.ID] || effect.Generation > journal.Generation || effect.UpdatedAt.After(journal.UpdatedAt) {
			return ErrInvalidModel
		}
		seen[effect.ID] = true
		for _, file := range journal.Effects {
			if file.Path == effect.Path || file.Kind == ResourceClient && strings.HasPrefix(file.Path, effect.Path+"/") {
				return ErrInvalidModel
			}
		}
		for _, service := range journal.Services {
			if service.Agent.Path == effect.Path || path.Dir(service.Agent.Path) == effect.Path {
				return ErrInvalidModel
			}
		}
		for _, directory := range journal.Directories {
			if directory.Path == effect.Path || strings.HasPrefix(directory.Path, effect.Path+"/") {
				return ErrInvalidModel
			}
		}
		if old, found := manifestPrevious[effect.Path]; found && (pendingManifestDirectory(old) || effect.CreatedAt.Before(old.UpdatedAt) || effect.Generation < old.Generation) {
			return ErrInvalidModel
		}
		manifestPrevious[effect.Path] = effect
	}
	quarantinePrevious := make(map[string]OwnedFileQuarantineEffect)
	for _, effect := range journal.Quarantines {
		if effect.Validate() != nil || seen[effect.ID] || effect.Generation > journal.Generation || effect.UpdatedAt.After(journal.UpdatedAt) ||
			!ownedFileQuarantineInstallReceipt(journal, effect) {
			return ErrInvalidModel
		}
		seen[effect.ID] = true
		// A pending native move cannot be bypassed by appending a different
		// typed writer at the same source. Earlier committed installation and
		// service-stop receipts remain historical evidence, not a new writer.
		if pendingOwnedFileQuarantine(effect) {
			for _, file := range journal.Effects {
				if file.Path == effect.Path && !file.CreatedAt.Before(effect.CreatedAt) {
					return ErrInvalidModel
				}
			}
			for _, service := range journal.Services {
				if service.Agent.Path == effect.Path && !service.CreatedAt.Before(effect.CreatedAt) {
					return ErrInvalidModel
				}
			}
		}
		if old, found := quarantinePrevious[effect.Path]; found && (pendingOwnedFileQuarantine(old) || effect.CreatedAt.Before(old.UpdatedAt) || effect.Generation < old.Generation) {
			return ErrInvalidModel
		}
		quarantinePrevious[effect.Path] = effect
	}
	return nil
}

func ReadFileEffectJournal(reader io.Reader) (FileEffectJournal, error) {
	var journal FileEffectJournal
	if err := decode(reader, &journal); err != nil {
		return FileEffectJournal{}, err
	}
	if err := journal.Validate(); err != nil {
		return FileEffectJournal{}, err
	}
	return journal, nil
}

type FileEffectDecision struct {
	Phase     EffectPhase
	RetrySafe bool
}

// ReconcileFileEffect classifies only, never executes/undoes/replays a write.
// Its observation must come from the trusted no-follow target adapter under
// the installation lock after the old writer has stopped. Workflow must
// durably publish the decision and obtain/revalidate authority before retry.
func ReconcileFileEffect(effect FileEffect, current FileProof, now time.Time) (FileEffectDecision, error) {
	if effect.Validate() != nil || current.validate(true) != nil || !timestamp(now) || now.Before(effect.UpdatedAt) {
		return FileEffectDecision{}, ErrInvalidModel
	}
	if effect.After != nil {
		if current == *effect.After {
			return FileEffectDecision{Phase: EffectCommitted}, nil
		}
		return FileEffectDecision{Phase: EffectConflict}, nil // Never restore the backup over a later edit.
	}
	if current == effect.Before {
		return FileEffectDecision{Phase: EffectNotApplied, RetrySafe: true}, nil
	}
	if effect.Prepared != nil && current == effect.Prepared.Proof {
		return FileEffectDecision{Phase: EffectCommitted}, nil
	}
	// Desired inode may be known if the adapter durably journalled its prepared
	// publication identity BEFORE rename. Without it, matching content/metadata
	// alone is still an unknown outcome and is never replayed automatically.
	if effect.matchesDesired(current) {
		if effect.Prepared != nil {
			return FileEffectDecision{Phase: EffectConflict}, nil
		}
		if !current.Exists || (effect.Desired.Identity != "" && current.Identity == effect.Desired.Identity) {
			return FileEffectDecision{Phase: EffectCommitted}, nil
		}
		return FileEffectDecision{Phase: EffectUnknown}, nil
	}
	return FileEffectDecision{Phase: EffectConflict}, nil
}

// CommitFileEffect is used only after the publisher returned a verified target
// identity. It cannot turn an arbitrary status report into effect authority.
func CommitFileEffect(effect FileEffect, observed FileProof, now time.Time) (FileEffect, error) {
	if effect.Validate() != nil || effect.Phase != EffectIntent || observed.validate(true) != nil || !effect.accepts(observed) ||
		(effect.Desired.Identity != "" && effect.Desired.Identity != observed.Identity) || !timestamp(now) || now.Before(effect.UpdatedAt) {
		return FileEffect{}, ErrInvalidModel
	}
	after := observed
	effect.After, effect.Phase, effect.UpdatedAt = &after, EffectCommitted, now
	return effect, effect.Validate()
}

func sameProofContent(left, right FileProof) bool {
	left.Identity, right.Identity = "", ""
	return left == right
}

func effectIdentity(value string) bool {
	const prefix = "effect-v1."
	return len(value) == len(prefix)+32 && value[:len(prefix)] == prefix && lowerHex(value[len(prefix):], 32)
}
