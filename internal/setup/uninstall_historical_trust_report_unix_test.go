//go:build darwin || linux

package setup

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"testing"
	"time"
)

// Model an exact protected native ACK in a private test directory. This does
// not invoke the platform trust writer; real dispatch has separate coverage.
func historicalReportFixtureRecord(t *testing.T, state *PrivateState, pair InitialPublication, edge uint64, phase EffectPhase, ack bool) historicalAnchorTrustRemovalRecord {
	t.Helper()
	_, bundle, ssl, err := nativeHistoricalAnchorEdge(state, pair, edge)
	if err != nil {
		t.Fatal(err)
	}
	installed, err := historicalAnchorInstallLocked(state, bundle, ssl)
	if err != nil {
		t.Fatal(err)
	}
	now := ssl.Effect.UpdatedAt.Add(time.Minute)
	if now.Before(installed.UpdatedAt) {
		now = installed.UpdatedAt.Add(time.Minute)
	}
	id, err := newClientAdditionEffectID(nil)
	if err != nil {
		t.Fatal(err)
	}
	before := *installed.After
	before.NarrowSSL = false
	record := historicalAnchorTrustRemovalRecord{Version: ModelVersion, ID: id, Runtime: pair.Runtime,
		RuntimeSHA256: pair.Installation.RuntimeSHA256, Selection: *pair.AnchorSelection, Install: installed,
		Consent: sslTrustRemovalConsent{Target: installed.Target, CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute), ApprovedAt: now, NoConcurrentTrustEdits: true},
		Before:  before, Phase: phase, CreatedAt: now, UpdatedAt: now}
	if ack {
		after := before
		after.RecordPresent, after.RecordIdentity, after.RecordSHA256 = false, "", ""
		record.After, record.AcknowledgedAt = &after, &now
	}
	if err := record.validate(pair, bundle, ssl, state.platform); err != nil {
		t.Fatal("fixture receipt", err)
	}
	return record
}

func TestUninstallHistoricalTrustReportRequiresExactCommittedAcknowledgement(t *testing.T) {
	platform, _, _ := ownedLaterServiceFixture(t, true, true)
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	pair, _, err := readInitialPublication(state.directory, platform)
	if err != nil {
		t.Fatal(err)
	}
	_, bundle, _, err := nativeAnchorSelection(state.directory, platform, pair)
	if err != nil {
		t.Fatal(err)
	}
	edges := []uint64{bundle.Generation, bundle.Source.Runtime.TLS.AnchorGeneration}
	check := func(want int) {
		t.Helper()
		tree := maintenanceFixtureTree(t, platform.HomeDir)
		items, err := uninstallHistoricalTrustReview(state)
		if err != nil || len(items) != want {
			t.Fatal("historical review", items, err)
		}
		seen := map[string]bool{}
		for _, item := range items {
			if item.Kind != ResourceTrust || item.State != historicalTrustRemovalUnconfirmed || item.Fingerprint == "" || item.Path == pair.Runtime.TLS.CA || item.HistoricalGeneration == 0 || seen[item.Fingerprint] {
				t.Fatal("unproved/duplicate/active report", item)
			}
			seen[item.Fingerprint] = true
		}
		assertMaintenanceFixtureTree(t, platform.HomeDir, tree)
	}
	check(2)
	for _, phase := range []EffectPhase{EffectIntent, EffectUnknown, EffectNotApplied, EffectConflict, EffectCommitted} {
		t.Run(string(phase), func(t *testing.T) {
			record := historicalReportFixtureRecord(t, state, pair, edges[0], phase, phase == EffectCommitted)
			raw, _ := json.Marshal(record)
			writeFixture(t, path.Join(pair.Runtime.StateDir, historicalAnchorTrustRemovalName(edges[0])), raw)
			want := 2
			if phase == EffectCommitted {
				want = 1
			}
			check(want)
		})
	}
	// An ACK saved before the final phase still requires classification.
	record := historicalReportFixtureRecord(t, state, pair, edges[0], EffectIntent, true)
	raw, _ := json.Marshal(record)
	writeFixture(t, path.Join(pair.Runtime.StateDir, historicalAnchorTrustRemovalName(edges[0])), raw)
	check(2)
	for _, edge := range edges {
		record := historicalReportFixtureRecord(t, state, pair, edge, EffectCommitted, true)
		raw, _ := json.Marshal(record)
		writeFixture(t, path.Join(pair.Runtime.StateDir, historicalAnchorTrustRemovalName(edge)), raw)
	}
	check(0)
	for _, damage := range []string{"missing-ack", "active-target", "wrong-selection", "invalid-json"} {
		t.Run(damage, func(t *testing.T) {
			record := historicalReportFixtureRecord(t, state, pair, edges[0], EffectCommitted, true)
			switch damage {
			case "missing-ack":
				record.After, record.AcknowledgedAt = nil, nil
			case "active-target":
				record.Consent.Target.Certificate.Path = pair.Runtime.TLS.CA
			case "wrong-selection":
				record.Selection.Identity += "-changed"
			}
			raw, _ := json.Marshal(record)
			if damage == "invalid-json" {
				raw = []byte("{")
			}
			writeFixture(t, path.Join(pair.Runtime.StateDir, historicalAnchorTrustRemovalName(edges[0])), raw)
			tree := maintenanceFixtureTree(t, platform.HomeDir)
			if _, err := uninstallHistoricalTrustReview(state); !errors.Is(err, ErrResourceReceipt) {
				t.Fatal("corrupt history accepted", err)
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, tree)
		})
	}
	if err := os.Remove(path.Join(pair.Runtime.StateDir, historicalAnchorTrustRemovalName(edges[0]))); err != nil {
		t.Fatal(err)
	}
	check(1)
}

func TestUninstallHistoricalTrustReportInitialRootHasNoInventedHistory(t *testing.T) {
	platform, _, _ := ownedInitialServiceFixture(t, false)
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	tree := maintenanceFixtureTree(t, platform.HomeDir)
	items, err := uninstallHistoricalTrustReview(state)
	if err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, tree)
}

func TestHistoricalTrustReviewNeverTurnsEraseIntoFullUninstall(t *testing.T) {
	for _, retained := range []bool{false, true} {
		response := SetupMaintenanceResponse{Complete: true, RecoveryRetained: retained,
			Retained: []SetupMaintenanceItem{{Kind: ResourceTrust, State: historicalTrustRemovalUnconfirmed}}}
		result, err := finishUninstallHistoricalTrustReport(response)
		if !errors.Is(err, ErrResourceReceipt) || result.Complete || result.RecoveryRetained != retained || result.Stage != "historical-trust-review-required" {
			t.Fatal(result, err)
		}
	}
}
