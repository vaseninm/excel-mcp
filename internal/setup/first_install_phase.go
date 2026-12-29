package setup

import (
	"context"
	"net"
	"path"
	"reflect"
	"time"

	"excel-mcp/internal/auth"
)

// Internal workflow progress only, never a finished-install or live-readiness
// report. The caller retains the endpoint lease through later service handoff.
// No trust/native service/manifest/client/invitation capability exists here.
type FirstInstallPreparation struct {
	Snapshot                Snapshot
	TLS                     TLSMaterialInfo
	TrustTarget             TrustTarget // Public exact CA/scope to display for separate consent.
	OwnerCredentialPrepared bool
	RecoveryPrepared        bool
	resumeProof             *firstPreparedResumeProof
}

// Package-private failure fixture, not selectable by CLI/JSON/environment.
type firstInstallPhaseBoundary struct{ checkpoint func(string) error }

func PrepareApprovedFirstInstallation(ctx context.Context, environment DiscoveryEnvironment, approval *ApprovedSetupPreview, lease *EndpointLease) (FirstInstallPreparation, error) {
	return prepareApprovedFirstInstallation(ctx, environment, approval, lease, firstInstallPhaseBoundary{})
}

func prepareApprovedFirstInstallation(ctx context.Context, environment DiscoveryEnvironment, approval *ApprovedSetupPreview, lease *EndpointLease, boundary firstInstallPhaseBoundary) (FirstInstallPreparation, error) {
	var result FirstInstallPreparation
	clock := environment.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	if approval == nil || lease == nil || approval.validate(ctx, environment.Platform, clock()) != nil || approval.preview.Discovery.snapshot != nil || approval.preview.Plan.BasedOnGeneration != 0 || approval.preview.Plan.Runtime.Generation != 1 {
		return result, ErrSetupApproval
	}
	preview := approval.preview
	if !reflect.DeepEqual(preview.Plan.Effects, expectedPreviewEffects(preview)) {
		return result, ErrSetupApproval
	}
	// Protect the actual held socket through all private publication. A closed
	// lease/cached endpoint or a JSON/synthetic listener cannot satisfy this.
	lease.mu.Lock()
	defer lease.mu.Unlock()
	listener, ok := lease.listener.(*net.TCPListener)
	if !ok || listener == nil || lease.endpoint != (EndpointCandidate{Listen: preview.Plan.Runtime.Listen, Origin: preview.Plan.Runtime.Origin}) || listener.Addr() == nil || listener.Addr().String() != lease.endpoint.Listen {
		return result, ErrEndpointProbe
	}
	check := func(point string) error {
		if approval.validate(ctx, environment.Platform, clock()) != nil {
			return ErrSetupApproval
		}
		if boundary.checkpoint != nil && boundary.checkpoint(point) != nil {
			return ErrStateDurability
		}
		return nil
	}
	// Refuse changed profiles/policies before publishing any private state. All
	// targets are still selected from the sealed native discovery, never IPC.
	for _, client := range preview.Discovery.Clients {
		if err := recheckAdditionProfile(approval, client); err != nil {
			return result, err
		}
		if client.NeedsDirectory {
			if err := recheckAdditionDirectories(client, nil, environment.Platform.UserID); err != nil {
				return result, err
			}
		} else {
			target := ClientTarget{Client: client.Client, Path: client.ConfigPath}
			files, err := NewLocalClientFiles(environment.Platform.UserID, []ClientTarget{target})
			if err != nil {
				return result, err
			}
			current, err := files.Read(target)
			if err != nil || !sameClientFile(current, client.file) {
				return result, ErrClientFileConflict
			}
		}
	}
	if err := check("before-private"); err != nil {
		return result, err
	}
	state, err := OpenPrivateState(environment.Platform, environment.StateBackend, true)
	if err != nil {
		return result, err
	}
	defer state.Close()
	result.Snapshot, err = state.InitializeJournalled(preview.Plan.Runtime, clock())
	if err != nil {
		return result, err
	} // Existing/partial/manual state is never adopted or reset.
	if err := check("private-committed"); err != nil {
		return result, err
	}
	tls, err := NewPrivateTLSMaterial(state)
	if err != nil {
		return result, err
	}
	result.TLS, err = tls.Initialize(clock(), environment.Random)
	if err != nil {
		return result, err
	}
	if err := check("tls-committed"); err != nil {
		return result, err
	}
	if _, err := auth.InitializeFreshPairing(auth.PairingConfig{Directory: path.Join(result.Snapshot.Runtime.StateDir, "auth"), Random: environment.Random}); err != nil {
		return result, ErrStateDurability
	}
	result.OwnerCredentialPrepared = true
	if err := check("owner-committed"); err != nil {
		return result, err
	}
	keyring, err := auth.InitializeFreshKeyring(auth.KeyringConfig{Directory: path.Join(result.Snapshot.Runtime.StateDir, "recovery"), Random: environment.Random})
	if err != nil {
		return result, ErrStateDurability
	}
	keyring.Close()
	result.RecoveryPrepared = true
	if err := check("recovery-committed"); err != nil {
		return result, err
	}
	result.TrustTarget, err = LoadManagedTrustTarget(environment.Platform, environment.StateBackend, result.Snapshot, clock())
	if err != nil || result.TrustTarget.Fingerprint != result.TLS.CAFingerprint {
		return result, ErrTrustConflict
	}
	if err := check("ready-for-separate-trust"); err != nil {
		return result, err
	}
	if err := state.Close(); err != nil {
		return result, err
	}
	return result, nil
}
