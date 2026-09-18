package sessions

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"excel-mcp/internal/confirmation"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

type recordingConfirmationIssuer struct {
	claims confirmation.Claims
	token  string
	err    error
}

func (issuer *recordingConfirmationIssuer) Issue(claims confirmation.Claims) (string, error) {
	issuer.claims = claims
	return issuer.token, issuer.err
}

func (issuer *recordingConfirmationIssuer) Bind(string, confirmation.Claims, string) error {
	return issuer.err
}

func TestOfficeJsPreviewAddsExactCodeHashAndOpaqueToken(t *testing.T) {
	issuer := &recordingConfirmationIssuer{token: "confirm-v1.opaque"}
	backend := ControlBackend{ConfirmationTokens: issuer}
	submission := officeJsPreviewSubmission(`const text = "Привет"; return text;`)
	payload := officeJsPreviewResult(`const text = "Привет"; return text;`)

	decorated, err := backend.decorateOfficeJsPreview(payload, submission)
	if err != nil {
		t.Fatalf("decorateOfficeJsPreview: %v", err)
	}
	if err := protocol.ValidateResult(decorated); err != nil {
		t.Fatalf("decorated result validation: %v", err)
	}
	wantHash := "107b685688f1d4869d455d0d9d34b10e0a1d9b12947d9b6dff37a95e37acc79b"
	if issuer.claims != (confirmation.Claims{
		ClientConnectionID: "client-preview",
		SessionID:          "session-preview",
		CodeHash:           wantHash,
	}) {
		t.Fatalf("issued claims = %+v", issuer.claims)
	}
	var envelope struct {
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal(decorated, &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Result["code_hash"] != wantHash || envelope.Result["confirmation_token"] != issuer.token {
		t.Fatalf("decorated preview = %+v", envelope.Result)
	}
	if envelope.Result["scope"] != "workbook" || envelope.Result["effects"] != "unknown" || envelope.Result["restore_supported"] != false {
		t.Fatalf("preview safety metadata = %+v", envelope.Result)
	}
}

func TestOfficeJsPreviewFailsClosedWithoutTrustedPreviewOrIssuer(t *testing.T) {
	submission := officeJsPreviewSubmission(`return 1;`)
	for name, test := range map[string]struct {
		backend ControlBackend
		payload []byte
	}{
		"missing issuer": {payload: officeJsPreviewResult(`return 1;`)},
		"wrong scope": {
			backend: ControlBackend{ConfirmationTokens: &recordingConfirmationIssuer{token: "token"}},
			payload: []byte(`{"version":"1.0.0","id":"request-preview","session":"session-preview","nonce":"nonce-preview","delivery_id":"delivery-preview","ok":true,"result":{"requires_confirmation":true,"session":"session-preview","scope":"sheet","sheet":"Sheet1","summary":"preview","restore_supported":false,"effects":"unknown"}}`),
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := test.backend.decorateOfficeJsPreview(test.payload, submission); !errors.Is(err, relay.ErrTransportUnavailable) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestOfficeJsPreviewLeavesParseFailuresAndForcedResultsUntouched(t *testing.T) {
	issuer := &recordingConfirmationIssuer{token: "token"}
	backend := ControlBackend{ConfirmationTokens: issuer}
	failure := []byte(`{"version":"1.0.0","id":"request-preview","session":"session-preview","nonce":"nonce-preview","delivery_id":"delivery-preview","ok":false,"error":{"code":"OFFICEJS_UNSUPPORTED_SYNTAX","message":"unsupported"}}`)
	returned, err := backend.decorateOfficeJsPreview(failure, officeJsPreviewSubmission(`while (true) {}`))
	if err != nil || string(returned) != string(failure) {
		t.Fatalf("failure decoration = (%s, %v)", returned, err)
	}
	forced := officeJsPreviewSubmission(`return 1;`)
	forced.Arguments = json.RawMessage(`{"code":"return 1;","force":true,"operation_id":"operation-a","confirmation_token":"token"}`)
	returned, err = backend.decorateOfficeJsPreview(failure, forced)
	if err != nil || string(returned) != string(failure) {
		t.Fatalf("forced decoration = (%s, %v)", returned, err)
	}
}

func officeJsPreviewSubmission(code string) relay.CommandSubmission {
	arguments, _ := json.Marshal(map[string]any{"code": code})
	return relay.CommandSubmission{
		Correlation: relay.Correlation{
			RequestID:  "request-preview",
			SessionID:  "session-preview",
			Nonce:      "nonce-preview",
			DeliveryID: "delivery-preview",
		},
		ClientConnectionID: "client-preview",
		Tool:               "execute_officejs",
		Arguments:          arguments,
	}
}

func officeJsPreviewResult(code string) []byte {
	digest := sha256.Sum256([]byte(code))
	return []byte(fmt.Sprintf(`{"version":"1.0.0","id":"request-preview","session":"session-preview","nonce":"nonce-preview","delivery_id":"delivery-preview","ok":true,"result":{"requires_confirmation":true,"session":"session-preview","scope":"workbook","summary":"preview","restore_supported":false,"effects":"unknown","code_hash":"%x","confirmation_token":"relay-pending"}}`, digest[:]))
}
