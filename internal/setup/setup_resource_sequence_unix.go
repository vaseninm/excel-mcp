//go:build darwin || linux

package setup

import (
	"context"
	"sync"
	"time"
)

type resourceRepairSequenceState struct {
	mu             sync.Mutex
	environment    DiscoveryEnvironment
	request        SetupMaintenanceRequest
	boundary       maintenanceBoundary
	steps          []SetupResourceRepairRequest
	index          int
	expires        time.Time
	last           time.Time
	installationID string
	child          *SetupMaintenanceSession
	outcomes       []SetupResourceRepairOutcome
	closed         bool
}

func (s *resourceRepairSequenceState) expiry() time.Time { return s.expires }
func (s *resourceRepairSequenceState) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	return s.closeChild()
}
func (s *resourceRepairSequenceState) closeChild() error {
	if s.child == nil {
		return nil
	}
	child := s.child
	s.child = nil
	return child.Close()
}
func (s *resourceRepairSequenceState) progress(response SetupMaintenanceResponse, complete bool) SetupMaintenanceResponse {
	response.ResourceSequence = &SetupResourceRepairSequenceProgress{Step: s.index + 1, Total: len(s.steps), ExpiresAt: s.expires, SequenceComplete: complete, Outcomes: append([]SetupResourceRepairOutcome{}, s.outcomes...)}
	response.Complete = false
	return response
}
func (s *resourceRepairSequenceState) fresh(ctx context.Context) bool {
	now := s.environment.Clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(s.last) || !now.Before(s.expires) {
		return false
	}
	s.last = now
	return true
}
func (s *resourceRepairSequenceState) prepare(ctx context.Context) (SetupMaintenanceResponse, error) {
	if !s.fresh(ctx) {
		return SetupMaintenanceResponse{}, ErrSetupApproval
	}
	request := s.request
	step := s.steps[s.index]
	request.Repair, request.RepairSequence = &step, nil
	child, response, err := beginSetupResourceRepair(ctx, s.environment, request, s.boundary)
	if err != nil {
		return response, err
	}
	s.child = child
	if !s.fresh(ctx) || response.ResourcePreview == nil || s.installationID != "" && response.ResourcePreview.InstallationID != s.installationID {
		_ = s.closeChild()
		return response, ErrResourceReceipt
	}
	s.installationID = response.ResourcePreview.InstallationID
	return s.progress(response, false), nil
}
func beginResourceRepairSequence(ctx context.Context, env DiscoveryEnvironment, request SetupMaintenanceRequest, boundary maintenanceBoundary) (*SetupMaintenanceSession, SetupMaintenanceResponse, error) {
	response := SetupMaintenanceResponse{Version: ModelVersion, Action: "repair", Stage: "resource-sequence-review-required", ErrorCode: "RESOURCE_SEQUENCE_REVIEW_REQUIRED", RecoveryRetained: true}
	if request.RepairSequence == nil || request.RepairSequence.Validate() != nil || request.Repair != nil || request.RecoveryPolicy != "" && request.RecoveryPolicy != "retain" {
		return nil, response, ErrInvalidModel
	}
	if env.Clock == nil {
		env.Clock = func() time.Time { return time.Now().UTC() }
	}
	created := env.Clock()
	if !timestamp(created) {
		return nil, response, ErrInvalidModel
	}
	native := &resourceRepairSequenceState{environment: env, request: request, boundary: boundary, steps: append([]SetupResourceRepairRequest(nil), request.RepairSequence.Steps...), expires: created.Add(MaxInvitationLifetime), last: created}
	// Do not retain a mutable caller-owned sequence as native authority.
	native.request.RepairSequence = nil
	first, err := native.prepare(ctx)
	if err != nil {
		_ = native.close()
		response.ResourceReview = first.ResourceReview
		return nil, response, err
	}
	return &SetupMaintenanceSession{native: native}, first, nil
}
func (s *resourceRepairSequenceState) apply(ctx context.Context, choice SetupApplyChoice, _ SetupSSLRemovalApprover, _ SetupRecoveryEraseApprover) (SetupMaintenanceResponse, error) {
	return s.applyResource(ctx, SetupResourceRepairChoice{Version: choice.Version, Kind: "effects", Action: choice.Action, PlanID: choice.PlanID, PreviewSHA256: choice.PreviewSHA256, ApproveEffects: choice.ApproveEffects})
}
func (s *resourceRepairSequenceState) applyResource(ctx context.Context, choice SetupResourceRepairChoice) (SetupMaintenanceResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	response := SetupMaintenanceResponse{Version: ModelVersion, Action: "repair", Stage: "resource-sequence-review-required", ErrorCode: "RESOURCE_SEQUENCE_REVIEW_REQUIRED", RecoveryRetained: true}
	if s.closed || s.child == nil || !s.fresh(ctx) {
		s.closed = true
		_ = s.closeChild()
		return s.progress(response, false), ErrSetupApproval
	}
	result, err := s.child.ApplyResource(ctx, choice)
	closeErr := s.closeChild()
	if result.ResourceOutcome != nil {
		s.outcomes = append(s.outcomes, *result.ResourceOutcome)
	}
	if err != nil || closeErr != nil || result.Stage == "cancelled" || result.ResourceOutcome == nil || !result.ResourceOutcome.StepComplete || result.ResourceOutcome.EffectPending || result.ResourceOutcome.OwnershipPending || result.ResourceOutcome.Outcome == EffectUnknown || result.ResourceOutcome.Outcome == EffectConflict {
		s.closed = true
		if err == nil {
			err = closeErr
		}
		if err == nil && result.Stage != "cancelled" {
			err = ErrResourceReceipt
		}
		return s.progress(result, false), err
	}
	if s.index+1 == len(s.steps) {
		s.closed = true
		result.Stage = "resource-sequence-completed-reevaluate"
		return s.progress(result, true), nil
	}
	s.index++
	next, nextErr := s.prepare(ctx)
	if nextErr != nil {
		s.closed = true
		_ = s.closeChild()
		response.CompletedSteps = result.CompletedSteps
		response.ResourceReview = next.ResourceReview
		return s.progress(response, false), nextErr
	}
	next.CompletedSteps = result.CompletedSteps
	return next, nil
}
