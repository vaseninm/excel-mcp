//go:build darwin || linux

package setup

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

// Decode the exact child projection, never an open-ended JSON object. These
// types contain public metadata only; private receipts/capabilities do not
// acquire authority by passing this outgoing validation.
func validMaintenanceResourcePreview(p SetupResourceRepairPreview) bool {
	if version(p.Version) != nil || !identity(p.PlanID) || !identity(p.InstallationID) || !validMaintenanceLifetime(p.CreatedAt, p.ExpiresAt) || len(p.Details) == 0 || len(p.Details) > MaxDocumentBytes {
		return false
	}
	var child any
	var scopes []string
	kind := "effects"
	switch p.Operation {
	case "restart-service":
		child, scopes, kind = &serviceRestartPreview{}, []string{"owned-service-restart-only"}, "service-restart"
	case "missing-plist":
		child, scopes = &MissingLaunchAgentRepairPreview{}, []string{"missing-owned-plist-only"}
	case "complete-plist-ownership":
		child, scopes = &MissingLaunchAgentRepairPreview{}, []string{"committed-repaired-plist-ownership-only"}
	case "missing-client-entry":
		child, scopes = &MissingClientRepairPreview{}, []string{"missing-owned-client-entry-only"}
	case "complete-client-ownership":
		child, scopes = &MissingClientRepairPreview{}, []string{"committed-repaired-client-ownership-only"}
	case "missing-manifest":
		child, scopes = &MissingManifestRepairPreview{}, []string{"missing-owned-manifest-only"}
	case "complete-manifest-ownership":
		child, scopes = &MissingManifestRepairPreview{}, []string{"committed-repaired-manifest-ownership-only"}
	case "continue-early-manifest":
		child, scopes = &MissingManifestRepairPreview{}, []string{"interrupted-original-manifest-phase-only"}
	case "missing-launchagents-directory", "missing-client-directory":
		child, scopes = &MissingResourceDirectoryPreview{}, []string{"missing-owned-resource-parent-directory-only"}
	case "missing-wef-directory":
		child, scopes = &MissingManifestDirectoryPreview{}, []string{"missing-manifest-parent-directory-only"}
	case "classify-file":
		child, scopes = &ResourceRepairOutcomePreview{}, []string{"recorded-file-outcome-classification-only"}
	case "classify-repair-file":
		child, scopes = &ResourceRepairOutcomePreview{}, []string{"resource-repair-outcome-classification-only"}
	case "classify-trust", "classify-client-directory", "classify-wef-directory":
		child, scopes = &ResourceRepairOutcomePreview{}, []string{"recorded-auxiliary-outcome-classification-only"}
	case "complete-recorded-file":
		child, scopes = &ResourceRepairOutcomePreview{}, []string{"committed-recorded-file-ownership-only"}
	case "complete-early-service-file":
		child, scopes = &ResourceRepairOutcomePreview{}, []string{"early-committed-service-file-ownership-only"}
	case "classify-service":
		child, scopes = &RecordedServiceOutcomePreview{}, []string{"recorded-service-outcome-classification-only"}
	case "prepare-anchor":
		child, scopes = &ExpiredAnchorPublicationPreview{}, []string{"expired-initial-anchor-immutable-bundle-only", "expired-selected-anchor-immutable-bundle-only"}
	case "continue-anchor-bundle":
		child, scopes = &ExpiredAnchorPublicationPreview{}, []string{"prepared-expired-anchor-bundle-continuation-only"}
	case "approve-anchor-ssl":
		child, scopes, kind = &ExpiredAnchorSSLTrustPreview{}, []string{"committed-expired-anchor-separate-ssl-write-only"}, "ssl"
	case "classify-anchor-ssl":
		child, scopes = &ExpiredAnchorSSLTrustPreview{}, []string{"recorded-expired-anchor-ssl-classification-only"}
	case "select-anchor", "continue-anchor-selection":
		child, scopes, kind = &ExpiredAnchorSelectionPreview{}, []string{"committed-expired-anchor-runtime-selection-only"}, "anchor-selection"
	case "start-owned-anchor":
		child, scopes, kind = &AnchorServicePreview{}, []string{"selected-anchor-owned-service-cold-start-only", "owned-selected-anchor-service-cold-start-only", "owned-initial-root-service-cold-start-only"}, "service"
	case "remove-historical-trust":
		child, scopes, kind = &HistoricalAnchorTrustRemovalPreview{}, []string{"remove-historical-owned-user-ssl-record-only"}, "ssl-removal"
	case "classify-historical-trust":
		child, scopes = &HistoricalAnchorTrustRemovalPreview{}, []string{"historical-ssl-removal-classification-only"}
	case "classify-enrollment":
		child, scopes = &recordedEnrollmentOutcomePreview{}, []string{"recorded-enrollment-publication-metadata-only"}
	case "continue-enrollment":
		child, scopes = &recordedEnrollmentOutcomePreview{}, []string{"recorded-enrollment-exact-publication-continuation-only"}
	default:
		return false
	}
	allowedScope := false
	for _, scope := range scopes {
		allowedScope = allowedScope || p.Scope == scope
	}
	if !allowedScope || p.ChoiceKind != kind || decode(bytes.NewReader(p.Details), child) != nil {
		return false
	}
	// The producer always marshals its typed projection. Canonical equality
	// additionally rejects missing required fields and null scalar substitutes.
	raw, err := json.Marshal(child)
	if err != nil || !bytes.Equal(raw, p.Details) {
		return false
	}
	var metadata struct {
		Version        int       `json:"version"`
		Scope          string    `json:"scope"`
		PlanID         string    `json:"plan_id"`
		InstallationID string    `json:"installation_id"`
		Generation     uint64    `json:"generation"`
		CreatedAt      time.Time `json:"created_at"`
		ExpiresAt      time.Time `json:"expires_at"`
	}
	if json.Unmarshal(raw, &metadata) != nil || metadata.Version != p.Version || metadata.Scope != p.Scope || metadata.PlanID != p.PlanID ||
		metadata.InstallationID != p.InstallationID || metadata.Generation != p.Generation || metadata.CreatedAt != p.CreatedAt || metadata.ExpiresAt != p.ExpiresAt {
		return false
	}
	if p.Generation == 0 && kind != "anchor-selection" || kind == "anchor-selection" && p.Generation != 0 {
		return false
	}
	switch v := child.(type) {
	case *serviceRestartPreview:
		return maintenanceOrigin(v.Origin)
	case *MissingLaunchAgentRepairPreview:
		return absolutePath(v.Path)
	case *MissingClientRepairPreview:
		return v.Client.valid() && absolutePath(v.Path) && (v.State == "file-missing" || v.State == "entry-missing" || v.State == "committed-repair-receipt")
	case *MissingManifestRepairPreview:
		return absolutePath(v.ManifestPath) && maintenanceOrigin(v.Origin) && v.Revision != 0 && v.InvitationLifetimeSeconds == int(MaxInvitationLifetime/time.Second) && v.PreserveActiveCredentials
	case *MissingResourceDirectoryPreview:
		return absolutePath(v.Path) && absolutePath(v.ResourcePath) && (p.Operation == "missing-client-directory" && v.Kind == ResourceClient && v.Client.valid() || p.Operation == "missing-launchagents-directory" && v.Kind == ResourceService && v.Client == "")
	case *MissingManifestDirectoryPreview:
		return absolutePath(v.Path)
	case *ResourceRepairOutcomePreview:
		if p.Operation == "classify-trust" && v.Kind != ResourceTrust || p.Operation == "classify-client-directory" && v.Kind != ResourceClient ||
			p.Operation == "classify-wef-directory" && v.Kind != ResourceManifest || p.Operation == "complete-early-service-file" && v.Kind != ResourceService ||
			(p.Operation == "classify-file" || p.Operation == "classify-repair-file" || p.Operation == "complete-recorded-file") && v.Kind == ResourceTrust {
			return false
		}
		return effectIdentity(v.EffectID) && resourceKind(v.Kind) && absolutePath(v.Path) && maintenancePhase(v.Outcome) &&
			(v.Client == "" || v.Kind == ResourceClient && v.Client.valid())
	case *RecordedServiceOutcomePreview:
		return effectIdentity(v.EffectID) && (v.Action == ServiceStart || v.Action == ServiceStop) && maintenancePhase(v.Outcome)
	case *ExpiredAnchorPublicationPreview:
		return maintenanceOrigin(v.Origin) && v.Previous.Validate() == nil && v.Previous.InstallationID == p.InstallationID && validTLSLeafInfo(v.Candidate) && v.Candidate.InstallationID == p.InstallationID && absolutePath(v.CandidatePath)
	case *ExpiredAnchorSSLTrustPreview:
		return v.CandidateGeneration > v.Generation && digest(v.PreviousFingerprint) && v.SSL.Validate() == nil && v.SSL.OriginalExpiry == v.ExpiresAt
	case *ExpiredAnchorSelectionPreview:
		return v.SourceGeneration != 0 && v.SelectedGeneration > v.SourceGeneration && maintenanceOrigin(v.Origin) && digest(v.PreviousFingerprint) && digest(v.SelectedFingerprint)
	case *AnchorServicePreview:
		return v.validate() == nil
	case *HistoricalAnchorTrustRemovalPreview:
		return v.HistoricalGeneration >= 2 && v.HistoricalGeneration <= v.Generation && digest(v.Fingerprint) && digest(v.RecordSHA256) && digest(v.ReplacementFingerprint) &&
			v.Domain == "user" && v.Purpose == "ssl" && v.Hostname == "127.0.0.1" && timestamp(v.CANotAfter) && v.NoAtomicTrustCAS &&
			(p.Operation == "remove-historical-trust" && v.RecordedPhase == "" || p.Operation == "classify-historical-trust" && maintenancePhase(v.RecordedPhase))
	case *recordedEnrollmentOutcomePreview:
		return maintenancePhase(v.Outcome)
	default:
		return false
	}
}

func maintenanceOrigin(origin string) bool {
	return (EndpointCandidate{Listen: strings.TrimPrefix(origin, "https://"), Origin: origin}).Validate() == nil
}
