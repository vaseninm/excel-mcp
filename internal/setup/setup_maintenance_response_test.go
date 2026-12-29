package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func maintenanceWirePreview() SetupMaintenanceResponse {
	now := time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC)
	p := SetupMaintenancePreview{Version: ModelVersion, Action: "repair", Scope: "recorded-uninstall-metadata-only",
		PlanID: "install-v1." + strings.Repeat("1", 32), InstallationID: "install-v1." + strings.Repeat("2", 32), Generation: 2,
		CreatedAt: now, ExpiresAt: now.Add(MaxInvitationLifetime), RecoveryPolicy: "retain", Items: []SetupMaintenanceItem{}}
	raw, _ := json.Marshal(p)
	return SetupMaintenanceResponse{Version: ModelVersion, Action: "repair", Stage: "preview", PlanID: p.PlanID, PreviewSHA256: contentDigest(raw), Preview: &p, RecoveryRetained: true}
}

func maintenanceWireBase(action, stage, code string) SetupMaintenanceResponse {
	return SetupMaintenanceResponse{Version: ModelVersion, Action: action, Stage: stage, ErrorCode: code, RecoveryRetained: true}
}

func assertMaintenanceResponseWire(t *testing.T, r SetupMaintenanceResponse) {
	t.Helper()
	var out bytes.Buffer
	if err := WriteSetupMaintenanceResponse(&out, r); err != nil {
		t.Fatalf("valid %s/%s response rejected: %v", r.Action, r.Stage, err)
	}
	if out.Len() > MaxDocumentBytes || !bytes.HasSuffix(out.Bytes(), []byte{'\n'}) || bytes.Count(out.Bytes(), []byte{'\n'}) != 1 {
		t.Fatal("response was not one bounded frame")
	}
	var parsed SetupMaintenanceResponse
	if json.Unmarshal(out.Bytes(), &parsed) != nil || validateSetupMaintenanceResponse(parsed) != nil || parsed.Stage != r.Stage || parsed.Complete != r.Complete || parsed.RecoveryRetained != r.RecoveryRetained {
		t.Fatal("response lost typed outcome")
	}
}

func TestMaintenanceResponseValidPartialAndTerminalStages(t *testing.T) {
	for _, action := range []string{"repair", "uninstall"} {
		for _, item := range [][2]string{{"failed", "MAINTENANCE_REVIEW_REQUIRED"}, {"approval", "MAINTENANCE_APPROVAL_REQUIRED"}, {"cancelled", ""},
			{"metadata-reconciliation", "MAINTENANCE_REVIEW_REQUIRED"}, {"outcome-reconciliation", "MAINTENANCE_REVIEW_REQUIRED"},
			{"client-ownership-reconciliation", "MAINTENANCE_REVIEW_REQUIRED"}, {"manual-review-required", "NATIVE_OUTCOME_UNRESOLVED"}} {
			t.Run(action+"/"+item[0], func(t *testing.T) { assertMaintenanceResponseWire(t, maintenanceWireBase(action, item[0], item[1])) })
		}
		for _, committed := range []bool{false, true} {
			r := maintenanceWireBase(action, "recovery-erasure-recorded", "RECOVERY_ERASURE_REVIEW_REQUIRED")
			r.RecoveryRetained = false
			r.RecoveryEraseResult = &RecoveryEraseResult{FilesErased: 2, Committed: committed, Pending: !committed}
			assertMaintenanceResponseWire(t, r)
		}
	}
	for _, stage := range []string{"bootstrap-close", "service-stop", "owned-files", "client-entries", "ssl-removal", "recovery-policy", "recovery-erase-approval-required"} {
		r := maintenanceWireBase("uninstall", stage, "MAINTENANCE_REVIEW_REQUIRED")
		r.CompletedSteps = []string{"bootstrap-closed"}
		assertMaintenanceResponseWire(t, r)
	}
	for _, stage := range []string{"metadata-reconciled", "uninstalled-recovery-retained", "uninstalled-recovery-erased"} {
		action := "uninstall"
		if stage == "metadata-reconciled" {
			action = "repair"
		}
		r := maintenanceWireBase(action, stage, "")
		r.Complete = true
		if action == "uninstall" {
			r.OwnedFilesResult = &UninstallOwnedFilesResult{}
			r.CompletedSteps = []string{"bootstrap-closed", "owned-service-unloaded", "owned-files-processed", "client-entries-processed"}
		}
		if stage == "uninstalled-recovery-erased" {
			r.RecoveryRetained = false
			r.RecoveryEraseResult = &RecoveryEraseResult{FilesErased: 3, Committed: true}
			r.CompletedSteps = append(r.CompletedSteps, "recovery-data-erased")
		}
		assertMaintenanceResponseWire(t, r)
		// CLI rejects trailing input after effects without concealing receipts.
		r.Complete, r.ErrorCode = false, "UNEXPECTED_MAINTENANCE_INPUT"
		assertMaintenanceResponseWire(t, r)
	}
	for _, erased := range []bool{false, true} {
		r := maintenanceWireBase("uninstall", "historical-trust-review-required", "HISTORICAL_TRUST_REMOVAL_UNCONFIRMED")
		r.Retained = []SetupMaintenanceItem{{Kind: ResourceTrust, Path: "/fixture/old-ca.pem", State: "historical-trust-removal-unconfirmed", Fingerprint: strings.Repeat("a", 64), HistoricalGeneration: 2}}
		if erased {
			r.RecoveryRetained = false
			r.RecoveryEraseResult = &RecoveryEraseResult{FilesErased: 3, Committed: true}
		}
		assertMaintenanceResponseWire(t, r)
	}
	r := maintenanceWireBase("repair", "resource-step-completed-reevaluate", "")
	r.ResourceOutcome = &SetupResourceRepairOutcome{Operation: "classify-trust", StepComplete: true, Outcome: EffectUnknown, EffectPending: true}
	r.CompletedSteps = []string{"classify-trust"}
	// Classification finished, but the native effect remains unknown: not full success.
	assertMaintenanceResponseWire(t, r)
	for _, stage := range []string{"resource-review-required", "resource-sequence-review-required"} {
		code := "RESOURCE_REPAIR_REVIEW_REQUIRED"
		if stage == "resource-sequence-review-required" {
			code = "RESOURCE_SEQUENCE_REVIEW_REQUIRED"
		}
		r := maintenanceWireBase("repair", stage, code)
		r.ResourceReview = resourceRepairReview("classify-trust")
		assertMaintenanceResponseWire(t, r)
	}
}

func TestMaintenanceResponseEmptyPreviewCanonicalDigestAndSeparateConsents(t *testing.T) {
	r := maintenanceWirePreview()
	r.Preview.Items = nil
	var out bytes.Buffer
	if WriteSetupMaintenanceResponse(&out, r) != nil || !bytes.Contains(out.Bytes(), []byte(`"items":[]`)) || r.Preview.Items != nil {
		t.Fatal("empty projection did not preserve digest or modified caller")
	}
	for _, action := range []string{"repair", "uninstall"} {
		r := maintenanceWirePreview()
		if action == "uninstall" {
			r.Action, r.Preview.Action, r.Preview.Scope = action, action, "installation-owned-uninstall"
			raw, _ := json.Marshal(r.Preview)
			r.PreviewSHA256 = contentDigest(raw)
		}
		assertMaintenanceResponseWire(t, r)
	}
	p := maintenanceWirePreview().Preview
	ssl := SSLTrustRemovalPreview{Version: ModelVersion, Scope: "remove-owned-user-ssl-record-only", PlanID: p.PlanID, InstallationID: p.InstallationID,
		Generation: p.Generation, CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt, Fingerprint: strings.Repeat("a", 64), RecordSHA256: strings.Repeat("b", 64), Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", CANotAfter: p.CreatedAt.Add(365 * 24 * time.Hour), NoAtomicTrustCAS: true}
	r = maintenanceWireBase("uninstall", "ssl-removal-approval", "")
	r.PlanID, r.SSLRemovalPreview = ssl.PlanID, &ssl
	raw, _ := json.Marshal(ssl)
	r.PreviewSHA256 = contentDigest(raw)
	assertMaintenanceResponseWire(t, r)
	erase := RecoveryErasePreview{Version: ModelVersion, Scope: "owned-recovery-data-only", PlanID: p.PlanID, InstallationID: p.InstallationID,
		CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt, Files: 3, Bytes: 1200, Warnings: []string{"restore-signing-and-verification-will-be-lost", "operation-status-results-and-resume-identities-will-be-lost", "workbook-snapshots-and-backups-are-not-erased", "no-forensic-wipe-guarantee", "empty-private-file-shells-and-installation-metadata-remain"}}
	r = maintenanceWireBase("uninstall", "recovery-erase-approval", "")
	r.PlanID, r.RecoveryErasePreview = erase.PlanID, &erase
	raw, _ = json.Marshal(erase)
	r.PreviewSHA256 = contentDigest(raw)
	assertMaintenanceResponseWire(t, r)
}

func TestMaintenanceResponseInvalidEnvelopesWriteNothing(t *testing.T) {
	tests := map[string]func(*SetupMaintenanceResponse){
		"version":          func(r *SetupMaintenanceResponse) { r.Version++ },
		"action":           func(r *SetupMaintenanceResponse) { r.Action = "execute" },
		"stage":            func(r *SetupMaintenanceResponse) { r.Stage = "DO-NOT-ECHO" },
		"error":            func(r *SetupMaintenanceResponse) { r.ErrorCode = "DO-NOT-ECHO" },
		"plan-id":          func(r *SetupMaintenanceResponse) { r.PlanID = "DO-NOT-ECHO" },
		"digest":           func(r *SetupMaintenanceResponse) { r.PreviewSHA256 = strings.Repeat("0", 64) },
		"scope":            func(r *SetupMaintenanceResponse) { r.Preview.Scope = "execute" },
		"preview-action":   func(r *SetupMaintenanceResponse) { r.Preview.Action = "uninstall" },
		"preview-version":  func(r *SetupMaintenanceResponse) { r.Preview.Version++ },
		"generation":       func(r *SetupMaintenanceResponse) { r.Preview.Generation = 0 },
		"installation-id":  func(r *SetupMaintenanceResponse) { r.Preview.InstallationID = "DO-NOT-ECHO" },
		"deadline":         func(r *SetupMaintenanceResponse) { r.Preview.ExpiresAt = r.Preview.ExpiresAt.Add(time.Second) },
		"preview-complete": func(r *SetupMaintenanceResponse) { r.Complete = true },
		"foreign-resource": func(r *SetupMaintenanceResponse) {
			r.Preview.Items = []SetupMaintenanceItem{{Kind: "execute", Path: "/fixture", State: "owned-resource-review"}}
		},
		"path": func(r *SetupMaintenanceResponse) {
			r.Preview.Items = []SetupMaintenanceItem{{Kind: ResourceService, Path: "../fixture", State: "owned-resource-review"}}
		},
		"client": func(r *SetupMaintenanceResponse) {
			r.Preview.Items = []SetupMaintenanceItem{{Kind: ResourceService, Path: "/fixture", Client: ClientCodex, State: "owned-resource-review"}}
		},
		"mixed-outcome": func(r *SetupMaintenanceResponse) {
			r.ResourceOutcome = &SetupResourceRepairOutcome{Operation: "missing-plist"}
		},
		"mixed-ssl":   func(r *SetupMaintenanceResponse) { r.SSLRemovalPreview = &SSLTrustRemovalPreview{} },
		"mixed-erase": func(r *SetupMaintenanceResponse) { r.RecoveryErasePreview = &RecoveryErasePreview{} },
		"review-reason": func(r *SetupMaintenanceResponse) {
			r.ResourceReview = &SetupResourceReview{Reason: "DO-NOT-ECHO", NextAction: "review", PreserveRecordedState: true}
		},
		"review-control": func(r *SetupMaintenanceResponse) {
			r.ResourceReview = resourceRepairReview("missing-plist")
			r.ResourceReview.NextAction = "\x00DO-NOT-ECHO"
		},
		"review-selector": func(r *SetupMaintenanceResponse) {
			r.ResourceReview = resourceRepairReview("missing-plist")
			r.ResourceReview.Suggestions = []SetupResourceRepairRequest{{Operation: "execute"}}
		},
		"steps": func(r *SetupMaintenanceResponse) { r.CompletedSteps = []string{"execute"} },
		"retained": func(r *SetupMaintenanceResponse) {
			r.Retained = []SetupMaintenanceItem{{Kind: ResourceTrust, Path: "/fixture", State: "historical-trust-removal-unconfirmed"}}
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			r := maintenanceWirePreview()
			change(&r)
			var out bytes.Buffer
			if err := WriteSetupMaintenanceResponse(&out, r); err != ErrInvalidModel || out.Len() != 0 || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("invalid envelope wrote data or leaked input", err, out.Len())
			}
		})
	}
	invalid := []SetupMaintenanceResponse{
		{Version: ModelVersion, Action: "uninstall", Stage: "uninstalled-recovery-erased", Complete: true},
		{Version: ModelVersion, Action: "repair", Stage: "metadata-reconciled", Complete: true, RecoveryRetained: true, Retained: []SetupMaintenanceItem{{Kind: ResourceService, Path: "/fixture", State: "review-required"}}},
		{Version: ModelVersion, Action: "repair", Stage: "resource-step-completed-reevaluate", Complete: true, RecoveryRetained: true},
		{Version: ModelVersion, Action: "uninstall", Stage: "ssl-removal-approval", RecoveryRetained: true},
		{Version: ModelVersion, Action: "uninstall", Stage: "owned-files", ErrorCode: "MAINTENANCE_REVIEW_REQUIRED", RecoveryRetained: true, OwnedFilesResult: &UninstallOwnedFilesResult{Quarantined: []UninstallOwnedFileItem{{Kind: ResourceClient, Path: "/fixture", State: "quarantined"}}}},
		{Version: ModelVersion, Action: "uninstall", Stage: "recovery-erasure-recorded", ErrorCode: "RECOVERY_ERASURE_REVIEW_REQUIRED", RecoveryEraseResult: &RecoveryEraseResult{FilesErased: -1}},
		{Version: ModelVersion, Action: "uninstall", Stage: "recovery-erasure-recorded", ErrorCode: "RECOVERY_ERASURE_REVIEW_REQUIRED", RecoveryEraseResult: &RecoveryEraseResult{Committed: true, Pending: true}},
		{Version: ModelVersion, Action: "repair", Stage: "resource-approval", ErrorCode: "RESOURCE_REPAIR_APPROVAL_REQUIRED", RecoveryRetained: true, ResourceOutcome: &SetupResourceRepairOutcome{Operation: "missing-wef-directory", TrustCommitted: true}},
	}
	for _, r := range invalid {
		var out bytes.Buffer
		if WriteSetupMaintenanceResponse(&out, r) != ErrInvalidModel || out.Len() != 0 {
			t.Fatal("invalid outcome accepted", r.Stage)
		}
	}
}

type maintenanceResponseWriter struct {
	n     int
	err   error
	calls int
}

func (w *maintenanceResponseWriter) Write(raw []byte) (int, error) {
	w.calls++
	if w.n == -1 {
		return len(raw), w.err
	}
	return w.n, w.err
}

func TestMaintenanceResponseShortWritesAndNewlineInclusiveLimit(t *testing.T) {
	r := maintenanceWirePreview()
	sentinel := errors.New("fixture writer failed")
	for _, tc := range []struct {
		n         int
		err, want error
	}{{0, nil, io.ErrShortWrite}, {1, nil, io.ErrShortWrite}, {-1, nil, nil}, {1, sentinel, sentinel}} {
		w := &maintenanceResponseWriter{n: tc.n, err: tc.err}
		if err := WriteSetupMaintenanceResponse(w, r); err != tc.want || w.calls != 1 {
			t.Fatal("write count/error not preserved", err, w.calls)
		}
	}
	if WriteSetupMaintenanceResponse(nil, r) != ErrInvalidModel {
		t.Fatal("nil writer accepted")
	}
	r = maintenanceWireBase("uninstall", "owned-files", "MAINTENANCE_REVIEW_REQUIRED")
	for i := 0; i < 15; i++ {
		r.Retained = append(r.Retained, SetupMaintenanceItem{Kind: ResourceService, Path: "/" + strings.Repeat("p", 4095), State: "review-required"})
	}
	r.Retained = append(r.Retained, SetupMaintenanceItem{Kind: ResourceService, Path: "/last", State: "review-required"})
	raw, _ := json.Marshal(r)
	padding := MaxDocumentBytes - 1 - len(raw)
	if padding < 0 || padding+len(r.Retained[15].Path) > 4096 {
		t.Fatal("boundary fixture padding out of range")
	}
	r.Retained[15].Path += strings.Repeat("p", padding)
	assertMaintenanceResponseWire(t, r)
	var out bytes.Buffer
	r.Retained[15].Path += "p"
	if WriteSetupMaintenanceResponse(&out, r) != ErrInvalidModel || out.Len() != 0 {
		t.Fatal("payload at limit plus newline was accepted")
	}
}

func TestMaintenanceResponseSeparateApprovalAndOutcomeGuards(t *testing.T) {
	p := maintenanceWirePreview().Preview
	ssl := SSLTrustRemovalPreview{Version: ModelVersion, Scope: "remove-owned-user-ssl-record-only", PlanID: p.PlanID, InstallationID: p.InstallationID,
		Generation: p.Generation, CreatedAt: p.CreatedAt, ExpiresAt: p.ExpiresAt, Fingerprint: strings.Repeat("a", 64), RecordSHA256: strings.Repeat("b", 64), Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", CANotAfter: p.CreatedAt.Add(365 * 24 * time.Hour), NoAtomicTrustCAS: true}
	for _, problem := range []string{"action", "scope", "fingerprint", "record", "domain", "purpose", "hostname", "time", "expiry", "cas", "digest", "mixed-result"} {
		r := maintenanceWireBase("uninstall", "ssl-removal-approval", "")
		preview := ssl
		r.PlanID, r.SSLRemovalPreview = preview.PlanID, &preview
		switch problem {
		case "action":
			r.Action = "repair"
		case "scope":
			preview.Scope = "trust-replacement"
		case "fingerprint":
			preview.Fingerprint = "DO-NOT-ECHO"
		case "record":
			preview.RecordSHA256 = ""
		case "domain":
			preview.Domain = "system"
		case "purpose":
			preview.Purpose = "all"
		case "hostname":
			preview.Hostname = "external.example"
		case "time":
			preview.CANotAfter = time.Time{}
		case "expiry":
			preview.ExpiresAt = preview.CreatedAt
		case "cas":
			preview.NoAtomicTrustCAS = false
		case "mixed-result":
			r.RecoveryEraseResult = &RecoveryEraseResult{Cancelled: true}
		}
		raw, _ := json.Marshal(preview)
		r.PreviewSHA256 = contentDigest(raw)
		if problem == "digest" {
			r.PreviewSHA256 = strings.Repeat("f", 64)
		}
		var out bytes.Buffer
		if WriteSetupMaintenanceResponse(&out, r) != ErrInvalidModel || out.Len() != 0 {
			t.Fatal("SSL removal boundary broadened", problem)
		}
	}
	for _, result := range []RecoveryEraseResult{{FilesErased: -1}, {FilesErased: 121}, {Committed: true, Pending: true}, {FilesErased: 1, Cancelled: true}, {Cancelled: true, Pending: true}, {}} {
		r := maintenanceWireBase("uninstall", "recovery-erasure-recorded", "RECOVERY_ERASURE_REVIEW_REQUIRED")
		r.RecoveryRetained, r.RecoveryEraseResult = false, &result
		var out bytes.Buffer
		if WriteSetupMaintenanceResponse(&out, r) != ErrInvalidModel || out.Len() != 0 {
			t.Fatal("invalid erase receipt accepted", result)
		}
	}
	for _, retained := range []bool{false, true} {
		r := maintenanceWireBase("uninstall", "recovery-policy", "MAINTENANCE_REVIEW_REQUIRED")
		r.RecoveryRetained = retained
		r.RecoveryEraseResult = &RecoveryEraseResult{Pending: true}
		if retained {
			assertMaintenanceResponseWire(t, r)
		} else if WriteSetupMaintenanceResponse(&bytes.Buffer{}, r) != ErrInvalidModel {
			t.Fatal("zero-erasure partial response lost retention")
		}
	}
}
