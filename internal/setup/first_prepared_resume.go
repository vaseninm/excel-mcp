package setup

import (
	"context"
	"errors"
	"net"
	"path"
	"reflect"
	"slices"
	"time"
)

// This capability is derived afresh from existing native publication proofs.
// It is not a reconstructed original first-install approval. No initializer,
// recovery, trust helper, service or credential entropy is invoked here.
type firstPreparedResumeProof struct {
	keys    map[string]FileStamp
	trust   *TrustEffect
	service *ServiceEffect
}

func loadPreparedFirstResume(ctx context.Context, environment DiscoveryEnvironment, before Snapshot) (FirstInstallPreparation, error) {
	result := FirstInstallPreparation{Snapshot: before}
	if ctx == nil || ctx.Err() != nil || before.Runtime.Generation != uint64(1+len(before.Installation.Resources)) || before.Runtime.Generation > 3 ||
		before.Runtime.TLS.LeafGeneration != 0 || before.Runtime.TLS.AnchorGeneration != 0 {
		return result, ErrSetupWorkflow
	}
	state, err := OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return result, err
	}
	defer state.Close()
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, before) {
		return result, ErrStateConflict
	}
	record, runtimeDecision, installationDecision, err := state.InitialPublicationStatus()
	if err != nil || record.Phase != EffectCommitted || record.Runtime != before.Runtime ||
		runtimeDecision.Phase != EffectCommitted || installationDecision.Phase != EffectCommitted {
		return result, ErrStateConflict
	}
	names, err := state.directory.Names()
	if err != nil {
		return result, err
	}
	for _, name := range names {
		if !slices.Contains([]string{runtimeFile, installationFile, lockFile, initialPublicationFile, tlsInitialFile, "tls", "auth", "recovery", "setup"}, name) {
			return result, ErrSetupWorkflow
		}
	}
	journal, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	loaded, err := journal.Load()
	journalPresent := err == nil
	if err != nil && !errors.Is(err, ErrStateMissing) {
		return result, ErrSetupWorkflow
	}
	tls, err := NewPrivateTLSMaterial(state)
	if err != nil {
		return result, err
	}
	result.TLS, err = tls.Load(environment.Clock())
	if err != nil {
		return result, err
	}
	result.TrustTarget, err = LoadManagedTrustTarget(environment.Platform, environment.StateBackend, before, environment.Clock())
	if err != nil || result.TrustTarget.Fingerprint != result.TLS.CAFingerprint {
		return result, ErrTrustConflict
	}
	keys, err := preparedResumeKeys(environment, before.Runtime, true)
	if err != nil {
		return result, err
	}
	result.resumeProof, err = preparedFirstJournalProof(before, result.TrustTarget, loaded, journalPresent, keys, environment.Platform)
	if err != nil {
		return result, err
	}
	result.OwnerCredentialPrepared, result.RecoveryPrepared = true, true
	if validateFirstProtectedPreparation(ctx, state, environment, result) != nil || state.Close() != nil {
		return FirstInstallPreparation{}, ErrStateConflict
	}
	return result, nil
}

func preparedResumeKeys(environment DiscoveryEnvironment, runtime RuntimeConfig, initial bool) (map[string]FileStamp, error) {
	backend := environment.StateBackend
	if backend == nil {
		backend = LocalStateBackend{}
	}
	keys := make(map[string]FileStamp, 2)
	for directory, name := range map[string]string{"auth": "pairing.json", "recovery": "signing-keyring.json"} {
		files, err := backend.OpenPrivateDirectory(path.Join(runtime.StateDir, directory), environment.Platform.UserID, false)
		if err != nil {
			return nil, ErrStateConflict
		}
		names, err := files.Names()
		if err != nil || initial && (len(names) != 1 || names[0] != name) {
			_ = files.Close()
			return nil, ErrStateConflict
		}
		// Keep the generic journal reader's allowlist unchanged. Only this
		// package-private native read capability may inspect the two fixed keys.
		native, ok := files.(interface {
			readProofAt(string) (FileProof, error)
		})
		if !ok {
			_ = files.Close()
			return nil, ErrUnsupportedPlatform
		}
		proof, err := native.readProofAt(name)
		closeErr := files.Close()
		if err != nil || closeErr != nil || !proof.Exists {
			return nil, ErrStateConflict
		}
		keys[directory] = FileStamp{Identity: proof.Identity, SHA256: proof.SHA256}
	}
	return keys, nil
}

func checkPreparedResumeKeys(environment DiscoveryEnvironment, prepared FirstInstallPreparation) error {
	keys, err := preparedResumeKeys(environment, prepared.Snapshot.Runtime, false)
	if err != nil || prepared.resumeProof == nil || !reflect.DeepEqual(keys, prepared.resumeProof.keys) {
		return ErrStateConflict
	}
	return nil
}

func recheckPreparedFirstResume(ctx context.Context, environment DiscoveryEnvironment, prepared FirstInstallPreparation) error {
	current, err := loadPreparedFirstResume(ctx, environment, prepared.Snapshot)
	if err != nil || current.TLS != prepared.TLS || current.TrustTarget != prepared.TrustTarget ||
		!reflect.DeepEqual(current.resumeProof, prepared.resumeProof) {
		return ErrStateConflict
	}
	return nil
}

func firstWorkflowParent(parent *ApprovedSetupPreview) bool {
	if parent == nil {
		return false
	}
	if parent.firstResume == nil {
		return !parent.preview.ResumePrepared && parent.preview.Discovery.snapshot == nil && parent.preview.Plan.BasedOnGeneration == 0
	}
	return parent.preview.ResumePrepared && parent.firstResume.resumeProof != nil && parent.preview.Discovery.snapshot != nil &&
		reflect.DeepEqual(*parent.preview.Discovery.snapshot, parent.firstResume.Snapshot)
}

func firstPreparedParentMatches(parent *ApprovedSetupPreview, prepared FirstInstallPreparation) bool {
	if !firstWorkflowParent(parent) {
		return false
	}
	if parent.firstResume != nil {
		return reflect.DeepEqual(prepared, *parent.firstResume)
	}
	return prepared.resumeProof == nil && parent.preview.Plan.Runtime == prepared.Snapshot.Runtime && prepared.Snapshot.Runtime.Generation == 1 && len(prepared.Snapshot.Installation.Resources) == 0
}

func preparedFirstJournalProof(before Snapshot, target TrustTarget, loaded FileEffectJournalSnapshot, present bool, keys map[string]FileStamp, platform Platform) (*firstPreparedResumeProof, error) {
	proof := &firstPreparedResumeProof{keys: keys}
	if present {
		j := loaded.Journal
		if len(j.Effects)+len(j.Directories)+len(j.ManifestDirectories)+len(j.Quarantines) != 0 || len(j.Services) > 2 {
			return nil, ErrSetupWorkflow
		}
		for _, effect := range j.Trusts {
			// A declined attempt applied nothing; only a later one may commit.
			if effect.Phase == EffectNotApplied && effect.Target == target && proof.trust == nil {
				continue
			}
			if proof.trust != nil || effect.Phase != EffectCommitted || effect.Target != target || effect.After == nil {
				return nil, ErrSetupWorkflow
			}
			copy := effect
			proof.trust = &copy
		}
		files, err := NewLocalLaunchAgentFiles(before.Runtime, platform)
		if err != nil {
			return nil, err
		}
		seenDirectory := false
		for _, effect := range j.Services {
			if effect.Phase != EffectCommitted || effect.Agent != files.Agent() || effect.Repair != nil {
				return nil, ErrSetupWorkflow
			}
			switch effect.Action {
			case ServiceDirectory:
				observed, err := files.ReadDirectory()
				if seenDirectory || err != nil || effect.AfterDirectory == nil || observed != *effect.AfterDirectory {
					return nil, ErrSetupWorkflow
				}
				seenDirectory = true
			case ServiceFile:
				observed, err := files.Read(files.Agent())
				if proof.service != nil || err != nil || effect.AfterFile == nil || observed.Proof != *effect.AfterFile || ownedAgentFile(before, files.Agent(), observed) != nil {
					return nil, ErrSetupWorkflow
				}
				copy := effect
				proof.service = &copy
			default:
				return nil, ErrSetupWorkflow // No bootstrap/bootout can be repeated.
			}
		}
	}
	for _, resource := range before.Installation.Resources {
		switch resource.Kind {
		case ResourceTrust:
			if proof.trust == nil || resource.Stamp != (ResourceStamp{Path: target.Certificate.Path, Identity: proof.trust.After.RecordIdentity, SHA256: proof.trust.After.RecordSHA256}) {
				return nil, ErrSetupWorkflow
			}
		case ResourceService:
			if proof.service == nil {
				return nil, ErrSetupWorkflow
			}
		default:
			return nil, ErrSetupWorkflow
		}
	}
	return proof, nil
}

// Reuse a committed, owned plist only after the fresh SSL observation. The
// recorded file write is never dispatched again, nor inferred from bytes alone.
func reusePreparedFirstServiceFiles(ctx context.Context, trust *ApprovedFirstSSLTrust) (FirstLaunchAgentPreparation, error) {
	if trust == nil || trust.state == nil {
		return FirstLaunchAgentPreparation{}, ErrSetupApproval
	}
	n := trust.state
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.serviceFilesConsumed || n.completed == nil || n.parent.firstResume == nil || n.prepared.resumeProof.service == nil || n.parent.validate(ctx, n.environment.Platform, n.environment.Clock()) != nil {
		return FirstLaunchAgentPreparation{}, ErrSetupApproval
	}
	n.serviceFilesConsumed = true
	before := n.completed.Snapshot
	files, err := NewLocalLaunchAgentFiles(before.Runtime, n.environment.Platform)
	if err != nil {
		return FirstLaunchAgentPreparation{}, err
	}
	observed, err := files.Read(files.Agent())
	if err != nil || observed.Proof != *n.prepared.resumeProof.service.AfterFile || ownedAgentFile(before, files.Agent(), observed) != nil {
		return FirstLaunchAgentPreparation{}, ErrServiceConflict
	}
	result := FirstLaunchAgentPreparation{Snapshot: before, FileCommitted: true}
	n.serviceFiles = &result
	return result, nil
}

// An already published origin can only be reserved exactly. A collision is
// repair-required; there is no high-port fallback or foreign process stop.
func reservePreparedFirstEndpoint(ctx context.Context, runtime RuntimeConfig) (*EndpointLease, error) {
	if ctx == nil || ctx.Err() != nil || runtime.Validate() != nil {
		return nil, ErrInvalidModel
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var config net.ListenConfig
	listener, err := config.Listen(ctx, "tcp4", runtime.Listen)
	if err != nil {
		return nil, ErrEndpointRepair
	}
	if ctx.Err() != nil || listener.Addr().String() != runtime.Listen {
		_ = listener.Close()
		return nil, ErrEndpointRepair
	}
	return &EndpointLease{listener: listener, endpoint: EndpointCandidate{Listen: runtime.Listen, Origin: runtime.Origin}}, nil
}
