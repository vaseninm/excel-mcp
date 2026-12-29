package cli

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"excel-mcp/internal/setup"
)

// Maintenance uses correlated, newline-delimited bounded frames: discovery,
// general effect choice, and (only when requested by the engine) separate SSL
// and recovery-erase choices. No caller-supplied plan/path is native authority.
func runSetupMaintenance(ctx context.Context, stdout, stderr io.Writer, deps dependencies, action string) int {
	if ctx == nil || deps.setupInput == nil || deps.setupEnvironment == nil {
		return 1
	}
	defer deps.setupInput.Close()
	reader := bufio.NewReaderSize(deps.setupInput, setup.MaxDocumentBytes+1)
	readFrame := func(ctx context.Context) ([]byte, error) {
		stop := context.AfterFunc(ctx, func() { _ = deps.setupInput.Close() })
		defer stop()
		frame, err := reader.ReadSlice('\n')
		if ctx.Err() != nil || err != nil || len(frame) > setup.MaxDocumentBytes {
			return nil, setup.ErrInvalidModel
		}
		return frame, nil
	}
	requireEOF := func(ctx context.Context) error {
		stop := context.AfterFunc(ctx, func() { _ = deps.setupInput.Close() })
		defer stop()
		tail, err := io.ReadAll(io.LimitReader(reader, setup.MaxDocumentBytes+1))
		if ctx.Err() != nil || err != nil || len(tail) > setup.MaxDocumentBytes || len(bytes.TrimSpace(tail)) != 0 {
			return setup.ErrInvalidModel
		}
		return nil
	}
	initialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	frame, err := readFrame(initialCtx)
	cancel()
	if err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: invalid or timed out bounded maintenance request")
		return 2
	}
	request, err := setup.ReadSetupMaintenanceRequest(bytes.NewReader(frame))
	if err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: invalid bounded maintenance request")
		return 2
	}
	environment, err := deps.setupEnvironment()
	if err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: supported Mac user environment required")
		return 1
	}
	if request.Discovery.AppBundle == "" && deps.executable != nil {
		binary, err := deps.executable()
		if err != nil {
			return 1
		}
		request.Discovery.AppBundle = strings.TrimSuffix(binary, "/Contents/MacOS/excel-live-mcp")
	}
	session, response, beginErr := setup.BeginSetupMaintenance(ctx, environment, request, action)
	if session != nil {
		defer session.Close()
	}
	if setup.WriteSetupMaintenanceResponse(stdout, response) != nil {
		return 1
	}
	if beginErr != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: maintenance prerequisites require review; no effects dispatched")
		return 1
	}
	clock := environment.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	remaining := session.ExpiresAt().Sub(clock())
	if remaining <= 0 {
		return 1
	}
	approvalCtx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	if request.Repair != nil || request.RepairSequence != nil {
		steps := 1
		if request.RepairSequence != nil {
			steps = len(request.RepairSequence.Steps)
		}
		for index := 0; index < steps; index++ {
			frame, err = readFrame(approvalCtx)
			choice, choiceErr := setup.ReadSetupResourceRepairChoice(bytes.NewReader(frame))
			if err != nil || choiceErr != nil || (index == steps-1 || choice.Action == "cancel") && requireEOF(approvalCtx) != nil {
				fmt.Fprintln(stderr, "excel-live-mcp setup: invalid or expired bounded resource repair decision")
				return 1
			}
			result, applyErr := session.ApplyResource(approvalCtx, choice)
			if setup.WriteSetupMaintenanceResponse(stdout, result) != nil {
				return 1
			}
			if applyErr != nil {
				fmt.Fprintln(stderr, "excel-live-mcp setup: resource repair requires review; retained outcomes are not permission to retry")
				return 1
			}
			if result.Stage == "cancelled" || result.ResourcePreview == nil {
				return 0
			}
		}
		return 1
	}
	frame, err = readFrame(approvalCtx)
	choice, choiceErr := setup.ReadSetupApplyChoice(bytes.NewReader(frame))
	if err != nil || choiceErr != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: invalid or expired maintenance approval")
		return 1
	}
	mayAskSSL := maintenanceMayAskCurrentSSL(action, response.Preview)
	askErase := request.RecoveryPolicy == "request-erase"
	consumedEOF := false
	if choice.Action == "cancel" || !choice.ApproveEffects || !mayAskSSL && !askErase {
		if requireEOF(approvalCtx) != nil {
			fmt.Fprintln(stderr, "excel-live-mcp setup: unexpected maintenance input")
			return 1
		}
		consumedEOF = true
	}
	result, applyErr := session.ApplyWithRecovery(approvalCtx, choice,
		func(ctx context.Context, preview setup.SSLTrustRemovalPreview, digest string) (setup.SSLTrustRemovalChoice, error) {
			response := setup.SetupMaintenanceResponse{Version: setup.ModelVersion, Action: action, Stage: "ssl-removal-approval", PlanID: preview.PlanID, PreviewSHA256: digest, SSLRemovalPreview: &preview, RecoveryRetained: true}
			if setup.WriteSetupMaintenanceResponse(stdout, response) != nil {
				return setup.SSLTrustRemovalChoice{}, setup.ErrInvalidModel
			}
			frame, err := readFrame(ctx)
			choice, choiceErr := setup.ReadSSLTrustRemovalChoice(bytes.NewReader(frame))
			if err != nil || choiceErr != nil {
				return setup.SSLTrustRemovalChoice{}, setup.ErrTrustConsent
			}
			if !askErase || choice.Action == "cancel" || !choice.ApproveRemoval {
				if requireEOF(ctx) != nil {
					return setup.SSLTrustRemovalChoice{}, setup.ErrTrustConsent
				}
				consumedEOF = true
			}
			return choice, nil
		},
		func(ctx context.Context, preview setup.RecoveryErasePreview, digest string) (setup.RecoveryEraseChoice, error) {
			response := setup.SetupMaintenanceResponse{Version: setup.ModelVersion, Action: action, Stage: "recovery-erase-approval", PlanID: preview.PlanID, PreviewSHA256: digest, RecoveryErasePreview: &preview, RecoveryRetained: true}
			if setup.WriteSetupMaintenanceResponse(stdout, response) != nil {
				return setup.RecoveryEraseChoice{}, setup.ErrInvalidModel
			}
			frame, err := readFrame(ctx)
			choice, choiceErr := setup.ReadRecoveryEraseChoice(bytes.NewReader(frame))
			if err != nil || choiceErr != nil || requireEOF(ctx) != nil {
				return setup.RecoveryEraseChoice{}, setup.ErrSetupApproval
			}
			consumedEOF = true
			return choice, nil
		})
	if applyErr == nil && !consumedEOF && requireEOF(approvalCtx) != nil {
		result.Complete, result.ErrorCode = false, "UNEXPECTED_MAINTENANCE_INPUT"
		applyErr = setup.ErrInvalidModel
	}
	if setup.WriteSetupMaintenanceResponse(stdout, result) != nil {
		return 1
	}
	if applyErr != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: maintenance is incomplete; inspect completed and retained steps before any new approval")
		return 1
	}
	return 0
}

func maintenanceMayAskCurrentSSL(action string, preview *setup.SetupMaintenancePreview) bool {
	if action != "uninstall" || preview == nil {
		return false
	}
	for _, item := range preview.Items {
		// Historical targets are report-only, not extra interactive SSL prompts.
		if item.Kind == setup.ResourceTrust && item.HistoricalGeneration == 0 {
			return true
		}
	}
	return false
}
