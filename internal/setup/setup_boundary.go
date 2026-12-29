package setup

import (
	"context"
	"encoding/json"
	"io"
)

// The boundary is data, never an arbitrary command/path executor. Mutating
// actions are not implemented through this read-only capability and cannot be
// enabled with a forged plan, consent boolean, environment, argv or raw secret.
type SetupReadRequest struct {
	Version        int              `json:"version"`
	Discovery      DiscoveryRequest `json:"discovery"`
	StreamProgress bool             `json:"stream_progress,omitempty"`
	ProbeCommand   bool             `json:"probe_managed_command,omitempty"`
}

func (request SetupReadRequest) Validate() error {
	if err := version(request.Version); err != nil {
		return err
	}
	selected := map[Client]bool{}
	if len(request.Discovery.Clients) > MaxSetupClients || len(request.Discovery.Codex.ObservedOtherHomes) > 8 || len(request.Discovery.ClaudeCode.ObservedOtherHomes) > 8 || len(request.Discovery.GeminiCLI.ObservedOtherHomes) > 8 || len(request.Discovery.Antigravity.ObservedOtherHomes) > 8 {
		return ErrInvalidModel
	}
	for _, client := range request.Discovery.Clients {
		if !client.valid() || selected[client] {
			return ErrInvalidModel
		}
		selected[client] = true
	}
	for _, filename := range []string{request.Discovery.AppBundle, request.Discovery.ExcelBundle, request.Discovery.CodexBundle, request.Discovery.ClaudeDesktopBundle,
		request.Discovery.ClaudeCodeExecutable, request.Discovery.Codex.OverrideHome, request.Discovery.Codex.ConfirmedConfigFile,
		request.Discovery.ClaudeCode.OverrideHome, request.Discovery.ClaudeCode.ConfirmedConfigFile,
		request.Discovery.GeminiExecutable, request.Discovery.AntigravityBundle,
		request.Discovery.GeminiCLI.OverrideHome, request.Discovery.GeminiCLI.ConfirmedConfigFile,
		request.Discovery.GeminiCLI.SystemSettingsPath, request.Discovery.GeminiCLI.SystemDefaultsPath,
		request.Discovery.Antigravity.OverrideHome, request.Discovery.Antigravity.ConfirmedConfigFile,
		request.Discovery.Antigravity.SystemSettingsPath, request.Discovery.Antigravity.SystemDefaultsPath} {
		if filename != "" && !absolutePath(filename) {
			return ErrInvalidModel
		}
	}
	for _, homes := range [][]string{request.Discovery.Codex.ObservedOtherHomes, request.Discovery.ClaudeCode.ObservedOtherHomes, request.Discovery.GeminiCLI.ObservedOtherHomes, request.Discovery.Antigravity.ObservedOtherHomes} {
		for _, home := range homes {
			if !absolutePath(home) {
				return ErrInvalidModel
			}
		}
	}
	return nil
}

func ReadSetupReadRequest(reader io.Reader) (SetupReadRequest, error) {
	var request SetupReadRequest
	if err := decode(reader, &request); err != nil {
		return request, ErrInvalidModel
	}
	if err := request.Validate(); err != nil {
		return SetupReadRequest{}, err
	}
	return request, nil
}

type SetupReadResponse struct {
	Version   int           `json:"version"`
	Action    string        `json:"action"`
	Ready     bool          `json:"ready_to_plan"`
	ErrorCode string        `json:"error_code,omitempty"`
	Discovery *Discovery    `json:"discovery,omitempty"`
	Preview   *SetupPreview `json:"preview,omitempty"`
	Report    *Report       `json:"report,omitempty"`
}

func RunSetupRead(ctx context.Context, action string, environment DiscoveryEnvironment, request SetupReadRequest, binder EndpointBinder) (SetupReadResponse, error) {
	response := SetupReadResponse{Version: ModelVersion, Action: action}
	if action != "plan" && action != "status" || request.Validate() != nil || request.ProbeCommand && action != "status" {
		return response, ErrInvalidModel
	}
	if action == "plan" {
		preview, err := PreviewSetup(ctx, environment, request.Discovery, binder)
		if err != nil {
			response.ErrorCode = "PLAN_REVIEW_REQUIRED"
			response.Discovery = &preview.Discovery
			return response, err
		}
		response.Preview, response.Ready = &preview, true
		return response, nil
	}
	discovery, err := DiscoverSetup(ctx, environment, request.Discovery)
	if err != nil {
		response.ErrorCode = "DISCOVERY_UNAVAILABLE"
		return response, err
	}
	report, err := DiagnoseSetup(ctx, environment, discovery, environment.Diagnostics)
	if err != nil {
		response.ErrorCode = "DISCOVERY_UNAVAILABLE"
		return response, err
	}
	if request.ProbeCommand {
		report, err = diagnoseManagedCommands(ctx, environment, discovery, report)
		if err != nil {
			response.ErrorCode = "DISCOVERY_UNAVAILABLE"
			return response, err
		}
	}
	response.Discovery, response.Report = &discovery, &report
	response.Ready = discovery.ReadyToPlan() // Planning readiness, never host/client verification.
	return response, nil
}

func WriteSetupReadResponse(writer io.Writer, response SetupReadResponse) error {
	if writer == nil || version(response.Version) != nil || response.Action != "plan" && response.Action != "status" ||
		(response.ErrorCode != "" && response.ErrorCode != "PLAN_REVIEW_REQUIRED" && response.ErrorCode != "DISCOVERY_UNAVAILABLE") ||
		(response.Report != nil && response.Report.Validate() != nil) {
		return ErrInvalidModel
	}
	if response.ErrorCode != "" {
		if response.Ready || response.Preview != nil || response.Report != nil {
			return ErrInvalidModel
		}
	} else if response.Action == "plan" {
		if !response.Ready || response.Discovery != nil || response.Report != nil || response.Preview == nil ||
			response.Preview.Plan.Validate(response.Preview.Plan.CreatedAt) != nil || !response.Preview.Discovery.ReadyToPlan() {
			return ErrInvalidModel
		}
	} else if response.Preview != nil || response.Report == nil || response.Discovery == nil || response.Ready != response.Discovery.ReadyToPlan() {
		return ErrInvalidModel
	}
	data, err := json.Marshal(response)
	if err != nil || len(data)+1 > MaxDocumentBytes {
		return ErrInvalidModel
	}
	data = append(data, '\n')
	n, err := writer.Write(data)
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return nil
}
