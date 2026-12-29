package setup

import (
	"context"
	"errors"
	"path"
	"reflect"
	"slices"
	"time"
)

// Internal configuration progress, never taskpane/enrollment/live workbook
// readiness. Invitation contents are not a result, JSON field or CLI argument.
type FirstManifestPreparation struct {
	Snapshot           Snapshot
	EnrollmentPrepared bool
	EnrollmentPending  bool
	InvitationIssued   bool
	InvitationPending  bool
	InvitationExpiry   time.Time
	DirectoryPrepared  bool
	DirectoryPending   bool
	ManifestCommitted  bool
	ManifestPending    bool
	OwnershipPending   bool
}

type firstManifestBoundary struct {
	service    firstServiceStartBoundary
	checkpoint func(string) error
}

func PrepareApprovedFirstManifest(ctx context.Context, trust *ApprovedFirstSSLTrust) (FirstManifestPreparation, error) {
	return prepareApprovedFirstManifest(ctx, trust, firstManifestBoundary{})
}

func prepareApprovedFirstManifest(ctx context.Context, trust *ApprovedFirstSSLTrust, boundary firstManifestBoundary) (FirstManifestPreparation, error) {
	var result FirstManifestPreparation
	if ctx == nil || trust == nil || trust.state == nil {
		return result, ErrSetupApproval
	}
	native := trust.state
	native.mu.Lock()
	defer native.mu.Unlock()
	started := native.serviceStart
	if native.manifestConsumed || started == nil || !started.ServiceReady || !started.StartCommitted || started.ServicePending || !started.ListenerConsumed || started.HandoffPending {
		return result, ErrSetupApproval
	}
	native.manifestConsumed = true
	environment := native.environment
	clock := environment.Clock
	remaining := native.parent.preview.Plan.ExpiresAt.Sub(clock())
	if remaining <= 0 {
		return result, ErrSetupApproval
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	guard := func() error { return native.parent.validate(ctx, environment.Platform, clock()) }
	check := func(stage string) error {
		if guard() != nil || boundary.checkpoint != nil && boundary.checkpoint(stage) != nil || guard() != nil {
			return ErrManifestOutcome
		}
		return nil
	}
	if check("before-first-manifest") != nil {
		return result, ErrSetupApproval
	}
	before := started.Snapshot
	observer, err := observeFirstManifestService(ctx, native, before, boundary.service)
	if err != nil {
		return result, ErrManifestUnavailable
	}
	files, err := NewLocalManifestFiles(before.Runtime, environment.Platform)
	if err != nil {
		return result, ErrManifestUnavailable
	}
	parent, directory, err := files.readDirectoryEvidence()
	if err != nil {
		return result, ErrManifestUnavailable // Never create Office containers/parents.
	}
	needed := 1
	if !directory.Exists {
		needed++
	}
	result.Snapshot = before
	directoryID, err := newClientAdditionEffectID(environment.Random)
	if err != nil {
		return result, ErrManifestUnavailable
	}
	manifestID, err := newClientAdditionEffectID(environment.Random)
	if err != nil || manifestID == directoryID {
		return result, ErrManifestUnavailable
	}
	var expectedLedger *EnrollmentDocument
	requireMissingLedger := true
	preflight := func(state *PrivateState, snapshot Snapshot) error {
		if guard() != nil || !reflect.DeepEqual(snapshot, before) {
			return ErrManifestConflict
		}
		prepared := native.prepared
		prepared.Snapshot = before
		if validateFirstProtectedPreparation(ctx, state, environment, prepared) != nil || validateFirstWorkflowEffectCapacity(state, needed) != nil {
			return ErrManifestConflict
		}
		proof, err := observeFirstHeldTrust(ctx, observer, state)
		if err != nil || proof != native.completed.Proof || !proof.NarrowSSL {
			return ErrManifestConflict
		}
		actualParent, actualDirectory, err := files.readDirectoryEvidence()
		if err != nil || actualParent != parent || actualDirectory != directory {
			return ErrManifestConflict
		}
		if actualDirectory.Exists {
			file, err := files.Read(files.Target())
			if err != nil || file.Proof.Exists {
				return ErrManifestConflict
			}
		}
		for _, resource := range snapshot.Installation.Resources {
			if resource.Kind == ResourceManifest || resource.Kind == ResourceClient {
				return ErrManifestConflict
			}
		}
		return nil
	}
	state, err := OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return result, ErrManifestConflict
	}
	defer state.Close()
	current, err := state.Load()
	if err != nil || preflight(state, current) != nil {
		return result, ErrManifestConflict
	}
	// Reuse only a protected, committed empty ledger. A missing ledger may be
	// explicitly initialized here; corrupt/partial/manual auth is never repaired.
	bootstrap, openErr := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(before.Runtime.StateDir, "auth/bootstrap"), environment.Platform.UserID, false)
	if openErr == nil {
		if bootstrap.Close() != nil {
			return result, ErrManifestConflict
		}
		document, err := readManifestEnrollment(state)
		if err != nil || len(document.Invitations)+len(document.Credentials)+len(document.Sessions) != 0 {
			return result, ErrManifestConflict
		}
		expectedLedger, requireMissingLedger = &document, false
	} else if !errors.Is(openErr, ErrStateMissing) {
		return result, ErrManifestConflict
	}
	if state.Close() != nil {
		return result, ErrManifestConflict
	}
	store := PrivateEnrollmentStore{Platform: environment.Platform, Backend: environment.StateBackend, Expected: before.Runtime,
		setupGuard: func(state *PrivateState, snapshot Snapshot) error {
			if preflight(state, snapshot) != nil {
				return ErrManifestConflict
			}
			if requireMissingLedger {
				directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(before.Runtime.StateDir, "auth/bootstrap"), environment.Platform.UserID, false)
				if directory != nil {
					_ = directory.Close()
				}
				if !errors.Is(err, ErrStateMissing) {
					return ErrManifestConflict
				}
				return nil
			}
			document, err := readManifestEnrollment(state)
			if err != nil || expectedLedger != nil && !reflect.DeepEqual(document, *expectedLedger) ||
				expectedLedger == nil && (document.Sequence != 1 || len(document.Invitations)+len(document.Credentials)+len(document.Sessions) != 0) {
				return ErrManifestConflict
			}
			return nil
		}}
	registry, err := NewEnrollmentRegistry(store, before.Runtime, clock, environment.Random)
	if err != nil || check("before-enrollment") != nil {
		return result, ErrManifestUnavailable
	}
	if requireMissingLedger {
		result.EnrollmentPending = true
		if registry.Initialize(ctx) != nil {
			return result, ErrManifestOutcome
		}
		requireMissingLedger = false
	}
	result.EnrollmentPending, result.EnrollmentPrepared = false, true
	loaded, err := store.Load(ctx)
	if err != nil || check("enrollment-committed") != nil {
		return result, ErrManifestOutcome
	}
	expectedLedger = &loaded.Document
	result.InvitationPending = true
	invitation, err := registry.Issue(ctx, MaxInvitationLifetime)
	if err != nil {
		return result, ErrManifestOutcome
	}
	result.InvitationIssued, result.InvitationPending = true, false
	if check("invitation-committed") != nil {
		return result, ErrManifestOutcome
	}
	state, err = OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return result, ErrManifestOutcome
	}
	defer state.Close()
	current, err = state.Load()
	if err != nil || preflight(state, current) != nil {
		return result, ErrManifestOutcome
	}
	ledger, err := readManifestEnrollment(state)
	if err != nil {
		return result, ErrManifestOutcome
	}
	want := enrollmentDigest(before.Runtime.InstallationID, before.Runtime.Origin, invitation)
	for _, entry := range ledger.Invitations {
		if entry.Digest == want && entry.Phase == InvitationPending {
			result.InvitationExpiry = entry.ExpiresAt
		}
	}
	if result.InvitationExpiry.IsZero() || !clock().Before(result.InvitationExpiry) {
		return result, ErrManifestOutcome
	}
	if !directory.Exists {
		if check("before-wef-directory") != nil {
			return result, ErrManifestOutcome
		}
		result.DirectoryPending = true
		if _, err := prepareJournalledManifestDirectory(ctx, state, files, directoryID, clock, guard); err != nil {
			return result, ErrManifestOutcome
		}
		result.DirectoryPending, result.DirectoryPrepared = false, true
		if check("wef-directory-committed") != nil {
			return result, ErrManifestOutcome
		}
	}
	if check("before-manifest-file") != nil {
		return result, ErrManifestOutcome
	}
	checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), manifestID, clock)
	if err != nil {
		return result, ErrManifestOutcome
	}
	authority, intent, prepared, commit := checkpoints.Authority, checkpoints.Intent, checkpoints.Prepared, checkpoints.Commit
	checkpoints.Authority = func() (EnrollmentDocument, error) {
		if guard() != nil {
			return EnrollmentDocument{}, ErrSetupApproval
		}
		return authority()
	}
	checkpoints.Intent = func(target ManifestTarget, before, desired FileProof) error {
		if guard() != nil || intent(target, before, desired) != nil {
			return ErrManifestOutcome
		}
		return check("manifest-intent")
	}
	checkpoints.Prepared = func(target ManifestTarget, file ClientPreparedFile) error {
		if guard() != nil || prepared(target, file) != nil {
			return ErrManifestOutcome
		}
		return check("manifest-prepared")
	}
	checkpoints.Commit = func(file ManifestFile) error {
		if commit(file) != nil {
			return ErrManifestOutcome
		}
		return check("manifest-receipt")
	}
	result.ManifestPending = true
	if _, err := files.Install(ctx, before, invitation, clock, checkpoints); err != nil {
		return result, ErrManifestOutcome
	}
	result.ManifestPending, result.ManifestCommitted, result.OwnershipPending = false, true, true
	if check("manifest-file-committed") != nil {
		return result, ErrManifestOutcome
	}
	result.Snapshot, err = PublishCommittedFileResources(ctx, state, before, []string{manifestID}, ResourceFileEvidence{Manifest: files}, clock())
	if err != nil {
		result.Snapshot = before
		return result, ErrManifestOutcome
	}
	result.OwnershipPending = false
	if check("manifest-ownership-committed") != nil || !clock().Before(result.InvitationExpiry) || state.Close() != nil {
		return result, ErrManifestOutcome
	}
	copy := result
	copy.Snapshot.Installation.Resources = slices.Clone(result.Snapshot.Installation.Resources)
	native.manifest = &copy
	return result, nil
}

func observeFirstHeldTrust(ctx context.Context, adapter TrustEffectAdapter, state *PrivateState) (TrustProof, error) {
	if observer, ok := adapter.(interface {
		observeTrustOwnership(context.Context, *PrivateState) (TrustProof, error)
	}); ok {
		return observer.observeTrustOwnership(ctx, state)
	}
	return adapter.Observe(ctx)
}

// Read-only native service + system-trust observation, before taking any
// installation write lock. No bootstrap/stop/repair is called by this phase.
func observeFirstManifestService(ctx context.Context, native *firstSSLTrustApprovalState, before Snapshot, boundary firstServiceStartBoundary) (TrustEffectAdapter, error) {
	environment := native.environment
	makeLaunchd := boundary.launchd
	if makeLaunchd == nil {
		makeLaunchd = func(platform Platform, snapshot Snapshot) (LaunchdAdapter, error) {
			return NewLocalLaunchd(snapshot.Runtime, platform)
		}
	}
	launchd, err := makeLaunchd(environment.Platform, before)
	if err != nil || launchd == nil {
		return nil, ErrServiceUnavailable
	}
	verifier := RelayIdentityVerifier(LocalRelayIdentityVerifier{Platform: environment.Platform, Backend: environment.StateBackend})
	if boundary.verifier != nil {
		verifier = boundary.verifier(environment.Platform, environment.StateBackend)
	}
	files, err := NewLocalLaunchAgentFiles(before.Runtime, environment.Platform)
	if err != nil || verifier == nil {
		return nil, ErrServiceConflict
	}
	status, err := ObserveLaunchAgent(ctx, before, environment.Platform, files, launchd, verifier)
	if err != nil || !status.Ready || status.Service.ProcessID != native.serviceStart.ConsumerPID || status.File != native.serviceStart.Status.File {
		return nil, ErrServiceConflict
	}
	makeTrust := boundary.trust
	if makeTrust == nil {
		makeTrust = func(platform Platform, snapshot Snapshot, target TrustTarget, consent TrustConsent, clock func() time.Time) (TrustEffectAdapter, error) {
			local, err := NewLocalMacSSLTrustNative(platform, snapshot, target)
			if err != nil {
				return nil, err
			}
			return NewMacSSLTrustAdapter(platform, target, consent, clock, local)
		}
	}
	adapter, err := makeTrust(environment.Platform, before, native.prepared.TrustTarget, native.consent, environment.Clock)
	if err != nil || adapter == nil || adapter.Target() != native.prepared.TrustTarget {
		return nil, ErrTrustUnavailable
	}
	proof, err := adapter.Observe(ctx)
	if err != nil || !proof.valid() || !proof.NarrowSSL || proof != native.completed.Proof {
		return nil, ErrTrustConflict
	}
	return adapter, nil
}
