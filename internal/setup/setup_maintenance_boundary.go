package setup

import (
	"context"
	"encoding/json"
	"io"
	"time"
)

type SetupMaintenanceRequest struct {
	Version        int                          `json:"version"`
	Discovery      DiscoveryRequest             `json:"discovery"`
	RecoveryPolicy string                       `json:"recovery_policy,omitempty"`
	Repair         *SetupResourceRepairRequest  `json:"resource_repair,omitempty"`
	RepairSequence *SetupResourceRepairSequence `json:"resource_sequence,omitempty"`
}

func ReadSetupMaintenanceRequest(reader io.Reader) (SetupMaintenanceRequest, error) {
	var request SetupMaintenanceRequest
	if decode(reader, &request) != nil || (SetupReadRequest{Version: request.Version, Discovery: request.Discovery}).Validate() != nil ||
		request.RecoveryPolicy != "" && request.RecoveryPolicy != "retain" && request.RecoveryPolicy != "request-erase" || request.Repair != nil && (request.Repair.Validate() != nil || request.RecoveryPolicy == "request-erase") ||
		request.RepairSequence != nil && (request.Repair != nil || request.RepairSequence.Validate() != nil || request.RecoveryPolicy == "request-erase") {
		return SetupMaintenanceRequest{}, ErrInvalidModel
	}
	return request, nil
}

type SetupMaintenanceItem struct {
	Kind                 ResourceKind `json:"kind"`
	Client               Client       `json:"client,omitempty"`
	Path                 string       `json:"path"`
	State                string       `json:"state"`
	Fingerprint          string       `json:"fingerprint,omitempty"`
	HistoricalGeneration uint64       `json:"historical_generation,omitempty"`
}
type SetupMaintenancePreview struct {
	Version        int                    `json:"version"`
	Action         string                 `json:"action"`
	Scope          string                 `json:"scope"`
	PlanID         string                 `json:"plan_id"`
	InstallationID string                 `json:"installation_id"`
	Generation     uint64                 `json:"generation"`
	CreatedAt      time.Time              `json:"created_at"`
	ExpiresAt      time.Time              `json:"expires_at"`
	RecoveryPolicy string                 `json:"recovery_policy"`
	Items          []SetupMaintenanceItem `json:"items"`
}
type SetupMaintenanceResponse struct {
	Version              int                                  `json:"version"`
	Action               string                               `json:"action"`
	Stage                string                               `json:"stage"`
	PlanID               string                               `json:"plan_id,omitempty"`
	PreviewSHA256        string                               `json:"preview_sha256,omitempty"`
	Preview              *SetupMaintenancePreview             `json:"preview,omitempty"`
	CompletedSteps       []string                             `json:"completed_steps,omitempty"`
	Retained             []SetupMaintenanceItem               `json:"retained_items,omitempty"`
	RecoveryRetained     bool                                 `json:"recovery_retained"`
	Complete             bool                                 `json:"complete"`
	ErrorCode            string                               `json:"error_code,omitempty"`
	SSLRemovalPreview    *SSLTrustRemovalPreview              `json:"ssl_removal_preview,omitempty"`
	RecoveryErasePreview *RecoveryErasePreview                `json:"recovery_erase_preview,omitempty"`
	RecoveryEraseResult  *RecoveryEraseResult                 `json:"recovery_erase_result,omitempty"`
	OwnedFilesResult     *UninstallOwnedFilesResult           `json:"owned_files_result,omitempty"`
	ResourcePreview      *SetupResourceRepairPreview          `json:"resource_preview,omitempty"`
	ResourceOutcome      *SetupResourceRepairOutcome          `json:"resource_outcome,omitempty"`
	ResourceSequence     *SetupResourceRepairSequenceProgress `json:"resource_sequence,omitempty"`
	ResourceReview       *SetupResourceReview                 `json:"resource_review,omitempty"`
}

// Informational selectors, never an executable plan or an eligibility verdict.
// Each requires a fresh native preview and a separately correlated decision.
type SetupResourceReview struct {
	Reason                string                       `json:"reason"`
	NextAction            string                       `json:"next_action"`
	PreserveRecordedState bool                         `json:"preserve_recorded_state"`
	Suggestions           []SetupResourceRepairRequest `json:"suggested_selectors,omitempty"`
	Truncated             bool                         `json:"suggestions_truncated,omitempty"`
}

func WriteSetupMaintenanceResponse(writer io.Writer, response SetupMaintenanceResponse) error {
	if response.Preview != nil {
		// Native preview construction hashes an empty array. Its public slice
		// copy can be nil when there are no resources: keep the wire projection
		// canonical without changing the caller or weakening digest validation.
		preview := *response.Preview
		preview.Items = append([]SetupMaintenanceItem{}, preview.Items...)
		response.Preview = &preview
	}
	if writer == nil || validateSetupMaintenanceResponse(response) != nil {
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

type SetupSSLRemovalApprover func(context.Context, SSLTrustRemovalPreview, string) (SSLTrustRemovalChoice, error)
type setupMaintenanceNative interface {
	expiry() time.Time
	close() error
	apply(context.Context, SetupApplyChoice, SetupSSLRemovalApprover, SetupRecoveryEraseApprover) (SetupMaintenanceResponse, error)
}
type SetupMaintenanceSession struct{ native setupMaintenanceNative }

func (SetupMaintenanceSession) String() string           { return "setup maintenance session [INTERNAL]" }
func (session SetupMaintenanceSession) GoString() string { return session.String() }
func (session SetupMaintenanceSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *SetupMaintenanceSession) ExpiresAt() time.Time {
	if session == nil || session.native == nil {
		return time.Time{}
	}
	return session.native.expiry()
}
func (session *SetupMaintenanceSession) Close() error {
	if session == nil || session.native == nil {
		return nil
	}
	return session.native.close()
}
func (session *SetupMaintenanceSession) Apply(ctx context.Context, choice SetupApplyChoice, approveSSL SetupSSLRemovalApprover) (SetupMaintenanceResponse, error) {
	if session == nil || session.native == nil {
		return SetupMaintenanceResponse{}, ErrSetupApproval
	}
	return session.native.apply(ctx, choice, approveSSL, nil)
}

func (session *SetupMaintenanceSession) ApplyWithRecovery(ctx context.Context, choice SetupApplyChoice, approveSSL SetupSSLRemovalApprover, approveErase SetupRecoveryEraseApprover) (SetupMaintenanceResponse, error) {
	if session == nil || session.native == nil {
		return SetupMaintenanceResponse{}, ErrSetupApproval
	}
	return session.native.apply(ctx, choice, approveSSL, approveErase)
}
