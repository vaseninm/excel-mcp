package setup

import (
	"context"
	"reflect"
	"slices"
	"time"
)

// A service/descriptor receipt, not Excel or AI client readiness. Unknown
// outcomes keep the private journal and never acquire a repeat-start token.
type FirstLaunchAgentStartResult struct {
	Snapshot         Snapshot
	Status           LaunchAgentStatus
	HandoffPrepared  bool
	HandoffPending   bool
	ListenerConsumed bool
	ConsumerPID      int
	StartCommitted   bool
	ServicePending   bool
	ServiceReady     bool
}

type firstServiceStartBoundary struct {
	launchd    func(Platform, Snapshot) (LaunchdAdapter, error)
	verifier   func(Platform, StateBackend) RelayIdentityVerifier
	trust      func(Platform, Snapshot, TrustTarget, TrustConsent, func() time.Time) (TrustEffectAdapter, error)
	checkpoint func(string) error
}

// This native continuation is available only after the same owner's successful
// first SSL and owned plist phases. The retained socket is transferred exactly
// once; no close/rebind window, client process or arbitrary command is added.
func StartApprovedFirstLaunchAgent(ctx context.Context, trust *ApprovedFirstSSLTrust, lease *EndpointLease) (FirstLaunchAgentStartResult, error) {
	return startApprovedFirstLaunchAgent(ctx, trust, lease, firstServiceStartBoundary{})
}

func startApprovedFirstLaunchAgent(ctx context.Context, trust *ApprovedFirstSSLTrust, lease *EndpointLease, boundary firstServiceStartBoundary) (FirstLaunchAgentStartResult, error) {
	var result FirstLaunchAgentStartResult
	if ctx == nil || trust == nil || trust.state == nil || lease == nil {
		return result, ErrSetupApproval
	}
	native := trust.state
	native.mu.Lock()
	defer native.mu.Unlock()
	prepared := native.serviceFiles
	if native.serviceStartConsumed || prepared == nil || !prepared.FileCommitted || prepared.FilePending || prepared.DirectoryPending || prepared.OwnershipPending || native.completed == nil || !native.completed.SSLVerified {
		return result, ErrSetupApproval
	}
	native.serviceStartConsumed = true
	environment := native.environment
	clock := environment.Clock
	remaining := native.parent.preview.Plan.ExpiresAt.Sub(clock())
	if remaining <= 0 {
		return result, ErrSetupApproval
	}
	// Covers observation, local IPC, bootstrap and HTTPS readiness together.
	if remaining > MaxInitialListenerLifetime {
		remaining = MaxInitialListenerLifetime
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	guard := func() error { return native.parent.validate(ctx, environment.Platform, clock()) }
	check := func(stage string) error {
		if guard() != nil || boundary.checkpoint != nil && boundary.checkpoint(stage) != nil || guard() != nil {
			return ErrServiceOutcome
		}
		return nil
	}
	if check("before-service-start") != nil {
		return result, ErrSetupApproval
	}
	before := prepared.Snapshot
	state, err := OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return result, ErrServiceConflict
	}
	defer state.Close()
	current, err := state.Load()
	protectedPreparation := native.prepared
	protectedPreparation.Snapshot = before
	if err != nil || !reflect.DeepEqual(current, before) || validateFirstTrustPreparation(ctx, state, environment, protectedPreparation) != nil {
		return result, ErrServiceConflict
	}
	target, err := LoadManagedTrustTarget(environment.Platform, environment.StateBackend, before, clock())
	if err != nil || target != native.prepared.TrustTarget || state.Close() != nil {
		return result, ErrServiceConflict
	}
	result.Snapshot = before
	files, err := NewLocalLaunchAgentFiles(before.Runtime, environment.Platform)
	if err != nil {
		return result, ErrServiceConflict
	}
	makeLaunchd := boundary.launchd
	if makeLaunchd == nil {
		makeLaunchd = func(platform Platform, snapshot Snapshot) (LaunchdAdapter, error) {
			return NewLocalLaunchd(snapshot.Runtime, platform)
		}
	}
	launchd, err := makeLaunchd(environment.Platform, before)
	if err != nil || launchd == nil {
		return result, ErrServiceUnavailable
	}
	verifier := RelayIdentityVerifier(LocalRelayIdentityVerifier{Platform: environment.Platform, Backend: environment.StateBackend})
	if boundary.verifier != nil {
		verifier = boundary.verifier(environment.Platform, environment.StateBackend)
	}
	if verifier == nil {
		return result, ErrServiceUnavailable
	}
	makeTrust := boundary.trust
	if makeTrust == nil {
		makeTrust = func(platform Platform, snapshot Snapshot, target TrustTarget, consent TrustConsent, clock func() time.Time) (TrustEffectAdapter, error) {
			native, err := NewLocalMacSSLTrustNative(platform, snapshot, target)
			if err != nil {
				return nil, err
			}
			return NewMacSSLTrustAdapter(platform, target, consent, clock, native)
		}
	}
	observer, err := makeTrust(environment.Platform, before, target, native.consent, clock)
	if err != nil || observer == nil || observer.Target() != target {
		return result, ErrServiceUnavailable
	}
	freshTrust := func() error {
		proof, err := observer.Observe(ctx)
		if err != nil || !proof.valid() || !proof.NarrowSSL || proof != native.completed.Proof || guard() != nil {
			return ErrServiceConflict
		}
		return nil
	}
	if freshTrust() != nil {
		return result, ErrServiceConflict
	}
	status, err := ObserveLaunchAgent(ctx, before, environment.Platform, files, launchd, verifier)
	if err != nil || status.Service.Loaded || status.Ready {
		return result, ErrServiceRepair // Existing job is never first-start authority.
	}
	result.Status = status
	id, err := newClientAdditionEffectID(environment.Random)
	if err != nil {
		return result, ErrServiceUnavailable
	}
	journal, err := NewPrivateServiceEffectJournal(environment.Platform, environment.StateBackend, before)
	if err != nil || check("before-handoff") != nil {
		return result, ErrServiceConflict
	}
	state, err = OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return result, ErrServiceConflict
	}
	defer state.Close()
	// Prepare takes the lease mutex itself. No installation lock is retained
	// across Serve/bootstrap/HTTPS, which independently reload the private pair.
	result.HandoffPending = true
	handoff, err := PrepareInitialListenerHandoff(ctx, state, before, lease, clock())
	if err != nil {
		return result, ErrServiceOutcome
	}
	result.HandoffPrepared = true
	defer handoff.Close()
	if state.Close() != nil || check("handoff-prepared") != nil {
		return result, ErrServiceOutcome
	}
	handoffContext, stopHandoff := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- handoff.Serve(handoffContext) }()
	// Always finish owned IPC before returning, including bootstrap failure.
	joined := false
	defer func() {
		stopHandoff()
		if !joined {
			<-done
		}
	}()
	guardedJournal := firstStartJournal{ServiceEffectJournalAccess: journal, guard: guard}
	guardedLaunchd := firstStartLaunchd{LaunchdAdapter: launchd, beforeBootstrap: func() error {
		if check("before-bootstrap") != nil || freshTrust() != nil {
			return ErrServiceConflict
		}
		state, err := OpenPrivateState(environment.Platform, environment.StateBackend, false)
		if err != nil {
			return ErrServiceConflict
		}
		defer state.Close()
		if validateFirstProtectedPreparation(ctx, state, environment, protectedPreparation) != nil || state.Close() != nil || guard() != nil {
			return ErrServiceConflict
		}
		return nil
	}}
	result.ServicePending = true
	publication, err := StartJournalledLaunchAgent(ctx, before, environment.Platform, files, guardedLaunchd, verifier, guardedJournal, id, clock)
	result.Status, result.ServiceReady = publication.Status, publication.Status.Ready
	if publication.Journal != nil {
		result.ServicePending = false
		for _, effect := range publication.Journal.Journal.Services {
			if effect.ID == id {
				result.StartCommitted = effect.Phase == EffectCommitted
				result.ServicePending = !result.StartCommitted
			}
		}
	}
	// Observe a committed consume even when bootstrap's reply was lost. This
	// is read-only partial evidence, never proof that the service is ready.
	if record, err := observeFirstListenerConsumption(environment, before); err == nil {
		result.ListenerConsumed, result.ConsumerPID, result.HandoffPending = true, record.ConsumerPID, false
	}
	if err != nil || !result.ServiceReady || !result.StartCommitted || check("service-committed") != nil {
		return result, ErrServiceOutcome
	}
	// Read the durable consumer identity rather than believing a launchd label,
	// socket ACK or HTTP status in isolation. A lost ACK remains conservatively
	// partial even if the relay subsequently verifies: never send the FD again.
	if !result.ListenerConsumed || result.ConsumerPID != result.Status.Service.ProcessID {
		return result, ErrServiceOutcome
	}
	if freshTrust() != nil || check("listener-verified") != nil {
		return result, ErrServiceOutcome
	}
	select {
	case err := <-done:
		joined = true
		if err != nil {
			return result, ErrServiceOutcome
		}
	case <-ctx.Done():
		return result, ErrServiceOutcome
	}
	if handoff.Close() != nil || guard() != nil {
		return result, ErrServiceOutcome
	}
	copy := result
	copy.Snapshot.Installation.Resources = slices.Clone(result.Snapshot.Installation.Resources)
	native.serviceStart = &copy
	return result, nil
}

func observeFirstListenerConsumption(environment DiscoveryEnvironment, before Snapshot) (InitialListenerRecord, error) {
	state, err := OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return InitialListenerRecord{}, ErrInitialListener
	}
	defer state.Close()
	current, loadErr := state.Load()
	record, _, recordErr := readInitialListener(state)
	if loadErr != nil || recordErr != nil || !reflect.DeepEqual(current, before) || record.Phase != EffectCommitted || record.RuntimeSHA256 != before.Installation.RuntimeSHA256 ||
		record.InstallationID != before.Runtime.InstallationID || record.Endpoint != (EndpointCandidate{Listen: before.Runtime.Listen, Origin: before.Runtime.Origin}) || state.Close() != nil {
		return InitialListenerRecord{}, ErrInitialListener
	}
	return record, nil
}

// Checks original owner approval at every durable checkpoint, without keeping
// the installation write lock during native or owner-authenticated network I/O.
type firstStartJournal struct {
	ServiceEffectJournalAccess
	guard func() error
}

func (journal firstStartJournal) Snapshot() (Snapshot, error) {
	if journal.guard() != nil {
		return Snapshot{}, ErrSetupApproval
	}
	return journal.ServiceEffectJournalAccess.Snapshot()
}
func (journal firstStartJournal) Load() (FileEffectJournalSnapshot, error) {
	if journal.guard() != nil {
		return FileEffectJournalSnapshot{}, ErrSetupApproval
	}
	return journal.ServiceEffectJournalAccess.Load()
}
func (journal firstStartJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	if journal.guard() != nil {
		return FileEffectJournalSnapshot{}, ErrSetupApproval
	}
	return journal.ServiceEffectJournalAccess.Publish(before, next)
}

type firstStartLaunchd struct {
	LaunchdAdapter
	beforeBootstrap func() error
}

func (adapter firstStartLaunchd) Bootstrap(ctx context.Context, agent LaunchAgent) error {
	if adapter.beforeBootstrap() != nil || ctx.Err() != nil {
		return ErrServiceConflict
	}
	return adapter.LaunchdAdapter.Bootstrap(ctx, agent)
}
