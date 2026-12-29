package setup

import (
	"context"
	"reflect"
	"slices"
)

// Configuration progress only. It never asserts that Excel has an open book,
// that an AI application connected, or that a wizard probe represents a client.
type FirstClientPreparation struct {
	ClientAdditionResult
	Configured bool
}

type firstClientBoundary struct {
	service    firstServiceStartBoundary
	checkpoint func(string) error
}

func PrepareApprovedFirstClients(ctx context.Context, trust *ApprovedFirstSSLTrust) (FirstClientPreparation, error) {
	return prepareApprovedFirstClients(ctx, trust, firstClientBoundary{})
}

// Continue only the same native initial-workflow approval after successful
// manifest ownership. Do not manufacture an additive-install approval by
// rewriting its snapshot, effect list, digest or original consent deadline.
func prepareApprovedFirstClients(ctx context.Context, trust *ApprovedFirstSSLTrust, boundary firstClientBoundary) (FirstClientPreparation, error) {
	var result FirstClientPreparation
	if ctx == nil || trust == nil || trust.state == nil {
		return result, ErrSetupApproval
	}
	native := trust.state
	native.mu.Lock()
	defer native.mu.Unlock()
	manifest := native.manifest
	if native.clientsConsumed || manifest == nil || !manifest.ManifestCommitted || manifest.ManifestPending || manifest.DirectoryPending || manifest.OwnershipPending || native.completed == nil || native.serviceStart == nil {
		return result, ErrSetupApproval
	}
	native.clientsConsumed = true // All copies share a one-shot continuation.
	environment := native.environment
	clock := environment.Clock
	before := manifest.Snapshot
	result.Snapshot = before
	last := before.Installation.UpdatedAt
	consent := func() error {
		now := clock()
		if now.Before(last) || native.parent.validate(ctx, environment.Platform, now) != nil {
			return ErrSetupApproval
		}
		last = now
		return nil
	}
	if consent() != nil || !firstWorkflowParent(&native.parent) {
		return result, ErrSetupApproval
	}
	remaining := native.parent.preview.Plan.ExpiresAt.Sub(clock())
	if remaining <= 0 {
		return result, ErrSetupApproval
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	if boundary.checkpoint != nil && boundary.checkpoint("before-first-clients") != nil || consent() != nil {
		return result, ErrSetupApproval
	}
	// Owner-authenticated TLS reads reload private state themselves. Do not hold
	// the installation lock across this check, or substitute a PID/port for it.
	observer, err := observeFirstManifestService(ctx, native, before, boundary.service)
	if err != nil {
		return result, ErrServiceConflict
	}
	makeLaunchd := boundary.service.launchd
	if makeLaunchd == nil {
		makeLaunchd = func(platform Platform, snapshot Snapshot) (LaunchdAdapter, error) {
			return NewLocalLaunchd(snapshot.Runtime, platform)
		}
	}
	launchd, err := makeLaunchd(environment.Platform, before)
	if err != nil || launchd == nil {
		return result, ErrServiceUnavailable
	}
	agents, err := NewLocalLaunchAgentFiles(before.Runtime, environment.Platform)
	if err != nil {
		return result, ErrServiceConflict
	}
	manifests, err := NewLocalManifestFiles(before.Runtime, environment.Platform)
	if err != nil {
		return result, ErrManifestConflict
	}
	state, err := OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return result, ErrStateConflict
	}
	defer state.Close()
	protected := native.prepared
	protected.Snapshot = before
	guard := func() error {
		if consent() != nil {
			return ErrSetupApproval
		}
		if validateFirstProtectedPreparation(ctx, state, environment, protected) != nil {
			return ErrStateConflict
		}
		proof, err := observeFirstHeldTrust(ctx, observer, state)
		if err != nil || proof != native.completed.Proof || !proof.NarrowSSL {
			return ErrTrustConflict
		}
		file, err := agents.Read(agents.Agent())
		if err != nil || file.Proof != native.serviceStart.Status.File || ownedAgentFile(before, agents.Agent(), file) != nil {
			return ErrServiceConflict
		}
		service, err := launchd.Inspect(ctx, agents.Agent())
		if err != nil || service != native.serviceStart.Status.Service || !service.Loaded || service.ProcessID != native.serviceStart.ConsumerPID {
			return ErrServiceConflict
		}
		manifestFile, err := manifests.Read(manifests.Target())
		if err != nil {
			return ErrManifestConflict
		}
		if _, _, err := ownedManifestFile(before, manifests.Target(), manifestFile); err != nil {
			return ErrManifestConflict
		}
		// Enrollment may legitimately have been redeemed by this point. Read and
		// validate its committed private authority; never issue/revoke/re-pair it.
		if _, err := readManifestEnrollment(state); err != nil {
			return ErrEnrollment
		}
		return consent()
	}
	if err := guard(); err != nil {
		return result, err
	}
	// Native sealed before-images/selection survive prerequisite generations.
	// The fixed runtime path/command must still derive exactly the approved edit.
	for _, client := range native.parent.preview.Discovery.Clients {
		edit, err := discoveryClientEdit(client, before.Runtime)
		if err != nil || !reflect.DeepEqual(edit, native.parent.preview.edits[client.Client]) {
			return result, ErrSetupApproval
		}
	}
	for _, resource := range before.Installation.Resources {
		if resource.Kind == ResourceClient {
			return result, ErrStateConflict // A rerun needs a fresh existing-install plan.
		}
	}
	result.ClientAdditionResult, err = applyApprovedSelectedClients(ctx, state, before, &native.parent, clock, environment.Random, boundary.checkpoint, guard)
	if err != nil {
		return result, ErrClientFileOutcome // Keep truthful partial file/ownership receipts.
	}
	if consent() != nil || state.Close() != nil {
		return result, ErrClientFileOutcome
	}
	if _, err := observeFirstManifestService(ctx, native, result.Snapshot, boundary.service); err != nil || consent() != nil {
		return result, ErrServiceConflict
	}
	result.Configured = true
	copy := result
	copy.Snapshot.Installation.Resources = slices.Clone(result.Snapshot.Installation.Resources)
	copy.Changed = slices.Clone(result.Changed)
	copy.PreparedDirectories = slices.Clone(result.PreparedDirectories)
	native.clients = &copy
	return result, nil
}
