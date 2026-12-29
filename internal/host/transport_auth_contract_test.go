//go:build darwin || linux

package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/setup"
)

func hostEnrollTransportFixture(t *testing.T) (ServeConfig, setup.ManagedRuntime, *ServeRuntime, *http.Client, string) {
	t.Helper()
	config, managed, clientTLS := hostManagedBootstrapFixture(t)
	if err := config.Enrollment.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	instance := hostStartBootstrap(t, config)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}, Timeout: 2 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	issued := hostBootstrapCall(t, client, config.ProductionOrigin, relay.InvitationIssuePath, http.MethodPost, `{"version":1}`, hostTestPairingSecret(0x33), "", 200)
	var invitation struct {
		Invitation string `json:"invitation"`
	}
	if err := json.Unmarshal(issued, &invitation); err != nil {
		t.Fatal(err)
	}
	credential := setup.AddinCredentialPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x44}, 32))
	body, _ := json.Marshal(map[string]any{"version": 1, "invitation": invitation.Invitation, "credential": credential})
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentPath, http.MethodPost, string(body), "", config.ProductionOrigin, 200)
	return config, managed, instance, client, credential
}

func hostAuthorityCall(t *testing.T, client *http.Client, origin, path, method, credential, body string, expected int) []byte {
	t.Helper()
	request, err := http.NewRequest(method, origin+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+credential)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != expected {
		t.Fatalf("%s %s: %d expected %d, error %v, body %s", method, path, response.StatusCode, expected, err, raw)
	}
	return raw
}

func TestScopedTransportAuthorityNeverAuthenticatesOwnerControlOrAdministration(t *testing.T) {
	config, _, _, client, credential := hostEnrollTransportFixture(t)
	paths := []string{relay.WorkbooksPath, relay.SessionsPath, relay.SessionsPath + "/session-fixture", relay.CommandsPath, relay.ClientsPath, relay.ClientHeartbeatPath, relay.ClientStatusPath,
		relay.InstallationStatusPath, relay.OperationsPath + "/operation-fixture", relay.CursorsPath, relay.CursorsPath + "/cursor-fixture",
		relay.InvitationIssuePath, relay.InvitationCancelPath, relay.EnrollmentRevokePath, relay.PanelApprovePath, relay.EnrollmentAdminStatusPath}
	for _, path := range paths {
		for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
			raw := hostAuthorityCall(t, client, config.ProductionOrigin, path, method, credential, `{"version":1}`, 401)
			if bytes.Contains(raw, []byte(credential)) || bytes.Contains(raw, []byte("pair-v1.")) {
				t.Fatal("denial exposed credentials")
			}
		}
	}
	for _, path := range []string{relay.EventsPath, relay.AcknowledgementsPath, relay.ResultsPath, relay.RegistrationsPath, relay.RecoverySnapshotsPath, relay.RecoveryBaselinesPath, relay.RecoveryRestoreAuthorizationsPath, relay.RecoveryRestoredPath} {
		method := http.MethodGet
		if path == relay.EventsPath {
			method = http.MethodPost
		}
		// A method rejection proves authentication passed without running a
		// recovery signing operation or opening an unbound SSE stream.
		hostAuthorityCall(t, client, config.ProductionOrigin, path, method, credential, "", 405)
		hostAuthorityCall(t, client, config.ProductionOrigin, path, method, hostTestPairingSecret(0x33), "", 405)
		for _, token := range []string{"addin-v1.bad", "invite-v1.bad", "resume-v1.bad", hostTestPairingSecret(0x34)} {
			hostAuthorityCall(t, client, config.ProductionOrigin, path, method, token, "", 401)
		}
	}
	registration := `{"version":"` + protocol.CurrentVersion + `","connection_id":"addin-scoped-1","name":"Scoped book","active_sheet":"Sheet1"}`
	raw := hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodPost, credential, registration, 200)
	if protocol.ValidateSessionRegistrationResult(raw) != nil {
		t.Fatal("scoped registration failed")
	}
	ownerStatus := hostAuthorityCall(t, client, config.ProductionOrigin, relay.SessionsPath, http.MethodGet, hostTestPairingSecret(0x33), "", 200)
	if !bytes.Contains(ownerStatus, []byte("Scoped book")) || bytes.Contains(ownerStatus, []byte(credential)) {
		t.Fatal("owner list lost scoped workbook or disclosed key")
	}
}

func TestScopedTransportAuthorityRestartAndRevocationRemainDurable(t *testing.T) {
	config, managed, instance, client, credential := hostEnrollTransportFixture(t)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodGet, credential, "", 405)
	if err := instance.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	var err error
	config.Enrollment, err = setup.NewEnrollmentRegistry(managed.Enrollment, managed.Config, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	hostStartBootstrap(t, config)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodGet, credential, "", 405)
	snapshot, err := managed.Enrollment.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"version": 1, "identity": snapshot.Document.Credentials[0].Digest})
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentRevokePath, http.MethodPost, string(body), hostTestPairingSecret(0x33), "", 200)
	for _, path := range []string{relay.EventsPath, relay.AcknowledgementsPath, relay.ResultsPath, relay.RegistrationsPath, relay.RecoverySnapshotsPath, relay.RecoveryBaselinesPath, relay.RecoveryRestoreAuthorizationsPath, relay.RecoveryRestoredPath} {
		hostAuthorityCall(t, client, config.ProductionOrigin, path, http.MethodGet, credential, "", 401)
	}
	// Revoking a scoped key does not rotate or disable the legacy owner key.
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodGet, hostTestPairingSecret(0x33), "", 405)
}
