package setup

import (
	"context"
	"time"
)

// Informational exact scope for a separate owner decision, not native trust
// authority. The parent setup approval does not approve this certificate.
type FirstSSLTrustPreview struct {
	Target           TrustTarget
	PlanID           string
	OriginalExpiry   time.Time
	NoAtomicTrustCAS bool
}

// A trusted local launcher supplies the informed decision after displaying
// this preview. It must not ask for or receive the user's macOS password.
type FirstSSLTrustApprover func(context.Context, FirstSSLTrustPreview) (FirstSSLTrustChoice, error)

// Native phase receipts retain independent/partial progress after a failure.
// ConfigurationComplete is not Excel or actual selected-client readiness.
type FirstSetupResult struct {
	Stage                 string
	Preparation           FirstInstallPreparation
	Trust                 FirstSSLTrustResult
	ServiceFiles          FirstLaunchAgentPreparation
	ServiceStart          FirstLaunchAgentStartResult
	Manifest              FirstManifestPreparation
	Clients               FirstClientPreparation
	ConfigurationComplete bool
}

type firstWorkflowBoundary struct {
	private      firstInstallPhaseBoundary
	trust        firstSSLTrustBoundary
	serviceFiles firstServiceFilesBoundary
	serviceStart firstServiceStartBoundary
	manifest     firstManifestBoundary
	clients      firstClientBoundary
	progress     func(SetupFirstProgress) error
}

// Ordered Go-engine orchestration, not a new public CLI/IPC action. The caller
// retains its reserved endpoint lease and displays separate trust consent.
// Every phase uses its existing durable checkpoints; a failed dependent phase
// is never dispatched, retried, rolled back, or silently reported complete.
func ApplyApprovedFirstSetup(ctx context.Context, environment DiscoveryEnvironment, approval *ApprovedSetupPreview, lease *EndpointLease, approveTrust FirstSSLTrustApprover) (FirstSetupResult, error) {
	return applyApprovedFirstSetup(ctx, environment, approval, lease, approveTrust, firstWorkflowBoundary{})
}

func applyApprovedFirstSetup(ctx context.Context, environment DiscoveryEnvironment, approval *ApprovedSetupPreview, lease *EndpointLease, approveTrust FirstSSLTrustApprover, boundary firstWorkflowBoundary) (FirstSetupResult, error) {
	result := FirstSetupResult{Stage: "approval"}
	if environment.Clock == nil {
		environment.Clock = func() time.Time { return time.Now().UTC() }
	}
	clock := environment.Clock
	if ctx == nil || approval == nil || lease == nil || approveTrust == nil || approval.validate(ctx, environment.Platform, clock()) != nil ||
		!firstWorkflowParent(approval) {
		return result, ErrSetupApproval
	}
	remaining := approval.preview.Plan.ExpiresAt.Sub(clock())
	if remaining <= 0 {
		return result, ErrSetupApproval
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	last := approval.approvedAt
	guard := func() error {
		now := clock()
		if now.Before(last) || approval.validate(ctx, environment.Platform, now) != nil {
			return ErrSetupApproval
		}
		last = now
		return nil
	}
	if err := guard(); err != nil {
		return result, err
	}
	advance := func(step string) error {
		result.Stage = step
		if err := guard(); err != nil {
			return err
		}
		if boundary.progress != nil {
			p := firstProgress(result)
			if p.Validate() != nil || boundary.progress(p) != nil {
				return ErrInvalidModel
			}
		}
		// Display/pipe callbacks are not authority and cannot refresh consent.
		return guard()
	}
	var err error
	if err := advance("private-preparation"); err != nil {
		return result, err
	}
	if approval.firstResume != nil {
		result.Preparation = *approval.firstResume
		err = recheckPreparedFirstResume(ctx, environment, result.Preparation)
	} else {
		result.Preparation, err = prepareApprovedFirstInstallation(ctx, environment, approval, lease, boundary.private)
	}
	if err != nil {
		return result, err
	}
	if err := advance("trust-consent"); err != nil {
		return result, err
	}
	preview := FirstSSLTrustPreview{Target: result.Preparation.TrustTarget, PlanID: approval.preview.Plan.PlanID,
		OriginalExpiry: approval.preview.Plan.ExpiresAt, NoAtomicTrustCAS: true}
	choice, err := approveTrust(ctx, preview)
	if err != nil {
		return result, ErrTrustConsent
	} // Never echo owner callback/private UI data.
	if err := guard(); err != nil {
		return result, err
	}
	trust, err := ApprovePreparedFirstSSLTrust(ctx, environment, approval, result.Preparation, choice)
	if err != nil {
		return result, err
	}
	if err := advance("ssl-trust"); err != nil {
		return result, err
	}
	result.Trust, err = applyApprovedFirstSSLTrust(ctx, trust, lease, boundary.trust)
	if err != nil {
		return result, err
	}
	if err := guard(); err != nil {
		return result, err
	}
	if err := advance("service-files"); err != nil {
		return result, err
	}
	if result.Preparation.resumeProof != nil && result.Preparation.resumeProof.service != nil {
		result.ServiceFiles, err = reusePreparedFirstServiceFiles(ctx, trust)
	} else {
		result.ServiceFiles, err = prepareApprovedFirstLaunchAgentFiles(ctx, trust, lease, boundary.serviceFiles)
	}
	if err != nil {
		return result, err
	}
	if err := guard(); err != nil {
		return result, err
	}
	if err := advance("service-start"); err != nil {
		return result, err
	}
	result.ServiceStart, err = startApprovedFirstLaunchAgent(ctx, trust, lease, boundary.serviceStart)
	if err != nil {
		return result, err
	}
	if err := guard(); err != nil {
		return result, err
	}
	if err := advance("manifest"); err != nil {
		return result, err
	}
	// The same read-only service/trust observers are reused; no secondary
	// bootstrap or newly manufactured first-start capability is added.
	boundary.manifest.service = boundary.serviceStart
	result.Manifest, err = prepareApprovedFirstManifest(ctx, trust, boundary.manifest)
	if err != nil {
		return result, err
	}
	if err := guard(); err != nil {
		return result, err
	}
	if err := advance("clients"); err != nil {
		return result, err
	}
	boundary.clients.service = boundary.serviceStart
	result.Clients, err = prepareApprovedFirstClients(ctx, trust, boundary.clients)
	if err != nil {
		return result, err
	}
	if err := guard(); err != nil {
		return result, err
	}
	result.Stage, result.ConfigurationComplete = "configured-waiting-for-activation", true
	return result, nil
}
