//go:build darwin || linux

package setup

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func nextPrivatePair(t *testing.T, before Snapshot, now time.Time) (RuntimeConfig, Installation) {
	t.Helper()
	runtime := before.Runtime
	runtime.Generation++
	installation := before.Installation
	installation.Generation = runtime.Generation
	installation.State = StateWaitingWorkbook
	installation.UpdatedAt = now
	raw, err := json.Marshal(runtime)
	if err != nil {
		t.Fatal(err)
	}
	installation.RuntimeSHA256 = contentDigest(raw)
	return runtime, installation
}

func privatePairFixture(t *testing.T) (Platform, *PrivateState, Snapshot) {
	t.Helper()
	platform := statePlatform(t)
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	first, err := state.InitializeJournalled(stateRuntime(platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"auth", "recovery"} {
		if err := os.Mkdir(filepath.Join(first.Runtime.StateDir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(first.Runtime.StateDir, name, "fixture-retained.json"), []byte(`{"private-fixture":"unchanged"}`))
	}
	writeFixture(t, filepath.Join(first.Runtime.StateDir, "serve.lock"), nil)
	return platform, state, first
}

func TestPrivatePairJournalledUpdateCASStableIdentityAndBoundedHistory(t *testing.T) {
	_, state, before := privatePairFixture(t)
	now := testNow().Add(time.Second)
	runtime, installation := nextPrivatePair(t, before, now)
	if _, err := state.Publish(before, runtime, installation); err != ErrStateConflict {
		t.Fatal("un-journalled managed update accepted", err)
	}
	first, err := state.PublishJournalled(before, runtime, installation, now)
	if err != nil {
		t.Fatal(err)
	}
	if first.Runtime.InstallationID != before.Runtime.InstallationID || first.Runtime.Origin != before.Runtime.Origin || first.Installation.CreatedAt != before.Installation.CreatedAt {
		t.Fatal("update changed identity/endpoint")
	}
	if _, err := state.PublishJournalled(before, runtime, installation, now); err != ErrStateConflict {
		t.Fatal("stale generation accepted", err)
	}
	healthy, err := state.ResumePrivatePublication(now.Add(time.Second))
	if err != nil || first.RuntimeFile != healthy.RuntimeFile || first.InstallationFile != healthy.InstallationFile {
		t.Fatal("healthy update replayed", err)
	}
	record, rt, inst, err := state.InitialPublicationStatus()
	if err != nil || len(record.History) != 1 || record.Before == nil || rt.Phase != EffectCommitted || inst.Phase != EffectCommitted {
		t.Fatal("commit history lost", err)
	}
	current := first
	for generation := 3; generation <= MaxPrivatePairHistory+1; generation++ {
		now = now.Add(time.Second)
		runtime, installation = nextPrivatePair(t, current, now)
		current, err = state.PublishJournalled(current, runtime, installation, now)
		if err != nil {
			t.Fatal("bounded history publication failed", generation, err)
		}
	}
	now = now.Add(time.Second)
	runtime, installation = nextPrivatePair(t, current, now)
	if _, err := state.PublishJournalled(current, runtime, installation, now); err != ErrStateConflict {
		t.Fatal("history overflow silently dropped records", err)
	}
	unchanged, err := state.Load()
	if err != nil || unchanged.RuntimeFile != current.RuntimeFile || unchanged.InstallationFile != current.InstallationFile {
		t.Fatal("history overflow changed pair", err)
	}
}

func TestPrivatePairUpdateFailuresResumeWithoutChangingCredentials(t *testing.T) {
	for _, stage := range []string{"intent-before", "intent-after", "runtime-before", "runtime-prepared", "runtime-after", "installation-before", "installation-prepared", "installation-after", "commit-before"} {
		t.Run(stage, func(t *testing.T) {
			platform, state, before := privatePairFixture(t)
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
			writer, err := OpenPrivateState(platform, initialFailureBackend{stage: stage}, false)
			if err != nil {
				t.Fatal(err)
			}
			now := testNow().Add(time.Second)
			runtime, installation := nextPrivatePair(t, before, now)
			if _, err := writer.PublishJournalled(before, runtime, installation, now); !errors.Is(err, ErrStateDurability) {
				t.Fatal("failure injection ignored", err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if stage == "intent-before" {
				ordinary, err := OpenPrivateState(platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer ordinary.Close()
				unchanged, err := ordinary.Load()
				if err != nil || unchanged.RuntimeFile != before.RuntimeFile || unchanged.InstallationFile != before.InstallationFile {
					t.Fatal("failed intent changed prior state")
				}
				return
			}
			if ordinary, err := OpenPrivateState(platform, nil, false); err == nil {
				_ = ordinary.Close()
				t.Fatal("uncommitted pair accepted")
			}
			recovery, err := OpenPrivatePublicationRecovery(platform, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer recovery.Close()
			completed, err := recovery.ResumePrivatePublication(now.Add(time.Second))
			if err != nil || completed.Runtime.Generation != 2 || completed.Runtime.InstallationID != before.Runtime.InstallationID || completed.Runtime.Origin != before.Runtime.Origin {
				t.Fatal("generation recovery failed", err)
			}
			for _, name := range []string{"auth", "recovery"} {
				data, err := os.ReadFile(filepath.Join(before.Runtime.StateDir, name, "fixture-retained.json"))
				if err != nil || string(data) != `{"private-fixture":"unchanged"}` {
					t.Fatal("credential/recovery state changed")
				}
			}
		})
	}
}

func TestPrivatePairUpdateRejectsEndpointChangesAndConcurrentFileEdits(t *testing.T) {
	for _, mode := range []string{"endpoint", "installation-id", "before-content", "before-inode", "missing-before", "after-content", "after-inode"} {
		t.Run(mode, func(t *testing.T) {
			platform, state, before := privatePairFixture(t)
			now := testNow().Add(time.Second)
			runtime, installation := nextPrivatePair(t, before, now)
			if mode == "endpoint" || mode == "installation-id" {
				if mode == "endpoint" {
					runtime.Listen = "127.0.0.1:33117"
					runtime.Origin = "https://127.0.0.1:33117"
				} else {
					runtime.InstallationID = "install-v1.ffffffffffffffffffffffffffffffff"
					installation.InstallationID = runtime.InstallationID
				}
				raw, _ := json.Marshal(runtime)
				installation.RuntimeSHA256 = contentDigest(raw)
				if _, err := state.PublishJournalled(before, runtime, installation, now); err == nil {
					t.Fatal("frozen installation changed")
				}
				return
			}
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
			stage := "intent-after"
			if mode == "after-content" || mode == "after-inode" {
				stage = "runtime-after"
			}
			writer, err := OpenPrivateState(platform, initialFailureBackend{stage: stage}, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := writer.PublishJournalled(before, runtime, installation, now); err == nil {
				t.Fatal("expected interrupted publication")
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			filename := filepath.Join(before.Runtime.StateDir, runtimeFile)
			retained := filepath.Join(platform.HomeDir, "fixture-retained-runtime")
			if mode == "missing-before" {
				if err := os.Rename(filename, retained); err != nil {
					t.Fatal(err)
				}
			} else if mode == "before-inode" || mode == "after-inode" {
				data, err := os.ReadFile(filename)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filename, retained); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, filename, data)
			} else {
				writeFixture(t, filename, []byte(`{"user-edit":"preserve"}`))
			}
			recovery, err := OpenPrivatePublicationRecovery(platform, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer recovery.Close()
			if _, err := recovery.ResumePrivatePublication(now.Add(time.Second)); err == nil {
				t.Fatal("changed or missing formerly existing file overwritten")
			}
			if mode == "before-content" || mode == "after-content" {
				data, err := os.ReadFile(filename)
				if err != nil || string(data) != `{"user-edit":"preserve"}` {
					t.Fatal("edit clobbered")
				}
			}
		})
	}
}

func TestPrivatePairUpdateCrashHelper(t *testing.T) {
	stage := os.Getenv("EXCEL_SETUP_PAIR_FIXTURE_CRASH")
	if stage == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_FIXTURE_UID"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: os.Getenv("EXCEL_SETUP_FIXTURE_HOME"), ConfigDir: os.Getenv("EXCEL_SETUP_FIXTURE_CONFIG"), UserID: uid}
	state, err := OpenPrivateState(platform, initialFailureBackend{stage: stage, crash: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	now := testNow().Add(time.Second)
	next, installation := nextPrivatePair(t, before, now)
	_, err = state.PublishJournalled(before, next, installation, now)
	t.Fatal("crash helper returned", err)
}

func TestPrivatePairUpdateRecoversAfterActualProcessCrash(t *testing.T) {
	for _, stage := range []string{"intent-after", "runtime-prepared", "runtime-after", "installation-prepared", "installation-after", "commit-before"} {
		t.Run(stage, func(t *testing.T) {
			platform, state, before := privatePairFixture(t)
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command(binary, "-test.run=^TestPrivatePairUpdateCrashHelper$")
			command.Env = []string{"EXCEL_SETUP_PAIR_FIXTURE_CRASH=" + stage, "EXCEL_SETUP_FIXTURE_HOME=" + platform.HomeDir, "EXCEL_SETUP_FIXTURE_CONFIG=" + platform.ConfigDir,
				"EXCEL_SETUP_FIXTURE_UID=" + strconv.Itoa(platform.UserID), "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 93 {
				t.Fatalf("fixture did not crash: %v %s", err, output)
			}
			recovery, err := OpenPrivatePublicationRecovery(platform, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer recovery.Close()
			completed, err := recovery.ResumePrivatePublication(testNow().Add(2 * time.Second))
			if err != nil || completed.Runtime.Generation != 2 || completed.Runtime.InstallationID != before.Runtime.InstallationID || completed.Runtime.Origin != before.Runtime.Origin {
				t.Fatal("crash recovery failed", err)
			}
		})
	}
}
