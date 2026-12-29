//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

type diagnosticRelayFixture struct {
	runtime                                      RuntimeConfig
	tlsErr, identityErr, workbookErr, clientsErr error
	fingerprint                                  string
	identity                                     RelayIdentity
	count                                        int
	clients                                      relay.ClientStatus
	calls                                        []string
	afterTLS                                     func()
}

func (probe *diagnosticRelayFixture) TLS(_ context.Context, runtime RuntimeConfig) (string, error) {
	probe.calls = append(probe.calls, "tls")
	if runtime != probe.runtime {
		return "", ErrDiagnostic
	}
	if probe.afterTLS != nil {
		probe.afterTLS()
	}
	return probe.fingerprint, probe.tlsErr
}
func (probe *diagnosticRelayFixture) Identity(_ context.Context, runtime RuntimeConfig) (RelayIdentity, error) {
	probe.calls = append(probe.calls, "identity")
	if runtime != probe.runtime {
		return RelayIdentity{}, ErrDiagnostic
	}
	return probe.identity, probe.identityErr
}
func (probe *diagnosticRelayFixture) Workbooks(_ context.Context, runtime RuntimeConfig) ([]relay.ControlWorkbook, error) {
	probe.calls = append(probe.calls, "workbooks")
	if runtime != probe.runtime {
		return nil, ErrDiagnostic
	}
	size := probe.count
	if size < 0 {
		size = 1025 // More than any real listing.
	}
	books := make([]relay.ControlWorkbook, size)
	for index := range books {
		books[index] = relay.ControlWorkbook{Name: "Book", ActiveSheet: "Sheet", Connected: true}
	}
	return books, probe.workbookErr
}
func (probe *diagnosticRelayFixture) Clients(_ context.Context, runtime RuntimeConfig) (relay.ClientStatus, error) {
	probe.calls = append(probe.calls, "clients")
	if runtime != probe.runtime {
		return relay.ClientStatus{}, ErrDiagnostic
	}
	return probe.clients, probe.clientsErr
}

type panelRelayFixture struct {
	*diagnosticRelayFixture
	refused, pending bool
	request          *PanelRequest
	err              error
}

func (probe panelRelayFixture) Panel(context.Context, RuntimeConfig) (DiagnosticPanelState, error) {
	return DiagnosticPanelState{Refused: probe.refused, Pending: probe.pending, Request: probe.request}, probe.err
}

// A panel may ask while other books are connected: its key was removed there.
func TestDiagnosticReportsAPanelWaitingForItsCode(t *testing.T) {
	request := &PanelRequest{Identity: strings.Repeat("a", 64), Code: "0421"}
	for _, item := range []struct {
		request *PanelRequest
		err     error
		books   int
		want    *PanelRequest
	}{
		{request, nil, 0, request}, {request, nil, 2, request}, {nil, nil, 0, nil}, {request, ErrDiagnostic, 0, nil},
		{&PanelRequest{Identity: "x", Code: "0421"}, nil, 0, nil}, {&PanelRequest{Identity: request.Identity, Code: "042"}, nil, 0, nil},
	} {
		environment, discovery, probe := diagnosticFixture(t)
		probe.count = item.books
		report, err := DiagnoseSetup(context.Background(), environment, discovery, DiagnosticObservers{Relay: panelRelayFixture{diagnosticRelayFixture: probe, request: item.request, err: item.err}})
		if err != nil || report.Validate() != nil || !reflect.DeepEqual(report.PanelRequest, item.want) {
			t.Fatal(item, report.PanelRequest, err)
		}
	}
	report := Report{PanelRequest: &PanelRequest{Identity: "x", Code: "0421"}}
	if report.PanelRequest.Validate() == nil {
		t.Fatal("invalid request accepted")
	}
}

func TestDiagnosticExplainsAnOpenPanelWithoutAUsableInvitation(t *testing.T) {
	for _, item := range []struct {
		refused, pending bool
		err              error
		books            int
		code, next       string
	}{
		{true, false, nil, 0, "PANEL_REFUSED", "repeat-connection"},
		{true, true, nil, 0, "PANEL_RESTART", "save-and-restart-excel"},
		{false, true, nil, 0, "NO_WORKBOOK", "open-addin"},
		{true, false, ErrDiagnostic, 0, "NO_WORKBOOK", "open-addin"},
		{true, false, nil, 1, "", "none"},
	} {
		environment, discovery, probe := diagnosticFixture(t)
		probe.count = item.books
		report, err := DiagnoseSetup(context.Background(), environment, discovery, DiagnosticObservers{Relay: panelRelayFixture{probe, item.refused, item.pending, nil, item.err}})
		if err != nil || report.Validate() != nil {
			t.Fatal(err)
		}
		if check := diagnosticCheck(t, report, "workbook", ""); check.Code != item.code || check.NextAction != item.next || check.Evidence != EvidenceNone && item.books == 0 {
			t.Fatal(item, check)
		}
	}
	if (Check{Component: "relay", State: StateWaitingWorkbook, Evidence: EvidenceNone, NextAction: "repeat-connection", Code: "PANEL_REFUSED"}).Validate() == nil {
		t.Fatal("a panel code outside the workbook check")
	}
}

type diagnosticTrustFixture struct {
	observation SSLTrustObservation
	err         error
	calls       int
}

type countingManifestObserver struct{ calls int }

func (p *countingManifestObserver) ObserveManifest(context.Context, RuntimeConfig, OwnedResource) error {
	p.calls++
	return ErrDiagnosticManifestMissing
}

type outdatedManifestObserver struct{}

func (outdatedManifestObserver) ObserveManifest(context.Context, RuntimeConfig, OwnedResource) error {
	return ErrDiagnosticManifestOutdated
}

// An older owned manifest still works, so it stays configured and only
// announces the available update.
func TestDiagnosticReportsOutdatedManifestAsConfigured(t *testing.T) {
	environment, discovery, relayProbe := diagnosticFixture(t)
	discovery.snapshot.Installation.Resources = []OwnedResource{{Kind: ResourceManifest}}
	report, err := DiagnoseSetup(context.Background(), environment, discovery, DiagnosticObservers{Relay: relayProbe, Manifest: outdatedManifestObserver{}})
	if err != nil || report.Validate() != nil {
		t.Fatal(err)
	}
	check := diagnosticCheck(t, report, "manifest", "")
	if check.Code != "MANIFEST_OUTDATED" || check.State != StateConfigured || check.Evidence != EvidenceConfiguration || check.ObservedAt == nil || check.NextAction != "repeat-connection" {
		t.Fatal("outdated manifest reported as", check)
	}
	for _, change := range []func(*Check){
		func(c *Check) { c.Component = "tls" },
		func(c *Check) { c.State = StateRepairRequired },
		func(c *Check) { c.NextAction = "none" },
	} {
		wrong := check
		change(&wrong)
		if wrong.Validate() == nil {
			t.Fatal("accepted a misplaced outdated manifest code", wrong)
		}
	}
}

func TestCancelledDiagnosticDoesNotObserveManifest(t *testing.T) {
	environment, discovery, relayProbe := diagnosticFixture(t)
	discovery.snapshot.Installation.Resources = []OwnedResource{{Kind: ResourceManifest}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	relayProbe.afterTLS = cancel
	observer := &countingManifestObserver{}
	_, _ = DiagnoseSetup(ctx, environment, discovery, DiagnosticObservers{Relay: relayProbe, Manifest: observer})
	if len(relayProbe.calls) == 0 {
		t.Fatal("cancellation fixture did not reach diagnostics")
	}
	if observer.calls != 0 {
		t.Fatal("cancelled status read a manifest")
	}
}

func (probe *diagnosticTrustFixture) ObserveSSLTrust(_ context.Context, _ RuntimeConfig, fingerprint string) (SSLTrustObservation, error) {
	probe.calls++
	if fingerprint != strings.Repeat("a", 64) {
		return SSLTrustObservation{}, ErrDiagnostic
	}
	return probe.observation, probe.err
}

func diagnosticFixture(t *testing.T) (DiscoveryEnvironment, Discovery, *diagnosticRelayFixture) {
	t.Helper()
	environment, _, _ := discoveryFixture(t)
	runtime := stateRuntime(environment.Platform)
	discovery := Discovery{snapshot: &Snapshot{Runtime: runtime}, Clients: []ClientDiscovery{
		{Client: ClientCodex, configuration: &Check{Component: "client-config", Client: ClientCodex, State: StateConfigured, Evidence: EvidenceConfiguration, NextAction: "none"}, owned: &OwnedClientEntry{}, file: ClientFileSnapshot{Data: []byte("DO-NOT-ECHO")}},
		{Client: ClientClaudeDesktop}, {Client: ClientClaudeCode},
	}}
	probe := &diagnosticRelayFixture{runtime: runtime, fingerprint: strings.Repeat("a", 64), count: 1,
		identity: RelayIdentity{ProcessID: 777, InstallationID: runtime.InstallationID, Generation: runtime.Generation, Origin: runtime.Origin},
		clients:  relay.ClientStatus{Version: protocol.CurrentVersion, Connections: []relay.ClientObservation{}}}
	return environment, discovery, probe
}

func diagnosticCheck(t *testing.T, report Report, component string, client Client) Check {
	t.Helper()
	for _, check := range report.Checks {
		if check.Component == component && check.Client == client {
			return check
		}
	}
	t.Fatal("missing diagnostic component", component, client)
	return Check{}
}

func TestDiagnosticsSeparateImportedTrustRelayWorkbookAndClientEvidence(t *testing.T) {
	environment, discovery, probe := diagnosticFixture(t)
	probe.count = 0
	observed := testNow().Add(-time.Second)
	probe.clients.Connections = []relay.ClientObservation{
		{ClientConnectionID: "probe-registration", Label: "setup-probe", LeaseUpdatedAt: observed},
		{ClientConnectionID: "legacy-registration", Label: "", LeaseUpdatedAt: observed},
		{ClientConnectionID: "desktop-registration", Label: "claude-desktop", LeaseUpdatedAt: observed},
	}
	trust := &diagnosticTrustFixture{observation: SSLTrustObservation{Fingerprint: probe.fingerprint, Imported: true}}
	report, err := DiagnoseSetup(context.Background(), environment, discovery, DiagnosticObservers{Relay: probe, Trust: trust})
	if err != nil || report.Validate() != nil {
		t.Fatal(err)
	}
	for _, component := range []string{"tls", "relay"} {
		if diagnosticCheck(t, report, component, "").State != StateVerified {
			t.Fatal("missing actual independent evidence", component)
		}
	}
	check := diagnosticCheck(t, report, "trust", "")
	if check.State != StateConfigured || check.Evidence != EvidenceNone || check.ObservedAt != nil || check.Code != "CERTIFICATE_IMPORTED_ONLY" || check.NextAction != "approve-ssl-trust" {
		t.Fatal("keychain listing became effective system trust", check)
	}
	check = diagnosticCheck(t, report, "workbook", "")
	if check.State != StateWaitingWorkbook || check.Evidence != EvidenceNone || check.Code != "NO_WORKBOOK" {
		t.Fatal("relay health became workbook readiness", check)
	}
	check = diagnosticCheck(t, report, "client-config", ClientCodex)
	if check.State != StateConfigured || check.Evidence != EvidenceConfiguration {
		t.Fatal("configured client lost distinct file evidence")
	}
	for _, client := range []Client{ClientCodex, ClientClaudeCode} {
		check = diagnosticCheck(t, report, "client-connection", client)
		if check.State != StateWaitingConnection || check.Evidence != EvidenceNone || check.Code != "NO_CLIENT_OBSERVATION" {
			t.Fatal("configuration/wizard/legacy became selected client", check)
		}
	}
	check = diagnosticCheck(t, report, "client-connection", ClientClaudeDesktop)
	if check.State != StateVerified || check.Evidence != EvidenceClient || !check.ObservedAt.Equal(observed) {
		t.Fatal("selected labeled observation missing", check)
	}
	data, err := json.Marshal(report)
	if err != nil || strings.Contains(string(data), "DO-NOT-ECHO") || strings.Contains(string(data), "registration") {
		t.Fatal("sensitive or unnecessary payload in report")
	}
	if _, err := ReadReport(bytes.NewReader(data)); err != nil {
		t.Fatal("structured report roundtrip", err)
	}
}

func TestDiagnosticsRequireExactEvaluatedSSLTrustAndDoNotInferMissingProbe(t *testing.T) {
	for _, scenario := range []string{"absent-probe", "trusted", "foreign-fingerprint", "not-evaluated", "not-imported", "denied", "failure", "tls-offline"} {
		t.Run(scenario, func(t *testing.T) {
			environment, discovery, probe := diagnosticFixture(t)
			trust := &diagnosticTrustFixture{observation: SSLTrustObservation{Fingerprint: probe.fingerprint, Imported: true, Evaluated: true, Trusted: true}}
			observers := DiagnosticObservers{Relay: probe, Trust: trust}
			switch scenario {
			case "absent-probe":
				observers.Trust = nil
			case "foreign-fingerprint":
				trust.observation.Fingerprint = strings.Repeat("b", 64)
			case "not-evaluated":
				trust.observation.Evaluated = false
			case "not-imported":
				trust.observation.Imported = false
			case "denied":
				trust.observation.Trusted = false
			case "failure":
				trust.err = errors.New("DO-NOT-ECHO")
			case "tls-offline":
				probe.tlsErr = errors.New("DO-NOT-ECHO")
			}
			report, err := DiagnoseSetup(context.Background(), environment, discovery, observers)
			if err != nil {
				t.Fatal(err)
			}
			check := diagnosticCheck(t, report, "trust", "")
			positive := scenario == "trusted" || scenario == "tls-offline"
			if (check.State == StateVerified) != positive || (check.Evidence == EvidenceSystemTrust) != positive {
				t.Fatal("incorrect system trust evidence", check)
			}
			if scenario == "absent-probe" && check.Code != "CHECK_FAILED" {
				t.Fatal("default native observer did not attempt protected-state validation", check)
			}
			if scenario == "tls-offline" && len(probe.calls) != 1 {
				t.Fatal("dependent HTTP continued after TLS failure")
			}
			data, _ := json.Marshal(report)
			if strings.Contains(string(data), "DO-NOT-ECHO") {
				t.Fatal("native exception echoed")
			}
		})
	}
}

func TestDiagnosticsRejectForeignRelayAndMalformedClientEvidenceWithoutCommands(t *testing.T) {
	for _, scenario := range []string{"id", "generation", "origin", "pid", "identity-error", "future-client", "duplicate-client", "workbook-error", "bad-count", "clients-error", "clients-format"} {
		t.Run(scenario, func(t *testing.T) {
			environment, discovery, probe := diagnosticFixture(t)
			switch scenario {
			case "id":
				probe.identity.InstallationID = "install-v1." + strings.Repeat("b", 32)
			case "generation":
				probe.identity.Generation++
			case "origin":
				probe.identity.Origin = "https://127.0.0.1:3001"
			case "pid":
				probe.identity.ProcessID = 0
			case "identity-error":
				probe.identityErr = errors.New("DO-NOT-ECHO")
			case "future-client":
				probe.clients.Connections = []relay.ClientObservation{{ClientConnectionID: "connection", Label: "codex", LeaseUpdatedAt: testNow().Add(time.Second)}}
			case "duplicate-client":
				probe.clients.Connections = []relay.ClientObservation{{ClientConnectionID: "connection", Label: "codex", LeaseUpdatedAt: testNow()}, {ClientConnectionID: "connection", Label: "claude-code", LeaseUpdatedAt: testNow()}}
			case "workbook-error":
				probe.workbookErr = errors.New("DO-NOT-ECHO")
			case "bad-count":
				probe.count = -1
			case "clients-error":
				probe.clientsErr = errors.New("DO-NOT-ECHO")
			case "clients-format":
				probe.clientsErr = errors.Join(ErrDiagnostic, ErrDiagnosticClientStatus)
			}
			report, err := DiagnoseSetup(context.Background(), environment, discovery, DiagnosticObservers{Relay: probe})
			if err != nil {
				t.Fatal(err)
			}
			if len(probe.calls) == 2 {
				if diagnosticCheck(t, report, "relay", "").State == StateVerified || diagnosticCheck(t, report, "workbook", "").Code != "CHECK_UNAVAILABLE" {
					t.Fatal("foreign relay became workbook evidence")
				}
			} else if scenario == "workbook-error" || scenario == "bad-count" {
				if diagnosticCheck(t, report, "workbook", "").State != StateFailed {
					t.Fatal("invalid workbook evidence accepted")
				}
			} else {
				check := diagnosticCheck(t, report, "client-connection", ClientCodex)
				expectedCode := "CLIENT_STATUS_INVALID"
				if scenario == "clients-error" {
					expectedCode = "CLIENT_STATUS_UNAVAILABLE"
				}
				if check.Code != expectedCode || check.State != StateFailed {
					t.Fatal("invalid client evidence accepted or presented as waiting", check)
				}
			}
			if len(probe.calls) == 2 {
				check := diagnosticCheck(t, report, "client-connection", ClientCodex)
				if check.State != StateNotTested || check.NextAction != "none" {
					t.Fatal("skipped connection check suggested restart", check)
				}
			}
		})
	}
}

func TestDiagnosticsCancelMissingAndConflictedStateHaveNoLiveEffects(t *testing.T) {
	environment, discovery, probe := diagnosticFixture(t)
	for _, scenario := range []string{"missing", "conflict", "cancelled", "during-tls"} {
		t.Run(scenario, func(t *testing.T) {
			copy := discovery
			probe.calls = nil
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch scenario {
			case "missing":
				copy.snapshot = nil
			case "conflict":
				copy.PrivateIssue = "reconcile-effects"
			case "cancelled":
				cancel()
			case "during-tls":
				probe.afterTLS = cancel
			}
			report, err := DiagnoseSetup(ctx, environment, copy, DiagnosticObservers{Relay: probe})
			if scenario == "cancelled" || scenario == "during-tls" {
				if !errors.Is(err, context.Canceled) || report.Version != 0 {
					t.Fatal("cancelled report was published", err)
				}
			} else if err != nil || len(report.Checks) != 7 || len(probe.calls) != 0 {
				t.Fatal("missing/conflicted state triggered native checks", err)
			}
		})
	}
}

func TestDiagnosticCodesCannotCarryRawExceptions(t *testing.T) {
	check := Check{Component: "relay", State: StateFailed, Evidence: EvidenceNone, NextAction: "repair", Code: "DO-NOT-ECHO"}
	if check.Validate() == nil {
		t.Fatal("arbitrary diagnostic text accepted")
	}
}
