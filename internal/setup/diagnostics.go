package setup

import (
	"context"
	"errors"
	"time"

	"excel-mcp/internal/relay"
)

var ErrDiagnostic = errors.New("managed diagnostic observation is unavailable")
var ErrDiagnosticClientStatus = errors.New("relay client observations cannot be validated")
var ErrDiagnosticManifestMissing = errors.New("owned manifest is absent")

// The owned manifest is intact and works, but an earlier app version wrote it.
var ErrDiagnosticManifestOutdated = errors.New("owned manifest has an earlier format")

// Diagnostic observers are internal read-only capabilities, never assertions
// accepted from a JSON request. In particular a system trust observer must use
// SSL policy in the user trust domain for the exact protected CA fingerprint.
// Keychain import/listing, explicit Go roots and /health are not that evidence.
type DiagnosticRelay interface {
	TLS(context.Context, RuntimeConfig) (string, error)
	Identity(context.Context, RuntimeConfig) (RelayIdentity, error)
	Workbooks(context.Context, RuntimeConfig) ([]relay.ControlWorkbook, error)
	Clients(context.Context, RuntimeConfig) (relay.ClientStatus, error)
}

// DiagnosticPanel is optional. It tells an open panel that cannot connect from
// a panel that is not open; pending means an unused invitation still waits.
type DiagnosticPanel interface {
	Panel(context.Context, RuntimeConfig) (DiagnosticPanelState, error)
}

type DiagnosticPanelState struct {
	Refused, Pending bool
	Request          *PanelRequest
}

type SSLTrustObservation struct {
	Fingerprint string
	Imported    bool
	Evaluated   bool
	Trusted     bool
}

type SSLTrustObserver interface {
	ObserveSSLTrust(context.Context, RuntimeConfig, string) (SSLTrustObservation, error)
}

type DiagnosticObservers struct {
	Relay    DiagnosticRelay
	Trust    SSLTrustObserver
	Manifest DiagnosticManifestObserver
	Stdio    DiagnosticStdioObserver
	Assets   DiagnosticAssetsObserver
}

type DiagnosticManifestObserver interface {
	ObserveManifest(context.Context, RuntimeConfig, OwnedResource) error
}

// DiagnoseSetup augments locally discovered configuration evidence with bounded
// fresh observations. It never issues commands, registers an MCP client, selects
// a workbook, creates keys, changes trust or repairs an installation. Missing
// probes and prerequisite failures are explicit, not fabricated verification.
func DiagnoseSetup(ctx context.Context, environment DiscoveryEnvironment, discovery Discovery, observers DiagnosticObservers) (Report, error) {
	if ctx == nil || environment.Platform.Validate() != nil {
		return Report{}, ErrInvalidModel
	}
	if ctx.Err() != nil {
		return Report{}, ctx.Err()
	}
	clock := environment.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	report, err := DiscoveryStatus(discovery, clock())
	if err != nil || discovery.snapshot == nil || discovery.PrivateIssue != "" {
		return report, err
	}
	runtime := discovery.snapshot.Runtime
	if runtime.ValidatePlatform(environment.Platform) != nil {
		return Report{}, ErrInvalidModel
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if observers.Relay == nil {
		observers.Relay = LocalDiagnosticRelay{Platform: environment.Platform, Backend: environment.StateBackend}
	}
	if observers.Trust == nil && environment.Platform.OS == "darwin" {
		observers.Trust = localDiagnosticSSLTrust{platform: environment.Platform, backend: environment.StateBackend,
			snapshot: *discovery.snapshot, clock: clock}
	}
	unavailable := func(component string) Check {
		return Check{Component: component, State: StateRepairRequired, Evidence: EvidenceNone, NextAction: "repair", Code: "CHECK_UNAVAILABLE"}
	}
	verified := func(component string, evidence Evidence) Check {
		now := clock()
		return Check{Component: component, State: StateVerified, Evidence: evidence, ObservedAt: &now, NextAction: "none"}
	}

	fingerprint, tlsErr := observers.Relay.TLS(ctx, runtime)
	tlsCheck := unavailable("tls")
	if tlsErr == nil && digest(fingerprint) {
		tlsCheck = verified("tls", EvidenceConfiguration) // Explicit private CA, NOT system/WebView trust.
	} else {
		tlsCheck.State, tlsCheck.Code = StateFailed, "CHECK_FAILED"
	}
	report.Checks = append(report.Checks, tlsCheck)

	trustCheck := unavailable("trust")
	if observers.Trust != nil && digest(fingerprint) && ctx.Err() == nil {
		observed, observeErr := observers.Trust.ObserveSSLTrust(ctx, runtime, fingerprint)
		valid := observed.Fingerprint == fingerprint && (!observed.Trusted || observed.Imported && observed.Evaluated)
		if observeErr == nil && valid {
			if observed.Trusted {
				trustCheck = verified("trust", EvidenceSystemTrust)
			} else {
				trustCheck = Check{Component: "trust", State: StateNotConfigured, Evidence: EvidenceNone, NextAction: "approve-ssl-trust"}
				if observed.Imported {
					trustCheck.State, trustCheck.Code = StateConfigured, "CERTIFICATE_IMPORTED_ONLY"
				}
			}
		} else if observeErr == nil {
			trustCheck.Code, trustCheck.NextAction = "IDENTITY_CONFLICT", "review-conflict"
		} else {
			trustCheck.Code = "CHECK_FAILED"
		}
	}
	report.Checks = append(report.Checks, trustCheck)

	relayCheck, workbookCheck := unavailable("relay"), unavailable("workbook")
	relayReady := false
	if tlsErr == nil && digest(fingerprint) && ctx.Err() == nil {
		observed, observeErr := observers.Relay.Identity(ctx, runtime)
		if observeErr == nil && observed.ProcessID > 0 && observed.InstallationID == runtime.InstallationID && observed.Generation == runtime.Generation && observed.Origin == runtime.Origin {
			relayReady, relayCheck = true, verified("relay", EvidenceRelay)
		} else if observeErr == nil {
			relayCheck.Code, relayCheck.NextAction = "IDENTITY_CONFLICT", "review-conflict"
		} else {
			relayCheck.State, relayCheck.Code = StateFailed, "CHECK_FAILED"
		}
	}
	if relayReady && ctx.Err() == nil {
		var panel DiagnosticPanelState
		if observer, ok := observers.Relay.(DiagnosticPanel); ok {
			if observed, err := observer.Panel(ctx, runtime); err == nil {
				panel = observed
			}
		}
		if panel.Request != nil && panel.Request.Validate() == nil {
			report.PanelRequest = panel.Request
		}
		workbooks, observeErr := observers.Relay.Workbooks(ctx, runtime)
		count := 0
		for _, book := range workbooks {
			if book.Connected {
				count++
			}
		}
		if observeErr == nil {
			report.Workbooks = reportWorkbooks(workbooks)
		}
		if observeErr == nil && count > 0 && count <= 1024 {
			workbookCheck = verified("workbook", EvidenceExcel)
		} else if observeErr == nil && count == 0 {
			workbookCheck = Check{Component: "workbook", State: StateWaitingWorkbook, Evidence: EvidenceNone, NextAction: "open-addin", Code: "NO_WORKBOOK"}
			if panel.Refused {
				workbookCheck.Code, workbookCheck.NextAction = "PANEL_REFUSED", "repeat-connection"
				if panel.Pending { // Excel reads a new invitation only when it starts.
					workbookCheck.Code, workbookCheck.NextAction = "PANEL_RESTART", "save-and-restart-excel"
				}
			}
		} else {
			workbookCheck.State, workbookCheck.Code = StateFailed, "CHECK_FAILED"
		}
	}
	report.Checks = append(report.Checks, relayCheck, workbookCheck)

	assetsCheck := unavailable("addin-assets")
	if relayReady && ctx.Err() == nil {
		observer := observers.Assets
		if observer == nil {
			observer = LocalDiagnosticAssets{Relay: LocalDiagnosticRelay{Platform: environment.Platform, Backend: environment.StateBackend}}
		}
		if err := observer.ObserveAssets(ctx, runtime); err == nil {
			assetsCheck = verified("addin-assets", EvidenceRelay)
		} else if errors.Is(err, ErrDiagnosticAssetsOutdated) {
			assetsCheck.State, assetsCheck.Code, assetsCheck.NextAction = StateWaitingRestart, "ASSETS_OUTDATED", "repair"
		} else {
			assetsCheck.State, assetsCheck.Code = StateFailed, "CHECK_FAILED"
		}
	}
	report.Checks = append(report.Checks, assetsCheck)

	manifestCheck := Check{Component: "manifest", State: StateNotConfigured, Evidence: EvidenceNone, NextAction: "approve-setup"}
	for _, resource := range discovery.snapshot.Installation.Resources {
		if resource.Kind != ResourceManifest {
			continue
		}
		manifestCheck = unavailable("manifest")
		observer := observers.Manifest
		if observer == nil {
			observer = LocalDiagnosticManifest{Platform: environment.Platform}
		}
		observeErr := ctx.Err()
		if observeErr == nil {
			observeErr = observer.ObserveManifest(ctx, runtime, resource)
		}
		outdated := errors.Is(observeErr, ErrDiagnosticManifestOutdated)
		if ctx.Err() == nil && (observeErr == nil || outdated) {
			now := clock()
			manifestCheck = Check{Component: "manifest", State: StateConfigured, Evidence: EvidenceConfiguration, ObservedAt: &now, NextAction: "open-addin"}
			if outdated {
				manifestCheck.Code, manifestCheck.NextAction = "MANIFEST_OUTDATED", "repeat-connection"
			}
		} else if ctx.Err() == nil && errors.Is(observeErr, ErrDiagnosticManifestMissing) {
			manifestCheck.Code, manifestCheck.NextAction = "MANIFEST_MISSING", "repair"
		} else {
			manifestCheck.Code, manifestCheck.NextAction = "IDENTITY_CONFLICT", "review-conflict"
		}
		break
	}
	report.Checks = append(report.Checks, manifestCheck)

	// Only selected client observations are reported. Configuration/probe success
	// is never promoted into an observed registration, and labels are not app ID.
	var clients relay.ClientStatus
	var clientsErr error = ErrDiagnostic
	if relayReady && len(discovery.Clients) > 0 && ctx.Err() == nil {
		clients, clientsErr = observers.Relay.Clients(ctx, runtime)
	}
	for index := range report.Checks {
		check := &report.Checks[index]
		if check.Component != "client-connection" {
			continue
		}
		check.Code = "CHECK_UNAVAILABLE"
		if clientsErr == nil {
			observed, err := ObservedClientCheck(clients, check.Client, clock())
			if err == nil {
				*check = observed
				if check.Evidence == EvidenceNone {
					check.Code = "NO_CLIENT_OBSERVATION"
				}
			} else {
				check.State, check.Code = StateFailed, "CLIENT_STATUS_INVALID"
			}
		} else if relayReady {
			check.State, check.Code = StateFailed, "CLIENT_STATUS_UNAVAILABLE"
			if errors.Is(clientsErr, ErrDiagnosticClientStatus) {
				check.Code = "CLIENT_STATUS_INVALID"
			}
		}
	}
	if ctx.Err() != nil {
		return Report{}, ctx.Err() // Do not publish stale partial success on cancel.
	}
	report.GeneratedAt = clock()
	return report, report.Validate()
}

func reportWorkbooks(workbooks []relay.ControlWorkbook) []ReportWorkbook {
	var result []ReportWorkbook
	for _, book := range workbooks {
		shown := ReportWorkbook{Name: displayText(book.Name), Sheet: displayText(book.ActiveSheet), Connected: book.Connected}
		if shown.Validate() == nil && len(result) < maxReportWorkbooks {
			result = append(result, shown)
		}
	}
	return result
}
