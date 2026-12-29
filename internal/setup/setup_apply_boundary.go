package setup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"
)

var ErrSetupWorkflow = errors.New("additional setup prerequisites need the complete approved workflow")

// This reply is owner IPC correlation, not a credential or executable plan.
// It applies only inside the local apply child that produced the preview;
// read-only plan/status commands cannot interpret it as effect authority.
type SetupApplyChoice struct {
	Version        int    `json:"version"`
	Action         string `json:"action"`
	PlanID         string `json:"plan_id"`
	PreviewSHA256  string `json:"preview_sha256"`
	ApproveEffects bool   `json:"approve_effects"`
}

func (choice SetupApplyChoice) Validate() error {
	if version(choice.Version) != nil || !identity(choice.PlanID) || !digest(choice.PreviewSHA256) ||
		(choice.Action != "approve-effects" && choice.Action != "cancel") || choice.Action == "cancel" && choice.ApproveEffects {
		return ErrInvalidModel
	}
	return nil
}

func ReadSetupApplyChoice(reader io.Reader) (SetupApplyChoice, error) {
	var choice SetupApplyChoice
	if decode(reader, &choice) != nil || choice.Validate() != nil {
		return SetupApplyChoice{}, ErrInvalidModel
	}
	return choice, nil
}

type SetupApplyResponse struct {
	Version             int                   `json:"version"`
	Action              string                `json:"action"`
	Stage               string                `json:"stage"`
	PlanID              string                `json:"plan_id,omitempty"`
	PreviewSHA256       string                `json:"preview_sha256,omitempty"`
	Preview             *SetupPreview         `json:"preview,omitempty"`
	Report              *Report               `json:"report,omitempty"`
	ErrorCode           string                `json:"error_code,omitempty"`
	Changed             []Client              `json:"changed_clients,omitempty"`
	PreparedDirectories int                   `json:"prepared_directories,omitempty"`
	OwnershipPending    bool                  `json:"ownership_pending,omitempty"`
	DirectoryPending    bool                  `json:"directory_pending,omitempty"`
	FirstInstall        bool                  `json:"first_install,omitempty"`
	ResumePrepared      bool                  `json:"resume_prepared,omitempty"`
	SSLTrustPreview     *SetupSSLTrustPreview `json:"ssl_trust_preview,omitempty"`
	FirstProgress       *SetupFirstProgress   `json:"first_progress,omitempty"`
}

// Native session and source snapshots are never serialised. One explicitly
// invoked local apply child owns them until approval/cancel/expiry. Its only
// effect capability is the additive selected-client phase. Ordered initial
// setup and proven pre-start continuation use the separate SetupApplySession;
// neither is reconstructed from this public display object.
type SetupClientApplySession struct {
	state *setupClientApplyState
}

type setupClientApplyState struct {
	mu          sync.Mutex
	preview     SetupPreview
	environment DiscoveryEnvironment
	consumed    bool
}

func (SetupClientApplySession) String() string   { return "setup apply session [INTERNAL]" }
func (SetupClientApplySession) GoString() string { return "setup apply session [INTERNAL]" }
func (SetupClientApplySession) MarshalJSON() ([]byte, error) {
	return []byte(`"setup apply session [INTERNAL]"`), nil
}

func BeginSetupClientApply(ctx context.Context, environment DiscoveryEnvironment, request SetupReadRequest) (*SetupClientApplySession, SetupApplyResponse, error) {
	response := SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "failed", ErrorCode: "SETUP_REVIEW_REQUIRED"}
	if request.Validate() != nil || request.ProbeCommand || ctx == nil || ctx.Err() != nil {
		return nil, response, ErrInvalidModel
	}
	preview, err := PreviewSetup(ctx, environment, request.Discovery, nil)
	if err != nil {
		return nil, response, err
	}
	return beginSetupClientPreview(environment, preview)
}

func beginSetupClientPreview(environment DiscoveryEnvironment, preview SetupPreview) (*SetupClientApplySession, SetupApplyResponse, error) {
	response := SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "failed", ErrorCode: "SETUP_REVIEW_REQUIRED"}
	if preview.Discovery.snapshot == nil {
		response.ErrorCode = "SETUP_WORKFLOW_REQUIRED"
		return nil, response, ErrSetupWorkflow
	}
	for _, effect := range preview.Plan.Effects {
		if effect.Kind != EffectPrivateState && effect.Kind != EffectClient {
			response.ErrorCode = "SETUP_WORKFLOW_REQUIRED"
			return nil, response, ErrSetupWorkflow
		}
	}
	if environment.Clock == nil {
		environment.Clock = func() time.Time { return time.Now().UTC() }
	}
	session := &SetupClientApplySession{state: &setupClientApplyState{preview: cloneSetupPreview(preview), environment: environment}}
	// Strip private fields from the display object even for an internal Go
	// consumer. Only session.preview retains the native approval capability.
	public := publicSetupPreview(preview)
	response = SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "preview", PlanID: preview.Plan.PlanID, PreviewSHA256: preview.previewDigest, Preview: &public}
	return session, response, nil
}

func publicSetupPreview(preview SetupPreview) SetupPreview {
	public := SetupPreview{Plan: cloneSetupPreview(preview).Plan, Discovery: Discovery{App: preview.Discovery.App, Excel: preview.Discovery.Excel, PrivateIssue: preview.Discovery.PrivateIssue, Clients: []ClientDiscovery{}}, Noop: preview.Noop, ResumePrepared: preview.ResumePrepared}
	if preview.Discovery.Clients == nil {
		public.Discovery.Clients = nil
	}
	for _, client := range preview.Discovery.Clients {
		public.Discovery.Clients = append(public.Discovery.Clients, ClientDiscovery{Client: client.Client, Application: client.Application, ConfigPath: client.ConfigPath, ConfigPresent: client.ConfigPresent, NeedsDirectory: client.NeedsDirectory, Directories: append([]string(nil), client.Directories...), Issue: client.Issue})
	}
	return public
}

func (session *SetupClientApplySession) ExpiresAt() time.Time {
	if session == nil || session.state == nil {
		return time.Time{}
	}
	return session.state.preview.Plan.ExpiresAt
}

func (session *SetupClientApplySession) Apply(ctx context.Context, choice SetupApplyChoice) (SetupApplyResponse, error) {
	response := SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "failed", ErrorCode: "SETUP_APPROVAL_REQUIRED"}
	if session == nil || session.state == nil {
		return response, ErrSetupApproval
	}
	native := session.state
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed {
		return response, ErrSetupApproval
	}
	native.consumed = true // Value copies share this one-shot native state too.
	preview := native.preview
	if choice.Validate() != nil || choice.PlanID != preview.Plan.PlanID || choice.PreviewSHA256 != preview.previewDigest || ctx == nil || ctx.Err() != nil {
		return response, ErrSetupApproval
	}
	response.PlanID = preview.Plan.PlanID
	if choice.Action == "cancel" || !choice.ApproveEffects {
		response.Stage, response.ErrorCode = "cancelled", ""
		return response, nil
	}
	clock := native.environment.Clock
	approval, err := ApproveSetupPreview(preview, native.environment.Platform, clock())
	if err != nil {
		return response, err
	}
	state, err := OpenPrivateState(native.environment.Platform, native.environment.StateBackend, false)
	if err != nil {
		response.ErrorCode = "SETUP_RECONCILE_REQUIRED"
		return response, err
	}
	defer state.Close()
	result, err := ApplyApprovedAdditionalClients(ctx, state, approval, clock, native.environment.Random)
	response.Changed, response.PreparedDirectories, response.OwnershipPending, response.DirectoryPending = result.Changed, len(result.PreparedDirectories), result.OwnershipPending, result.DirectoryPending
	if err != nil {
		response.ErrorCode = "SETUP_RECONCILE_REQUIRED"
		return response, err
	}
	// Configuration-only evidence. No service health, workbook or observed AI
	// client connection is inferred from an edited file or a healthy no-op.
	now := clock()
	report := Report{Version: ModelVersion, InstallationID: result.Snapshot.Runtime.InstallationID, Generation: result.Snapshot.Runtime.Generation, GeneratedAt: now, Checks: []Check{{Component: "private-state", State: StateConfigured, Evidence: EvidenceConfiguration, ObservedAt: &now, NextAction: "none"}}}
	for _, client := range preview.Discovery.Clients {
		report.Checks = append(report.Checks, Check{Component: "client-config", Client: client.Client, State: StateConfigured, Evidence: EvidenceConfiguration, ObservedAt: &now, NextAction: "none"}, Check{Component: "client-connection", Client: client.Client, State: StateWaitingConnection, Evidence: EvidenceNone, NextAction: "restart-client"})
	}
	if report.Validate() != nil {
		response.ErrorCode = "SETUP_RECONCILE_REQUIRED"
		return response, ErrInvalidModel
	}
	if err := state.Close(); err != nil {
		response.ErrorCode = "SETUP_RECONCILE_REQUIRED"
		return response, err
	}
	response.Stage, response.ErrorCode, response.Report = "clients-configured", "", &report
	return response, nil
}

func WriteSetupApplyResponse(writer io.Writer, response SetupApplyResponse) error {
	if writer == nil || version(response.Version) != nil || response.Action != "apply" || response.PreparedDirectories < 0 || response.PreparedDirectories > MaxFileEffects || len(response.Changed) > MaxSetupClients {
		return ErrInvalidModel
	}
	seen := map[Client]bool{}
	for _, client := range response.Changed {
		if !client.valid() || seen[client] {
			return ErrInvalidModel
		}
		seen[client] = true
	}
	if response.FirstInstall {
		if validateFirstApplyResponse(response) != nil {
			return ErrInvalidModel
		}
	} else if response.SSLTrustPreview != nil || response.FirstProgress != nil || response.ResumePrepared {
		return ErrInvalidModel
	}
	switch response.Stage {
	case "preview":
		if response.Preview == nil || response.Preview.Plan.Validate(response.Preview.Plan.CreatedAt) != nil || !response.Preview.Discovery.ReadyToPlan() || response.PlanID != response.Preview.Plan.PlanID || response.PreviewSHA256 != setupPreviewDigest(*response.Preview) || response.Report != nil || response.ErrorCode != "" || len(response.Changed) != 0 || response.PreparedDirectories != 0 || response.OwnershipPending || response.DirectoryPending {
			return ErrInvalidModel
		}
		if !response.FirstInstall && response.Preview.Plan.BasedOnGeneration == 0 {
			return ErrInvalidModel
		}
	case "clients-configured":
		if response.FirstInstall || response.Report == nil || response.Report.Validate() != nil || response.Preview != nil || response.PreviewSHA256 != "" || !identity(response.PlanID) || response.ErrorCode != "" || response.OwnershipPending || response.DirectoryPending {
			return ErrInvalidModel
		}
		for _, check := range response.Report.Checks {
			if check.State == StateVerified || check.Evidence != EvidenceNone && check.Evidence != EvidenceConfiguration {
				return ErrInvalidModel
			}
		}
	case "cancelled":
		if response.Report != nil || response.Preview != nil || response.PreviewSHA256 != "" || !identity(response.PlanID) || response.ErrorCode != "" || len(response.Changed) != 0 || response.PreparedDirectories != 0 || response.OwnershipPending || response.DirectoryPending {
			return ErrInvalidModel
		}
	case "progress", "ssl-trust-preview", "configured-waiting-for-activation":
		if !response.FirstInstall {
			return ErrInvalidModel
		}
	case "failed":
		if response.Report != nil || response.Preview != nil || response.PreviewSHA256 != "" || response.PlanID != "" && !identity(response.PlanID) || (response.ErrorCode != "SETUP_REVIEW_REQUIRED" && response.ErrorCode != "SETUP_WORKFLOW_REQUIRED" && response.ErrorCode != "SETUP_APPROVAL_REQUIRED" && response.ErrorCode != "SETUP_RECONCILE_REQUIRED") {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	raw, err := json.Marshal(response)
	if err != nil || len(raw)+1 > MaxDocumentBytes {
		return ErrInvalidModel
	}
	n, err := writer.Write(append(raw, '\n'))
	if err != nil {
		return err
	}
	if n != len(raw)+1 {
		return io.ErrShortWrite
	}
	return nil
}
