package setup

import (
	"context"
	"encoding/json"
	"io"
	"time"
)

// An allowlisted selector, never a path, command, runtime or saved plan. Every
// selected child derives fresh native authority from the existing installation.
type SetupResourceRepairRequest struct {
	Operation            string `json:"operation"`
	Client               Client `json:"client,omitempty"`
	EffectID             string `json:"effect_id,omitempty"`
	HistoricalGeneration uint64 `json:"historical_generation,omitempty"`
}

const MaxResourceRepairSteps = 32

// An ordered list of selectors, not a saved executable plan. Each step is
// freshly prepared and separately approved; no decision authorizes later steps.
type SetupResourceRepairSequence struct {
	Steps []SetupResourceRepairRequest `json:"steps"`
}

func (sequence SetupResourceRepairSequence) Validate() error {
	if len(sequence.Steps) == 0 || len(sequence.Steps) > MaxResourceRepairSteps {
		return ErrInvalidModel
	}
	seen := map[SetupResourceRepairRequest]bool{}
	previous := 0
	for _, step := range sequence.Steps {
		rank := resourceRepairRank(step.Operation)
		if step.Validate() != nil || seen[step] || rank < previous {
			return ErrInvalidModel
		}
		seen[step], previous = true, rank
	}
	return nil
}

func resourceRepairRank(operation string) int {
	switch operation {
	case "classify-file", "classify-repair-file", "classify-service", "classify-trust", "classify-client-directory", "classify-wef-directory", "classify-enrollment", "continue-enrollment":
		return 1
	case "complete-recorded-file", "complete-early-service-file":
		return 2
	case "missing-launchagents-directory", "missing-wef-directory", "missing-client-directory":
		return 3
	case "missing-plist", "missing-manifest", "missing-client-entry":
		return 4
	case "complete-plist-ownership", "complete-manifest-ownership", "complete-client-ownership":
		return 5
	case "prepare-anchor", "continue-anchor-bundle":
		return 6
	case "approve-anchor-ssl", "classify-anchor-ssl":
		return 7
	case "select-anchor", "continue-anchor-selection":
		return 8
	case "start-owned-anchor", "restart-service":
		return 9
	case "continue-early-manifest":
		return 10
	case "remove-historical-trust", "classify-historical-trust":
		return 11
	default:
		return 0
	}
}

type SetupResourceRepairSequenceProgress struct {
	Step             int                          `json:"step"`
	Total            int                          `json:"total"`
	ExpiresAt        time.Time                    `json:"expires_at"`
	SequenceComplete bool                         `json:"sequence_complete"`
	Outcomes         []SetupResourceRepairOutcome `json:"outcomes"`
}

func (request SetupResourceRepairRequest) Validate() error {
	client, effect := false, false
	switch request.Operation {
	case "missing-client-entry", "complete-client-ownership", "missing-client-directory":
		client = true
	case "classify-file", "classify-repair-file", "complete-recorded-file", "complete-early-service-file", "classify-service", "classify-trust", "classify-client-directory", "classify-wef-directory":
		effect = true
	case "missing-plist", "missing-manifest", "complete-plist-ownership", "complete-manifest-ownership", "missing-launchagents-directory", "missing-wef-directory",
		"prepare-anchor", "continue-anchor-bundle", "approve-anchor-ssl", "classify-anchor-ssl", "select-anchor", "continue-anchor-selection", "start-owned-anchor",
		"remove-historical-trust", "classify-historical-trust", "continue-early-manifest", "classify-enrollment", "continue-enrollment", "restart-service":
	default:
		return ErrInvalidModel
	}
	if client && !request.Client.valid() || !client && request.Client != "" || effect && !effectIdentity(request.EffectID) || !effect && request.EffectID != "" {
		return ErrInvalidModel
	}
	if request.HistoricalGeneration != 0 && (request.HistoricalGeneration < 2 || request.Operation != "remove-historical-trust" && request.Operation != "classify-historical-trust") {
		return ErrInvalidModel
	}
	return nil
}

type SetupResourceRepairPreview struct {
	Version        int       `json:"version"`
	Operation      string    `json:"operation"`
	Scope          string    `json:"scope"`
	ChoiceKind     string    `json:"choice_kind"`
	PlanID         string    `json:"plan_id"`
	InstallationID string    `json:"installation_id"`
	Generation     uint64    `json:"generation"`
	CreatedAt      time.Time `json:"created_at"`
	ExpiresAt      time.Time `json:"expires_at"`
	// Informational child projection only. The digest correlates these details;
	// a JSON copy cannot recreate the in-process opaque child capability.
	Details json.RawMessage `json:"details"`
}

// One correlated, explicitly typed decision. Effects cannot authorize SSL,
// root selection, service start or removal; unrelated fields are rejected.
type SetupResourceRepairChoice struct {
	Version                int    `json:"version"`
	Kind                   string `json:"kind"`
	Action                 string `json:"action"`
	PlanID                 string `json:"plan_id"`
	PreviewSHA256          string `json:"preview_sha256"`
	Fingerprint            string `json:"fingerprint,omitempty"`
	ApproveEffects         bool   `json:"approve_effects,omitempty"`
	ApproveSSL             bool   `json:"approve_ssl,omitempty"`
	ApproveSelection       bool   `json:"approve_selection,omitempty"`
	ApproveStart           bool   `json:"approve_start,omitempty"`
	ApproveRestart         bool   `json:"approve_restart,omitempty"`
	ApproveRemoval         bool   `json:"approve_ssl_removal,omitempty"`
	NoConcurrentTrustEdits bool   `json:"no_concurrent_trust_edits,omitempty"`
}

func (choice SetupResourceRepairChoice) Validate() error {
	if version(choice.Version) != nil || !identity(choice.PlanID) || !digest(choice.PreviewSHA256) {
		return ErrInvalidModel
	}
	action := ""
	approved := false
	count := 0
	for _, flag := range []bool{choice.ApproveEffects, choice.ApproveSSL, choice.ApproveSelection, choice.ApproveStart, choice.ApproveRestart, choice.ApproveRemoval} {
		if flag {
			count++
		}
	}
	switch choice.Kind {
	case "service-restart":
		action, approved = "restart-service", choice.ApproveRestart
		if choice.Fingerprint != "" || choice.NoConcurrentTrustEdits {
			return ErrInvalidModel
		}
	case "effects":
		action, approved = "approve-effects", choice.ApproveEffects
		if choice.Fingerprint != "" || choice.NoConcurrentTrustEdits {
			return ErrInvalidModel
		}
	case "ssl":
		action, approved = "approve-ssl", choice.ApproveSSL
	case "anchor-selection":
		action, approved = "select-anchor", choice.ApproveSelection
		if choice.NoConcurrentTrustEdits {
			return ErrInvalidModel
		}
	case "service":
		action, approved = "start-service", choice.ApproveStart
		if choice.NoConcurrentTrustEdits {
			return ErrInvalidModel
		}
	case "ssl-removal":
		action, approved = "approve-ssl-removal", choice.ApproveRemoval
		if choice.Fingerprint != "" {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	if choice.Kind != "effects" && choice.Kind != "ssl-removal" && choice.Kind != "service-restart" && !digest(choice.Fingerprint) {
		return ErrInvalidModel
	}
	if choice.Action == "cancel" {
		if count != 0 || choice.NoConcurrentTrustEdits {
			return ErrInvalidModel
		}
		return nil
	}
	if choice.Action != action || count != 1 || !approved || (choice.Kind == "ssl" || choice.Kind == "ssl-removal") && !choice.NoConcurrentTrustEdits {
		return ErrInvalidModel
	}
	return nil
}

func ReadSetupResourceRepairChoice(reader io.Reader) (SetupResourceRepairChoice, error) {
	var choice SetupResourceRepairChoice
	if decode(reader, &choice) != nil || choice.Validate() != nil {
		return SetupResourceRepairChoice{}, ErrInvalidModel
	}
	return choice, nil
}

type SetupResourceRepairOutcome struct {
	Operation          string      `json:"operation"`
	StepComplete       bool        `json:"step_complete"`
	DirectoryCommitted bool        `json:"directory_committed,omitempty"`
	FileCommitted      bool        `json:"file_committed,omitempty"`
	OwnershipPending   bool        `json:"ownership_pending,omitempty"`
	EffectPending      bool        `json:"effect_pending,omitempty"`
	Outcome            EffectPhase `json:"outcome,omitempty"`
	TrustCommitted     bool        `json:"trust_committed,omitempty"`
	SelectionCommitted bool        `json:"selection_committed,omitempty"`
	ServiceReady       bool        `json:"service_ready,omitempty"`
	ServiceCommitted   bool        `json:"service_committed,omitempty"`
	ListenerConsumed   bool        `json:"listener_consumed,omitempty"`
	InvitationIssued   bool        `json:"invitation_issued,omitempty"`
}

type resourceRepairMaintenanceNative interface {
	applyResource(context.Context, SetupResourceRepairChoice) (SetupMaintenanceResponse, error)
}

func (session *SetupMaintenanceSession) ApplyResource(ctx context.Context, choice SetupResourceRepairChoice) (SetupMaintenanceResponse, error) {
	if session == nil || session.native == nil {
		return SetupMaintenanceResponse{}, ErrSetupApproval
	}
	native, ok := session.native.(resourceRepairMaintenanceNative)
	if !ok {
		return SetupMaintenanceResponse{}, ErrSetupApproval
	}
	return native.applyResource(ctx, choice)
}
