//go:build darwin || linux

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"time"

	"excel-mcp/internal/setup"
)

// Public response writers only: no filesystem discovery, sockets or native
// effects. Every child preview is marshalled with its actual production type.
func operations() error {
	now := time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)
	expiry := now.Add(15 * time.Minute)
	id := "install-v1." + strings.Repeat("a", 32)
	hash := strings.Repeat("b", 64)
	file := "/Users/Fixture/Library/Owned/resource"
	digest := func(raw []byte) string { value := sha256.Sum256(raw); return hex.EncodeToString(value[:]) }
	d := setup.Discovery{App: setup.PackageDiscovery{Path: "/Users/Fixture/Applications/Excel MCP.app", Present: true}, Excel: setup.PackageDiscovery{Path: "/Applications/Microsoft Excel.app", Present: true}}
	r := setup.Report{Version: 1, InstallationID: id, Generation: 4, GeneratedAt: now}
	for component, evidence := range map[string]setup.Evidence{"private-state": setup.EvidenceConfiguration, "tls": setup.EvidenceConfiguration, "trust": setup.EvidenceSystemTrust, "relay": setup.EvidenceRelay, "manifest": setup.EvidenceConfiguration, "workbook": setup.EvidenceExcel} {
		r.Checks = append(r.Checks, setup.Check{Component: component, State: setup.StateVerified, Evidence: evidence, ObservedAt: &now, NextAction: "none"})
	}
	for _, client := range []setup.Client{setup.ClientCodex, setup.ClientClaudeDesktop, setup.ClientClaudeCode} {
		r.Checks = append(r.Checks, setup.Check{Component: "client-config", Client: client, State: setup.StateConfigured, Evidence: setup.EvidenceConfiguration, ObservedAt: &now, NextAction: "restart-client"}, setup.Check{Component: "client-command", Client: client, State: setup.StateVerified, Evidence: setup.EvidenceStdioProbe, ObservedAt: &now, NextAction: "none"}, setup.Check{Component: "client-connection", Client: client, State: setup.StateWaitingConnection, Evidence: setup.EvidenceNone, NextAction: "restart-client", Code: "NO_CLIENT_OBSERVATION"})
	}
	if err := setup.WriteSetupReadResponse(os.Stdout, setup.SetupReadResponse{Version: 1, Action: "status", Ready: true, Discovery: &d, Report: &r}); err != nil {
		return err
	}
	p := setup.SetupFirstProgress{}
	for _, step := range []string{"private-preparation", "trust-consent", "ssl-trust", "service-files", "service-start", "manifest", "clients", "configured-waiting-for-activation"} {
		p.Step = step
		switch step {
		case "trust-consent":
			p.PrivateStatePrepared, p.TLSPrepared, p.OwnerPrepared, p.RecoveryPrepared = true, true, true, true
		case "service-files":
			p.SSLVerified = true
		case "service-start":
			p.ServiceFilesCommitted = true
		case "manifest":
			p.ServiceStarted = true
		case "clients":
			p.ManifestCommitted, p.InvitationIssued, p.InvitationExpiry = true, true, &expiry
		case "configured-waiting-for-activation":
			p.ClientsConfigured = true
		}
		stage := "progress"
		if p.ClientsConfigured {
			stage = p.Step
		}
		if err := setup.WriteSetupApplyResponse(os.Stdout, setup.SetupApplyResponse{Version: 1, Action: "apply", Stage: stage, PlanID: id, FirstInstall: true, FirstProgress: &p}); err != nil {
			return err
		}
	}
	write := func(response setup.SetupMaintenanceResponse, preview any) error {
		if preview != nil {
			raw, err := json.Marshal(preview)
			if err != nil {
				return err
			}
			response.PlanID, response.PreviewSHA256 = id, digest(raw)
		}
		return setup.WriteSetupMaintenanceResponse(os.Stdout, response)
	}
	general := setup.SetupMaintenancePreview{Version: 1, Action: "uninstall", Scope: "installation-owned-uninstall", PlanID: id, InstallationID: id, Generation: 4, CreatedAt: now, ExpiresAt: expiry, RecoveryPolicy: "retain", Items: []setup.SetupMaintenanceItem{{Kind: setup.ResourceTrust, Path: file, State: "owned-resource-review"}}}
	if err := write(setup.SetupMaintenanceResponse{Version: 1, Action: "uninstall", Stage: "preview", Preview: &general, RecoveryRetained: true}, general); err != nil {
		return err
	}
	ssl := setup.SSLTrustRemovalPreview{Version: 1, Scope: "remove-owned-user-ssl-record-only", PlanID: id, InstallationID: id, Generation: 4, CreatedAt: now, ExpiresAt: expiry, Fingerprint: hash, RecordSHA256: hash, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", CANotAfter: now.AddDate(1, 0, 0), NoAtomicTrustCAS: true}
	if err := write(setup.SetupMaintenanceResponse{Version: 1, Action: "uninstall", Stage: "ssl-removal-approval", SSLRemovalPreview: &ssl, RecoveryRetained: true}, ssl); err != nil {
		return err
	}
	erase := setup.RecoveryErasePreview{Version: 1, Scope: "owned-recovery-data-only", PlanID: id, InstallationID: id, CreatedAt: now, ExpiresAt: expiry, Files: 8, Bytes: 1234, Warnings: []string{"restore-signing-and-verification-will-be-lost", "operation-status-results-and-resume-identities-will-be-lost", "workbook-snapshots-and-backups-are-not-erased", "no-forensic-wipe-guarantee", "empty-private-file-shells-and-installation-metadata-remain"}}
	if err := write(setup.SetupMaintenanceResponse{Version: 1, Action: "uninstall", Stage: "recovery-erase-approval", RecoveryErasePreview: &erase, RecoveryRetained: true}, erase); err != nil {
		return err
	}
	for _, op := range []string{"missing-plist", "complete-plist-ownership", "missing-client-entry", "complete-client-ownership", "missing-manifest", "complete-manifest-ownership", "continue-early-manifest", "missing-launchagents-directory", "missing-client-directory", "missing-wef-directory", "classify-file", "classify-repair-file", "classify-trust", "classify-client-directory", "classify-wef-directory", "complete-recorded-file", "complete-early-service-file", "classify-service", "prepare-anchor", "continue-anchor-bundle", "approve-anchor-ssl", "classify-anchor-ssl", "select-anchor", "continue-anchor-selection", "start-owned-anchor", "remove-historical-trust", "classify-historical-trust", "classify-enrollment", "continue-enrollment"} {
		var child any
		scope, kind := "", "effects"
		generation := uint64(4)
		switch op {
		case "missing-plist", "complete-plist-ownership":
			scope = "missing-owned-plist-only"
			if op != "missing-plist" {
				scope = "committed-repaired-plist-ownership-only"
			}
			child = setup.MissingLaunchAgentRepairPreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, Path: file, CreatedAt: now, ExpiresAt: expiry}
		case "missing-client-entry", "complete-client-ownership":
			scope = "missing-owned-client-entry-only"
			if op != "missing-client-entry" {
				scope = "committed-repaired-client-ownership-only"
			}
			child = setup.MissingClientRepairPreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, Client: setup.ClientCodex, Path: file, State: "entry-missing", CreatedAt: now, ExpiresAt: expiry}
		case "missing-manifest", "complete-manifest-ownership", "continue-early-manifest":
			scope = "missing-owned-manifest-only"
			if op == "complete-manifest-ownership" {
				scope = "committed-repaired-manifest-ownership-only"
			}
			if op == "continue-early-manifest" {
				scope = "interrupted-original-manifest-phase-only"
			}
			child = setup.MissingManifestRepairPreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, ManifestPath: file, Origin: "https://127.0.0.1:33017", Revision: 2, CreatedAt: now, ExpiresAt: expiry, InvitationLifetimeSeconds: 900, PreserveActiveCredentials: true}
		case "missing-launchagents-directory", "missing-client-directory":
			scope = "missing-owned-resource-parent-directory-only"
			resource, client := setup.ResourceService, setup.Client("")
			if op == "missing-client-directory" {
				resource, client = setup.ResourceClient, setup.ClientCodex
			}
			child = setup.MissingResourceDirectoryPreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, Kind: resource, Client: client, ResourcePath: file, Path: "/Users/Fixture/Library/Owned", CreatedAt: now, ExpiresAt: expiry}
		case "missing-wef-directory":
			scope = "missing-manifest-parent-directory-only"
			child = setup.MissingManifestDirectoryPreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, Path: file, CreatedAt: now, ExpiresAt: expiry}
		case "classify-service":
			scope = "recorded-service-outcome-classification-only"
			child = setup.RecordedServiceOutcomePreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, EffectID: "effect-v1." + strings.Repeat("c", 32), Action: setup.ServiceStart, Outcome: setup.EffectUnknown, CreatedAt: now, ExpiresAt: expiry}
		case "prepare-anchor", "continue-anchor-bundle":
			scope = "expired-selected-anchor-immutable-bundle-only"
			if op != "prepare-anchor" {
				scope = "prepared-expired-anchor-bundle-continuation-only"
			}
			previous := setup.TrustTarget{InstallationID: id, Certificate: setup.ResourceStamp{Path: file, Identity: "fixture", SHA256: hash}, Fingerprint: hash, UserID: 501, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", NotBefore: now.AddDate(-1, 0, 0), NotAfter: now}
			candidate := setup.TLSMaterialInfo{Version: 1, InstallationID: id, CAFingerprint: hash, LeafFingerprint: hash, CANotBefore: now, CANotAfter: now.AddDate(1, 0, 0), LeafNotBefore: now, LeafNotAfter: now.Add(30 * 24 * time.Hour)}
			child = setup.ExpiredAnchorPublicationPreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, Origin: "https://127.0.0.1:33017", Previous: previous, Candidate: candidate, CandidatePath: file, CreatedAt: now, ExpiresAt: expiry}
		case "approve-anchor-ssl", "classify-anchor-ssl":
			scope = "committed-expired-anchor-separate-ssl-write-only"
			kind = "ssl"
			if op != "approve-anchor-ssl" {
				scope, kind = "recorded-expired-anchor-ssl-classification-only", "effects"
			}
			child = setup.ExpiredAnchorSSLTrustPreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, CandidateGeneration: 5, PreviousFingerprint: hash, SSL: setup.SetupSSLTrustPreview{Fingerprint: hash, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", NotBefore: now, NotAfter: now.AddDate(1, 0, 0), OriginalExpiry: expiry, NoAtomicTrustCAS: true}, CreatedAt: now, ExpiresAt: expiry}
		case "select-anchor", "continue-anchor-selection":
			scope, kind, generation = "committed-expired-anchor-runtime-selection-only", "anchor-selection", 0
			child = setup.ExpiredAnchorSelectionPreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, SourceGeneration: 4, SelectedGeneration: 5, Origin: "https://127.0.0.1:33017", PreviousFingerprint: hash, SelectedFingerprint: hash, CreatedAt: now, ExpiresAt: expiry}
		case "start-owned-anchor":
			scope, kind = "owned-selected-anchor-service-cold-start-only", "service"
			child = setup.AnchorServicePreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, Origin: "https://127.0.0.1:33017", Fingerprint: hash, CreatedAt: now, ExpiresAt: expiry}
		case "remove-historical-trust", "classify-historical-trust":
			scope, kind = "remove-historical-owned-user-ssl-record-only", "ssl-removal"
			phase := setup.EffectPhase("")
			if op != "remove-historical-trust" {
				scope, kind, phase = "historical-ssl-removal-classification-only", "effects", setup.EffectUnknown
			}
			child = setup.HistoricalAnchorTrustRemovalPreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, HistoricalGeneration: 2, CreatedAt: now, ExpiresAt: expiry, Fingerprint: hash, RecordSHA256: hash, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", CANotAfter: now, NoAtomicTrustCAS: true, ReplacementFingerprint: hash, RecordedPhase: phase}
		case "classify-enrollment", "continue-enrollment":
			scope = "recorded-enrollment-publication-metadata-only"
			if op != "classify-enrollment" {
				scope = "recorded-enrollment-exact-publication-continuation-only"
			}
			child = struct {
				Version        int               `json:"version"`
				Scope          string            `json:"scope"`
				PlanID         string            `json:"plan_id"`
				InstallationID string            `json:"installation_id"`
				Generation     uint64            `json:"generation"`
				CreatedAt      time.Time         `json:"created_at"`
				ExpiresAt      time.Time         `json:"expires_at"`
				Outcome        setup.EffectPhase `json:"outcome"`
			}{1, scope, id, id, 4, now, expiry, setup.EffectNotApplied}
		default:
			scope = "recorded-file-outcome-classification-only"
			resource := setup.ResourceManifest
			if op == "classify-repair-file" {
				scope = "resource-repair-outcome-classification-only"
			}
			if op == "complete-recorded-file" {
				scope = "committed-recorded-file-ownership-only"
			}
			if op == "complete-early-service-file" {
				scope, resource = "early-committed-service-file-ownership-only", setup.ResourceService
			}
			if op == "classify-trust" || op == "classify-client-directory" || op == "classify-wef-directory" {
				scope = "recorded-auxiliary-outcome-classification-only"
				if op == "classify-trust" {
					resource = setup.ResourceTrust
				}
				if op == "classify-client-directory" {
					resource = setup.ResourceClient
				}
			}
			child = setup.ResourceRepairOutcomePreview{Version: 1, Scope: scope, PlanID: id, InstallationID: id, Generation: 4, EffectID: "effect-v1." + strings.Repeat("c", 32), Kind: resource, Path: file, Outcome: setup.EffectCommitted, CreatedAt: now, ExpiresAt: expiry}
		}
		raw, err := json.Marshal(child)
		if err != nil {
			return err
		}
		preview := setup.SetupResourceRepairPreview{Version: 1, Operation: op, Scope: scope, ChoiceKind: kind, PlanID: id, InstallationID: id, Generation: generation, CreatedAt: now, ExpiresAt: expiry, Details: raw}
		if err := setup.WriteSetupMaintenanceResponse(os.Stdout, setup.SetupMaintenanceResponse{Version: 1, Action: "repair", Stage: "resource-preview", PlanID: id, PreviewSHA256: digest(raw), ResourcePreview: &preview, RecoveryRetained: true}); err != nil {
			return err
		}
	}
	return nil
}
