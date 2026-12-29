//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"testing"
	"time"
)

func TestMaintenanceBUG2SelectedSSLObserverRejectsSubstitutedLineageBeforeNativeCall(t *testing.T) {
	platform, before, _ := ownedLaterServiceFixture(t, true, true)
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	pair, _, err := readInitialPublication(state.directory, platform)
	if err != nil {
		t.Fatal(err)
	}
	_, bundle, ssl, err := nativeAnchorSelection(state.directory, platform, pair)
	if err != nil {
		t.Fatal(err)
	}
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	productionObserver, err := (&setupMaintenanceState{}).sslObserver(state, before)
	local, ok := productionObserver.(*LocalMacSSLTrustNative)
	if err != nil || !ok || local.target != ssl.Effect.Target || !local.removalEnabled {
		t.Fatal("fixed production SSL factory lost selected target", err)
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	nativeCalls := 0
	native := &setupMaintenanceState{boundary: maintenanceBoundary{ssl: func(_ *PrivateState, _ Snapshot, target TrustTarget) (UninstallSSLTrustObserver, error) {
		nativeCalls++
		if target != ssl.Effect.Target {
			t.Fatal("selected target changed")
		}
		return &macTrustFixture{}, nil
	}}}
	if _, err := native.sslObserver(state, before); err != nil || nativeCalls != 1 {
		t.Fatal("valid current lineage refused", err)
	}
	for _, name := range []string{
		anchorBundleReceiptName(bundle, "selection"),
		anchorBundleReceiptName(bundle, "ssl-trust"),
		tlsAnchorSelectionFile,
		tlsAnchorSSLTrustFile,
	} {
		t.Run(name, func(t *testing.T) {
			target := path.Join(before.Runtime.StateDir, name)
			repairReplaceFixture(t, target) // Identical bytes are not the recorded inode.
			t.Cleanup(func() {
				if err := os.Remove(target); err != nil {
					t.Fatal("fixture substitute cleanup", err)
				}
				if err := os.Rename(target+"-retained-fixture", target); err != nil {
					t.Fatal("fixture original restore", err)
				}
			})
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			calls := nativeCalls
			if observer, err := native.sslObserver(state, before); observer != nil || err == nil || nativeCalls != calls {
				t.Fatal("substituted lineage reached native SSL observer", err)
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
		})
	}
	t.Run("stale-snapshot", func(t *testing.T) {
		stale := before
		stale.Runtime.Generation++
		calls := nativeCalls
		prior := maintenanceFixtureTree(t, platform.HomeDir)
		if observer, err := native.sslObserver(state, stale); observer != nil || err == nil || nativeCalls != calls {
			t.Fatal("stale snapshot reached native SSL observer", err)
		}
		assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	})
}

func TestMaintenanceBUG2UninstallUsesCurrentSelectedRootAfterSecondReplacementAndRenewal(t *testing.T) {
	for _, erase := range []bool{false, true} {
		t.Run(map[bool]string{false: "retain", true: "explicit-erase"}[erase], func(t *testing.T) {
			platform, before, _ := ownedLaterServiceFixture(t, true, true)
			state, err := OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			pair, _, err := readInitialPublication(state.directory, platform)
			if err != nil {
				t.Fatal(err)
			}
			installed, err := selectedAnchorTrustInstallLocked(state, pair)
			if err != nil {
				t.Fatal(err)
			}
			observation := macTrustedObservation(installed.Target)
			observation.Proof = *installed.After
			observation.Proof.NarrowSSL = false
			writer := &sslRemovalWriterFixture{macTrustFixture: &macTrustFixture{current: observation}, t: t}
			state.Close()
			agent, _ := ManagedLaunchAgent(before.Runtime, platform)
			service := &uninstallFilesServiceFixture{agent: agent}
			boundary := maintenanceBoundary{service: func(Platform, Snapshot) (LaunchdStopAdapter, error) { return maintenanceStoppedService{service}, nil },
				ssl: func(_ *PrivateState, _ Snapshot, target TrustTarget) (UninstallSSLTrustObserver, error) {
					if target != installed.Target {
						t.Fatal("BUG2: uninstall selected stale initial target")
					}
					return writer, nil
				}}
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return time.Now().UTC() }}}
			keyringPath := path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json")
			original, err := os.ReadFile(keyringPath)
			if err != nil {
				t.Fatal(err)
			}
			foreign := path.Join(platform.HomeDir, "Library/Containers/com.microsoft.Excel/Data/Library/Caches/retained-foreign-cache")
			if os.MkdirAll(path.Dir(foreign), 0700) != nil {
				t.Fatal("foreign fixture")
			}
			writeFixture(t, foreign, []byte("unrelated Office cache"))
			request := SetupMaintenanceRequest{Version: ModelVersion}
			if erase {
				request.RecoveryPolicy = "request-erase"
				writeFixture(t, path.Join(before.Runtime.StateDir, "serve.lock"), nil)
			}
			session, preview, err := beginSetupMaintenance(context.Background(), env, request, "uninstall", boundary)
			if err != nil {
				t.Fatal("lineage uninstall preview", err)
			}
			defer session.Close()
			assertMaintenanceResponseWire(t, preview)
			sslCalls, eraseCalls := 0, 0
			result, err := session.ApplyWithRecovery(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256),
				func(_ context.Context, p SSLTrustRemovalPreview, sha string) (SSLTrustRemovalChoice, error) {
					sslCalls++
					if p.Fingerprint != installed.Target.Fingerprint {
						t.Fatal("wrong exact SSL consent")
					}
					return trustRemovalChoice(p, sha), nil
				}, func(_ context.Context, p RecoveryErasePreview, sha string) (RecoveryEraseChoice, error) {
					eraseCalls++
					return recoveryEraseChoice(p, sha), nil
				})
			assertMaintenanceResponseWire(t, result)
			if !errors.Is(err, ErrResourceReceipt) || result.Complete || result.ErrorCode != "HISTORICAL_TRUST_REMOVAL_UNCONFIRMED" || len(result.Retained) != 2 || result.RecoveryRetained == erase || sslCalls != 1 || writer.writes != 1 || erase && (eraseCalls != 1 || result.RecoveryEraseResult == nil || !result.RecoveryEraseResult.Committed) || !erase && eraseCalls != 0 {
				t.Fatal("lineage uninstall outcome", result.Stage, result.ErrorCode, err)
			}
			for _, item := range result.Retained {
				if item.State != historicalTrustRemovalUnconfirmed || item.Fingerprint == "" || item.Path == installed.Target.Certificate.Path || item.HistoricalGeneration == 0 {
					t.Fatal("historical report adopted active/unproved trust")
				}
			}
			retained, err := os.ReadFile(keyringPath)
			if err != nil || erase && len(retained) != 0 || !erase && !bytes.Equal(original, retained) {
				t.Fatal("recovery policy mismatch", err)
			}
			if retained, err := os.ReadFile(foreign); err != nil || string(retained) != "unrelated Office cache" {
				t.Fatal("Office cache changed", err)
			}
			if _, _, err := BeginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "missing-plist"}}, "repair"); err == nil {
				t.Fatal("terminal uninstall reopened")
			}
		})
	}
}
