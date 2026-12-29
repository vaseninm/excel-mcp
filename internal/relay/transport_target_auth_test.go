package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type deniedTargetBackend struct {
	*fakeTransportBackend
	calls int
}

func (backend *deniedTargetBackend) AuthorizeTarget(context.Context, SessionID, string) error {
	backend.calls++
	return ErrTransportCredentialRejected
}

type targetCountingVerifier struct{ calls int }

func (verifier *targetCountingVerifier) VerifyRestoreToken(string) (RestoreTokenClaims, error) {
	verifier.calls++
	return RestoreTokenClaims{}, ErrTransportCredentialRejected
}
func (verifier *targetCountingVerifier) VerifyBaselineAttestation(string) (BaselineAttestationClaims, error) {
	verifier.calls++
	return BaselineAttestationClaims{}, ErrTransportCredentialRejected
}

func TestTransportTargetDenialPrecedesRecoverySigningAndVerification(t *testing.T) {
	base := `"version":"1.0.0","id":"request-a","session":"session-a","nonce":"nonce-a","delivery_id":"delivery-a","operation_id":"operation-a"`
	snapshot := `{"version":1,"sheet_id":"sheet-a","address":"A1","row_count":1,"column_count":1,"cells":[[{"kind":"blank"}]],"number_formats":[["General"]],"footprint":{"contents":true,"number_format":false}}`
	for _, test := range []struct{ path, body string }{
		{RecoverySnapshotsPath, `{` + base + `,"connection_id":"connection-a","operation_kind":"set_range","snapshot_id":"snapshot-a","snapshot":` + snapshot + `}`},
		{RecoveryBaselinesPath, `{` + base + `,"connection_id":"connection-a","operation_kind":"set_range","snapshot_id":"snapshot-a","snapshot_digest":"` + strings.Repeat("1", 64) + `","footprint_digest":"` + strings.Repeat("2", 64) + `","baseline":` + snapshot + `}`},
		{RecoveryRestoreAuthorizationsPath, `{` + base + `,"connection_id":"connection-a","restore_token":"restore-v1.payload.signature"}`},
		{RecoveryRestoredPath, `{` + base + `,"connection_id":"connection-a","source_operation_id":"operation-source","snapshot_id":"snapshot-a","restore_token":"restore-v1.payload.signature"}`},
		{AcknowledgementsPath, `{` + base + `}`},
		{ResultsPath, `{` + base + `,"ok":true,"result":{"success":true,"scope":"range","sheet":"Sheet1","affected_range":"A1","summary":"Updated Sheet1!A1","restore_supported":false},"execution_state":"succeeded","mutation_outcome":"applied","retry_safe":false,"recovery":{"state":"unavailable","reason":"snapshot_not_registered"}}`},
	} {
		t.Run(test.path, func(t *testing.T) {
			backend := &deniedTargetBackend{fakeTransportBackend: newFakeTransportBackend()}
			issuer := &fakeRestoreTokenIssuer{}
			verifier := &targetCountingVerifier{}
			handler, err := NewTransportHTTPHandler(TransportHTTPConfig{Backend: backend, BearerValidator: BearerValidatorFunc(func(context.Context, string) bool { return true }), RestoreTokenIssuer: issuer, RestoreTokenVerifier: verifier})
			if err != nil {
				t.Fatal(err)
			}
			request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer secret")
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != 403 || backend.calls != 1 || issuer.binding.SessionID != "" || issuer.attestationBinding.SessionID != "" || verifier.calls != 0 || len(backend.snapshots)+len(backend.baselines)+len(backend.authorizations)+len(backend.restored) != 0 || len(backend.ack)+len(backend.complete) != 0 {
				t.Fatal("target denial ran protected action", response.Code, response.Body.String())
			}
		})
	}
}
