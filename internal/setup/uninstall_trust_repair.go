package setup

import (
	"context"
	"encoding/json"
	"io"
	"path"
	"reflect"
	"sync"
	"time"
)

// Metadata-only consent is distinct from removing SSL trust. Its expiry never
// extends the original native-removal consent and it grants no native writer.
type SSLTrustOwnershipRepairPreview struct {
	Version        int       `json:"version"`
	Scope          string    `json:"scope"`
	PlanID         string    `json:"plan_id"`
	InstallationID string    `json:"installation_id"`
	Generation     uint64    `json:"generation"`
	CreatedAt      time.Time `json:"created_at"`
	ExpiresAt      time.Time `json:"expires_at"`
	Fingerprint    string    `json:"fingerprint"`
}

type SSLTrustOwnershipRepairSession struct{ native *sslTrustOwnershipRepairState }
type sslTrustOwnershipRepairState struct {
	mu           sync.Mutex
	state        *PrivateState
	observer     UninstallSSLTrustObserver
	before       Snapshot
	record       sslTrustRemovalRecord
	stamp        FileStamp
	journal      FileStamp
	preview      SSLTrustOwnershipRepairPreview
	digest       string
	consumed     bool
	observedAt   time.Time
	resume       bool
	runtime      RuntimeConfig
	installation Installation
	checkpoint   func(string) error // Fixture-only; never an IPC command.
}

func (SSLTrustOwnershipRepairSession) String() string {
	return "SSL ownership repair session [INTERNAL]"
}
func (SSLTrustOwnershipRepairSession) GoString() string {
	return "SSL ownership repair session [INTERNAL]"
}
func (SSLTrustOwnershipRepairSession) MarshalJSON() ([]byte, error) {
	return []byte(`"SSL ownership repair session [INTERNAL]"`), nil
}

// Only a committed removal receipt can justify forgetting ownership. Absence
// in Keychain, even matching the desired after-state, is not a removal receipt.
func BeginSSLTrustOwnershipRepair(ctx context.Context, state *PrivateState, observer UninstallSSLTrustObserver, clock func() time.Time, random io.Reader) (*SSLTrustOwnershipRepairSession, SSLTrustOwnershipRepairPreview, string, error) {
	var preview SSLTrustOwnershipRepairPreview
	if ctx == nil || ctx.Err() != nil || state == nil || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	if !timestamp(created) {
		return nil, preview, "", ErrSetupApproval
	}
	state.mu.Lock()
	if state.directory == nil {
		state.mu.Unlock()
		return nil, preview, "", ErrStateClosed
	}
	pair, _, pairErr := readInitialPublication(state.directory, state.platform)
	record, stamp, recordErr := boundSSLTrustRemovalLocked(state, pair)
	journal, journalErr := sslRemovalJournalStampLocked(state, pair.Runtime)
	before, beforeErr := state.load()
	resume := false
	var candidate RuntimeConfig
	var installation Installation
	// Interrupted ownership publication, or a lost final acknowledgement, is
	// recognised by the exact retained before pair and the derived metadata-only
	// candidate. An unrelated pending update never gets recovery authority here.
	if pairErr == nil && recordErr == nil && record.Phase == EffectCommitted && pair.Before != nil {
		prior := Snapshot{Runtime: pair.Before.Runtime, Installation: pair.Before.Installation,
			RuntimeFile:      FileStamp{Identity: pair.Before.RuntimeProof.Identity, SHA256: pair.Before.RuntimeProof.SHA256},
			InstallationFile: FileStamp{Identity: pair.Before.InstallationProof.Identity, SHA256: pair.Before.InstallationProof.SHA256}}
		rt, inst, candidateErr := sslRemovalOwnershipCandidate(prior, record, pair.CreatedAt)
		if candidateErr == nil && rt == pair.Runtime && reflect.DeepEqual(inst, pair.Installation) {
			before, beforeErr, resume, candidate, installation = prior, nil, true, rt, inst
		}
	}
	state.mu.Unlock()
	if pairErr != nil || recordErr != nil || journalErr != nil || beforeErr != nil || record.Phase != EffectCommitted || record.After == nil ||
		created.Before(before.Installation.UpdatedAt) || created.Before(record.UpdatedAt) || created.Before(pair.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	if !resume {
		if _, _, err := sslRemovalOwnershipCandidate(before, record, created); err != nil {
			return nil, preview, "", err
		}
		candidate, installation = before.Runtime, before.Installation
	}
	if observer == nil {
		var observerErr error
		observer, observerErr = newLocalSSLTrustOwnershipObserver(state, before, record.Consent.Target)
		if observerErr != nil {
			return nil, preview, "", observerErr
		}
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = SSLTrustOwnershipRepairPreview{Version: ModelVersion, Scope: "committed-ssl-removal-ownership-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: pair.Runtime.Generation, CreatedAt: created,
		ExpiresAt: created.Add(15 * time.Minute), Fingerprint: record.Consent.Target.Fingerprint}
	native := &sslTrustOwnershipRepairState{state: state, observer: observer, before: before, record: record, stamp: stamp,
		journal: journal, preview: preview, observedAt: created, resume: resume, runtime: candidate, installation: installation}
	for count := 0; count < 2; count++ {
		if sslRemovalRepairConsent(ctx, native, clock) != nil || checkSSLRemovalRepair(ctx, native, candidate, installation) != nil || sslRemovalRepairConsent(ctx, native, clock) != nil {
			return nil, SSLTrustOwnershipRepairPreview{}, "", ErrResourceReceipt
		}
	}
	raw, _ := json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &SSLTrustOwnershipRepairSession{native: native}, preview, native.digest, nil
}

func sslRemovalRepairConsent(ctx context.Context, native *sslTrustOwnershipRepairState, clock func() time.Time) error {
	now := clock()
	if ctx.Err() != nil || !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.observedAt = now
	return nil
}

func sslRemovalOwnershipCandidate(before Snapshot, record sslTrustRemovalRecord, now time.Time) (RuntimeConfig, Installation, error) {
	runtime, installation := before.Runtime, before.Installation
	installation.Resources = []OwnedResource{}
	removed := 0
	for _, resource := range before.Installation.Resources {
		if resource == record.Resource {
			removed++
		} else {
			installation.Resources = append(installation.Resources, resource)
		}
	}
	if removed != 1 || record.Phase != EffectCommitted || record.After == nil || runtime.Generation == ^uint64(0) ||
		!timestamp(now) || now.Before(before.Installation.UpdatedAt) || now.Before(record.UpdatedAt) {
		return RuntimeConfig{}, Installation{}, ErrResourceReceipt
	}
	runtime.Generation++
	installation.Generation, installation.UpdatedAt = runtime.Generation, now
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	return runtime, installation, nil
}

func sslRemovalJournalStampLocked(state *PrivateState, runtime RuntimeConfig) (FileStamp, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(runtime.StateDir, "setup"), state.platform.UserID, false)
	if err != nil {
		return FileStamp{}, ErrResourceReceipt
	}
	defer directory.Close()
	if lockEffectJournal(directory, false) != nil {
		return FileStamp{}, ErrResourceReceipt
	}
	file, err := directory.Read(journalFile)
	return file.Stamp, err
}

// Can recognise only the unchanged before pair or this precisely derived
// metadata update, including its prepared inode proofs. It cannot legitimise a
// different pending publication, overwrite substituted files or alter TLS.
func checkSSLRemovalRepairLocked(native *sslTrustOwnershipRepairState, runtime RuntimeConfig, installation Installation) error {
	state := native.state
	if state.directory == nil {
		return ErrStateClosed
	}
	pair, _, err := readInitialPublication(state.directory, state.platform)
	if err != nil {
		return ErrResourceReceipt
	}
	before := native.before
	oldPair := pair.Phase == EffectCommitted && pair.Runtime == before.Runtime && reflect.DeepEqual(pair.Installation, before.Installation)
	if native.resume {
		oldPair = false
	}
	newPair := pair.Runtime == runtime && reflect.DeepEqual(pair.Installation, installation) && pair.Before != nil &&
		pair.Before.Runtime == before.Runtime && reflect.DeepEqual(pair.Before.Installation, before.Installation) &&
		pair.Before.RuntimeProof.Identity == before.RuntimeFile.Identity && pair.Before.RuntimeProof.SHA256 == before.RuntimeFile.SHA256 &&
		pair.Before.InstallationProof.Identity == before.InstallationFile.Identity && pair.Before.InstallationProof.SHA256 == before.InstallationFile.SHA256
	if !oldPair && !newPair {
		return ErrResourceReceipt
	}
	directory, ok := state.directory.(CheckpointStateDirectory)
	if !ok {
		return ErrUnsupportedPlatform
	}
	for _, item := range []struct {
		name     string
		prepared *StatePreparedFile
	}{{runtimeFile, pair.PreparedRuntime}, {installationFile, pair.PreparedInstallation}} {
		decision, err := privatePairFileDecision(directory, item.name, item.prepared, pair.beforeProof(item.name))
		if err != nil || pair.Phase == EffectCommitted && decision.Phase != EffectCommitted {
			return ErrResourceReceipt
		}
		if oldPair {
			proof, err := directory.ReadProof(item.name)
			stamp := before.RuntimeFile
			if item.name == installationFile {
				stamp = before.InstallationFile
			}
			if err != nil || proof.Identity != stamp.Identity || proof.SHA256 != stamp.SHA256 {
				return ErrResourceReceipt
			}
		}
	}
	record, stamp, err := boundSSLTrustRemovalLocked(state, pair)
	journal, journalErr := sslRemovalJournalStampLocked(state, before.Runtime)
	target, targetErr := LoadManagedTrustTarget(state.platform, nil, before, native.record.Consent.Target.NotBefore)
	if err != nil || stamp != native.stamp || !reflect.DeepEqual(record, native.record) || journalErr != nil || journal != native.journal ||
		targetErr != nil || target != record.Consent.Target {
		return ErrResourceReceipt
	}
	return nil
}

func checkSSLRemovalRepair(ctx context.Context, native *sslTrustOwnershipRepairState, runtime RuntimeConfig, installation Installation) error {
	state := native.state
	state.mu.Lock()
	defer state.mu.Unlock()
	return checkSSLRemovalRepairWithObservationLocked(ctx, native, runtime, installation)
}

func checkSSLRemovalRepairWithObservationLocked(ctx context.Context, native *sslTrustOwnershipRepairState, runtime RuntimeConfig, installation Installation) error {
	check := func() error { return checkSSLRemovalRepairLocked(native, runtime, installation) }
	if ctx.Err() != nil || check() != nil {
		return ErrResourceReceipt
	}
	var observed MacTrustObservation
	var err error
	if local, ok := native.observer.(*LocalMacSSLTrustNative); ok {
		observed, err = local.observeSSLRemovalPublication(ctx, native.state, native.before, native.record.Consent.Target, check)
	} else {
		observed, err = native.observer.Observe(ctx, native.record.Consent.Target)
	}
	proof, proofErr := uninstallSSLRecordProof(native.record.Consent.Target, observed)
	if err != nil || proofErr != nil || native.record.After == nil || proof != *native.record.After || ctx.Err() != nil || check() != nil {
		return ErrResourceReceipt
	}
	return nil
}

// This phase writes only runtime/installation ownership metadata. It retains
// the committed removal receipt, old trust journal, certificate, auth/recovery
// state and unrelated owned resources. Cancellation/faults never replay SSL.
func RepairApprovedSSLTrustOwnership(ctx context.Context, state *PrivateState, session *SSLTrustOwnershipRepairSession, choice SetupApplyChoice, clock func() time.Time) (SSLTrustRemovalResult, error) {
	var result SSLTrustRemovalResult
	if ctx == nil || state == nil || session == nil || session.native == nil || clock == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.state != state {
		return result, ErrSetupApproval
	}
	native.consumed = true
	if ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrSetupApproval
	}
	result.IntentRecorded, result.RemovalCommitted, result.OwnershipPending = true, true, true
	if choice.Action == "cancel" || !choice.ApproveEffects {
		return result, nil
	}
	if sslRemovalRepairConsent(ctx, native, clock) != nil || checkSSLRemovalRepair(ctx, native, native.runtime, native.installation) != nil || sslRemovalRepairConsent(ctx, native, clock) != nil {
		return result, ErrResourceReceipt
	}
	runtime, installation := native.runtime, native.installation
	var err error
	if !native.resume {
		runtime, installation, err = sslRemovalOwnershipCandidate(native.before, native.record, native.observedAt)
		if err != nil {
			return result, err
		}
	}
	publicationGuard := func(point string) error {
		if native.checkpoint != nil && native.checkpoint("ownership:"+point) != nil {
			return ErrStateDurability
		}
		if sslRemovalRepairConsent(ctx, native, clock) != nil || checkSSLRemovalRepairWithObservationLocked(ctx, native, runtime, installation) != nil || sslRemovalRepairConsent(ctx, native, clock) != nil {
			return ErrResourceReceipt
		}
		return nil
	}
	state.mu.Lock()
	if native.resume {
		directory, ok := state.directory.(CheckpointStateDirectory)
		if !ok {
			err = ErrUnsupportedPlatform
		} else {
			_, err = state.finishInitialPublicationWithCheckpoint(directory, native.observedAt, publicationGuard)
		}
	} else {
		_, err = state.publishJournalledWithCheckpoint(native.before, runtime, installation, installation.UpdatedAt, publicationGuard)
	}
	state.mu.Unlock()
	if err != nil {
		return result, err
	}
	result.OwnershipPending = false
	return result, nil
}
