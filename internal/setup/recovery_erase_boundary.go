package setup

import (
	"context"
	"io"
	"time"
)

const recoveryErasureFile = "recovery-erasure.json"

type RecoveryErasePreview struct {
	Version        int       `json:"version"`
	Scope          string    `json:"scope"`
	PlanID         string    `json:"plan_id"`
	InstallationID string    `json:"installation_id"`
	CreatedAt      time.Time `json:"created_at"`
	ExpiresAt      time.Time `json:"expires_at"`
	Files          int       `json:"files"`
	Bytes          int64     `json:"bytes"`
	Warnings       []string  `json:"warnings"`
}

type RecoveryEraseChoice struct {
	Version              int    `json:"version"`
	Action               string `json:"action"`
	PlanID               string `json:"plan_id"`
	PreviewSHA256        string `json:"preview_sha256"`
	ApproveErase         bool   `json:"approve_recovery_erase"`
	AcceptRestoreLoss    bool   `json:"accept_restore_loss"`
	AcceptStatusLoss     bool   `json:"accept_operation_status_loss"`
	AcceptNoForensicWipe bool   `json:"accept_no_forensic_wipe"`
}

func (choice RecoveryEraseChoice) Validate() error {
	if version(choice.Version) != nil || !identity(choice.PlanID) || !digest(choice.PreviewSHA256) ||
		choice.Action != "approve-recovery-erase" && choice.Action != "cancel" || choice.Action == "cancel" && choice.ApproveErase ||
		choice.ApproveErase && (!choice.AcceptRestoreLoss || !choice.AcceptStatusLoss || !choice.AcceptNoForensicWipe) {
		return ErrSetupApproval
	}
	return nil
}

func ReadRecoveryEraseChoice(reader io.Reader) (RecoveryEraseChoice, error) {
	var choice RecoveryEraseChoice
	if decode(reader, &choice) != nil || choice.Validate() != nil {
		return RecoveryEraseChoice{}, ErrSetupApproval
	}
	return choice, nil
}

type SetupRecoveryEraseApprover func(context.Context, RecoveryErasePreview, string) (RecoveryEraseChoice, error)

type RecoveryEraseResult struct {
	FilesErased int  `json:"files_erased"`
	Committed   bool `json:"committed"`
	Pending     bool `json:"pending"`
	Cancelled   bool `json:"cancelled"`
}
