//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path"
	"sync/atomic"
	"testing"
	"time"
)

func ownedLaterServiceFixture(t *testing.T, renew bool, serviceHistory ...bool) (Platform, Snapshot, anchorServiceBoundary) {
	t.Helper()
	initial := time.Now().UTC().AddDate(-2, 0, 0).Add(-2 * time.Minute)
	if renew {
		initial = initial.Add(-26 * 24 * time.Hour)
	}
	state, _, selection, preview, sha, _, _ := laterAnchorSelectionFixtureAt(t, initial, serviceHistory...)
	result, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, selection, anchorSelectionChoice(preview, sha))
	if err != nil {
		t.Fatal("later selected root", err)
	}
	if renew {
		leaf, err := NewPrivateTLSLeafStore(state)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := leaf.Renew(time.Now().UTC(), nil); err != nil {
			t.Fatal("later-root renewal", err)
		}
		result.Snapshot, err = state.Load()
		if err != nil {
			t.Fatal(err)
		}
	}
	boundary := anchorServiceBoundary{launchd: &firstStartLaunchdFixture{}, run: selection.native.observer.run}
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("unlock")
	}
	return platform, result.Snapshot, boundary
}

func TestOwnedSelectedAnchorServiceStartsLaterRootAndRenewedLeafWithCurrentTLS(t *testing.T) {
	for _, renew := range []bool{false, true} {
		t.Run(map[bool]string{false: "later-root", true: "renewed-leaf"}[renew], func(t *testing.T) {
			platform, selected, boundary := ownedLaterServiceFixture(t, renew)
			var requests atomic.Int32
			launchd := boundary.launchd.(*firstStartLaunchdFixture)
			launchd.start = anchorStartLocalRelay(t, platform, selected.Runtime, &requests)
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			session, preview, sha, err := beginOwnedSelectedAnchorService(context.Background(), platform, func() time.Time { return time.Now().UTC() }, nil, boundary)
			if err != nil || preview.Generation != selected.Runtime.Generation {
				t.Fatal("fresh current-scope preview", err)
			}
			defer session.Close()
			assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
			result, err := StartApprovedSelectedAnchorService(context.Background(), session, anchorStartChoice(preview, sha))
			if err != nil || !result.ServiceReady || !result.StartCommitted || !result.ListenerConsumed || launchd.bootstraps != 1 || requests.Load() == 0 {
				t.Fatal("later-root owner HTTPS start", err)
			}
			state, err := OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			record, _, err := readAnchorListener(state)
			if err != nil || record.Runtime == nil || *record.Runtime != selected.Runtime || record.Listener.Phase != EffectCommitted {
				t.Fatal("fresh protected receipt", err)
			}
			if _, err := state.directory.Read(ownedAnchorListenerName(selected.Runtime)); err != nil {
				t.Fatal(err)
			}
			pair, _, pairErr := readInitialPublication(state.directory, platform)
			names, namesErr := ownedTLSRecoveryNames(state, pair)
			if pairErr != nil || namesErr != nil || !names[ownedAnchorListenerName(selected.Runtime)] {
				t.Fatal("general receipt missing from recovery", pairErr, namesErr)
			}
			if state.Close() != nil {
				t.Fatal("close")
			}
			if _, _, _, err := beginOwnedSelectedAnchorService(context.Background(), platform, func() time.Time { return time.Now().UTC() }, nil, boundary); err == nil {
				t.Fatal("same attempt replayed")
			}
			state, err = OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			config, installation := selected.Runtime, selected.Installation
			config.Generation++
			installation.Generation = config.Generation
			installation.UpdatedAt = time.Now().UTC()
			raw, _ := json.Marshal(config)
			installation.RuntimeSHA256 = contentDigest(raw)
			advanced, advanceErr := state.PublishJournalled(selected, config, installation, installation.UpdatedAt)
			if advanceErr != nil {
				t.Fatal("later metadata", advanceErr)
			}
			if state.Close() != nil {
				t.Fatal("close")
			}
			if listener, err := ReceiveManagedListener(context.Background(), platform, nil, advanced.Runtime); err != nil || listener != nil {
				t.Fatal("later metadata replayed handoff", err)
			}
			fresh, public, digest, err := beginOwnedSelectedAnchorService(context.Background(), platform, func() time.Time { return time.Now().UTC() }, nil, boundary)
			if err != nil {
				t.Fatal("new generation preview", err)
			}
			unchanged := maintenanceFixtureTree(t, platform.HomeDir)
			if _, err := StartApprovedSelectedAnchorService(context.Background(), fresh, anchorStartChoice(public, digest)); err == nil || launchd.bootstraps != 1 {
				t.Fatal("loaded job bootstrapped again", err)
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, unchanged)
			listener, err := net.Listen("tcp4", selected.Runtime.Listen)
			if listener != nil {
				listener.Close()
			}
			if err == nil {
				t.Fatal("relay lost endpoint")
			}
		})
	}
}

func TestOwnedSelectedAnchorServiceLostBootstrapReceiptIsClassificationOnly(t *testing.T) {
	platform, selected, boundary := ownedLaterServiceFixture(t, true)
	var requests atomic.Int32
	launchd := boundary.launchd.(*firstStartLaunchdFixture)
	start := anchorStartLocalRelay(t, platform, selected.Runtime, &requests)
	launchd.start = func(ctx context.Context) (int, error) {
		pid, err := start(ctx)
		if err != nil {
			return pid, err
		}
		return pid, errors.New("fixture lost bootstrap acknowledgment")
	}
	session, preview, sha, err := beginOwnedSelectedAnchorService(context.Background(), platform, func() time.Time { return time.Now().UTC() }, nil, boundary)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	result, err := StartApprovedSelectedAnchorService(context.Background(), session, anchorStartChoice(preview, sha))
	if err == nil || result.StartCommitted || launchd.bootstraps != 1 {
		t.Fatal("lost reply reported ready", err)
	}
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	if _, _, _, err := beginOwnedSelectedAnchorService(context.Background(), platform, func() time.Time { return time.Now().UTC() }, nil, boundary); err == nil {
		t.Fatal("unknown start replayed")
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	classification, public, digest, err := beginRecordedServiceOutcome(context.Background(), platform, session.native.id, func() time.Time { return time.Now().UTC() }, nil, launchd, nil)
	if err != nil || public.Outcome != EffectCommitted {
		t.Fatal("fresh actual-owner classification", err)
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	decision, err := ClassifyApprovedRecordedServiceOutcome(context.Background(), classification, maintenanceChildChoice(public.PlanID, digest))
	if err != nil || decision.Phase != EffectCommitted || launchd.bootstraps != 1 {
		t.Fatal("classification replayed bootstrap", err)
	}
}

func TestOwnedSelectedAnchorServiceCancelsBeforeEffectAndRejectsEditedChoice(t *testing.T) {
	platform, selected, boundary := ownedLaterServiceFixture(t, true)
	for _, mode := range []string{"cancel", "wrong-fingerprint", "wrong-digest"} {
		t.Run(mode, func(t *testing.T) {
			session, preview, sha, err := beginOwnedSelectedAnchorService(context.Background(), platform, func() time.Time { return time.Now().UTC() }, nil, boundary)
			if err != nil {
				t.Fatal(err)
			}
			choice := anchorStartChoice(preview, sha)
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveStart = "cancel", false
			case "wrong-fingerprint":
				choice.Fingerprint = sha
			case "wrong-digest":
				choice.PreviewSHA256 = preview.Fingerprint
			}
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			result, err := StartApprovedSelectedAnchorService(context.Background(), session, choice)
			if mode == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("tampered decision accepted")
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
			if boundary.launchd.(*firstStartLaunchdFixture).bootstraps != 0 {
				t.Fatal("cancel bootstrapped")
			}
		})
	}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	_, err = state.directory.Read(ownedAnchorListenerName(selected.Runtime))
	if err == nil {
		t.Fatal("cancel wrote listener")
	}
	raw, _ := json.Marshal(selected.Runtime)
	if len(raw) == 0 || path.Base(selected.Runtime.TLS.CA) != "ca.pem" {
		t.Fatal("fixture")
	}
}
