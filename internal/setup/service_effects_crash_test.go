//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Only controlled fixture files represent launchd here. No launchctl, relay
// process, keychain/trust or real user profile is used by these crash helpers.
type crashServiceJournal struct {
	ServiceEffectJournalAccess
	stage string
}

func persistFixtureServiceJob(t *testing.T, platform Platform, observation ServiceObservation) {
	t.Helper()
	raw, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(platform.HomeDir, "fixture-native-job.json")
	writeFixture(t, name, raw)
	file, err := os.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	parent, err := os.Open(platform.HomeDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Sync(); err != nil {
		t.Fatal(err)
	}
	if err := parent.Close(); err != nil {
		t.Fatal(err)
	}
}

func (journal crashServiceJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	last := next.Services[len(next.Services)-1]
	if last.Phase == EffectCommitted && ((journal.stage == "directory" && last.Action == ServiceDirectory) || (journal.stage == "plist" && last.Action == ServiceFile) || (journal.stage == "verified" && last.Action == ServiceStart) || (journal.stage == "stop-verified" && last.Action == ServiceStop)) {
		os.Exit(95)
	}
	after, err := journal.ServiceEffectJournalAccess.Publish(before, next)
	if err == nil {
		if journal.stage == "prepared" && last.Prepared != nil {
			os.Exit(94)
		}
		if journal.stage == "start-intent" && last.Action == ServiceStart && last.Phase == EffectIntent {
			os.Exit(94)
		}
		if journal.stage == "stop-intent" && last.Action == ServiceStop && last.Phase == EffectIntent {
			os.Exit(94)
		}
	}
	return after, err
}

func TestServiceEffectsCrashHelper(t *testing.T) {
	stage := os.Getenv("EXCEL_SETUP_SERVICE_CRASH")
	if stage == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_SERVICE_UID"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: os.Getenv("EXCEL_SETUP_SERVICE_HOME"), ConfigDir: os.Getenv("EXCEL_SETUP_SERVICE_HOME"), UserID: uid}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err = state.Close(); err != nil {
		t.Fatal(err)
	}
	access, err := NewPrivateServiceEffectJournal(platform, nil, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	journal := crashServiceJournal{access, stage}
	files, err := NewLocalLaunchAgentFiles(snapshot.Runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if loaded, loadErr := access.Load(); loadErr == nil && loaded.Journal.UpdatedAt.After(now) {
		now = loaded.Journal.UpdatedAt
	}
	clock := func() time.Time { now = now.Add(time.Second); return now }
	switch stage {
	case "directory":
		_, err = PrepareJournalledLaunchAgentDirectory(context.Background(), snapshot, platform, files, journal, serviceFixtureID, clock)
	case "prepared", "plist":
		_, err = InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, journal, serviceFixtureID, clock)
	case "stop-intent", "stop-dispatched", "stop-verified":
		launchd := &fakeStopLaunchd{fakeLaunchd: fakeLaunchd{observation: ServiceObservation{Loaded: true, ProcessID: 777}}}
		launchd.stopHook = func() {
			persistFixtureServiceJob(t, platform, launchd.observation)
			if stage == "stop-dispatched" {
				os.Exit(96)
			}
		}
		verifier := &fakeServiceIdentity{value: RelayIdentity{InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation, Origin: snapshot.Runtime.Origin, ProcessID: 777}}
		_, err = StopJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, journal, serviceEffectID("3"), clock)
	default:
		launchd := &fakeLaunchd{}
		launchd.bootstrapHook = func() {
			raw, _ := json.Marshal(launchd.observation)
			name := filepath.Join(platform.HomeDir, "fixture-native-job.json")
			writeFixture(t, name, raw)
			file, err := os.OpenFile(name, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err = file.Sync(); err != nil {
				t.Fatal(err)
			}
			if err = file.Close(); err != nil {
				t.Fatal(err)
			}
			parent, err := os.Open(platform.HomeDir)
			if err != nil {
				t.Fatal(err)
			}
			if err = parent.Sync(); err != nil {
				t.Fatal(err)
			}
			if err = parent.Close(); err != nil {
				t.Fatal(err)
			}
			if stage == "dispatched" {
				os.Exit(96)
			}
		}
		verifier := &fakeServiceIdentity{value: RelayIdentity{InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation, Origin: snapshot.Runtime.Origin, ProcessID: 777}}
		_, err = StartJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, journal, serviceEffectID("3"), clock)
	}
	t.Fatal("fixture did not terminate at checkpoint", err)
}

func TestJournalledServiceRecoversAfterRealWriterExitAtNativeBoundaries(t *testing.T) {
	for _, stage := range []string{"directory", "prepared", "plist", "start-intent", "dispatched", "verified", "stop-intent", "stop-dispatched", "stop-verified"} {
		t.Run(stage, func(t *testing.T) {
			var platform Platform
			var snapshot Snapshot
			var files *LocalLaunchAgentFiles
			var journal *PrivateServiceEffectJournal
			var clock func() time.Time
			start := stage == "start-intent" || stage == "dispatched" || stage == "verified" || strings.HasPrefix(stage, "stop-")
			if start {
				platform, snapshot, files, journal, clock = installedServiceEffectFixture(t)
			} else {
				platform, snapshot, files, journal, clock = serviceEffectFixture(t)
				if stage != "directory" {
					if err := files.PrepareDirectory(func() error { return nil }); err != nil {
						t.Fatal(err)
					}
				}
			}
			keys := map[string][]byte{"auth/fixture-owner.bin": []byte("opaque-existing-owner"), "recovery/fixture-recovery.bin": []byte("opaque-existing-recovery")}
			for relative, data := range keys {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(snapshot.Runtime.StateDir, relative)), 0o700); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, filepath.Join(snapshot.Runtime.StateDir, relative), data)
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			childContext, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			command := exec.CommandContext(childContext, binary, "-test.run=^TestServiceEffectsCrashHelper$")
			command.WaitDelay = 250 * time.Millisecond
			command.Env = []string{"EXCEL_SETUP_SERVICE_CRASH=" + stage, "EXCEL_SETUP_SERVICE_HOME=" + platform.HomeDir, "EXCEL_SETUP_SERVICE_UID=" + strconv.Itoa(platform.UserID), "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			wantExit := 95
			if stage == "prepared" || stage == "start-intent" || stage == "stop-intent" {
				wantExit = 94
			}
			if stage == "dispatched" || stage == "stop-dispatched" {
				wantExit = 96
			}
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != wantExit {
				t.Fatalf("wrong crash boundary: %v %s", err, output)
			}
			// Child has exited: now re-acquire the normal lock and inspect only.
			state, err := OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal("lock survived process exit", err)
			}
			current, err := state.Load()
			if err != nil {
				t.Fatal(err)
			}
			if current.Runtime != snapshot.Runtime || current.RuntimeFile != snapshot.RuntimeFile || current.InstallationFile != snapshot.InstallationFile {
				t.Fatal("crash mutated protected pair")
			}
			if err = state.Close(); err != nil {
				t.Fatal(err)
			}
			journal, err = NewPrivateServiceEffectJournal(platform, nil, current)
			if err != nil {
				t.Fatal(err)
			}
			loaded, err := journal.Load()
			if err != nil {
				t.Fatal(err)
			}
			last := loaded.Journal.Services[len(loaded.Journal.Services)-1]
			if last.Phase != EffectIntent {
				t.Fatal("intent lost")
			}
			launchd := &fakeLaunchd{}
			if stage == "stop-intent" {
				launchd.observation = ServiceObservation{Loaded: true, ProcessID: 777}
			}
			if stage == "dispatched" || stage == "verified" || stage == "stop-dispatched" || stage == "stop-verified" {
				raw, err := os.ReadFile(filepath.Join(platform.HomeDir, "fixture-native-job.json"))
				if err != nil {
					t.Fatal(err)
				}
				if err = json.Unmarshal(raw, &launchd.observation); err != nil {
					t.Fatal(err)
				}
			}
			verifier := &fakeServiceIdentity{value: RelayIdentity{InstallationID: current.Runtime.InstallationID, Generation: current.Runtime.Generation, Origin: current.Runtime.Origin, ProcessID: 777}}
			agent, _ := ManagedLaunchAgent(current.Runtime, platform)
			before, _ := files.Read(agent)
			when := clock()
			if !when.After(loaded.Journal.UpdatedAt) {
				when = loaded.Journal.UpdatedAt.Add(time.Second)
			}
			_, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, launchd, verifier, journal, last.ID, when)
			want := EffectCommitted
			switch stage {
			case "directory":
				want = EffectUnknown
			case "prepared", "start-intent", "stop-intent":
				want = EffectNotApplied
			}
			if err != nil || decision.Phase != want || launchd.bootstraps != 0 {
				t.Fatal("crash reconciliation", decision, err)
			}
			after, _ := files.Read(agent)
			if before.Proof != after.Proof {
				t.Fatal("recovery repeated native publish")
			}
			if stage == "prepared" || stage == "plist" {
				if err := CleanupReconciledLaunchAgentPreparation(files, journal, last.ID); err != nil {
					t.Fatal(err)
				}
				if err := CleanupReconciledLaunchAgentPreparation(files, journal, last.ID); err != nil {
					t.Fatal("cleanup not idempotent", err)
				}
				if _, err := os.Lstat(filepath.Join(filepath.Dir(agent.Path), last.Prepared.Name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("owned stage retained", err)
				}
			}
			for relative, data := range keys {
				got, err := os.ReadFile(filepath.Join(snapshot.Runtime.StateDir, relative))
				if err != nil || string(got) != string(data) {
					t.Fatal("keys changed", err)
				}
			}
		})
	}
}
