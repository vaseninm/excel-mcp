//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"testing/fstest"
)

func TestDiagnosticAssetsRequireCurrentHTMLIconsAndScripts(t *testing.T) {
	files := fstest.MapFS{
		"taskpane.html":                 {Data: []byte("current panel")},
		"assets/icons/excel-mcp-32.png": {Data: []byte("icon32")},
		"assets/icons/excel-mcp-64.png": {Data: []byte("icon64")},
		"assets/panel-current.js":       {Data: []byte("current code")},
	}
	for _, mode := range []string{"current", "old HTML", "missing icon", "old script", "unavailable", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := compareDiagnosticAssets(ctx, files, func(name string) ([]byte, error) {
				if mode == "cancelled" {
					cancel()
				}
				if mode == "unavailable" {
					return nil, ErrDiagnostic
				}
				if mode == "missing icon" && name == "assets/icons/excel-mcp-32.png" {
					return nil, ErrDiagnosticAssetsOutdated
				}
				if mode == "old HTML" && name == "taskpane.html" || mode == "old script" && name == "assets/panel-current.js" {
					return []byte("old"), nil
				}
				return fs.ReadFile(files, name)
			})
			wantOld := mode == "old HTML" || mode == "missing icon" || mode == "old script"
			if (mode == "current") != (err == nil) || errors.Is(err, ErrDiagnosticAssetsOutdated) != wantOld {
				t.Fatalf("%s: %v", mode, err)
			}
		})
	}
	files["assets/oversized.js"] = &fstest.MapFile{Data: make([]byte, (2<<20)+1)}
	if err := compareDiagnosticAssets(context.Background(), files, func(name string) ([]byte, error) { return fs.ReadFile(files, name) }); !errors.Is(err, ErrDiagnostic) {
		t.Fatal("unbounded local build", err)
	}
}

type diagnosticAssetFixture struct{ err error }

func (fixture diagnosticAssetFixture) ObserveAssets(context.Context, RuntimeConfig) error {
	return fixture.err
}

func TestDiagnosticAssetsReadinessDoesNotAuthorizeRepair(t *testing.T) {
	for _, mode := range []error{nil, ErrDiagnosticAssetsOutdated, ErrDiagnostic} {
		environment, discovery, probe := diagnosticFixture(t)
		report, err := DiagnoseSetup(context.Background(), environment, discovery, DiagnosticObservers{Relay: probe, Assets: diagnosticAssetFixture{mode}})
		if err != nil {
			t.Fatal(err)
		}
		check := diagnosticCheck(t, report, "addin-assets", "")
		if mode == nil && (check.State != StateVerified || check.Evidence != EvidenceRelay) || errors.Is(mode, ErrDiagnosticAssetsOutdated) && (check.Code != "ASSETS_OUTDATED" || check.State != StateWaitingRestart || check.Evidence != EvidenceNone) || mode == ErrDiagnostic && check.Code == "ASSETS_OUTDATED" {
			t.Fatal(check)
		}
	}
}
