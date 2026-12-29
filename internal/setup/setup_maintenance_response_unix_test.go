//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMaintenanceResponsePublicServiceClassificationCancelRetainsObservation(t *testing.T) {
	platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
	fault := &faultServiceJournal{ServiceEffectJournalAccess: journal, fail: 2}
	id := serviceEffectID("3")
	if _, err := StopJournalledLaunchAgent(context.Background(), snapshot, platform, files, adapter, verifier, fault, id, clock); err == nil {
		t.Fatal("fixture did not lose stop receipt")
	}
	now := clock().Add(time.Minute)
	env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return now }}}
	boundary := maintenanceBoundary{resource: resourceRepairFixtureBoundary{launchd: adapter, verifier: verifier}}
	session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "classify-service", EffectID: id}}, "repair", boundary)
	if err != nil {
		t.Fatal("classification preview", err)
	}
	defer session.Close()
	assertMaintenanceResponseWire(t, preview)
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	choice := resourceEffectChoice(preview)
	choice.Action, choice.ApproveEffects = "cancel", false
	result, err := session.ApplyResource(context.Background(), choice)
	if err != nil || result.Stage != "cancelled" || result.ResourceOutcome == nil || result.ResourceOutcome.Outcome != EffectCommitted || result.ResourceOutcome.StepComplete || result.Complete {
		t.Fatal("decline concealed observed phase or claimed effect", err)
	}
	assertMaintenanceResponseWire(t, result)
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
}

func maintenanceResourceWireFixtures(t *testing.T) []SetupMaintenanceResponse {
	t.Helper()
	base := maintenanceWirePreview().Preview
	header := map[string]any{"version": ModelVersion, "plan_id": base.PlanID, "installation_id": base.InstallationID, "generation": base.Generation, "created_at": base.CreatedAt, "expires_at": base.ExpiresAt}
	fingerprint := strings.Repeat("a", 64)
	info := TLSMaterialInfo{Version: ModelVersion, InstallationID: base.InstallationID, CAFingerprint: fingerprint, LeafFingerprint: strings.Repeat("b", 64),
		CANotBefore: base.CreatedAt, CANotAfter: base.CreatedAt.Add(365 * 24 * time.Hour), LeafNotBefore: base.CreatedAt, LeafNotAfter: base.CreatedAt.Add(TLSLeafValidity)}
	target := TrustTarget{InstallationID: base.InstallationID, Certificate: ResourceStamp{Path: "/fixture/ca.pem", Identity: "fixture-ca", SHA256: fingerprint}, Fingerprint: fingerprint,
		UserID: 501, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", NotBefore: base.CreatedAt.Add(-365 * 24 * time.Hour), NotAfter: base.CreatedAt}
	tests := []struct {
		operation string
		scope     string
		kind      string
		child     any
	}{
		{"missing-plist", "missing-owned-plist-only", "effects", &MissingLaunchAgentRepairPreview{Path: "/fixture/agent.plist"}},
		{"complete-plist-ownership", "committed-repaired-plist-ownership-only", "effects", &MissingLaunchAgentRepairPreview{Path: "/fixture/agent.plist"}},
		{"missing-client-entry", "missing-owned-client-entry-only", "effects", &MissingClientRepairPreview{Client: ClientCodex, Path: "/fixture/config.toml", State: "entry-missing"}},
		{"complete-client-ownership", "committed-repaired-client-ownership-only", "effects", &MissingClientRepairPreview{Client: ClientClaudeCode, Path: "/fixture/claude.json", State: "committed-repair-receipt"}},
		{"missing-manifest", "missing-owned-manifest-only", "effects", &MissingManifestRepairPreview{ManifestPath: "/fixture/addin.xml", Origin: "https://127.0.0.1:33017", Revision: 2, InvitationLifetimeSeconds: 900, PreserveActiveCredentials: true}},
		{"complete-manifest-ownership", "committed-repaired-manifest-ownership-only", "effects", &MissingManifestRepairPreview{ManifestPath: "/fixture/addin.xml", Origin: "https://127.0.0.1:33017", Revision: 2, InvitationLifetimeSeconds: 900, PreserveActiveCredentials: true}},
		{"continue-early-manifest", "interrupted-original-manifest-phase-only", "effects", &MissingManifestRepairPreview{ManifestPath: "/fixture/addin.xml", Origin: "https://127.0.0.1:33017", Revision: 1, InvitationLifetimeSeconds: 900, PreserveActiveCredentials: true}},
		{"missing-launchagents-directory", "missing-owned-resource-parent-directory-only", "effects", &MissingResourceDirectoryPreview{Kind: ResourceService, Path: "/fixture/LaunchAgents", ResourcePath: "/fixture/LaunchAgents/agent.plist"}},
		{"missing-client-directory", "missing-owned-resource-parent-directory-only", "effects", &MissingResourceDirectoryPreview{Kind: ResourceClient, Client: ClientCodex, Path: "/fixture/codex", ResourcePath: "/fixture/codex/config.toml"}},
		{"missing-wef-directory", "missing-manifest-parent-directory-only", "effects", &MissingManifestDirectoryPreview{Path: "/fixture/wef"}},
		{"classify-service", "recorded-service-outcome-classification-only", "effects", &RecordedServiceOutcomePreview{EffectID: "effect-v1." + strings.Repeat("c", 32), Action: ServiceStart, Outcome: EffectUnknown}},
		{"prepare-anchor", "expired-initial-anchor-immutable-bundle-only", "effects", &ExpiredAnchorPublicationPreview{Origin: "https://127.0.0.1:33017", Previous: target, Candidate: info, CandidatePath: "/fixture/new-ca"}},
		{"prepare-anchor", "expired-selected-anchor-immutable-bundle-only", "effects", &ExpiredAnchorPublicationPreview{Origin: "https://127.0.0.1:33017", Previous: target, Candidate: info, CandidatePath: "/fixture/new-ca"}},
		{"continue-anchor-bundle", "prepared-expired-anchor-bundle-continuation-only", "effects", &ExpiredAnchorPublicationPreview{Origin: "https://127.0.0.1:33017", Previous: target, Candidate: info, CandidatePath: "/fixture/new-ca"}},
		{"approve-anchor-ssl", "committed-expired-anchor-separate-ssl-write-only", "ssl", &ExpiredAnchorSSLTrustPreview{CandidateGeneration: 3, PreviousFingerprint: fingerprint, SSL: SetupSSLTrustPreview{Fingerprint: fingerprint, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", NotBefore: base.CreatedAt, NotAfter: info.CANotAfter, OriginalExpiry: base.ExpiresAt, NoAtomicTrustCAS: true}}},
		{"classify-anchor-ssl", "recorded-expired-anchor-ssl-classification-only", "effects", &ExpiredAnchorSSLTrustPreview{CandidateGeneration: 3, PreviousFingerprint: fingerprint, SSL: SetupSSLTrustPreview{Fingerprint: fingerprint, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", NotBefore: base.CreatedAt, NotAfter: info.CANotAfter, OriginalExpiry: base.ExpiresAt, NoAtomicTrustCAS: true}}},
		{"select-anchor", "committed-expired-anchor-runtime-selection-only", "anchor-selection", &ExpiredAnchorSelectionPreview{SourceGeneration: 2, SelectedGeneration: 3, Origin: "https://127.0.0.1:33017", PreviousFingerprint: fingerprint, SelectedFingerprint: strings.Repeat("b", 64)}},
		{"continue-anchor-selection", "committed-expired-anchor-runtime-selection-only", "anchor-selection", &ExpiredAnchorSelectionPreview{SourceGeneration: 2, SelectedGeneration: 3, Origin: "https://127.0.0.1:33017", PreviousFingerprint: fingerprint, SelectedFingerprint: strings.Repeat("b", 64)}},
		{"start-owned-anchor", "owned-initial-root-service-cold-start-only", "service", &AnchorServicePreview{Origin: "https://127.0.0.1:33017", Fingerprint: fingerprint}},
		{"start-owned-anchor", "owned-selected-anchor-service-cold-start-only", "service", &AnchorServicePreview{Origin: "https://127.0.0.1:33017", Fingerprint: fingerprint}},
		{"start-owned-anchor", "selected-anchor-owned-service-cold-start-only", "service", &AnchorServicePreview{Origin: "https://127.0.0.1:33017", Fingerprint: fingerprint}},
		{"remove-historical-trust", "remove-historical-owned-user-ssl-record-only", "ssl-removal", &HistoricalAnchorTrustRemovalPreview{HistoricalGeneration: 2, Fingerprint: fingerprint, RecordSHA256: fingerprint, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", CANotAfter: base.CreatedAt, NoAtomicTrustCAS: true, ReplacementFingerprint: strings.Repeat("b", 64)}},
		{"classify-historical-trust", "historical-ssl-removal-classification-only", "effects", &HistoricalAnchorTrustRemovalPreview{HistoricalGeneration: 2, Fingerprint: fingerprint, RecordSHA256: fingerprint, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", CANotAfter: base.CreatedAt, NoAtomicTrustCAS: true, ReplacementFingerprint: strings.Repeat("b", 64), RecordedPhase: EffectUnknown}},
		{"classify-enrollment", "recorded-enrollment-publication-metadata-only", "effects", &recordedEnrollmentOutcomePreview{Outcome: EffectUnknown}},
		{"continue-enrollment", "recorded-enrollment-exact-publication-continuation-only", "effects", &recordedEnrollmentOutcomePreview{Outcome: EffectNotApplied}},
	}
	for _, tc := range [][2]string{{"classify-file", "recorded-file-outcome-classification-only"}, {"classify-repair-file", "resource-repair-outcome-classification-only"}, {"classify-trust", "recorded-auxiliary-outcome-classification-only"}, {"classify-client-directory", "recorded-auxiliary-outcome-classification-only"}, {"classify-wef-directory", "recorded-auxiliary-outcome-classification-only"}, {"complete-recorded-file", "committed-recorded-file-ownership-only"}, {"complete-early-service-file", "early-committed-service-file-ownership-only"}} {
		kind := ResourceService
		client := Client("")
		switch tc[0] {
		case "classify-trust":
			kind = ResourceTrust
		case "classify-wef-directory":
			kind = ResourceManifest
		case "classify-client-directory":
			kind, client = ResourceClient, ClientCodex
		}
		tests = append(tests, struct {
			operation, scope, kind string
			child                  any
		}{tc[0], tc[1], "effects", &ResourceRepairOutcomePreview{EffectID: "effect-v1." + strings.Repeat("c", 32), Kind: kind, Client: client, Path: "/fixture/agent.plist", Outcome: EffectCommitted}})
	}
	var responses []SetupMaintenanceResponse
	for _, tc := range tests {
		raw, _ := json.Marshal(tc.child)
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil {
			t.Fatal("child fixture")
		}
		for key, value := range header {
			// Selection deliberately projects source/selected generations instead.
			if key == "generation" && tc.kind == "anchor-selection" {
				continue
			}
			fields[key], _ = json.Marshal(value)
		}
		fields["scope"], _ = json.Marshal(tc.scope)
		raw, _ = json.Marshal(fields)
		if json.Unmarshal(raw, tc.child) != nil {
			t.Fatal("child fixture metadata")
		}
		raw, _ = json.Marshal(tc.child)
		generation := base.Generation
		if tc.kind == "anchor-selection" {
			generation = 0
		}
		p := SetupResourceRepairPreview{Version: ModelVersion, Operation: tc.operation, Scope: tc.scope, ChoiceKind: tc.kind, PlanID: base.PlanID, InstallationID: base.InstallationID,
			Generation: generation, CreatedAt: base.CreatedAt, ExpiresAt: base.ExpiresAt, Details: raw}
		r := maintenanceWireBase("repair", "resource-preview", "")
		r.PlanID, r.PreviewSHA256, r.ResourcePreview = p.PlanID, contentDigest(raw), &p
		responses = append(responses, r)
	}
	return responses
}

func TestMaintenanceResponseEveryTypedResourcePreview(t *testing.T) {
	for _, r := range maintenanceResourceWireFixtures(t) {
		t.Run(r.ResourcePreview.Operation+"/"+r.ResourcePreview.Scope, func(t *testing.T) {
			assertMaintenanceResponseWire(t, r)
			for _, problem := range []string{"unknown-field", "duplicate-field", "version-type", "missing-field", "null-field", "wrong-scope", "wrong-plan", "wrong-generation", "wrong-choice", "extra-document"} {
				t.Run(problem, func(t *testing.T) {
					bad := r
					p := *r.ResourcePreview
					bad.ResourcePreview = &p
					switch problem {
					case "unknown-field":
						p.Details = append([]byte(`{"private_key":"DO-NOT-ECHO",`), p.Details[1:]...)
					case "duplicate-field":
						p.Details = append([]byte(`{"version":1,`), p.Details[1:]...)
					case "version-type":
						p.Details = bytes.Replace(p.Details, []byte(`"version":1`), []byte(`"version":"DO-NOT-ECHO"`), 1)
					case "missing-field":
						p.Details = bytes.Replace(p.Details, []byte(`"version":1,`), nil, 1)
					case "null-field":
						p.Details = bytes.Replace(p.Details, []byte(`"version":1`), []byte(`"version":null`), 1)
					case "wrong-scope":
						p.Scope = "execute"
					case "wrong-plan":
						p.PlanID = "install-v1." + strings.Repeat("f", 32)
						bad.PlanID = p.PlanID
					case "wrong-generation":
						p.Generation++
					case "wrong-choice":
						p.ChoiceKind = "execute"
					case "extra-document":
						p.Details = append(append([]byte{}, p.Details...), []byte(` {}`)...)
					}
					bad.PreviewSHA256 = contentDigest(p.Details)
					var out bytes.Buffer
					if WriteSetupMaintenanceResponse(&out, bad) != ErrInvalidModel || out.Len() != 0 {
						t.Fatal("unsafe child projection written", problem)
					}
				})
			}
		})
	}
}

func TestMaintenanceResponseResourceSequenceRetainsParentAndPartialOutcomes(t *testing.T) {
	r := maintenanceResourceWireFixtures(t)[0]
	r.ResourceSequence = &SetupResourceRepairSequenceProgress{Step: 2, Total: 3, ExpiresAt: r.ResourcePreview.ExpiresAt.Add(-time.Second), Outcomes: []SetupResourceRepairOutcome{{Operation: "classify-file", StepComplete: true, Outcome: EffectCommitted}}}
	r.CompletedSteps = []string{"classify-file"}
	assertMaintenanceResponseWire(t, r)
	final := maintenanceWireBase("repair", "resource-sequence-completed-reevaluate", "")
	final.ResourceOutcome = &SetupResourceRepairOutcome{Operation: "missing-plist", StepComplete: true, FileCommitted: true}
	final.CompletedSteps = []string{"missing-plist"}
	final.ResourceSequence = &SetupResourceRepairSequenceProgress{Step: 2, Total: 2, ExpiresAt: r.ResourceSequence.ExpiresAt, SequenceComplete: true, Outcomes: []SetupResourceRepairOutcome{r.ResourceSequence.Outcomes[0], *final.ResourceOutcome}}
	assertMaintenanceResponseWire(t, final)
	for _, problem := range []string{"total", "step", "unknown-prior", "pending-prior", "false-complete", "last-outcome", "full-ready"} {
		bad := final
		seq := *final.ResourceSequence
		seq.Outcomes = append([]SetupResourceRepairOutcome{}, seq.Outcomes...)
		bad.ResourceSequence = &seq
		switch problem {
		case "total":
			seq.Total = MaxResourceRepairSteps + 1
		case "step":
			seq.Step = 0
		case "unknown-prior":
			seq.Outcomes[0].Outcome = EffectUnknown
		case "pending-prior":
			seq.Outcomes[0].EffectPending = true
		case "false-complete":
			seq.SequenceComplete = false
		case "last-outcome":
			seq.Outcomes[1].FileCommitted = false
		case "full-ready":
			bad.Complete = true
		}
		var out bytes.Buffer
		if WriteSetupMaintenanceResponse(&out, bad) != ErrInvalidModel || out.Len() != 0 {
			t.Fatal("invalid sequence accepted", problem)
		}
	}
}
