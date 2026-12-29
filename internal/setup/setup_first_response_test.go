package setup

import (
	"bytes"
	"strings"
	"testing"
)

func validFirstCompleteResponse() SetupApplyResponse {
	expiry := testNow()
	return SetupApplyResponse{Version: ModelVersion, Action: "apply", Stage: "configured-waiting-for-activation", FirstInstall: true,
		PlanID: "install-v1." + strings.Repeat("a", 32), Changed: []Client{ClientCodex}, FirstProgress: &SetupFirstProgress{
			Step: "configured-waiting-for-activation", PrivateStatePrepared: true, TLSPrepared: true, OwnerPrepared: true,
			RecoveryPrepared: true, SSLVerified: true, ServiceFilesCommitted: true, ServiceStarted: true, ManifestCommitted: true,
			InvitationIssued: true, InvitationExpiry: &expiry, ClientsConfigured: true}}
}

func TestSetupFirstResponseWriterRejectsScopeMixingAndIncompleteSuccess(t *testing.T) {
	if WriteSetupApplyResponse(&bytes.Buffer{}, validFirstCompleteResponse()) != nil {
		t.Fatal("complete configuration-only response rejected")
	}
	mutations := map[string]func(*SetupApplyResponse){
		"missing-first-tag":         func(r *SetupApplyResponse) { r.FirstInstall = false },
		"wrong-action":              func(r *SetupApplyResponse) { r.Action = "pair" },
		"unsupported-stage":         func(r *SetupApplyResponse) { r.Stage = "verified" },
		"generic-client-stage":      func(r *SetupApplyResponse) { r.Stage = "clients-configured" },
		"missing-progress":          func(r *SetupApplyResponse) { r.FirstProgress = nil },
		"missing-client-receipt":    func(r *SetupApplyResponse) { r.FirstProgress.ClientsConfigured = false },
		"missing-manifest-receipt":  func(r *SetupApplyResponse) { r.FirstProgress.ManifestCommitted = false },
		"missing-invitation-expiry": func(r *SetupApplyResponse) { r.FirstProgress.InvitationExpiry = nil },
		"pending-trust":             func(r *SetupApplyResponse) { r.FirstProgress.TrustPending = true },
		"pending-handoff":           func(r *SetupApplyResponse) { r.FirstProgress.HandoffPending = true },
		"pending-service":           func(r *SetupApplyResponse) { r.FirstProgress.ServicePending = true },
		"pending-manifest":          func(r *SetupApplyResponse) { r.FirstProgress.ManifestPending = true },
		"pending-invitation":        func(r *SetupApplyResponse) { r.FirstProgress.InvitationPending = true },
		"pending-enrollment":        func(r *SetupApplyResponse) { r.FirstProgress.EnrollmentPending = true },
		"pending-ownership":         func(r *SetupApplyResponse) { r.FirstProgress.OwnershipPending = true; r.OwnershipPending = true },
		"pending-directory":         func(r *SetupApplyResponse) { r.FirstProgress.DirectoryPending = true; r.DirectoryPending = true },
		"pending-mismatch":          func(r *SetupApplyResponse) { r.OwnershipPending = true },
		"wrong-step":                func(r *SetupApplyResponse) { r.FirstProgress.Step = "clients" },
		"unbound-plan":              func(r *SetupApplyResponse) { r.PlanID = "" },
		"duplicate-client":          func(r *SetupApplyResponse) { r.Changed = append(r.Changed, ClientCodex) },
		"too-many-directories":      func(r *SetupApplyResponse) { r.PreparedDirectories = MaxFileEffects + 1 },
		"mixed-ssl-preview":         func(r *SetupApplyResponse) { p := validSetupSSLTrustPreview(); r.SSLTrustPreview = &p },
	}
	for name, change := range mutations {
		t.Run(name, func(t *testing.T) {
			r := validFirstCompleteResponse()
			change(&r)
			var output bytes.Buffer
			if WriteSetupApplyResponse(&output, r) == nil || output.Len() != 0 {
				t.Fatal("invalid success/scope written")
			}
		})
	}
}

func TestSetupFirstResponseWriterRetainsPartialFailuresWithoutLiveSuccess(t *testing.T) {
	r := validFirstCompleteResponse()
	r.Stage, r.ErrorCode = "failed", "SETUP_RECONCILE_REQUIRED"
	r.FirstProgress.Step = "clients"
	r.FirstProgress.ClientsConfigured = false
	r.FirstProgress.OwnershipPending, r.OwnershipPending = true, true
	if WriteSetupApplyResponse(&bytes.Buffer{}, r) != nil {
		t.Fatal("known writes and pending ownership hidden")
	}
	r.PlanID = ""
	if WriteSetupApplyResponse(&bytes.Buffer{}, r) == nil {
		t.Fatal("unbound partial receipt accepted")
	}
	r.FirstProgress = nil
	if WriteSetupApplyResponse(&bytes.Buffer{}, r) == nil {
		t.Fatal("first progress omitted while claiming partial writes")
	}
	r.Changed = nil
	r.OwnershipPending = false
	if WriteSetupApplyResponse(&bytes.Buffer{}, r) != nil {
		t.Fatal("unbound pre-effect approval error rejected")
	}
}
