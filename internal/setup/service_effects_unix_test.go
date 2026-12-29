//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

const serviceFixtureID = "effect-v1.123456789abcdef0123456789abcdef1"

func serviceEffectID(suffix string) string {
	return serviceFixtureID[:len(serviceFixtureID)-1] + suffix
}

func serviceEffectFixture(t *testing.T) (Platform, Snapshot, *LocalLaunchAgentFiles, *PrivateServiceEffectJournal, func() time.Time) {
	t.Helper()
	platform := statePlatform(t)
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := state.InitializeJournalled(stateRuntime(platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	if err = state.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(platform.HomeDir, "Library"), 0o700); err != nil {
		t.Fatal(err)
	}
	files, err := NewLocalLaunchAgentFiles(snapshot.Runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := NewPrivateServiceEffectJournal(platform, nil, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	return platform, snapshot, files, journal, func() time.Time { now = now.Add(time.Second); return now }
}

func recordServiceFixtureOwnership(t *testing.T, platform Platform, snapshot Snapshot, file LaunchAgentFile, now time.Time) (Snapshot, *PrivateServiceEffectJournal) {
	t.Helper()
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	runtime, installation := snapshot.Runtime, snapshot.Installation
	runtime.Generation++
	installation.Generation = runtime.Generation
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256, installation.UpdatedAt = contentDigest(raw), now
	installation.Resources = append(append([]OwnedResource(nil), installation.Resources...), OwnedResource{Kind: ResourceService, Stamp: ResourceStamp{Path: file.Agent.Path, Identity: file.Proof.Identity, SHA256: file.Proof.SHA256}})
	after, err := state.PublishJournalled(snapshot, runtime, installation, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = state.Close(); err != nil {
		t.Fatal(err)
	}
	journal, err := NewPrivateServiceEffectJournal(platform, nil, after)
	if err != nil {
		t.Fatal(err)
	}
	return after, journal
}

func installedServiceEffectFixture(t *testing.T) (Platform, Snapshot, *LocalLaunchAgentFiles, *PrivateServiceEffectJournal, func() time.Time) {
	t.Helper()
	platform, snapshot, files, journal, clock := serviceEffectFixture(t)
	if err := files.PrepareDirectory(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	publication, err := InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, journal, serviceFixtureID, clock)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, journal = recordServiceFixtureOwnership(t, platform, snapshot, publication.File, clock())
	return platform, snapshot, files, journal, clock
}

type faultServiceJournal struct {
	ServiceEffectJournalAccess
	calls, fail int
	lose        bool
	hook        func(FileEffectJournal)
}

func (journal *faultServiceJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	journal.calls++
	if journal.hook != nil {
		journal.hook(next)
	}
	if journal.calls == journal.fail && !journal.lose {
		return FileEffectJournalSnapshot{}, ErrStateDurability
	}
	after, err := journal.ServiceEffectJournalAccess.Publish(before, next)
	if err == nil && journal.calls == journal.fail && journal.lose {
		return FileEffectJournalSnapshot{}, ErrStateDurability
	}
	return after, err
}

func TestJournalledServiceDirectorySharedNoopPrivateReceiptsAndLostCommit(t *testing.T) {
	for _, mode := range []string{"normal", "intent failure", "commit failure", "lost commit", "shared"} {
		t.Run(mode, func(t *testing.T) {
			platform, snapshot, files, journal, clock := serviceEffectFixture(t)
			fault := &faultServiceJournal{ServiceEffectJournalAccess: journal}
			if mode == "intent failure" {
				fault.fail = 1
			}
			if mode == "commit failure" {
				fault.fail = 2
			}
			if mode == "lost commit" {
				fault.fail = 2
				fault.lose = true
			}
			if mode == "shared" {
				if err := os.Mkdir(filepath.Join(platform.HomeDir, "Library/LaunchAgents"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			publication, err := PrepareJournalledLaunchAgentDirectory(context.Background(), snapshot, platform, files, fault, serviceFixtureID, clock)
			if (mode == "normal" || mode == "shared") != (err == nil) {
				t.Fatal(mode, err)
			}
			proof, readErr := files.ReadDirectory()
			if readErr != nil {
				t.Fatal(readErr)
			}
			if mode == "intent failure" && proof.Exists {
				t.Fatal("mkdir before durable intent")
			}
			if mode == "shared" {
				if proof.Mode != 0o755 || publication.Journal != nil || fault.calls != 0 {
					t.Fatal("shared directory adopted or changed")
				}
				if _, err := journal.Load(); !errors.Is(err, ErrStateMissing) {
					t.Fatal(err)
				}
				return
			}
			if mode == "intent failure" {
				return
			}
			loaded, err := journal.Load()
			if err != nil {
				t.Fatal(err)
			}
			beforeProof := proof
			_, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, nil, nil, journal, serviceFixtureID, clock())
			want := EffectCommitted
			if mode == "commit failure" {
				want = EffectUnknown
			}
			if err != nil || decision.Phase != want {
				t.Fatal(decision, err)
			}
			if mode == "normal" && loaded.Journal.Services[0].AfterDirectory == nil {
				t.Fatal("directory receipt missing")
			}
			if mode == "commit failure" {
				if _, err := InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, journal, serviceEffectID("2"), clock); !errors.Is(err, ErrServiceOutcome) {
					t.Fatal("unknown directory bypassed", err)
				}
			}
			current, _ := files.ReadDirectory()
			if current != beforeProof {
				t.Fatal("reconciliation mutated directory")
			}
		})
	}
}

func TestJournalledServiceFileCheckpointsAndNoBlindReplay(t *testing.T) {
	for _, mode := range []string{"normal", "intent failure", "prepared failure", "commit failure", "lost prepared", "lost commit"} {
		t.Run(mode, func(t *testing.T) {
			platform, snapshot, files, journal, clock := serviceEffectFixture(t)
			if err := files.PrepareDirectory(func() error { return nil }); err != nil {
				t.Fatal(err)
			}
			fault := &faultServiceJournal{ServiceEffectJournalAccess: journal}
			switch mode {
			case "intent failure":
				fault.fail = 1
			case "prepared failure":
				fault.fail = 2
			case "commit failure":
				fault.fail = 3
			case "lost prepared":
				fault.fail = 2
				fault.lose = true
			case "lost commit":
				fault.fail = 3
				fault.lose = true
			}
			publication, err := InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, fault, serviceFixtureID, clock)
			if (mode == "normal") != (err == nil) {
				t.Fatal(mode, err)
			}
			agent, _ := ManagedLaunchAgent(snapshot.Runtime, platform)
			file, err := files.Read(agent)
			if err != nil {
				t.Fatal(err)
			}
			published := mode == "normal" || mode == "commit failure" || mode == "lost commit"
			if file.Proof.Exists != published {
				t.Fatal("effect crossed failed checkpoint")
			}
			if mode == "intent failure" {
				return
			}
			if mode != "normal" && mode != "lost commit" {
				if _, err := InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, journal, serviceFixtureID, clock); !errors.Is(err, ErrServiceOutcome) {
					t.Fatal("pending effect replayed", err)
				}
			}
			_, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, nil, nil, journal, serviceFixtureID, clock())
			want := EffectNotApplied
			if published {
				want = EffectCommitted
			}
			if err != nil || decision.Phase != want {
				t.Fatal(decision, err)
			}
			if publication.Journal != nil && publication.Journal.Journal.Services[0].Prepared != nil {
				if err := CleanupReconciledLaunchAgentPreparation(files, journal, serviceFixtureID); err != nil {
					t.Fatal(err)
				}
			}
			after, _ := files.Read(agent)
			if !reflect.DeepEqual(file, after) {
				t.Fatal("recovery rewrote target")
			}
			if !published {
				if _, err := InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, journal, serviceFixtureID, clock); err == nil {
					t.Fatal("old effect ID repurposed")
				}
				fresh := serviceEffectID("2")
				if _, err := InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, journal, fresh, clock); err != nil {
					t.Fatal("fresh scoped retry", err)
				}
			}
		})
	}
}

func TestJournalledServiceStartReleasesLockProvesPIDAndHealthyNoop(t *testing.T) {
	platform, snapshot, files, journal, clock := installedServiceEffectFixture(t)
	launchd := &fakeLaunchd{}
	verifier := &fakeServiceIdentity{value: RelayIdentity{InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation, Origin: snapshot.Runtime.Origin, ProcessID: 777}}
	verifier.hook = func() {
		state, err := OpenPrivateState(platform, nil, false)
		if err != nil {
			t.Fatal("write-phase lock held during TLS", err)
		}
		if _, err = state.Load(); err != nil {
			t.Fatal(err)
		}
		if err = state.Close(); err != nil {
			t.Fatal(err)
		}
	}
	startID := serviceEffectID("3")
	launchd.bootstrapHook = func() {
		if _, err := StartJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, journal, serviceEffectID("4"), clock); !errors.Is(err, ErrServiceOutcome) {
			t.Fatal("second master bypassed intent", err)
		}
	}
	started, err := StartJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, journal, startID, clock)
	if err != nil || !started.Status.Ready || launchd.bootstraps != 1 || started.Journal.Journal.Services[1].AfterService == nil {
		t.Fatal("start proof", err)
	}
	stamp := started.Journal.Stamp
	for _, id := range []string{startID, serviceEffectID("5")} {
		noop, err := StartJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, journal, id, clock)
		if err != nil || !noop.Status.Ready || noop.Journal.Stamp != stamp || launchd.bootstraps != 1 {
			t.Fatal("healthy relay restarted or re-journalled", err)
		}
	}
	loaded, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, launchd, verifier, journal, startID, clock())
	if err != nil || decision.Phase != EffectCommitted || loaded.Stamp != stamp {
		t.Fatal("healthy reconcile rewrote receipt", err)
	}
}

func TestJournalledServiceStartLostReceiptRequiresFreshNativeTLSProof(t *testing.T) {
	for _, mode := range []string{"intent failure", "commit failure", "lost commit", "lost bootstrap", "foreign PID", "absent", "failed job"} {
		t.Run(mode, func(t *testing.T) {
			platform, snapshot, files, journal, clock := installedServiceEffectFixture(t)
			launchd := &fakeLaunchd{}
			verifier := &fakeServiceIdentity{value: RelayIdentity{InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation, Origin: snapshot.Runtime.Origin, ProcessID: 777}}
			fault := &faultServiceJournal{ServiceEffectJournalAccess: journal}
			if mode == "intent failure" {
				fault.fail = 1
			} else if mode == "lost bootstrap" {
				launchd.failBootstrap = true
			} else {
				fault.fail = 2
				fault.lose = mode == "lost commit"
			}
			id := serviceEffectID("3")
			if _, err := StartJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, fault, id, clock); err == nil {
				t.Fatal("missing receipt ignored")
			}
			if mode == "intent failure" {
				if launchd.bootstraps != 0 {
					t.Fatal("bootstrap before intent")
				}
				return
			}
			if launchd.bootstraps != 1 {
				t.Fatal("bootstrap repeated")
			}
			if mode != "lost commit" {
				if _, err := StartJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, journal, id, clock); !errors.Is(err, ErrServiceOutcome) {
					t.Fatal("healthy but pending effect bypassed", err)
				}
			}
			switch mode {
			case "foreign PID":
				verifier.value.ProcessID = 888
			case "absent":
				launchd.observation = ServiceObservation{}
			case "failed job":
				launchd.observation = ServiceObservation{Loaded: true, LastExitStatus: 1}
			}
			_, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, launchd, verifier, journal, id, clock())
			want := EffectCommitted
			switch mode {
			case "foreign PID", "failed job":
				want = EffectUnknown
			case "absent":
				want = EffectNotApplied
			}
			if err != nil || decision.Phase != want || decision.RetrySafe || launchd.bootstraps != 1 {
				t.Fatal(decision, err)
			}
		})
	}
}

func TestJournalledClientAndServiceUpdatesRetainEachOthersTypedHistory(t *testing.T) {
	platform, snapshot, agentFiles, serviceJournal, clock := installedServiceEffectFixture(t)
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(platform.HomeDir, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := ClientTarget{Client: ClientCodex, Path: filepath.Join(platform.HomeDir, ".codex/config.toml")}
	clientFiles, err := NewLocalClientFiles(platform.UserID, []ClientTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	clientBefore, err := clientFiles.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	edit, err := EditCodex(clientBefore.Data, snapshot.Runtime, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		t.Fatal(err)
	}
	publication, err := ApplyJournalledClientEdit(clientFiles, backups, store, snapshot.Runtime, clientBefore, edit, serviceEffectID("9"), clock)
	if err != nil || !reflect.DeepEqual(publication.Journal.Journal.Services, before.Journal.Services) {
		t.Fatal("client clobbered service history", err)
	}
	clientEffects := publication.Journal.Journal.Effects
	if err = state.Close(); err != nil {
		t.Fatal(err)
	}
	launchd := &fakeLaunchd{}
	verifier := &fakeServiceIdentity{value: RelayIdentity{InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation, Origin: snapshot.Runtime.Origin, ProcessID: 777}}
	started, err := StartJournalledLaunchAgent(context.Background(), snapshot, platform, agentFiles, launchd, verifier, serviceJournal, serviceEffectID("3"), clock)
	if err != nil || !reflect.DeepEqual(started.Journal.Journal.Effects, clientEffects) {
		t.Fatal("service clobbered client history", err)
	}
}
