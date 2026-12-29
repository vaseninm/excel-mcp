//go:build darwin || linux

package setup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestTLSMaterialCrashHelper(t *testing.T) {
	point := os.Getenv("EXCEL_SETUP_TLS_FIXTURE_POINT")
	if point == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_TLS_FIXTURE_UID"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: os.Getenv("EXCEL_SETUP_TLS_FIXTURE_HOME"), ConfigDir: os.Getenv("EXCEL_SETUP_TLS_FIXTURE_HOME"), UserID: uid}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	store, err := NewPrivateTLSMaterial(state)
	if err != nil {
		t.Fatal(err)
	}
	store.checkpoint = func(current string) error {
		if current == point {
			os.Exit(map[string]int{"prepared": 113, "published": 114, "committed": 115}[point])
		}
		return nil
	}
	_, err = store.Initialize(testNow(), nil)
	t.Fatal("TLS crash fixture unexpectedly returned", err)
}

func TestPrivateTLSMaterialProcessCrashPreservesPreparedIdentityKeysAndRecovery(t *testing.T) {
	for _, point := range []string{"prepared", "published", "committed"} {
		t.Run(point, func(t *testing.T) {
			platform, state, snapshot, _ := privateTLSFixture(t)
			for _, name := range []string{"auth", "recovery"} {
				root := filepath.Join(snapshot.Runtime.StateDir, name)
				if err := os.Mkdir(root, 0o700); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, filepath.Join(root, "retained-fixture"), []byte(name+":preserve"))
			}
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command(binary, "-test.run=^TestTLSMaterialCrashHelper$")
			command.Env = []string{"EXCEL_SETUP_TLS_FIXTURE_POINT=" + point, "EXCEL_SETUP_TLS_FIXTURE_HOME=" + platform.HomeDir, "EXCEL_SETUP_TLS_FIXTURE_UID=" + strconv.Itoa(platform.UserID), "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != map[string]int{"prepared": 113, "published": 114, "committed": 115}[point] {
				t.Fatalf("wrong crash boundary: %v %s", err, output)
			}
			state, err = OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal("process retained lock", err)
			}
			defer state.Close()
			store, err := NewPrivateTLSMaterial(state)
			if err != nil {
				t.Fatal(err)
			}
			record, _, err := store.ownedRecord(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			wanted := tlsPreparedPhase
			if point == "committed" {
				wanted = EffectCommitted
			}
			if record.Phase != wanted {
				t.Fatal("lost durable preparation/commit")
			}
			info, err := store.Recover(testNow().Add(time.Second))
			if err != nil || info.InstallationID != snapshot.Runtime.InstallationID {
				t.Fatal("known TLS recovery failed", err)
			}
			after, _, err := store.ownedRecord(snapshot)
			if err != nil || !reflect.DeepEqual(record.Files, after.Files) || record.Directory.Identity != after.Directory.Identity {
				t.Fatal("recovery regenerated/replaced prepared files", err)
			}
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, snapshot) {
				t.Fatal("private installation changed", err)
			}
			for _, name := range []string{"auth", "recovery"} {
				data, err := os.ReadFile(filepath.Join(snapshot.Runtime.StateDir, name, "retained-fixture"))
				if err != nil || string(data) != name+":preserve" {
					t.Fatal("auth/recovery bytes changed", err)
				}
			}
		})
	}
}
