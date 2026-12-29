package cli

import (
	"excel-mcp/internal/setup"
	"testing"
)

func TestMaintenanceHistoricalReportDoesNotRequestPhantomSSLFrame(t *testing.T) {
	preview := &setup.SetupMaintenancePreview{Items: []setup.SetupMaintenanceItem{{Kind: setup.ResourceTrust, HistoricalGeneration: 2}, {Kind: setup.ResourceTrust, HistoricalGeneration: 5}}}
	if maintenanceMayAskCurrentSSL("uninstall", preview) {
		t.Fatal("report-only history requested a new SSL frame")
	}
	preview.Items = append(preview.Items, setup.SetupMaintenanceItem{Kind: setup.ResourceTrust})
	if !maintenanceMayAskCurrentSSL("uninstall", preview) || maintenanceMayAskCurrentSSL("repair", preview) || maintenanceMayAskCurrentSSL("uninstall", nil) {
		t.Fatal("current SSL frame gating changed")
	}
}
