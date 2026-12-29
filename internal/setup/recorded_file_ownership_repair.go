//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"path"
	"reflect"
	"time"

	"golang.org/x/sys/unix"
)

// This private capability finishes metadata ownership of an original committed
// file publication. It has no external writer, invitation issuer, trust or job
// adapter. Missing-resource replacement uses the distinct Repair-source scopes.
type RecordedFileOwnershipSession struct{ native *recordedFileOwnershipState }
type RecordedFileOwnershipResult struct {
	Cancelled        bool
	FileCommitted    bool
	OwnershipPending bool
	Snapshot         Snapshot
}
type recordedFileOwnershipState struct {
	proof           *resourceRepairOutcomeState
	resource        provenResource
	enrollment      EnrollmentDocument
	backup          *repairClientBackupEvidence
	policyFS        ReadOnlyFS
	profile         repairClientProfile
	bootstrapAbsent *DirectoryProof
	checkpoint      func(string) error
}

func (RecordedFileOwnershipSession) String() string {
	return "recorded file ownership session [INTERNAL]"
}
func (session RecordedFileOwnershipSession) GoString() string { return session.String() }
func (session RecordedFileOwnershipSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *RecordedFileOwnershipSession) Close() error {
	if session != nil && session.native != nil {
		session.native.proof.mu.Lock()
		defer session.native.proof.mu.Unlock()
		session.native.proof.consumed = true
	}
	return nil
}

func BeginRecordedFileOwnership(ctx context.Context, state *PrivateState, effectID string, policyFS ReadOnlyFS, clock func() time.Time,
	random io.Reader) (*RecordedFileOwnershipSession, ResourceRepairOutcomePreview, string, error) {
	return beginRecordedFileOwnership(ctx, state, effectID, policyFS, clock, random, false)
}

// Explicit early-install metadata scope. It neither initializes bootstrap nor
// regenerates missing authority. Only an original service-file publication may
// finish ownership while the exact existing auth parent's bootstrap is absent.
func BeginEarlyRecordedServiceOwnership(ctx context.Context, state *PrivateState, effectID string, clock func() time.Time, random io.Reader) (*RecordedFileOwnershipSession, ResourceRepairOutcomePreview, string, error) {
	return beginRecordedFileOwnership(ctx, state, effectID, nil, clock, random, true)
}

func beginRecordedFileOwnership(ctx context.Context, state *PrivateState, effectID string, policyFS ReadOnlyFS, clock func() time.Time,
	random io.Reader, early bool) (*RecordedFileOwnershipSession, ResourceRepairOutcomePreview, string, error) {
	var public ResourceRepairOutcomePreview
	observed, _, _, err := BeginRecordedFileOutcome(ctx, state, effectID, clock, random)
	if err != nil {
		return nil, public, "", err
	}
	native := &recordedFileOwnershipState{proof: observed.native}
	proof := native.proof
	if proof.preview.Outcome != EffectCommitted || unresolvedUninstallJournal(proof.journal.Journal) || len(proof.pair.History) >= MaxPrivatePairHistory {
		return nil, public, "", ErrResourceReceipt
	}
	var prior FileProof
	var found bool
	for _, effect := range proof.journal.Journal.Effects {
		if effect.ID != effectID {
			continue
		}
		if effect.Repair != nil || effect.Phase != EffectCommitted || effect.After == nil || effect.Prepared == nil || effect.Prepared.Proof != *effect.After || *effect.After != proof.current {
			return nil, public, "", ErrResourceReceipt
		}
		prior, found = effect.Before, true
		if effect.Kind == ResourceClient {
			if effect.Backup == nil {
				return nil, public, "", ErrResourceReceipt
			}
			evidence, err := readRepairClientBackupEvidence(state.platform, proof.before.Runtime, *effect.Backup, effect.Before)
			if err != nil {
				return nil, public, "", err
			}
			backups, err := NewPrivateClientBackups(state)
			if err != nil {
				return nil, public, "", err
			}
			// Prove the managed entry by reconstructing the exact original
			// after-image from its backup. A removal receipt cannot be turned
			// into ownership of an absent entry, even if the file still exists.
			resource := OwnedResource{Kind: ResourceClient, Client: effect.Client, Stamp: ResourceStamp{Path: effect.Path, Identity: proof.current.Identity, SHA256: proof.current.SHA256}}
			owned, err := deriveRecordedClientEntry(state, proof.before, proof.journal.Journal, backups, resource)
			if err != nil {
				return nil, public, "", err
			}
			files, err := NewLocalClientFiles(state.platform.UserID, []ClientTarget{{Client: effect.Client, Path: effect.Path}})
			if err != nil {
				return nil, public, "", err
			}
			file, err := files.Read(ClientTarget{Client: effect.Client, Path: effect.Path})
			sha, present, entryErr := discoveryEntry(effect.Client, file.Data)
			if err != nil || entryErr != nil || !present || sha != owned.EntrySHA256 {
				return nil, public, "", ErrResourceReceipt
			}
			native.backup = &evidence
		} else if effect.Kind == ResourceManifest {
			files, err := NewLocalManifestFiles(proof.before.Runtime, state.platform)
			if err != nil {
				return nil, public, "", err
			}
			file, err := files.Read(files.Target())
			if err != nil {
				return nil, public, "", err
			}
			if _, _, err := parseOwnedManifest(files.Target(), file.XML); err != nil {
				return nil, public, "", ErrResourceReceipt
			}
		} else {
			return nil, public, "", ErrResourceReceipt
		}
	}
	for _, effect := range proof.journal.Journal.Services {
		if effect.ID != effectID {
			continue
		}
		if effect.Action != ServiceFile || effect.Repair != nil || effect.Phase != EffectCommitted || effect.BeforeFile == nil || effect.AfterFile == nil ||
			effect.Prepared == nil || effect.Prepared.Proof != *effect.AfterFile || *effect.AfterFile != proof.current || !effect.validFile(proof.current) {
			return nil, public, "", ErrResourceReceipt
		}
		prior, found = *effect.BeforeFile, true
	}
	if !found {
		return nil, public, "", ErrResourceReceipt
	}
	previous := ResourceStamp{}
	if prior.Exists {
		previous = ResourceStamp{Path: proof.preview.Path, Identity: prior.Identity, SHA256: prior.SHA256}
	}
	native.resource = provenResource{resource: OwnedResource{Kind: proof.preview.Kind, Client: proof.preview.Client,
		Stamp: ResourceStamp{Path: proof.preview.Path, Identity: proof.current.Identity, SHA256: proof.current.SHA256}}, before: previous}
	for _, old := range proof.before.Installation.Resources {
		if old.Kind == native.resource.resource.Kind && old.Client == native.resource.resource.Client && old != native.resource.resource && old.Stamp != previous {
			return nil, public, "", ErrResourceReceipt
		}
	}
	// This scope requires an existing open bootstrap. Early original setup
	// before bootstrap initialization still needs its separate continuation
	// boundary; this metadata capability cannot initialize missing authority.
	if early {
		if proof.preview.Kind != ResourceService || proof.before.Runtime.TLS.AnchorGeneration != 0 || len(proof.journal.Journal.Effects)+len(proof.journal.Journal.Directories)+len(proof.journal.Journal.ManifestDirectories)+len(proof.journal.Journal.Quarantines) != 0 {
			return nil, public, "", ErrResourceReceipt
		}
		for _, effect := range proof.journal.Journal.Services {
			if effect.Action != ServiceDirectory && effect.Action != ServiceFile {
				return nil, public, "", ErrResourceReceipt
			}
		}
		for _, resource := range proof.before.Installation.Resources {
			if resource.Kind != ResourceService && resource.Kind != ResourceTrust {
				return nil, public, "", ErrResourceReceipt
			}
		}
		parent, err := absentEarlyBootstrap(state)
		if err != nil {
			return nil, public, "", err
		}
		native.bootstrapAbsent = &parent
	} else {
		native.enrollment, err = readManifestEnrollment(state)
		if err != nil || native.enrollment.ClosedAt != nil || proof.preview.CreatedAt.Before(native.enrollment.UpdatedAt) {
			return nil, public, "", ErrEnrollment
		}
	}
	if policyFS == nil {
		policyFS = LocalReadOnlyFS{}
	}
	native.policyFS = policyFS
	native.profile, err = missingClientProfile(state.platform, proof.preview.Client, proof.preview.Path, policyFS)
	if err != nil {
		return nil, public, "", err
	}
	proof.preview.Scope = "committed-recorded-file-ownership-only"
	if early {
		proof.preview.Scope = "early-committed-service-file-ownership-only"
	}
	if proof.guard(ctx) != nil || native.nativeGuard(ctx) != nil {
		return nil, public, "", ErrResourceReceipt
	}
	raw, _ := json.Marshal(proof.preview)
	proof.digest = contentDigest(raw)
	return &RecordedFileOwnershipSession{native: native}, proof.preview, proof.digest, nil
}

func absentEarlyBootstrap(state *PrivateState) (DirectoryProof, error) {
	auth, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(state.platform.ConfigDir, "excel-live-mcp", "auth"), state.platform.UserID, false)
	if err != nil {
		return DirectoryProof{}, ErrEnrollment
	}
	defer auth.Close()
	root, ok := auth.(*localStateDirectory)
	if !ok {
		return DirectoryProof{}, ErrUnsupportedPlatform
	}
	parent, err := tlsDirectoryProof(root)
	if err != nil {
		return parent, ErrEnrollment
	}
	var stat unix.Stat_t
	if err := unix.Fstatat(int(root.file.Fd()), "bootstrap", &stat, unix.AT_SYMLINK_NOFOLLOW); !errors.Is(err, unix.ENOENT) {
		return DirectoryProof{}, ErrEnrollment
	}
	confirmed, err := tlsDirectoryProof(root)
	if err != nil || confirmed != parent {
		return DirectoryProof{}, ErrEnrollment
	}
	return parent, nil
}

// No state.Load or journal.Load here: the private-pair publisher calls this
// while holding state.mu. All external evidence remains read-only and exact.
func (native *recordedFileOwnershipState) nativeGuard(ctx context.Context) error {
	proof := native.proof
	if proof.consent(ctx) != nil {
		return ErrSetupApproval
	}
	file, directory, err := proof.observe()
	if err != nil || file != proof.current || directory != proof.directory {
		return ErrResourceReceipt
	}
	if native.backup != nil {
		actual, err := readRepairClientBackupEvidence(proof.state.platform, proof.before.Runtime, native.backup.ref, native.backup.before)
		if err != nil || !reflect.DeepEqual(actual, *native.backup) {
			return ErrResourceReceipt
		}
	}
	profile, err := missingClientProfile(proof.state.platform, proof.preview.Client, proof.preview.Path, native.policyFS)
	if err != nil || profile != native.profile {
		return ErrResourceReceipt
	}
	if native.bootstrapAbsent != nil {
		parent, err := absentEarlyBootstrap(proof.state)
		if err != nil || parent != *native.bootstrapAbsent {
			return ErrResourceReceipt
		}
	} else {
		enrollment, err := readRepairEnrollmentLocked(proof.state, proof.before.Runtime)
		if err != nil || !reflect.DeepEqual(enrollment, native.enrollment) {
			return ErrResourceReceipt
		}
	}
	return proof.consent(ctx)
}

func CompleteApprovedRecordedFileOwnership(ctx context.Context, state *PrivateState, session *RecordedFileOwnershipSession, choice SetupApplyChoice) (result RecordedFileOwnershipResult, resultErr error) {
	if state == nil || session == nil || session.native == nil {
		return result, ErrSetupApproval
	}
	native, proof := session.native, session.native.proof
	proof.mu.Lock()
	defer proof.mu.Unlock()
	if proof.consumed || proof.state != state {
		return result, ErrSetupApproval
	}
	proof.consumed = true
	if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != proof.preview.PlanID || choice.PreviewSHA256 != proof.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	if proof.guard(ctx) != nil || native.nativeGuard(ctx) != nil {
		return result, ErrResourceReceipt
	}
	ctx, cancel := context.WithTimeout(ctx, proof.preview.ExpiresAt.Sub(proof.clock()))
	defer cancel()
	result.FileCommitted, result.OwnershipPending = true, true
	runtime, installation := proof.before.Runtime, proof.before.Installation
	installation.Resources = append([]OwnedResource(nil), installation.Resources...)
	found, changed := false, false
	for i, old := range installation.Resources {
		if old.Kind != native.resource.resource.Kind || old.Client != native.resource.resource.Client {
			continue
		}
		found = true
		if old != native.resource.resource {
			if old.Stamp != native.resource.before {
				return result, ErrResourceReceipt
			}
			installation.Resources[i], changed = native.resource.resource, true
		}
	}
	if !found {
		installation.Resources = append(installation.Resources, native.resource.resource)
		changed = true
	}
	if !changed {
		result.Snapshot, result.OwnershipPending = proof.before, false
		return result, nil
	}
	if runtime.Generation == ^uint64(0) {
		return result, ErrResourceReceipt
	}
	runtime.Generation++
	now := proof.clock()
	installation.Generation, installation.UpdatedAt = runtime.Generation, now
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	guard := func(point string) error {
		if native.checkpoint != nil && native.checkpoint(point) != nil {
			return ErrStateDurability
		}
		if native.nativeGuard(ctx) != nil || quarantineOwnershipJournalUnchangedLocked(state, proof.journal) != nil {
			return ErrResourceReceipt
		}
		return proof.consent(ctx)
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if guard("before-publication") != nil {
		return result, ErrResourceReceipt
	}
	after, err := state.publishJournalledWithCheckpoint(proof.before, runtime, installation, now, guard)
	if err != nil {
		return result, err
	}
	if guard("committed") != nil {
		return result, ErrResourceReceipt
	}
	result.Snapshot, result.OwnershipPending = after, false
	return result, nil
}
