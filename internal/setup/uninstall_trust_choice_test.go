package setup

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func validSSLTrustRemovalChoice() SSLTrustRemovalChoice {
	return SSLTrustRemovalChoice{Version: ModelVersion, Action: "approve-ssl-removal",
		PlanID: "install-v1." + strings.Repeat("a", 32), PreviewSHA256: strings.Repeat("b", 64),
		ApproveRemoval: true, NoConcurrentTrustEdits: true}
}

func TestSSLTrustRemovalChoiceValidatesCorrelatedApproveAndDecline(t *testing.T) {
	for _, choice := range []SSLTrustRemovalChoice{
		validSSLTrustRemovalChoice(),
		{Version: ModelVersion, Action: "cancel", PlanID: "install-v1." + strings.Repeat("a", 32), PreviewSHA256: strings.Repeat("b", 64)},
		{Version: ModelVersion, Action: "approve-ssl-removal", PlanID: "install-v1." + strings.Repeat("a", 32), PreviewSHA256: strings.Repeat("b", 64)},
	} {
		if err := choice.Validate(); err != nil {
			t.Fatalf("valid correlated choice rejected: %+v: %v", choice, err)
		}
		raw, err := json.Marshal(choice)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := ReadSSLTrustRemovalChoice(bytes.NewReader(raw))
		if err != nil || decoded != choice {
			t.Fatalf("valid choice JSON rejected: %+v err=%v", decoded, err)
		}
	}
}

func TestSSLTrustRemovalChoiceRejectsInvalidScopeAndCorrelation(t *testing.T) {
	base := validSSLTrustRemovalChoice()
	for name, mutate := range map[string]func(*SSLTrustRemovalChoice){
		"generic setup approval":                  func(choice *SSLTrustRemovalChoice) { choice.Action = "approve-effects" },
		"trust install action":                    func(choice *SSLTrustRemovalChoice) { choice.Action = "trust-install" },
		"missing plan id":                         func(choice *SSLTrustRemovalChoice) { choice.PlanID = "" },
		"missing preview digest":                  func(choice *SSLTrustRemovalChoice) { choice.PreviewSHA256 = "" },
		"missing version":                         func(choice *SSLTrustRemovalChoice) { choice.Version = 0 },
		"missing concurrent edit acknowledgement": func(choice *SSLTrustRemovalChoice) { choice.NoConcurrentTrustEdits = false },
		"cancel with approval":                    func(choice *SSLTrustRemovalChoice) { choice.Action, choice.ApproveRemoval = "cancel", true },
	} {
		t.Run(name, func(t *testing.T) {
			choice := base
			mutate(&choice)
			if err := choice.Validate(); err == nil {
				t.Fatal("invalid removal choice accepted")
			}
		})
	}
}

func TestReadSSLTrustRemovalChoiceIsStrictBoundedAndCannotDecodeAuthority(t *testing.T) {
	choice := validSSLTrustRemovalChoice()
	raw, err := json.Marshal(choice)
	if err != nil {
		t.Fatal(err)
	}
	for name, input := range map[string]string{
		"unknown field":   strings.Replace(string(raw), `"action":`, `"extra":true,"action":`, 1),
		"duplicate field": strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1),
		"case alias":      strings.Replace(string(raw), `"action":`, `"Action":`, 1),
		"trailing JSON":   string(raw) + `{}`,
		"oversized":       strings.Repeat("x", MaxDocumentBytes+1),
		"malformed JSON":  `{"version":`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadSSLTrustRemovalChoice(strings.NewReader(input)); err == nil {
				t.Fatal("invalid choice JSON accepted")
			}
		})
	}

	var decodedSession SSLTrustRemovalSession
	if err := json.Unmarshal([]byte(`{"native":{"preview":{"plan_id":"install-v1.`+strings.Repeat("a", 32)+`"}}}`), &decodedSession); err != nil {
		t.Fatal(err)
	}
	if decodedSession.native != nil {
		t.Fatal("JSON populated native session authority")
	}
	var decodedApproval ApprovedSSLTrustRemoval
	if err := json.Unmarshal([]byte(`{"state":{},"approved_at":"2026-10-01T01:00:00Z"}`), &decodedApproval); err != nil {
		t.Fatal(err)
	}
	if decodedApproval.state != nil || decodedApproval.observer != nil || decodedApproval.review.items != nil {
		t.Fatal("JSON populated native removal approval authority")
	}
}
