//go:build darwin || linux

package setup

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func statePlatform(t *testing.T) Platform {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	return Platform{OS: "darwin", Arch: "arm64", HomeDir: base, ConfigDir: base, UserID: os.Getuid()}
}

func stateRuntime(platform Platform) RuntimeConfig {
	value := testRuntime()
	value.StateDir = filepath.Join(platform.ConfigDir, "excel-live-mcp")
	value.AppBundle = filepath.Join(platform.HomeDir, "Applications/Excel MCP.app")
	value.Executable = filepath.Join(value.AppBundle, "Contents/MacOS/excel-live-mcp")
	value.TLS = TLSPaths{CA: filepath.Join(value.StateDir, "tls/ca.pem"), Certificate: filepath.Join(value.StateDir, "tls/server-chain.pem"), PrivateKey: filepath.Join(value.StateDir, "tls/server-key.pem")}
	return value
}

func newState(t *testing.T) (Platform, *PrivateState, Snapshot) {
	t.Helper()
	platform := statePlatform(t)
	store, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	snapshot, err := store.Initialize(stateRuntime(platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	return platform, store, snapshot
}

func writeFixture(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(name, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPrivateStateInitializeLoadAndModes(t *testing.T) {
	platform, store, first := newState(t)
	root := filepath.Join(platform.ConfigDir, "excel-live-mcp")
	for name, mode := range map[string]os.FileMode{"": 0o700, lockFile: 0o600, runtimeFile: 0o600, installationFile: 0o600} {
		info, err := os.Lstat(filepath.Join(root, name))
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("mode for %s: %v %v", name, info, err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	second, err := reopened.Load()
	if err != nil {
		t.Fatal(err)
	}
	if first.RuntimeFile != second.RuntimeFile || first.InstallationFile != second.InstallationFile || first.Runtime.InstallationID != second.Runtime.InstallationID {
		t.Fatal("healthy state changed")
	}
	if _, err := reopened.Initialize(stateRuntime(platform), testNow()); !errors.Is(err, ErrStateConflict) {
		t.Fatal("regeneration accepted", err)
	}
}

func TestReadOnlyStateOpenNeverWritesOrAdoptsManualState(t *testing.T) {
	platform := statePlatform(t)
	root := filepath.Join(platform.ConfigDir, "excel-live-mcp")
	if _, err := OpenPrivateState(platform, nil, false); !errors.Is(err, ErrStateMissing) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read-only created root")
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenPrivateState(platform, nil, false); !errors.Is(err, ErrStateMissing) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, lockFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read-only created lock")
	}
	if err := os.Mkdir(filepath.Join(root, "auth"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, "auth/pairing.json"), []byte("opaque manual secret"))
	if _, err := OpenPrivateState(platform, nil, true); !errors.Is(err, ErrUnmanagedState) {
		t.Fatal("manual state adopted", err)
	}
	if _, err := os.Lstat(filepath.Join(root, lockFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("manual state modified")
	}
}

func TestParallelMastersAndLockRelease(t *testing.T) {
	platform, store, _ := newState(t)
	var wait sync.WaitGroup
	for range 12 {
		wait.Go(func() {
			other, err := OpenPrivateState(platform, nil, true)
			if other != nil {
				_ = other.Close()
			}
			if !errors.Is(err, ErrStateLocked) {
				t.Errorf("parallel master: %v", err)
			}
		})
	}
	wait.Wait()
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Load(); !errors.Is(err, ErrStateClosed) {
		t.Fatal(err)
	}
	if _, err := other.Initialize(stateRuntime(platform), testNow()); !errors.Is(err, ErrStateClosed) {
		t.Fatal(err)
	}
}

func TestUninitializedLiveLockNotCorruptionOrReplacement(t *testing.T) {
	platform := statePlatform(t)
	first, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenPrivateState(platform, nil, true); !errors.Is(err, ErrStateLocked) {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenPrivateState(platform, nil, true); !errors.Is(err, ErrStateCorrupt) {
		t.Fatal("orphan lock silently reinitialized", err)
	}
}

func TestUnsafePrivatePathsAndFiles(t *testing.T) {
	for _, kind := range []string{"root-mode", "ancestor-mode", "ancestor-symlink", "root-symlink", "file-mode", "file-symlink", "file-hardlink", "auth-symlink", "wrong-user", "missing-lock", "oversized", "unknown-version", "unknown-fields"} {
		t.Run(kind, func(t *testing.T) {
			platform, store, _ := newState(t)
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(platform.ConfigDir, "excel-live-mcp")
			switch kind {
			case "root-mode":
				if err := os.Chmod(root, 0o755); err != nil {
					t.Fatal(err)
				}
			case "ancestor-mode":
				if err := os.Chmod(platform.ConfigDir, 0o777); err != nil {
					t.Fatal(err)
				}
			case "ancestor-symlink":
				other := filepath.Join(platform.ConfigDir, "alias")
				if err := os.Symlink(platform.ConfigDir, other); err != nil {
					t.Fatal(err)
				}
				platform.ConfigDir = other
			case "root-symlink":
				if err := os.Rename(root, root+"-retained"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(root+"-retained", root); err != nil {
					t.Fatal(err)
				}
			case "file-mode":
				if err := os.Chmod(filepath.Join(root, runtimeFile), 0o644); err != nil {
					t.Fatal(err)
				}
			case "file-symlink":
				if err := os.Rename(filepath.Join(root, runtimeFile), filepath.Join(root, "original")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(root, "original"), filepath.Join(root, runtimeFile)); err != nil {
					t.Fatal(err)
				}
			case "file-hardlink":
				if err := os.Link(filepath.Join(root, runtimeFile), filepath.Join(root, "alias")); err != nil {
					t.Fatal(err)
				}
			case "auth-symlink":
				if err := os.Symlink(platform.ConfigDir, filepath.Join(root, "auth")); err != nil {
					t.Fatal(err)
				}
			case "wrong-user":
				platform.UserID++
			case "missing-lock":
				if err := os.Remove(filepath.Join(root, lockFile)); err != nil {
					t.Fatal(err)
				}
			case "oversized":
				writeFixture(t, filepath.Join(root, runtimeFile), []byte(strings.Repeat(" ", MaxDocumentBytes+1)))
			case "unknown-version":
				data := strings.Replace(encoded(t, stateRuntime(platform)), `"version":1`, `"version":2`, 1)
				writeFixture(t, filepath.Join(root, runtimeFile), []byte(data))
			case "unknown-fields":
				data := strings.Replace(encoded(t, stateRuntime(platform)), `"version":1`, `"version":1,"untrusted":"do-not-echo"`, 1)
				writeFixture(t, filepath.Join(root, runtimeFile), []byte(data))
			}
			if other, err := OpenPrivateState(platform, nil, true); err == nil {
				_ = other.Close()
				t.Fatal("unsafe state accepted")
			} else if strings.Contains(err.Error(), "do-not-echo") {
				t.Fatal("untrusted error exposed")
			}
		})
	}
}

func nextState(t *testing.T, before Snapshot) (RuntimeConfig, Installation) {
	t.Helper()
	runtime := before.Runtime
	runtime.Generation++
	installation := before.Installation
	installation.Generation++
	installation.UpdatedAt = installation.UpdatedAt.Add(1)
	installation.RuntimeSHA256 = contentDigest([]byte(encoded(t, runtime)))
	return runtime, installation
}

func TestStatePublicationCASAndStableIdentity(t *testing.T) {
	platform, store, before := newState(t)
	root := filepath.Join(platform.ConfigDir, "excel-live-mcp")
	for _, folder := range []string{"auth", "recovery"} {
		if err := os.Mkdir(filepath.Join(root, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(root, folder, "retained-key"), []byte("opaque preexisting key material"))
	}
	runtime, installation := nextState(t, before)
	after, err := store.Publish(before, runtime, installation)
	if err != nil {
		t.Fatal(err)
	}
	if after.Runtime.Generation != 2 || after.Runtime.InstallationID != before.Runtime.InstallationID || after.RuntimeFile.Identity == before.RuntimeFile.Identity {
		t.Fatal("publication not atomic/new generation")
	}
	if _, err := store.Publish(before, runtime, installation); !errors.Is(err, ErrStateConflict) {
		t.Fatal("stale snapshot accepted", err)
	}
	for _, folder := range []string{"auth", "recovery"} {
		data, err := os.ReadFile(filepath.Join(root, folder, "retained-key"))
		if err != nil || string(data) != "opaque preexisting key material" {
			t.Fatal("key material changed", err)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".setup-publish-") {
			t.Fatal("temporary publication leaked")
		}
	}
}

func TestStatePublishRejectsChangedContentOrIdentity(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(map[bool]string{false: "content", true: "identity"}[replace], func(t *testing.T) {
			platform, store, before := newState(t)
			file := filepath.Join(platform.ConfigDir, "excel-live-mcp", installationFile)
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if replace {
				writeFixture(t, file+"-next", data)
				if err := os.Rename(file+"-next", file); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFixture(t, file, append(data, '\n'))
			}
			runtime, installation := nextState(t, before)
			if _, err := store.Publish(before, runtime, installation); !errors.Is(err, ErrStateConflict) {
				t.Fatal("concurrent change overwritten", err)
			}
		})
	}
}

func TestStatePublishRejectsIDOriginAndGenerationChanges(t *testing.T) {
	for _, change := range []func(*RuntimeConfig, *Installation){
		func(r *RuntimeConfig, i *Installation) {
			r.InstallationID = "install-v1." + strings.Repeat("b", 32)
			i.InstallationID = r.InstallationID
		},
		func(r *RuntimeConfig, i *Installation) { r.Generation++; i.Generation++ },
		func(r *RuntimeConfig, i *Installation) { r.Listen = "127.0.0.1:4000"; r.Origin = "https://" + r.Listen },
		func(r *RuntimeConfig, i *Installation) { i.CreatedAt = i.CreatedAt.Add(1) },
	} {
		_, store, before := newState(t)
		runtime, installation := nextState(t, before)
		change(&runtime, &installation)
		installation.RuntimeSHA256 = contentDigest([]byte(encoded(t, runtime)))
		if _, err := store.Publish(before, runtime, installation); !errors.Is(err, ErrStateConflict) {
			t.Fatal(err)
		}
	}
}

type failingBackend struct {
	afterWrite bool
	calls      int
	failAt     int
}

func (backend *failingBackend) OpenPrivateDirectory(path string, uid int, create bool) (StateDirectory, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path, uid, create)
	if err != nil {
		return nil, err
	}
	return &failingDirectory{StateDirectory: directory, backend: backend}, nil
}

type failingDirectory struct {
	StateDirectory
	backend *failingBackend
}

func (directory *failingDirectory) Publish(name string, data []byte, before *FileStamp) error {
	directory.backend.calls++
	fail := directory.backend.calls == directory.backend.failAt
	if fail && !directory.backend.afterWrite {
		return ErrStateIO
	}
	if err := directory.StateDirectory.Publish(name, data, before); err != nil {
		return err
	}
	if fail {
		return ErrStateDurability
	}
	return nil
}

func TestInjectedPublicationFailuresFailClosedWithoutRegeneration(t *testing.T) {
	for _, afterWrite := range []bool{false, true} {
		t.Run(map[bool]string{false: "before-commit", true: "after-commit"}[afterWrite], func(t *testing.T) {
			platform := statePlatform(t)
			backend := &failingBackend{afterWrite: afterWrite, failAt: 2}
			store, err := OpenPrivateState(platform, backend, true)
			if err != nil {
				t.Fatal(err)
			}
			_, err = store.Initialize(stateRuntime(platform), testNow())
			if err == nil {
				t.Fatal("failure ignored")
			}
			if _, err := store.Initialize(stateRuntime(platform), testNow()); !errors.Is(err, ErrStateConflict) {
				t.Fatal("failed initialization replayed", err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenPrivateState(platform, nil, true)
			if afterWrite {
				if err != nil {
					t.Fatal("durably written matching state not loadable", err)
				}
				defer reopened.Close()
			} else if !errors.Is(err, ErrStateCorrupt) {
				t.Fatal("partial state regenerated", err)
			}
		})
	}
}

func TestDirectorySubstitutionAfterOpenFailsClosed(t *testing.T) {
	platform, store, before := newState(t)
	root := filepath.Join(platform.ConfigDir, "excel-live-mcp")
	if err := os.Rename(root, root+"-retained"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	runtime, installation := nextState(t, before)
	if _, err := store.Publish(before, runtime, installation); !errors.Is(err, ErrStateConflict) {
		t.Fatal("substituted directory accepted", err)
	}
}

func TestStateRuntimeBindingMismatchFailsClosed(t *testing.T) {
	platform, store, before := newState(t)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	value := before.Installation
	value.RuntimeSHA256 = strings.Repeat("f", 64)
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(platform.ConfigDir, "excel-live-mcp", installationFile), data)
	if _, err := OpenPrivateState(platform, nil, true); !errors.Is(err, ErrStateCorrupt) {
		t.Fatal("mismatch regenerated", err)
	}
}

func TestHeldLockSubstitutionFailsClosed(t *testing.T) {
	platform, store, before := newState(t)
	lock := filepath.Join(platform.ConfigDir, "excel-live-mcp", lockFile)
	writeFixture(t, lock+"-next", nil)
	if err := os.Rename(lock+"-next", lock); err != nil {
		t.Fatal(err)
	}
	runtime, installation := nextState(t, before)
	if _, err := store.Publish(before, runtime, installation); !errors.Is(err, ErrStateConflict) {
		t.Fatal("replaced lock accepted", err)
	}
}

func TestPrivateStateProcessBoundary(t *testing.T) {
	// The child uses a private fixture path, never a user installation or keys.
	if childPath := os.Getenv("EXCEL_SETUP_TEST_PROCESS_ROOT"); childPath != "" {
		platform := Platform{OS: "darwin", Arch: "arm64", HomeDir: childPath, ConfigDir: childPath, UserID: os.Getuid()}
		if os.Getenv("EXCEL_SETUP_TEST_PROCESS_MODE") == "locked" {
			if _, err := OpenPrivateState(platform, nil, false); !errors.Is(err, ErrStateLocked) {
				t.Fatal(err)
			}
			return
		}
		store, err := OpenPrivateState(platform, nil, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Initialize(stateRuntime(platform), testNow()); err != nil {
			t.Fatal(err)
		}
		os.Exit(23) // no defer/Close: the OS must release the held installation lock.
	}
	platform, store, _ := newState(t)
	child := exec.Command(os.Args[0], "-test.run=^TestPrivateStateProcessBoundary$")
	child.Env = append(os.Environ(), "EXCEL_SETUP_TEST_PROCESS_ROOT="+platform.ConfigDir, "EXCEL_SETUP_TEST_PROCESS_MODE=locked")
	if output, err := child.CombinedOutput(); err != nil {
		t.Fatalf("cross-process lock: %v %s", err, output)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	crashPlatform := statePlatform(t)
	child = exec.Command(os.Args[0], "-test.run=^TestPrivateStateProcessBoundary$")
	child.Env = append(os.Environ(), "EXCEL_SETUP_TEST_PROCESS_ROOT="+crashPlatform.ConfigDir, "EXCEL_SETUP_TEST_PROCESS_MODE=exit-without-close")
	err := child.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 23 {
		t.Fatalf("child exit: %v", err)
	}
	reopened, err := OpenPrivateState(crashPlatform, nil, false)
	if err != nil {
		t.Fatal("process exit retained lock", err)
	}
	defer reopened.Close()
	if _, err := reopened.Load(); err != nil {
		t.Fatal(err)
	}
}
