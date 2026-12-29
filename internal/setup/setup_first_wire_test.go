package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func validSetupSSLTrustChoice() SetupSSLTrustChoice {
	return SetupSSLTrustChoice{Version: ModelVersion, Action: "approve-ssl", PlanID: "install-v1." + strings.Repeat("a", 32),
		PreviewSHA256: strings.Repeat("b", 64), Fingerprint: strings.Repeat("c", 64), ApproveSSL: true, NoConcurrentTrustEdits: true}
}

func TestReadSetupSSLTrustChoiceAcceptsScopedApproveAndCancel(t *testing.T) {
	for _, choice := range []SetupSSLTrustChoice{
		validSetupSSLTrustChoice(),
		{Version: ModelVersion, Action: "cancel", PlanID: "install-v1." + strings.Repeat("a", 32),
			PreviewSHA256: strings.Repeat("b", 64), Fingerprint: strings.Repeat("c", 64)},
	} {
		raw, err := json.Marshal(choice)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := ReadSetupSSLTrustChoice(bytes.NewReader(raw))
		if err != nil || decoded != choice {
			t.Fatalf("valid SSL choice rejected: choice=%+v decoded=%+v err=%v", choice, decoded, err)
		}
	}
}

func TestReadSetupSSLTrustChoiceRejectsMalformedOrGenericChoices(t *testing.T) {
	choice := validSetupSSLTrustChoice()
	raw, err := json.Marshal(choice)
	if err != nil {
		t.Fatal(err)
	}
	for name, input := range map[string]string{
		"wrong version":           strings.Replace(string(raw), `"version":1`, `"version":99`, 1),
		"wrong action":            strings.Replace(string(raw), `"approve-ssl"`, `"approve-effects"`, 1),
		"unknown key":             strings.Replace(string(raw), `"action":`, `"extra":true,"action":`, 1),
		"duplicate key":           strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1),
		"case alias":              strings.Replace(string(raw), `"action":`, `"Action":`, 1),
		"missing acknowledgement": strings.Replace(string(raw), `"no_concurrent_trust_edits":true`, `"no_concurrent_trust_edits":false`, 1),
		"generic effects choice":  `{"version":1,"action":"approve-effects","plan_id":"install-v1.` + strings.Repeat("a", 32) + `","preview_sha256":"` + strings.Repeat("b", 64) + `","approve_effects":true}`,
		"oversized":               strings.Repeat("x", MaxDocumentBytes+1),
		"trailing document":       string(raw) + `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadSetupSSLTrustChoice(strings.NewReader(input)); err == nil {
				t.Fatal("invalid or generic setup choice accepted")
			}
		})
	}
}

func TestSetupApplySessionNilZeroAndJSONRoundTripHaveNoAuthority(t *testing.T) {
	var zero SetupApplySession
	for name, session := range map[string]*SetupApplySession{"nil": nil, "zero": &zero} {
		t.Run(name, func(t *testing.T) {
			response, err := session.Apply(context.Background(), SetupApplyChoice{}, nil)
			if err != ErrSetupApproval || response.Stage != "failed" {
				t.Fatalf("nil/zero session accepted: response=%+v err=%v", response, err)
			}
		})
	}

	raw, err := json.Marshal(zero)
	if err != nil || !bytes.Equal(raw, []byte(`"setup workflow session [INTERNAL]"`)) {
		t.Fatalf("session JSON was not redacted: %s err=%v", raw, err)
	}
	var reconstructed SetupApplySession
	_ = json.Unmarshal(raw, &reconstructed) // An opaque JSON string may fail to decode into the struct.
	if reconstructed.state != nil {
		t.Fatal("JSON populated native session authority")
	}
	if _, err := reconstructed.Apply(context.Background(), SetupApplyChoice{}, nil); err != ErrSetupApproval {
		t.Fatalf("JSON round-trip session granted authority: %v", err)
	}
}

func validSetupSSLTrustPreview() SetupSSLTrustPreview {
	now := testNow()
	return SetupSSLTrustPreview{Fingerprint: strings.Repeat("a", 64), Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1",
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), OriginalExpiry: now.Add(15 * time.Minute), NoAtomicTrustCAS: true}
}

func TestSetupSSLTrustPreviewValidatesNarrowScopeHexAndTimes(t *testing.T) {
	preview := validSetupSSLTrustPreview()
	if err := preview.Validate(); err != nil {
		t.Fatalf("valid preview rejected: %v", err)
	}
	for name, mutate := range map[string]func(*SetupSSLTrustPreview){
		"non-hex fingerprint":           func(value *SetupSSLTrustPreview) { value.Fingerprint = strings.Repeat("g", 64) },
		"wrong fingerprint length":      func(value *SetupSSLTrustPreview) { value.Fingerprint = "abcd" },
		"foreign domain":                func(value *SetupSSLTrustPreview) { value.Domain = "system" },
		"wrong purpose":                 func(value *SetupSSLTrustPreview) { value.Purpose = "any" },
		"wrong hostname":                func(value *SetupSSLTrustPreview) { value.Hostname = "localhost" },
		"reversed certificate lifetime": func(value *SetupSSLTrustPreview) { value.NotAfter = value.NotBefore },
		"missing original expiry":       func(value *SetupSSLTrustPreview) { value.OriginalExpiry = time.Time{} },
		"atomic CAS claimed":            func(value *SetupSSLTrustPreview) { value.NoAtomicTrustCAS = false },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := preview
			mutate(&candidate)
			if err := candidate.Validate(); err == nil {
				t.Fatal("invalid SSL preview accepted")
			}
		})
	}
}
