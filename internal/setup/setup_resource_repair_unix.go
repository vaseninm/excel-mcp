//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// Test seams are private capabilities, never selectable by input JSON or env.
// The public maintenance entry point always supplies the fixed native adapters.
type resourceRepairFixtureBoundary struct {
	launchd  LaunchdAdapter
	verifier RelayIdentityVerifier
	run      func(context.Context, string, []byte, bool) ([]byte, error)
}

type resourceRepairMaintenanceState struct {
	mu         sync.Mutex
	preview    SetupResourceRepairPreview
	digest     string
	consumed   bool
	closeChild func() error
	applyChild func(context.Context, SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error)
}

func (s *resourceRepairMaintenanceState) expiry() time.Time { return s.preview.ExpiresAt }
func (s *resourceRepairMaintenanceState) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.consumed = true
	if s.closeChild != nil {
		close := s.closeChild
		s.closeChild = nil
		return close()
	}
	return nil
}
func (s *resourceRepairMaintenanceState) apply(ctx context.Context, choice SetupApplyChoice, _ SetupSSLRemovalApprover, _ SetupRecoveryEraseApprover) (SetupMaintenanceResponse, error) {
	return s.applyResource(ctx, SetupResourceRepairChoice{Version: choice.Version, Kind: "effects", Action: choice.Action, PlanID: choice.PlanID, PreviewSHA256: choice.PreviewSHA256, ApproveEffects: choice.ApproveEffects})
}
func (s *resourceRepairMaintenanceState) applyResource(ctx context.Context, choice SetupResourceRepairChoice) (SetupMaintenanceResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	response := SetupMaintenanceResponse{Version: ModelVersion, Action: "repair", Stage: "resource-approval", RecoveryRetained: true, ErrorCode: "RESOURCE_REPAIR_APPROVAL_REQUIRED"}
	if s.consumed {
		return response, ErrSetupApproval
	}
	s.consumed = true
	if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.Kind != s.preview.ChoiceKind || choice.PlanID != s.preview.PlanID || choice.PreviewSHA256 != s.digest {
		return response, ErrSetupApproval
	}
	cancelled, outcome, err := s.applyChild(ctx, choice)
	outcome.Operation = s.preview.Operation
	response.ResourceOutcome = &outcome
	if err != nil {
		response.Stage, response.ErrorCode = "resource-review-required", "RESOURCE_REPAIR_REVIEW_REQUIRED"
		response.ResourceReview = resourceRepairReview(s.preview.Operation)
		return response, err
	}
	response.ErrorCode = ""
	if cancelled {
		response.Stage = "cancelled"
		return response, nil
	}
	outcome.StepComplete = true
	response.Stage = "resource-step-completed-reevaluate"
	response.ResourceOutcome = &outcome
	response.CompletedSteps = []string{s.preview.Operation}
	// A completed resource step is not full installation/client/Excel readiness.
	response.Complete = false
	return response, nil
}

func beginSetupResourceRepair(ctx context.Context, env DiscoveryEnvironment, request SetupMaintenanceRequest, boundary maintenanceBoundary) (session *SetupMaintenanceSession, response SetupMaintenanceResponse, resultErr error) {
	response = SetupMaintenanceResponse{Version: ModelVersion, Action: "repair", Stage: "resource-review-required", RecoveryRetained: true, ErrorCode: "RESOURCE_REPAIR_REVIEW_REQUIRED"}
	if ctx == nil || ctx.Err() != nil || env.Platform.Validate() != nil || env.Platform.OS != "darwin" || request.Version != ModelVersion || request.Repair == nil || request.Repair.Validate() != nil ||
		(SetupReadRequest{Version: request.Version, Discovery: request.Discovery}).Validate() != nil || request.RecoveryPolicy != "" && request.RecoveryPolicy != "retain" {
		return nil, response, ErrInvalidModel
	}
	if env.Clock == nil {
		env.Clock = func() time.Time { return time.Now().UTC() }
	}
	native := &resourceRepairMaintenanceState{}
	failed := true
	defer func() {
		if failed {
			_ = native.close()
		}
	}()
	operation := request.Repair.Operation
	response.ResourceReview = resourceRepairReview(operation)
	var state *PrivateState
	// These child factories own/release native locks themselves, including TLS.
	independent := operation == "missing-manifest" || operation == "complete-manifest-ownership" || operation == "classify-service" || operation == "start-owned-anchor" || operation == "remove-historical-trust" || operation == "classify-historical-trust" || operation == "continue-early-manifest" || operation == "classify-enrollment" || operation == "continue-enrollment"
	independent = independent || operation == "restart-service"
	if !independent {
		var err error
		if operation == "continue-anchor-selection" {
			state, err = OpenPrivatePublicationRecovery(env.Platform, env.StateBackend)
		} else {
			state, err = OpenPrivateState(env.Platform, env.StateBackend, false)
		}
		if err != nil {
			return nil, response, err
		}
		native.closeChild = state.Close
		pair, _, err := readInitialPublication(state.directory, env.Platform)
		if err != nil || request.Discovery.AppBundle != "" && request.Discovery.AppBundle != pair.Runtime.AppBundle {
			return nil, response, ErrResourceReceipt
		}
	}
	if independent {
		observed, err := OpenPrivateState(env.Platform, env.StateBackend, false)
		if err != nil {
			return nil, response, err
		}
		pair, _, pairErr := readInitialPublication(observed.directory, env.Platform)
		closeErr := observed.Close()
		if pairErr != nil || closeErr != nil || request.Discovery.AppBundle != "" && request.Discovery.AppBundle != pair.Runtime.AppBundle {
			return nil, response, ErrResourceReceipt
		}
	}
	bind := func(preview any, digest, kind string, closeChild func() error, apply func(context.Context, SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error)) error {
		oldClose := native.closeChild
		native.closeChild = func() error {
			var err error
			if closeChild != nil {
				err = closeChild()
			}
			if oldClose != nil {
				if closeErr := oldClose(); err == nil {
					err = closeErr
				}
			}
			return err
		}
		raw, err := json.Marshal(preview)
		var metadata struct {
			Scope          string    `json:"scope"`
			PlanID         string    `json:"plan_id"`
			InstallationID string    `json:"installation_id"`
			Generation     uint64    `json:"generation"`
			CreatedAt      time.Time `json:"created_at"`
			ExpiresAt      time.Time `json:"expires_at"`
		}
		if err != nil || len(raw) > MaxDocumentBytes || json.Unmarshal(raw, &metadata) != nil || !identity(metadata.PlanID) || !identity(metadata.InstallationID) || !timestamp(metadata.CreatedAt) || !timestamp(metadata.ExpiresAt) || !digestValid(digest) || contentDigest(raw) != digest {
			return ErrInvalidModel
		}
		native.preview = SetupResourceRepairPreview{Version: ModelVersion, Operation: operation, Scope: metadata.Scope, ChoiceKind: kind, PlanID: metadata.PlanID, InstallationID: metadata.InstallationID, Generation: metadata.Generation, CreatedAt: metadata.CreatedAt, ExpiresAt: metadata.ExpiresAt, Details: raw}
		native.digest, native.applyChild = digest, apply
		return nil
	}
	effects := func(c SetupResourceRepairChoice) SetupApplyChoice {
		return SetupApplyChoice{Version: c.Version, Action: c.Action, PlanID: c.PlanID, PreviewSHA256: c.PreviewSHA256, ApproveEffects: c.ApproveEffects}
	}
	var err error
	serviceObserver := func() (UninstallServiceObserver, error) {
		if boundary.resource.launchd != nil {
			return boundary.resource.launchd, nil
		}
		if boundary.service == nil {
			return nil, nil
		}
		current, err := state.Load()
		if err != nil {
			return nil, err
		}
		return boundary.service(env.Platform, current)
	}
	switch operation {
	case "restart-service":
		p, sha, apply, e := prepareServiceRestart(ctx, env, boundary)
		err = e
		if err == nil {
			err = bind(p, sha, "service-restart", nil, apply)
		}
	case "classify-enrollment", "continue-enrollment":
		factory := beginRecordedEnrollmentOutcome
		if operation == "continue-enrollment" {
			factory = beginRecordedEnrollmentContinuation
		}
		child, p, sha, e := factory(ctx, env)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				return child.Apply(ctx, effects(c))
			})
		}
	case "continue-early-manifest":
		child, p, sha, e := beginEarlyManifestContinuation(ctx, env, boundary.resource)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := child.Apply(ctx, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{FileCommitted: r.FileCommitted, OwnershipPending: r.OwnershipPending, EffectPending: r.PairingPending || r.ManifestPending, InvitationIssued: r.InvitationIssued}, e
			})
		}
	case "missing-plist":
		observer, e := serviceObserver()
		if e != nil {
			return nil, response, e
		}
		child, p, sha, e := BeginMissingLaunchAgentRepair(ctx, state, observer, env.Clock, env.Random)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := RepairApprovedMissingLaunchAgent(ctx, state, child, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{FileCommitted: r.FileCommitted, OwnershipPending: r.OwnershipPending}, e
			})
		}
	case "complete-plist-ownership":
		observer, e := serviceObserver()
		if e != nil {
			return nil, response, e
		}
		child, p, sha, e := BeginMissingLaunchAgentOwnership(ctx, state, observer, env.Clock, env.Random)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := CompleteApprovedMissingLaunchAgentOwnership(ctx, state, child, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{FileCommitted: r.FileCommitted, OwnershipPending: r.OwnershipPending}, e
			})
		}
	case "missing-client-entry":
		child, p, sha, e := BeginMissingClientRepair(ctx, state, request.Repair.Client, env.Files, env.Clock, env.Random)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := RepairApprovedMissingClient(ctx, state, child, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{FileCommitted: r.FileCommitted, OwnershipPending: r.OwnershipPending, EffectPending: r.FilePending}, e
			})
		}
	case "complete-client-ownership":
		child, p, sha, e := BeginMissingClientOwnership(ctx, state, request.Repair.Client, env.Files, env.Clock, env.Random)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := CompleteApprovedMissingClientOwnership(ctx, state, child, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{FileCommitted: r.FileCommitted, OwnershipPending: r.OwnershipPending}, e
			})
		}
	case "missing-manifest":
		child, p, sha, e := BeginMissingManifestRepair(ctx, env)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := child.Apply(ctx, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{FileCommitted: r.FileCommitted, OwnershipPending: r.OwnershipPending, EffectPending: r.ManifestPending || r.PairingPending, InvitationIssued: r.InvitationIssued}, e
			})
		}
	case "complete-manifest-ownership":
		child, p, sha, e := BeginMissingManifestOwnership(ctx, env)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := child.Apply(ctx, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{FileCommitted: r.FileCommitted, OwnershipPending: r.OwnershipPending}, e
			})
		}
	case "missing-launchagents-directory", "missing-client-directory":
		var child *MissingResourceDirectorySession
		var p MissingResourceDirectoryPreview
		var sha string
		if operation == "missing-launchagents-directory" {
			observer, e := serviceObserver()
			if e != nil {
				return nil, response, e
			}
			child, p, sha, err = BeginMissingLaunchAgentDirectory(ctx, state, observer, env.Clock, env.Random)
		} else {
			child, p, sha, err = BeginMissingClientDirectory(ctx, state, request.Repair.Client, env.Files, env.Clock, env.Random)
		}
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := RepairApprovedMissingResourceDirectory(ctx, state, child, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{DirectoryCommitted: r.DirectoryCommitted, EffectPending: r.DirectoryPending}, e
			})
		}
	case "missing-wef-directory":
		child, p, sha, e := BeginMissingManifestDirectory(ctx, state, env.Clock, env.Random)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := RepairApprovedMissingManifestDirectory(ctx, state, child, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{DirectoryCommitted: r.DirectoryCommitted, EffectPending: r.DirectoryPending}, e
			})
		}
	case "classify-file", "classify-repair-file":
		var child *ResourceRepairOutcomeSession
		var p ResourceRepairOutcomePreview
		var sha string
		if operation == "classify-file" {
			child, p, sha, err = BeginRecordedFileOutcome(ctx, state, request.Repair.EffectID, env.Clock, env.Random)
		} else {
			child, p, sha, err = BeginResourceRepairOutcome(ctx, state, request.Repair.EffectID, env.Clock, env.Random)
		}
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := ClassifyApprovedResourceRepairOutcome(ctx, state, child, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{Outcome: r.Outcome, EffectPending: r.JournalPending}, e
			})
		}
	case "classify-trust", "classify-client-directory", "classify-wef-directory":
		var observer UninstallSSLTrustObserver
		if operation == "classify-trust" && boundary.ssl != nil {
			current, e := state.Load()
			if e != nil {
				return nil, response, e
			}
			journal, e := anchorStartReadJournalLocked(state, current)
			if e != nil {
				return nil, response, e
			}
			var target TrustTarget
			for _, effect := range journal.Journal.Trusts {
				if effect.ID == request.Repair.EffectID {
					target = effect.Target
				}
			}
			observer, err = boundary.ssl(state, current, target)
			if err != nil {
				return nil, response, err
			}
		}
		child, p, sha, e := beginRecordedAuxiliaryOutcome(ctx, state, operation, request.Repair.EffectID, observer, env.Clock, env.Random)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := classifyApprovedAuxiliaryOutcome(ctx, child, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{Outcome: r.Outcome, EffectPending: r.JournalPending || r.Outcome == EffectUnknown || r.Outcome == EffectConflict}, e
			})
		}
	case "complete-recorded-file", "complete-early-service-file":
		var child *RecordedFileOwnershipSession
		var p ResourceRepairOutcomePreview
		var sha string
		if operation == "complete-recorded-file" {
			child, p, sha, err = BeginRecordedFileOwnership(ctx, state, request.Repair.EffectID, env.Files, env.Clock, env.Random)
		} else {
			child, p, sha, err = BeginEarlyRecordedServiceOwnership(ctx, state, request.Repair.EffectID, env.Clock, env.Random)
		}
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := CompleteApprovedRecordedFileOwnership(ctx, state, child, effects(c))
				return r.Cancelled, SetupResourceRepairOutcome{FileCommitted: r.FileCommitted, OwnershipPending: r.OwnershipPending}, e
			})
		}
	case "classify-service":
		child, p, sha, e := beginRecordedServiceOutcome(ctx, env.Platform, request.Repair.EffectID, env.Clock, env.Random, boundary.resource.launchd, boundary.resource.verifier)
		err = e
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := ClassifyApprovedRecordedServiceOutcome(ctx, child, effects(c))
				return c.Action == "cancel", SetupResourceRepairOutcome{Outcome: r.Phase}, e
			})
		}
	case "prepare-anchor", "continue-anchor-bundle":
		var child *ExpiredAnchorPublicationSession
		var p ExpiredAnchorPublicationPreview
		var sha string
		if operation == "prepare-anchor" {
			candidate, _, _, e := BeginExpiredAnchorCandidate(ctx, state, env.Clock, env.Random)
			err = e
			if err == nil {
				child, p, sha, err = BeginExpiredAnchorPublication(ctx, state, candidate)
				_ = candidate.Close()
			}
		} else {
			child, p, sha, err = BeginExpiredAnchorBundleRecovery(ctx, state, env.Clock, env.Random)
		}
		if err == nil {
			err = bind(p, sha, "effects", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				var r ExpiredAnchorPublicationResult
				var e error
				if operation == "prepare-anchor" {
					r, e = StageApprovedExpiredAnchor(ctx, state, child, effects(c))
				} else {
					r, e = ResumeApprovedExpiredAnchorBundle(ctx, state, child, effects(c))
				}
				return r.Cancelled, SetupResourceRepairOutcome{FileCommitted: r.BundleCommitted, EffectPending: r.BundlePending}, e
			})
		}
	case "approve-anchor-ssl", "classify-anchor-ssl":
		var child *ExpiredAnchorSSLTrustSession
		var p ExpiredAnchorSSLTrustPreview
		var sha string
		if operation == "approve-anchor-ssl" {
			child, p, sha, err = BeginExpiredAnchorSSLTrust(ctx, state, env.Clock, env.Random)
		} else {
			child, p, sha, err = BeginExpiredAnchorSSLTrustReconciliation(ctx, state, env.Clock, env.Random)
		}
		kind := "effects"
		if operation == "approve-anchor-ssl" {
			kind = "ssl"
		}
		if err == nil {
			if boundary.resource.run != nil {
				child.native.observer.run = boundary.resource.run
			}
			err = bind(p, sha, kind, child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				var r ExpiredAnchorSSLTrustResult
				var e error
				if operation == "approve-anchor-ssl" {
					r, e = ApplyApprovedExpiredAnchorSSLTrust(ctx, state, child, SetupSSLTrustChoice{Version: c.Version, Action: c.Action, PlanID: c.PlanID, PreviewSHA256: c.PreviewSHA256, Fingerprint: c.Fingerprint, ApproveSSL: c.ApproveSSL, NoConcurrentTrustEdits: c.NoConcurrentTrustEdits})
				} else {
					r, e = ReconcileApprovedExpiredAnchorSSLTrust(ctx, state, child, effects(c))
				}
				return r.Cancelled, SetupResourceRepairOutcome{TrustCommitted: r.TrustCommitted, EffectPending: r.TrustPending, Outcome: r.Phase}, e
			})
		}
	case "select-anchor", "continue-anchor-selection":
		var child *ExpiredAnchorSelectionSession
		var p ExpiredAnchorSelectionPreview
		var sha string
		if operation == "select-anchor" {
			child, p, sha, err = BeginExpiredAnchorSelection(ctx, state, boundary.resource.launchd, env.Clock, env.Random)
		} else {
			child, p, sha, err = BeginExpiredAnchorSelectionContinuation(ctx, state, boundary.resource.launchd, env.Clock, env.Random)
		}
		if err == nil {
			if boundary.resource.run != nil {
				child.native.observer.run = boundary.resource.run
			}
			err = bind(p, sha, "anchor-selection", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := ApplyApprovedExpiredAnchorSelection(ctx, state, child, ExpiredAnchorSelectionChoice{Version: c.Version, Action: c.Action, PlanID: c.PlanID, PreviewSHA256: c.PreviewSHA256, Fingerprint: c.Fingerprint, ApproveSelection: c.ApproveSelection})
				return r.Cancelled, SetupResourceRepairOutcome{SelectionCommitted: r.SelectionCommitted, EffectPending: r.SelectionPending}, e
			})
		}
	case "start-owned-anchor":
		child, p, sha, e := beginOwnedSelectedAnchorService(ctx, env.Platform, env.Clock, env.Random, anchorServiceBoundary{launchd: boundary.resource.launchd, verifier: boundary.resource.verifier, run: boundary.resource.run, checkpoint: boundary.checkpoint})
		err = e
		if err == nil {
			err = bind(p, sha, "service", child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				r, e := StartApprovedSelectedAnchorService(ctx, child, AnchorServiceChoice{Version: c.Version, Action: c.Action, PlanID: c.PlanID, PreviewSHA256: c.PreviewSHA256, Fingerprint: c.Fingerprint, ApproveStart: c.ApproveStart})
				return r.Cancelled, SetupResourceRepairOutcome{ServiceCommitted: r.StartCommitted, ServiceReady: r.ServiceReady, ListenerConsumed: r.ListenerConsumed, EffectPending: r.ServicePending || r.HandoffPending}, e
			})
		}
	case "remove-historical-trust", "classify-historical-trust":
		var child *HistoricalAnchorTrustRemovalSession
		var p HistoricalAnchorTrustRemovalPreview
		var sha string
		child, p, sha, err = beginHistoricalAnchorTrustRemoval(ctx, env.Platform, env.Clock, env.Random, historicalAnchorTrustBoundary{service: boundary.resource.launchd, verifier: boundary.resource.verifier, run: boundary.resource.run, generation: request.Repair.HistoricalGeneration}, operation == "classify-historical-trust")
		kind := "effects"
		if operation == "remove-historical-trust" {
			kind = "ssl-removal"
		}
		if err == nil {
			err = bind(p, sha, kind, child.Close, func(ctx context.Context, c SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
				var r HistoricalAnchorTrustRemovalResult
				var e error
				if operation == "remove-historical-trust" {
					r, e = RemoveApprovedHistoricalAnchorTrust(ctx, child, SSLTrustRemovalChoice{Version: c.Version, Action: c.Action, PlanID: c.PlanID, PreviewSHA256: c.PreviewSHA256, ApproveRemoval: c.ApproveRemoval, NoConcurrentTrustEdits: c.NoConcurrentTrustEdits})
				} else {
					r, e = ReconcileApprovedHistoricalAnchorTrustRemoval(ctx, child, effects(c))
				}
				return r.Cancelled, SetupResourceRepairOutcome{TrustCommitted: r.RemovalCommitted, EffectPending: r.EffectPending, Outcome: r.Phase}, e
			})
		}
	default:
		err = ErrInvalidModel
	}
	if err != nil {
		return nil, response, err
	}
	public := native.preview
	public.Details = append(json.RawMessage(nil), native.preview.Details...)
	response.Stage, response.ErrorCode, response.PlanID, response.PreviewSHA256, response.ResourcePreview = "resource-preview", "", public.PlanID, native.digest, &public
	response.ResourceReview = nil
	failed = false
	return &SetupMaintenanceSession{native: native}, response, nil
}

func digestValid(value string) bool { return digest(value) }
