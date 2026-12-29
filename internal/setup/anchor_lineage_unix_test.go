//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"runtime"
	"testing"
	"time"
)

func laterAnchorSelectionFixture(t *testing.T) (*PrivateState, Snapshot, *ExpiredAnchorSelectionSession, ExpiredAnchorSelectionPreview, string, *anchorSSLHelperFixture, *time.Time) {
	return laterAnchorSelectionFixtureAt(t, time.Now().UTC().AddDate(-2, 0, 0).Add(-2*time.Minute))
}

func laterAnchorSelectionFixtureAt(t *testing.T, initialNow time.Time, serviceHistory ...bool) (*PrivateState, Snapshot, *ExpiredAnchorSelectionSession, ExpiredAnchorSelectionPreview, string, *anchorSSLHelperFixture, *time.Time) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("isolated Mac helper fixture")
	}
	withHistory := len(serviceHistory) == 1 && serviceHistory[0]
	state, _, first, preview, sha, _, service, now := anchorSelectionFixtureWithHistoryAt(t, initialNow, withHistory, true)
	selected, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, first, anchorSelectionChoice(preview, sha))
	if err != nil || !selected.SelectionCommitted {
		t.Fatal("first selection", err)
	}
	state.mu.Lock()
	pair, _, err := readInitialPublication(state.directory, state.platform)
	_, bundle, _, lineageErr := nativeAnchorSelection(state.directory, state.platform, pair)
	state.mu.Unlock()
	if err != nil || lineageErr != nil {
		t.Fatal("first lineage", err, lineageErr)
	}
	*now = bundle.Info.CANotAfter
	before := maintenanceFixtureTree(t, state.platform.HomeDir)
	publication, pub, hash := beginExpiredAnchorPublication(t, state, now)
	if pub.Scope != "expired-selected-anchor-immutable-bundle-only" {
		t.Fatal("later scope", pub.Scope)
	}
	if result, err := StageApprovedExpiredAnchor(context.Background(), state, publication, maintenanceChildChoice(pub.PlanID, hash)); err != nil || !result.BundleCommitted {
		t.Fatal("later publication", err)
	}
	after := maintenanceFixtureTree(t, state.platform.HomeDir)
	for name, node := range before {
		got := after[name]
		if got.info == nil || !os.SameFile(node.info, got.info) || !reflect.DeepEqual(node.data, got.data) || node.info.Mode() != got.info.Mode() {
			t.Fatal("historical resource overwritten", name)
		}
	}
	ssl, sslPreview, sslSHA, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal("later SSL preview", err)
	}
	defer ssl.Close()
	helper := installAnchorSSLHelperFixture(t, ssl)
	if result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, ssl, anchorSSLChoice(sslPreview, sslSHA)); err != nil || !result.TrustCommitted {
		t.Fatal("later SSL effect", err)
	}
	session, selection, selectionSHA, err := BeginExpiredAnchorSelection(context.Background(), state, service, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal("later selection preview", err)
	}
	reader := installSelectionHelperFixture(t, session)
	reader.current = helper.current
	t.Cleanup(func() { _ = session.Close() })
	return state, selected.Snapshot, session, selection, selectionSHA, reader, now
}

func TestAnchorLineageSecondReplacementPreservesAllReceiptsAndDispatchBindings(t *testing.T) {
	state, before, session, preview, sha, helper, _ := laterAnchorSelectionFixture(t)
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	result, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, session, anchorSelectionChoice(preview, sha))
	if err != nil || !result.SelectionCommitted {
		t.Fatal("second selection", err)
	}
	if helper.writes != 0 || result.Snapshot.Runtime.TLS.AnchorGeneration <= before.Runtime.TLS.AnchorGeneration {
		t.Fatal("wrong second selection")
	}
	after := maintenanceFixtureTree(t, state.platform.HomeDir)
	for name, node := range prior {
		if name == path.Join(before.Runtime.StateDir, runtimeFile) || name == path.Join(before.Runtime.StateDir, installationFile) || name == path.Join(before.Runtime.StateDir, initialPublicationFile) {
			continue
		}
		got := after[name]
		if got.info == nil || !os.SameFile(node.info, got.info) || !reflect.DeepEqual(node.data, got.data) {
			t.Fatal("retained resource changed", name)
		}
	}
	state.mu.Lock()
	pair, _, err := readInitialPublication(state.directory, state.platform)
	_, bundle, ssl, proofErr := nativeAnchorSelection(state.directory, state.platform, pair)
	names, namesErr := anchorRecoveryNames(state, pair)
	oldInstall, installErr := historicalAnchorInstallLocked(state, bundle, ssl)
	state.mu.Unlock()
	if err != nil || proofErr != nil || namesErr != nil || installErr != nil || oldInstall.Target.Certificate.Path != before.Runtime.TLS.CA {
		t.Fatal("second lineage", err, proofErr, namesErr, installErr)
	}
	for _, name := range []string{tlsAnchorSelectionFile, tlsAnchorSSLTrustFile, tlsAnchorPublicationFile, anchorBundleReceiptName(bundle, "selection"), anchorBundleReceiptName(bundle, "ssl-trust"), anchorBundleReceiptName(bundle, "publication")} {
		if !names[name] {
			t.Fatal("history omitted from recovery", name)
		}
	}
	journal, err := readAnchorEffectJournalLocked(state, result.Snapshot)
	if err != nil || journal == nil || len(journal.Journal.Trusts) != 1 || journal.Journal.Trusts[0].Target.Certificate.Path == before.Runtime.TLS.CA {
		t.Fatal("original effect rebound", err)
	}
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("unlock")
	}
	for _, purpose := range []RuntimeUse{RuntimeServe, RuntimeMCP, RuntimeDoctor, RuntimeIdentity} {
		loaded, err := LoadManagedRuntime(path.Join(before.Runtime.StateDir, runtimeFile), platform, nil, purpose)
		if err != nil || loaded.Config != result.Snapshot.Runtime {
			t.Fatal("consumer lost lineage", purpose, err)
		}
	}
}

func TestAnchorLineageSecondReplacementRefusesReplacedPredecessorReceipt(t *testing.T) {
	state, _, session, preview, sha, helper, _ := laterAnchorSelectionFixture(t)
	repairReplaceFixture(t, path.Join(state.platform.ConfigDir, "excel-live-mcp", tlsAnchorSelectionFile))
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	if _, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, session, anchorSelectionChoice(preview, sha)); err == nil || helper.writes != 0 {
		t.Fatal("foreign predecessor adopted", err)
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
	if _, _, _, err := BeginExpiredAnchorCandidate(context.Background(), state, func() time.Time { return time.Now().UTC() }, nil); err == nil {
		t.Fatal("damaged predecessor regenerated")
	}
}

func TestAnchorLineageNamesRejectAliases(t *testing.T) {
	for _, name := range []string{"tls-anchor-02-publication.json", "tls-anchor-0-selection.json", "tls-anchor-1-ssl-trust.json", "tls-anchor-2-command.json", "../tls-anchor-2-selection.json"} {
		if anchorGenerationReceiptName(name) {
			t.Fatal("receipt alias", name)
		}
	}
	for _, kind := range []string{"publication", "selection", "ssl-trust"} {
		if !anchorGenerationReceiptName(anchorReceiptName(kind, 2, true)) {
			t.Fatal("canonical name refused")
		}
	}
	// Stable field tags preserve strict history encoding, not arbitrary models.
	raw, _ := json.Marshal(tlsAnchorPublication{})
	if len(raw) == 0 {
		t.Fatal("codec")
	}
}
