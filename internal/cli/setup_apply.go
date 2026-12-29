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

// Explicit local owner command, bounded JSON IPC. Discovery and effect choice
// precede an optional, distinct exact SSL decision for a first installation.
// Existing add-client/pair keep their original one-choice + EOF protocol.
// No supplied Plan/executable/secret becomes native effect authority.
func runSetupApply(ctx context.Context, stdout, stderr io.Writer, deps dependencies) int {
	return runSetupApprovedCommand(ctx, stdout, stderr, deps, "apply")
}

func runSetupApprovedCommand(ctx context.Context, stdout, stderr io.Writer, deps dependencies, action string) int {
	if action != "apply" && action != "pair" {
		return 2
	}
	if ctx == nil || deps.setupInput == nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: request input is unavailable")
		return 1
	}
	defer deps.setupInput.Close()
	reader := bufio.NewReaderSize(deps.setupInput, setup.MaxDocumentBytes+1)
	inputContext, cancel := context.WithTimeout(ctx, 5*time.Second)
	stop := context.AfterFunc(inputContext, func() { _ = deps.setupInput.Close() })
	frame, err := reader.ReadSlice('\n')
	inputErr := inputContext.Err()
	stop()
	cancel()
	if inputErr != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: request input cancelled or timed out")
		return 1
	}
	if err != nil || len(frame) > setup.MaxDocumentBytes {
		fmt.Fprintln(stderr, "excel-live-mcp setup: invalid bounded discovery frame")
		return 2
	}
	request, err := setup.ReadSetupReadRequest(bytes.NewReader(frame))
	if err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: invalid or unsupported bounded JSON request")
		return 2
	}
	if deps.setupEnvironment == nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: discovery is unavailable")
		return 1
	}
	environment, err := deps.setupEnvironment()
	if err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: a supported Mac user environment is required")
		return 1
	}
	if request.Discovery.AppBundle == "" && deps.executable != nil {
		binary, err := deps.executable()
		if err != nil {
			fmt.Fprintln(stderr, "excel-live-mcp setup: application location is unavailable")
			return 1
		}
		request.Discovery.AppBundle = strings.TrimSuffix(binary, "/Contents/MacOS/excel-live-mcp")
	}
	var expiresAt time.Time
	var firstInstall bool
	var resumePrepared bool
	var apply func(context.Context, setup.SetupApplyChoice) error
	var writeApprovalError func() error
	var beginErr, writeErr error
	if action == "apply" {
		session, response, err := setup.BeginSetupApply(ctx, environment, request)
		beginErr, writeErr = err, setup.WriteSetupApplyResponse(stdout, response)
		if session != nil {
			defer session.Close()
		}
		if err == nil {
			expiresAt = session.ExpiresAt()
			firstInstall = session.FirstInstall()
			resumePrepared = session.ResumePrepared()
			apply = func(ctx context.Context, choice setup.SetupApplyChoice) error {
				var progress func(setup.SetupApplyResponse) error
				if request.StreamProgress {
					progress = func(frame setup.SetupApplyResponse) error { return setup.WriteSetupApplyResponse(stdout, frame) }
				}
				response, err := session.ApplyWithProgress(ctx, choice, func(ctx context.Context, preview setup.SetupApplyResponse) (setup.SetupSSLTrustChoice, error) {
					if setup.WriteSetupApplyResponse(stdout, preview) != nil {
						return setup.SetupSSLTrustChoice{}, setup.ErrInvalidModel
					}
					stop := context.AfterFunc(ctx, func() { _ = deps.setupInput.Close() })
					defer stop()
					choice, err := setup.ReadSetupSSLTrustChoice(io.LimitReader(reader, setup.MaxDocumentBytes+1))
					if ctx.Err() != nil || err != nil {
						return setup.SetupSSLTrustChoice{}, setup.ErrTrustConsent
					}
					return choice, nil
				}, progress)
				if setup.WriteSetupApplyResponse(stdout, response) != nil {
					return setup.ErrInvalidModel
				}
				return err
			}
		}
		writeApprovalError = func() error {
			return setup.WriteSetupApplyResponse(stdout, setup.SetupApplyResponse{Version: setup.ModelVersion, Action: "apply", Stage: "failed", FirstInstall: firstInstall, ResumePrepared: resumePrepared, ErrorCode: "SETUP_APPROVAL_REQUIRED"})
		}
	} else {
		session, response, err := setup.BeginSetupPair(ctx, environment, request)
		beginErr, writeErr = err, setup.WriteSetupPairResponse(stdout, response)
		if err == nil {
			expiresAt = session.ExpiresAt()
			apply = func(ctx context.Context, choice setup.SetupApplyChoice) error {
				response, err := session.Apply(ctx, choice)
				if setup.WriteSetupPairResponse(stdout, response) != nil {
					return setup.ErrInvalidModel
				}
				return err
			}
		}
		writeApprovalError = func() error {
			return setup.WriteSetupPairResponse(stdout, setup.SetupPairResponse{Version: setup.ModelVersion, Action: "pair", Stage: "failed", ErrorCode: "PAIR_APPROVAL_REQUIRED"})
		}
	}
	if writeErr != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: report could not be written")
		return 1
	}
	if beginErr != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: prerequisites or current resources require review")
		return 1
	}
	clock := environment.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	remaining := expiresAt.Sub(clock())
	if remaining <= 0 {
		fmt.Fprintln(stderr, "excel-live-mcp setup: preview expired before approval")
		return 1
	}
	choiceContext, cancelChoice := context.WithTimeout(ctx, remaining)
	stopChoice := context.AfterFunc(choiceContext, func() { _ = deps.setupInput.Close() })
	var choice setup.SetupApplyChoice
	if firstInstall {
		// Do not wait for EOF here: the owner must see the newly generated exact
		// certificate before supplying its second, separately correlated choice.
		frame, readErr := reader.ReadSlice('\n')
		if readErr != nil || len(frame) > setup.MaxDocumentBytes {
			err = setup.ErrInvalidModel
		} else {
			choice, err = setup.ReadSetupApplyChoice(bytes.NewReader(frame))
			if err == nil && (choice.Action == "cancel" || !choice.ApproveEffects) {
				// A cancelled first preview has no further input phase.
				tail, tailErr := io.ReadAll(io.LimitReader(reader, setup.MaxDocumentBytes+1))
				if tailErr != nil || len(tail) > setup.MaxDocumentBytes || len(bytes.TrimSpace(tail)) != 0 {
					err = setup.ErrInvalidModel
				}
			}
		}
	} else {
		choice, err = setup.ReadSetupApplyChoice(io.LimitReader(reader, setup.MaxDocumentBytes+1))
	}
	choiceErr := choiceContext.Err()
	stopChoice()
	cancelChoice()
	if err != nil || choiceErr != nil {
		_ = writeApprovalError()
		fmt.Fprintln(stderr, "excel-live-mcp setup: effect approval is invalid, cancelled or expired")
		return 1
	}
	err = apply(ctx, choice)
	if err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: approved configuration needs reconciliation; retained effects were not replayed")
		return 1
	}
	return 0
}
