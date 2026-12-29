package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"excel-mcp/internal/relay"
)

var (
	ErrSetupConnect       = errors.New("the waiting Excel panel was not connected")
	errPanelChanged       = errors.New("no panel waits with this code")
	errPanelLimit         = errors.New("Add-in enrollment history limit reached")
	setupConnectErrorCode = map[string]bool{"CONNECT_REVIEW_REQUIRED": true, "PANEL_REQUEST_CHANGED": true, "PANEL_LIMIT_REACHED": true, "CONNECT_FAILED": true}
)

// SetupConnectRequest carries the owner's explicit choice: the one panel whose
// code the owner compared. It changes no file and holds no key or invitation.
type SetupConnectRequest struct {
	Version      int              `json:"version"`
	Discovery    DiscoveryRequest `json:"discovery"`
	PanelRequest PanelRequest     `json:"panel_request"`
}

func (request SetupConnectRequest) Validate() error {
	if (SetupReadRequest{Version: request.Version, Discovery: request.Discovery}).Validate() != nil || len(request.Discovery.Clients) != 0 {
		return ErrInvalidModel
	}
	return request.PanelRequest.Validate()
}

func ReadSetupConnectRequest(reader io.Reader) (SetupConnectRequest, error) {
	var request SetupConnectRequest
	if decode(reader, &request) != nil || request.Validate() != nil {
		return SetupConnectRequest{}, ErrInvalidModel
	}
	return request, nil
}

type SetupConnectResponse struct {
	Version   int    `json:"version"`
	Action    string `json:"action"`
	Stage     string `json:"stage"`
	ErrorCode string `json:"error_code,omitempty"`
}

func RunSetupConnect(ctx context.Context, environment DiscoveryEnvironment, request SetupConnectRequest) (SetupConnectResponse, error) {
	response := SetupConnectResponse{Version: ModelVersion, Action: "connect", Stage: "failed", ErrorCode: "CONNECT_REVIEW_REQUIRED"}
	if ctx == nil || ctx.Err() != nil || request.Validate() != nil {
		return response, ErrSetupConnect
	}
	discovery, err := DiscoverSetup(ctx, environment, request.Discovery)
	if err != nil || discovery.snapshot == nil || discovery.PrivateIssue != "" {
		return response, ErrSetupConnect
	}
	service := LocalDiagnosticRelay{Platform: environment.Platform, Backend: environment.StateBackend}
	err = service.approvePanel(ctx, discovery.snapshot.Runtime, request.PanelRequest)
	switch {
	case err == nil:
		response.Stage, response.ErrorCode = "connected", ""
		return response, nil
	case errors.Is(err, errPanelChanged):
		response.ErrorCode = "PANEL_REQUEST_CHANGED"
	case errors.Is(err, errPanelLimit):
		response.ErrorCode = "PANEL_LIMIT_REACHED"
	default:
		response.ErrorCode = "CONNECT_FAILED"
	}
	return response, ErrSetupConnect
}

// approvePanel is the single write of this otherwise read-only client. It is
// not part of any diagnostic interface; only RunSetupConnect reaches it.
func (probe LocalDiagnosticRelay) approvePanel(ctx context.Context, expected RuntimeConfig, request PanelRequest) error {
	if _, err := probe.Identity(ctx, expected); err != nil {
		return ErrDiagnostic
	}
	body, err := json.Marshal(enrollmentHTTPPanelApproval{ModelVersion, request.Identity, request.Code})
	if err != nil {
		return ErrDiagnostic
	}
	status, raw, err := probe.exchange(ctx, expected, http.MethodPost, relay.PanelApprovePath, body, MaxEnrollmentBodyBytes)
	if err != nil {
		return err
	}
	switch status {
	case http.StatusOK:
		var reply struct {
			Version int    `json:"version"`
			Status  string `json:"status"`
		}
		if decode(bytes.NewReader(raw), &reply) != nil || reply.Version != ModelVersion || reply.Status != "ok" {
			return ErrDiagnostic
		}
		return nil
	case http.StatusForbidden:
		return errPanelChanged
	case http.StatusConflict:
		return errPanelLimit
	}
	return ErrDiagnostic
}

func WriteSetupConnectResponse(writer io.Writer, response SetupConnectResponse) error {
	if writer == nil || version(response.Version) != nil || response.Action != "connect" ||
		!(response.Stage == "connected" && response.ErrorCode == "" || response.Stage == "failed" && setupConnectErrorCode[response.ErrorCode]) {
		return ErrInvalidModel
	}
	raw, err := json.Marshal(response)
	if err != nil {
		return ErrInvalidModel
	}
	raw = append(raw, '\n')
	count, err := writer.Write(raw)
	if err == nil && count != len(raw) {
		err = io.ErrShortWrite
	}
	return err
}
