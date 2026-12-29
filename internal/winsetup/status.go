package winsetup

import (
	"context"
	"errors"
	"time"

	"excel-mcp/internal/relay"
	"excel-mcp/internal/setup"
)

// Status is everything the setup window shows. It changes nothing and holds no
// key, invitation or settings of an assistant.
type Status struct {
	Version int `json:"version"`
	// State: "absent", "installed" or "damaged".
	State       string                  `json:"state"`
	Problems    []string                `json:"problems"`
	Excel       Excel                   `json:"excel"`
	WebView     bool                    `json:"webview"`
	Clients     []ClientStatus          `json:"clients"`
	Certificate *CertificateStatus      `json:"certificate,omitempty"`
	Panel       *setup.PanelRequest     `json:"panel_request,omitempty"`
	Workbooks   []relay.ControlWorkbook `json:"workbooks"`
}

type CertificateStatus struct {
	Fingerprint string    `json:"fingerprint"`
	Expires     time.Time `json:"expires"`
	Trusted     bool      `json:"trusted"`
}

// The authority lives a year and is never replaced in place, because trusting a
// new one needs the user. The window says so in time.
const certificateWarning = 30 * 24 * time.Hour

func (engine Engine) Status(ctx context.Context) Status {
	result := Status{Version: setup.ModelVersion, State: "absent", Problems: []string{}, Excel: engine.Machine.Excel(), WebView: engine.Machine.WebView(), Workbooks: []relay.ControlWorkbook{}}
	add := func(code string) { result.Problems = append(result.Problems, code) }
	if err := engine.prerequisites(); err != nil {
		var problem *Problem
		if errors.As(err, &problem) {
			add(problem.Code)
		}
	}
	if !result.WebView {
		add("WEBVIEW_MISSING")
	}
	record, recordErr := engine.records().Load()
	for _, client := range allClients {
		result.Clients = append(result.Clients, engine.clientStatus(client, record))
	}
	if errors.Is(recordErr, setup.ErrStateMissing) || recordErr != nil && engine.neverFinished() {
		return result
	}
	result.State = "damaged"
	if errors.Is(recordErr, setup.ErrStateLocked) {
		add("BUSY")
		return result
	}
	if recordErr != nil {
		add("STATE_REVIEW")
		return result
	}
	runtime, target, _, err := setup.LoadInstallation(engine.Platform, engine.Backend, engine.Now())
	if err != nil {
		if errors.Is(err, setup.ErrCertificateExpired) {
			add("CERTIFICATE_EXPIRED")
		} else {
			add("STATE_REVIEW")
		}
		return result
	}
	trusted, err := engine.Trust.Installed(target.Fingerprint)
	result.Certificate = &CertificateStatus{Fingerprint: target.Fingerprint, Expires: target.NotAfter, Trusted: err == nil && trusted}
	if !result.Certificate.Trusted {
		add("CERTIFICATE_UNTRUSTED")
	}
	if registered, err := engine.Autostart.Registered(ctx, record.Autostart, ServiceName(runtime), serviceProgram(runtime)); record.Autostart == "" || err != nil || !registered {
		add("SERVICE_AUTOSTART")
	}
	if !engine.panelRegistered(runtime, record) {
		add("PANEL_REGISTER")
	}
	if _, err := engine.Service.Identity(ctx, runtime); err != nil || record.Stopped {
		add("SERVICE_NOT_READY")
	} else {
		if panel, err := engine.Service.Panel(ctx, runtime); err == nil {
			result.Panel = panel.Request
		}
		if books, err := engine.Service.Workbooks(ctx, runtime); err == nil && books != nil {
			result.Workbooks = books
		}
	}
	if len(result.Problems) == 0 {
		result.State = "installed"
	}
	// These need attention but do not break a working installation.
	if engine.Now().Add(certificateWarning).After(target.NotAfter) {
		add("CERTIFICATE_EXPIRES_SOON")
	}
	return result
}

func (engine Engine) panelRegistered(runtime setup.RuntimeConfig, record setup.WindowsRecord) bool {
	target, err := setup.ManagedManifest(runtime, engine.Platform)
	if err != nil || record.Manifest == nil || record.Manifest.Path != target.Path {
		return false
	}
	raw, err := engine.Files.Read(target.Path)
	if err != nil {
		return false
	}
	if _, own := setup.OwnManifest(target, raw); !own {
		return false
	}
	registered, found, err := engine.Manifests.Lookup(target.AddinID)
	return err == nil && found && registered == setup.NativePath(target.Path)
}

func (engine Engine) clientStatus(client setup.Client, record setup.WindowsRecord) ClientStatus {
	result := engine.discover(client)
	for _, known := range record.Clients {
		if known.Client != client {
			continue
		}
		before, err := engine.read(known.Path)
		if err != nil {
			result.Issue = "CLIENT_FILE"
			return result
		}
		edit, err := engine.edit(before, record.Runtime, known, false)
		if err != nil {
			result.Issue = clientCode(err)
			return result
		}
		result.ConfigPath, result.Connected = known.Path, !edit.Changed
		if edit.Changed {
			result.Issue = "CLIENT_ENTRY_MISSING"
		}
	}
	return result
}
