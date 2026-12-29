package setup

import (
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"
)

// Outgoing frames are informational projections, not native capabilities.
// Validate before writing any bytes, including partial/unknown outcomes; an
// arbitrary stage or a resource success must never become full uninstall.
func validateSetupMaintenanceResponse(r SetupMaintenanceResponse) error {
	if version(r.Version) != nil || r.Action != "repair" && r.Action != "uninstall" ||
		r.PlanID != "" && !identity(r.PlanID) || r.PreviewSHA256 != "" && !digest(r.PreviewSHA256) ||
		len(r.CompletedSteps) > MaxResourceRepairSteps || len(r.Retained) > maxResources+MaxFileEffects+MaxPrivatePairHistory {
		return ErrInvalidModel
	}
	resource := r.ResourcePreview != nil || r.ResourceOutcome != nil || r.ResourceSequence != nil || strings.HasPrefix(r.Stage, "resource-")
	if resource && (r.Action != "repair" || !r.RecoveryRetained || r.Complete || len(r.Retained) != 0 || r.Preview != nil ||
		r.SSLRemovalPreview != nil || r.RecoveryErasePreview != nil || r.RecoveryEraseResult != nil || r.OwnedFilesResult != nil) {
		return ErrInvalidModel
	}
	if r.Action == "repair" && (r.SSLRemovalPreview != nil || r.RecoveryErasePreview != nil || r.RecoveryEraseResult != nil || r.OwnedFilesResult != nil || !r.RecoveryRetained) && r.Stage != "recovery-erasure-recorded" {
		return ErrInvalidModel
	}
	if r.ResourceReview != nil && (r.Action != "repair" || !validMaintenanceReview(*r.ResourceReview)) {
		return ErrInvalidModel
	}
	if !r.RecoveryRetained && r.RecoveryEraseResult == nil {
		return ErrInvalidModel
	}
	for _, item := range r.Retained {
		if !validMaintenanceItem(item, false) {
			return ErrInvalidModel
		}
	}
	counts := map[string]int{}
	for _, step := range r.CompletedSteps {
		if resource {
			if resourceRepairRank(step) == 0 {
				return ErrInvalidModel
			}
		} else {
			switch step {
			case "recorded-metadata-reconciled", "native-outcome-classified", "quarantine-ownership-completed":
			case "bootstrap-closed", "owned-service-unloaded", "owned-files-processed", "client-entries-processed", "ssl-trust-removed", "recovery-data-erased":
				if r.Action != "uninstall" {
					return ErrInvalidModel
				}
			default:
				return ErrInvalidModel
			}
			counts[step]++
			if counts[step] > 1 && (step != "quarantine-ownership-completed" || counts[step] > 2) {
				return ErrInvalidModel
			}
		}
	}
	if r.RecoveryEraseResult != nil && !validMaintenanceEraseResult(*r.RecoveryEraseResult, r.RecoveryRetained) ||
		r.OwnedFilesResult != nil && !validMaintenanceOwnedFiles(*r.OwnedFilesResult) ||
		r.ResourceOutcome != nil && !validMaintenanceResourceOutcome(*r.ResourceOutcome) ||
		r.ResourceSequence != nil && !validMaintenanceSequence(*r.ResourceSequence) {
		return ErrInvalidModel
	}
	if r.RecoveryEraseResult != nil && r.Stage != "recovery-erasure-recorded" && r.RecoveryRetained != (r.RecoveryEraseResult.FilesErased == 0 && !r.RecoveryEraseResult.Committed) {
		return ErrInvalidModel
	}
	previews := 0
	for _, present := range []bool{r.Preview != nil, r.ResourcePreview != nil, r.SSLRemovalPreview != nil, r.RecoveryErasePreview != nil} {
		if present {
			previews++
		}
	}
	if previews > 1 || previews != 0 && (r.Complete || r.ErrorCode != "" || r.ResourceOutcome != nil || r.OwnedFilesResult != nil || r.RecoveryEraseResult != nil || len(r.Retained) != 0 || !r.RecoveryRetained) {
		return ErrInvalidModel
	}
	if previews == 0 && (r.PlanID != "" || r.PreviewSHA256 != "") {
		return ErrInvalidModel
	}
	if r.ResourceSequence != nil {
		p := r.ResourceSequence
		// A later child's intrinsic deadline may exceed the original parent
		// deadline. The progress frame retains that stricter parent deadline.
		if r.ResourcePreview != nil && (len(p.Outcomes) != p.Step-1 || !r.ResourcePreview.CreatedAt.Before(p.ExpiresAt)) ||
			r.ResourceOutcome != nil && (len(p.Outcomes) != p.Step || p.Outcomes[len(p.Outcomes)-1] != *r.ResourceOutcome) ||
			p.SequenceComplete != (r.Stage == "resource-sequence-completed-reevaluate") {
			return ErrInvalidModel
		}
	}
	if r.Complete && (r.ErrorCode != "" || r.ResourceReview != nil || r.ResourceSequence != nil || r.ResourceOutcome != nil || len(r.Retained) != 0 ||
		r.OwnedFilesResult != nil && (r.OwnedFilesResult.Pending || r.OwnedFilesResult.OwnershipPending || r.OwnedFilesResult.Cancelled || len(r.OwnedFilesResult.Retained) != 0)) {
		return ErrInvalidModel
	}
	clean := len(r.CompletedSteps) == 0 && len(r.Retained) == 0 && r.OwnedFilesResult == nil && r.RecoveryEraseResult == nil && r.ResourceOutcome == nil
	switch r.Stage {
	case "preview":
		if r.Preview == nil || !clean || r.ResourceSequence != nil || !validMaintenancePreview(*r.Preview, r.Action) || !maintenanceCorrelation(r, r.Preview.PlanID, *r.Preview) {
			return ErrInvalidModel
		}
	case "ssl-removal-approval":
		if r.Action != "uninstall" || r.SSLRemovalPreview == nil || !clean || r.ResourceReview != nil || !validMaintenanceSSLPreview(*r.SSLRemovalPreview) || !maintenanceCorrelation(r, r.SSLRemovalPreview.PlanID, *r.SSLRemovalPreview) {
			return ErrInvalidModel
		}
	case "recovery-erase-approval":
		if r.Action != "uninstall" || r.RecoveryErasePreview == nil || !clean || r.ResourceReview != nil || !validMaintenanceErasePreview(*r.RecoveryErasePreview) || !maintenanceCorrelation(r, r.RecoveryErasePreview.PlanID, *r.RecoveryErasePreview) {
			return ErrInvalidModel
		}
	case "resource-preview":
		if r.ResourcePreview == nil || r.ResourceReview != nil || !validMaintenanceResourcePreview(*r.ResourcePreview) || r.PlanID != r.ResourcePreview.PlanID || r.PreviewSHA256 != contentDigest(r.ResourcePreview.Details) || r.ResourceSequence == nil && len(r.CompletedSteps) != 0 {
			return ErrInvalidModel
		}
	case "resource-approval":
		if previews != 0 || r.ResourceOutcome != nil || len(r.CompletedSteps) != 0 || r.ResourceReview != nil || r.ErrorCode != "RESOURCE_REPAIR_APPROVAL_REQUIRED" {
			return ErrInvalidModel
		}
	case "resource-review-required", "resource-sequence-review-required":
		expected := "RESOURCE_REPAIR_REVIEW_REQUIRED"
		if r.Stage == "resource-sequence-review-required" {
			expected = "RESOURCE_SEQUENCE_REVIEW_REQUIRED"
		}
		if previews != 0 || r.ErrorCode != expected || r.ResourceOutcome != nil && r.ResourceOutcome.StepComplete {
			return ErrInvalidModel
		}
	case "resource-step-completed-reevaluate", "resource-sequence-completed-reevaluate":
		if previews != 0 || r.ErrorCode != "" || r.ResourceReview != nil || r.ResourceOutcome == nil || !r.ResourceOutcome.StepComplete || len(r.CompletedSteps) != 1 || r.CompletedSteps[0] != r.ResourceOutcome.Operation ||
			r.Stage == "resource-sequence-completed-reevaluate" && (r.ResourceSequence == nil || !r.ResourceSequence.SequenceComplete) {
			return ErrInvalidModel
		}
	case "cancelled":
		cancelledOutcome := r.ResourceOutcome == nil
		if r.ResourceOutcome != nil {
			known := SetupResourceRepairOutcome{Operation: r.ResourceOutcome.Operation}
			// Service classification can carry the already observed phase on
			// decline. It is observation, not a new effect or completed step.
			if known.Operation == "classify-service" {
				known.Outcome = r.ResourceOutcome.Outcome
			}
			cancelledOutcome = *r.ResourceOutcome == known
		}
		if previews != 0 || r.Complete || r.ErrorCode != "" || !r.RecoveryRetained || len(r.CompletedSteps) != 0 || len(r.Retained) != 0 || r.ResourceReview != nil ||
			r.OwnedFilesResult != nil || r.RecoveryEraseResult != nil || !cancelledOutcome {
			return ErrInvalidModel
		}
	case "failed":
		if !clean || previews != 0 || r.Complete || !r.RecoveryRetained || r.ErrorCode != "MAINTENANCE_REVIEW_REQUIRED" || resource {
			return ErrInvalidModel
		}
	case "approval":
		if !clean || previews != 0 || r.Complete || !r.RecoveryRetained || r.ResourceReview != nil || resource ||
			r.ErrorCode != "" && r.ErrorCode != "MAINTENANCE_APPROVAL_REQUIRED" && r.ErrorCode != "MAINTENANCE_REVIEW_REQUIRED" {
			return ErrInvalidModel
		}
	case "recovery-erasure-recorded":
		if previews != 0 || r.Complete || r.RecoveryRetained || r.ErrorCode != "RECOVERY_ERASURE_REVIEW_REQUIRED" || r.RecoveryEraseResult == nil || r.ResourceReview != nil || r.OwnedFilesResult != nil || len(r.CompletedSteps) != 0 || len(r.Retained) != 0 || resource {
			return ErrInvalidModel
		}
		if !r.RecoveryEraseResult.Pending && !r.RecoveryEraseResult.Committed {
			return ErrInvalidModel
		}
	case "metadata-reconciliation", "outcome-reconciliation", "client-ownership-reconciliation", "bootstrap-close", "service-stop", "owned-files", "client-entries", "ssl-removal", "recovery-policy", "recovery-erase-approval-required":
		if previews != 0 || resource || r.Complete || r.ResourceReview != nil || r.ErrorCode != "MAINTENANCE_REVIEW_REQUIRED" ||
			r.Action != "uninstall" && r.Stage != "metadata-reconciliation" && r.Stage != "outcome-reconciliation" && r.Stage != "client-ownership-reconciliation" {
			return ErrInvalidModel
		}
	case "manual-review-required":
		if previews != 0 || resource || r.Complete || r.ResourceReview != nil || r.ErrorCode != "NATIVE_OUTCOME_UNRESOLVED" && r.ErrorCode != "OWNED_RESOURCES_RETAINED" ||
			r.ErrorCode == "OWNED_RESOURCES_RETAINED" && r.Action != "uninstall" {
			return ErrInvalidModel
		}
	case "historical-trust-review-required":
		if r.Action != "uninstall" || previews != 0 || resource || r.Complete || r.ErrorCode != "HISTORICAL_TRUST_REMOVAL_UNCONFIRMED" || r.ResourceReview != nil {
			return ErrInvalidModel
		}
		historical := false
		for _, item := range r.Retained {
			historical = historical || item.HistoricalGeneration != 0
		}
		if !historical {
			return ErrInvalidModel
		}
	case "metadata-reconciled", "uninstalled-recovery-retained", "uninstalled-recovery-erased":
		if previews != 0 || resource || r.ResourceReview != nil || r.Complete != (r.ErrorCode == "") || r.ErrorCode != "" && r.ErrorCode != "UNEXPECTED_MAINTENANCE_INPUT" {
			return ErrInvalidModel
		}
		if r.Stage == "metadata-reconciled" {
			if r.Action != "repair" || !r.RecoveryRetained || r.OwnedFilesResult != nil || r.RecoveryEraseResult != nil {
				return ErrInvalidModel
			}
		} else if r.Action != "uninstall" || r.Stage == "uninstalled-recovery-retained" && !r.RecoveryRetained ||
			r.Stage == "uninstalled-recovery-erased" && (r.RecoveryRetained || r.RecoveryEraseResult == nil || !r.RecoveryEraseResult.Committed) {
			return ErrInvalidModel
		}
		if r.Action == "uninstall" && (r.OwnedFilesResult == nil || counts["bootstrap-closed"] != 1 || counts["owned-service-unloaded"] != 1 || counts["owned-files-processed"] != 1 || counts["client-entries-processed"] != 1 ||
			r.Stage == "uninstalled-recovery-erased" && counts["recovery-data-erased"] != 1) {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	return nil
}

func maintenanceCorrelation(r SetupMaintenanceResponse, id string, preview any) bool {
	raw, err := json.Marshal(preview)
	return err == nil && r.PlanID == id && r.PreviewSHA256 == contentDigest(raw)
}

func validMaintenanceLifetime(created, expires time.Time) bool {
	return timestamp(created) && timestamp(expires) && expires.After(created) && !expires.After(created.Add(MaxInvitationLifetime))
}

func validMaintenancePreview(p SetupMaintenancePreview, action string) bool {
	scope := "installation-owned-uninstall"
	if action == "repair" {
		scope = "recorded-uninstall-metadata-only"
	}
	if version(p.Version) != nil || p.Action != action || p.Scope != scope || !identity(p.PlanID) || !identity(p.InstallationID) || p.Generation == 0 ||
		!validMaintenanceLifetime(p.CreatedAt, p.ExpiresAt) || p.RecoveryPolicy != "retain" && p.RecoveryPolicy != "request-erase" || action == "repair" && p.RecoveryPolicy != "retain" || len(p.Items) > maxResources+MaxPrivatePairHistory {
		return false
	}
	for _, item := range p.Items {
		if !validMaintenanceItem(item, true) || action == "repair" && item.HistoricalGeneration != 0 {
			return false
		}
	}
	return true
}

func validMaintenanceItem(item SetupMaintenanceItem, preview bool) bool {
	if !resourceKind(item.Kind) || !absolutePath(item.Path) || item.Client != "" && (!item.Client.valid() || item.Kind != ResourceClient) {
		return false
	}
	if item.HistoricalGeneration != 0 || item.Fingerprint != "" || item.State == "historical-trust-removal-unconfirmed" {
		return item.Kind == ResourceTrust && item.Client == "" && item.HistoricalGeneration >= 2 && digest(item.Fingerprint) && item.State == "historical-trust-removal-unconfirmed"
	}
	if preview {
		return item.State == "owned-resource-review" && (item.Kind != ResourceClient || item.Client.valid())
	}
	switch item.State {
	case "review-required", "unknown", "conflict":
		return true
	case "missing":
		return item.Kind == ResourceManifest || item.Kind == ResourceService
	case "file-missing", "entry-missing":
		return item.Kind == ResourceClient && item.Client.valid()
	default:
		return false
	}
}

func validMaintenanceReview(r SetupResourceReview) bool {
	if !r.PreserveRecordedState || !maintenanceText(r.NextAction, 2048) || len(r.Suggestions) > MaxResourceRepairSteps || r.Truncated && len(r.Suggestions) != MaxResourceRepairSteps {
		return false
	}
	switch r.Reason {
	case "native-resource-proof-or-outcome-requires-review", "resource-selectors-require-fresh-native-preview", "recorded-private-pair-publication-pending", "recorded-uninstall-is-terminal-or-pending":
	default:
		return false
	}
	seen := map[SetupResourceRepairRequest]bool{}
	for _, selector := range r.Suggestions {
		if selector.Validate() != nil || seen[selector] {
			return false
		}
		seen[selector] = true
	}
	return true
}

func maintenanceText(s string, limit int) bool {
	if s == "" || len(s) > limit || !utf8.ValidString(s) {
		return false
	}
	for _, c := range s {
		if c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

func validMaintenanceSSLPreview(p SSLTrustRemovalPreview) bool {
	return version(p.Version) == nil && p.Scope == "remove-owned-user-ssl-record-only" && identity(p.PlanID) && identity(p.InstallationID) && p.Generation != 0 &&
		validMaintenanceLifetime(p.CreatedAt, p.ExpiresAt) && digest(p.Fingerprint) && digest(p.RecordSHA256) && p.Domain == "user" && p.Purpose == "ssl" && p.Hostname == "127.0.0.1" && timestamp(p.CANotAfter) && p.NoAtomicTrustCAS
}

func validMaintenanceErasePreview(p RecoveryErasePreview) bool {
	warnings := []string{"restore-signing-and-verification-will-be-lost", "operation-status-results-and-resume-identities-will-be-lost", "workbook-snapshots-and-backups-are-not-erased", "no-forensic-wipe-guarantee", "empty-private-file-shells-and-installation-metadata-remain"}
	if version(p.Version) != nil || p.Scope != "owned-recovery-data-only" || !identity(p.PlanID) || !identity(p.InstallationID) || !validMaintenanceLifetime(p.CreatedAt, p.ExpiresAt) || p.Files < 0 || p.Files > 120 || p.Bytes < 0 || len(p.Warnings) != len(warnings) {
		return false
	}
	for i, warning := range warnings {
		if p.Warnings[i] != warning {
			return false
		}
	}
	return true
}

func validMaintenanceEraseResult(r RecoveryEraseResult, retained bool) bool {
	return r.FilesErased >= 0 && r.FilesErased <= 120 && !(r.Committed && r.Pending) &&
		(!r.Cancelled || r.FilesErased == 0 && !r.Committed && !r.Pending) &&
		(!retained || r.FilesErased == 0 && !r.Committed) && (retained || !r.Cancelled)
}

func validMaintenanceOwnedFiles(r UninstallOwnedFilesResult) bool {
	if len(r.Quarantined)+len(r.Retained) > 2 || r.Cancelled && (len(r.Quarantined)+len(r.Retained) != 0 || r.Pending || r.OwnershipPending) {
		return false
	}
	for _, group := range []struct {
		items []UninstallOwnedFileItem
		state string
	}{{r.Quarantined, "quarantined"}, {r.Retained, "review-required"}} {
		for _, item := range group.items {
			if item.Kind != ResourceManifest && item.Kind != ResourceService || !absolutePath(item.Path) || item.State != group.state && !(group.state == "review-required" && item.State == "missing") {
				return false
			}
		}
	}
	return true
}

func validMaintenanceResourceOutcome(o SetupResourceRepairOutcome) bool {
	if resourceRepairRank(o.Operation) == 0 || o.Outcome != "" && !maintenancePhase(o.Outcome) {
		return false
	}
	// Fields are operation-specific; a directory receipt cannot claim SSL or
	// readiness, and a classification cannot invent a new file publication.
	allowed := SetupResourceRepairOutcome{Operation: o.Operation, StepComplete: o.StepComplete}
	switch o.Operation {
	case "missing-launchagents-directory", "missing-client-directory", "missing-wef-directory":
		allowed.DirectoryCommitted, allowed.EffectPending = o.DirectoryCommitted, o.EffectPending
	case "missing-plist", "complete-plist-ownership", "complete-client-ownership", "complete-manifest-ownership", "complete-recorded-file", "complete-early-service-file":
		allowed.FileCommitted, allowed.OwnershipPending = o.FileCommitted, o.OwnershipPending
	case "missing-client-entry":
		allowed.FileCommitted, allowed.OwnershipPending, allowed.EffectPending = o.FileCommitted, o.OwnershipPending, o.EffectPending
	case "prepare-anchor", "continue-anchor-bundle":
		allowed.FileCommitted, allowed.EffectPending = o.FileCommitted, o.EffectPending
	case "missing-manifest", "continue-early-manifest":
		allowed.FileCommitted, allowed.OwnershipPending, allowed.EffectPending, allowed.InvitationIssued = o.FileCommitted, o.OwnershipPending, o.EffectPending, o.InvitationIssued
	case "approve-anchor-ssl", "classify-anchor-ssl", "remove-historical-trust", "classify-historical-trust":
		allowed.TrustCommitted, allowed.EffectPending, allowed.Outcome = o.TrustCommitted, o.EffectPending, o.Outcome
	case "select-anchor", "continue-anchor-selection":
		allowed.SelectionCommitted, allowed.EffectPending = o.SelectionCommitted, o.EffectPending
	case "start-owned-anchor":
		allowed.ServiceCommitted, allowed.ServiceReady, allowed.ListenerConsumed, allowed.EffectPending = o.ServiceCommitted, o.ServiceReady, o.ListenerConsumed, o.EffectPending
	case "restart-service":
		allowed.ServiceCommitted, allowed.ServiceReady, allowed.EffectPending = o.ServiceCommitted, o.ServiceReady, o.EffectPending
	case "classify-service":
		allowed.Outcome = o.Outcome
	default:
		allowed.Outcome, allowed.EffectPending = o.Outcome, o.EffectPending
	}
	return allowed == o
}

func maintenancePhase(p EffectPhase) bool {
	return p == EffectIntent || p == EffectCommitted || p == EffectNotApplied || p == EffectUnknown || p == EffectConflict
}

func validMaintenanceSequence(p SetupResourceRepairSequenceProgress) bool {
	if p.Total < 1 || p.Total > MaxResourceRepairSteps || p.Step < 1 || p.Step > p.Total || !timestamp(p.ExpiresAt) || len(p.Outcomes) > p.Step || p.SequenceComplete && (p.Step != p.Total || len(p.Outcomes) != p.Total) {
		return false
	}
	for _, outcome := range p.Outcomes {
		if !validMaintenanceResourceOutcome(outcome) || p.SequenceComplete && (!outcome.StepComplete || outcome.EffectPending || outcome.OwnershipPending || outcome.Outcome == EffectUnknown || outcome.Outcome == EffectConflict) {
			return false
		}
	}
	return true
}
