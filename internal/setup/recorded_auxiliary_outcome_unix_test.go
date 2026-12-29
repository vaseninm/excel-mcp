//go:build darwin || linux

package setup

import (
	"context"
	"os"
	"path"
	"testing"
	"time"
)

func TestPublicAuxiliaryDirectoryClassificationPreservesUnknownMkdirWithoutReplay(t *testing.T) {
	for _, operation := range []string{"classify-client-directory", "classify-wef-directory"} {
		for _, present := range []bool{false, true} {
			t.Run(operation+map[bool]string{false: "/absent", true: "/lost-ack"}[present], func(t *testing.T) {
				platform := statePlatform(t)
				state, err := OpenPrivateState(platform, nil, true)
				if err != nil {
					t.Fatal(err)
				}
				before, err := state.InitializeJournalled(stateRuntime(platform), testNow())
				if err != nil {
					t.Fatal(err)
				}
				store, _ := NewPrivateFileEffectJournal(state)
				id := serviceFixtureID
				now := testNow()
				var directory string
				journal := FileEffectJournal{Version: ModelVersion, InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, Sequence: 1, UpdatedAt: now, Effects: []FileEffect{}}
				if operation == "classify-client-directory" {
					target := ClientTarget{Client: ClientCodex, Path: path.Join(platform.HomeDir, ".codex/config.toml")}
					directory = path.Dir(target.Path)
					files, _ := NewLocalClientFiles(platform.UserID, []ClientTarget{target})
					parent, _, err := files.readClientDirectory(target, directory)
					if err != nil {
						t.Fatal(err)
					}
					journal.Directories = []ClientDirectoryEffect{{ID: id, Generation: before.Runtime.Generation, RuntimeSHA256: before.Installation.RuntimeSHA256, Client: target.Client, ConfigPath: target.Path, Path: directory, Parent: parent, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}}
				} else {
					files, _ := NewLocalManifestFiles(before.Runtime, platform)
					directory = path.Dir(files.Target().Path)
					if os.MkdirAll(path.Dir(directory), 0700) != nil {
						t.Fatal("Office fixture parents")
					}
					parent, _, err := files.readDirectoryEvidence()
					if err != nil {
						t.Fatal(err)
					}
					journal.ManifestDirectories = []ManifestDirectoryEffect{{ID: id, InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, RuntimeSHA256: before.Installation.RuntimeSHA256, Origin: before.Runtime.Origin, Path: directory, Parent: parent, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}}
				}
				if _, err := store.Publish(nil, journal); err != nil {
					t.Fatal(err)
				}
				if present && os.Mkdir(directory, 0700) != nil {
					t.Fatal("unacknowledged mkdir")
				}
				state.Close()
				env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return now.Add(time.Minute) }}}
				request := SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: operation, EffectID: id}}
				prior := maintenanceFixtureTree(t, platform.HomeDir)
				session, preview, err := BeginSetupMaintenance(context.Background(), env, request, "repair")
				if err != nil {
					t.Fatal("directory classifier preview", err)
				}
				defer session.Close()
				assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
				result, err := session.ApplyResource(context.Background(), resourceEffectChoice(preview))
				wanted := EffectNotApplied
				if present {
					wanted = EffectUnknown
				}
				if err != nil || result.Complete || result.ResourceOutcome.Outcome != wanted || result.ResourceOutcome.DirectoryCommitted || result.ResourceOutcome.EffectPending != present {
					t.Fatal("unknown mkdir adopted/replayed", err)
				}
				info, err := os.Stat(directory)
				if present && (err != nil || !os.SameFile(info, prior[directory].info)) || !present && !os.IsNotExist(err) {
					t.Fatal("classifier changed directory")
				}
			})
		}
	}
}

func TestPublicAuxiliaryTrustClassificationDoesNotInventLostNativeReceipt(t *testing.T) {
	environment, approval, lease := firstPreparationAt(t, testNow())
	prepared, err := PrepareApprovedFirstInstallation(context.Background(), environment, approval, lease)
	lease.Close()
	if err != nil {
		t.Fatal(err)
	}
	platform, before, clock := environment.Platform, prepared.Snapshot, environment.Clock
	journal, err := NewPrivateTrustEffectJournal(platform, nil, before, prepared.TrustTarget)
	if err != nil {
		t.Fatal(err)
	}
	adapter := &fixtureTrustAdapter{target: prepared.TrustTarget}
	consent := TrustConsent{Target: prepared.TrustTarget, ApprovedAt: clock()}
	if _, err := ApplyJournalledSSLTrust(context.Background(), before, platform, adapter, &faultTrustJournal{TrustEffectJournalAccess: journal, fail: 2}, consent, trustFixtureID, clock); err == nil {
		t.Fatal("fixture commit did not fail")
	}
	observation := macTrustedObservation(consent.Target)
	observation.Proof = adapter.proof
	observation.Proof.NarrowSSL = false
	observer := &macTrustFixture{current: observation}
	boundary := maintenanceBoundary{ssl: func(*PrivateState, Snapshot, TrustTarget) (UninstallSSLTrustObserver, error) { return observer, nil }}
	env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: clock}}
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "classify-trust", EffectID: trustFixtureID}}, "repair", boundary)
	if err != nil {
		t.Fatal("trust classifier", err)
	}
	defer session.Close()
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	result, err := session.ApplyResource(context.Background(), resourceEffectChoice(preview))
	if err != nil || result.ResourceOutcome.Outcome != EffectUnknown || result.ResourceOutcome.TrustCommitted || !result.ResourceOutcome.EffectPending || adapter.writes != 1 || observer.writes != 0 {
		t.Fatal("lost native ACK adopted/replayed", err)
	}
}
