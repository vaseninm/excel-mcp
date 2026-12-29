package setup

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/auth"
)

// The same checks run against the real Windows adapter on Windows, and against
// a small stand-in elsewhere: see portableStateFixture in the two other files.

func windowsRuntime(platform Platform) RuntimeConfig {
	application, state := WindowsApplicationDirectory(platform), path.Join(platform.ConfigDir, "excel-live-mcp")
	return RuntimeConfig{
		Version: ModelVersion, InstallationID: "install-v1." + strings.Repeat("a", 32), Generation: 1,
		AppBundle: application, Executable: path.Join(application, "excel-live-mcp.exe"), StateDir: state,
		Listen: PreferredManagedListen, Origin: "https://" + PreferredManagedListen,
		TLS: TLSPaths{CA: path.Join(state, "tls/ca.pem"), Certificate: path.Join(state, "tls/server-chain.pem"), PrivateKey: path.Join(state, "tls/server-key.pem")},
	}
}

func portableNow() time.Time { return time.Date(2026, 10, 1, 1, 0, 0, 0, time.UTC) }

// portableInstallation prepares everything the service needs before it starts.
func portableInstallation(t *testing.T) (Platform, StateBackend, Snapshot) {
	t.Helper()
	platform, backend := portableStateFixture(t)
	state, err := OpenPrivateState(platform, backend, true)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	snapshot, err := state.InitializeJournalled(windowsRuntime(platform), portableNow())
	if err != nil {
		t.Fatal(err)
	}
	material, err := NewPrivateTLSMaterial(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := material.Initialize(portableNow(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.InitializeFreshPairing(auth.PairingConfig{Directory: path.Join(snapshot.Runtime.StateDir, "auth")}); err != nil {
		t.Fatal(err)
	}
	keyring, err := auth.InitializeFreshKeyring(auth.KeyringConfig{Directory: path.Join(snapshot.Runtime.StateDir, "recovery")})
	if err != nil {
		t.Fatal(err)
	}
	keyring.Close()
	return platform, backend, snapshot
}

func TestPortableStateServesACompleteInstallation(t *testing.T) {
	platform, backend, snapshot := portableInstallation(t)
	ctx := context.Background()
	managed, err := LoadManagedRuntime(path.Join(snapshot.Runtime.StateDir, runtimeFile), platform, backend, RuntimeServe)
	if err != nil || managed.Config != snapshot.Runtime {
		t.Fatal("installed runtime was not loaded", err)
	}
	registry, err := NewEnrollmentRegistry(managed.Enrollment, managed.Config, portableNow, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Issue(ctx, MaxInvitationLifetime); err != nil {
		t.Fatal(err)
	}
	if _, err := managed.Enrollment.Load(ctx); err != nil {
		t.Fatal("a second reader could not load the enrollment", err)
	}
	target, err := LoadManagedTrustTarget(platform, backend, snapshot, portableNow())
	if err != nil || target.Certificate.Path != snapshot.Runtime.TLS.CA {
		t.Fatal("public certificate was not found", err)
	}
	if raw, err := managedCA(platform, backend, snapshot.Runtime.TLS.CA); err != nil || contentDigest(raw) != target.Certificate.SHA256 {
		t.Fatal("public certificate was not read", err)
	}
	if listener, err := ReceiveInitialListener(ctx, platform, backend, snapshot.Runtime); err != nil || listener != nil {
		t.Fatal("a Windows installation has no handed-over listener", err)
	}
}

func TestPortableStateRenewsTheServerCertificate(t *testing.T) {
	platform, backend, snapshot := portableInstallation(t)
	now := portableNow()
	controller, err := NewManagedTLSController(context.Background(), platform, backend, snapshot.Runtime, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	first := controller.Info()
	for range 3 {
		now = now.Add(28 * 24 * time.Hour)
		if err := controller.Refresh(context.Background()); err != nil {
			t.Fatal("certificate was not renewed", err)
		}
		next := controller.Info()
		if next.CAFingerprint != first.CAFingerprint || !now.Before(next.LeafNotAfter) {
			t.Fatal("unexpected renewed certificate")
		}
	}
	managed, err := LoadManagedRuntime(path.Join(snapshot.Runtime.StateDir, runtimeFile), platform, backend, RuntimeServe)
	if err != nil || managed.Config.TLS.LeafGeneration == 0 || managed.Config.InstallationID != snapshot.Runtime.InstallationID {
		t.Fatal("renewed installation cannot be loaded", err)
	}
}

func TestPortableStateFinishesAnInterruptedRenewal(t *testing.T) {
	reached := map[string]bool{}
	for _, point := range []string{"prepared", "published", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:after", "pair:commit:before", "runtime"} {
		t.Run(strings.ReplaceAll(point, ":", "-"), func(t *testing.T) {
			platform, backend, snapshot := portableInstallation(t)
			later := portableNow().Add(28 * 24 * time.Hour)
			state, err := OpenPrivateState(platform, backend, false)
			if err != nil {
				t.Fatal(err)
			}
			store, err := NewPrivateTLSLeafStore(state)
			if err != nil {
				t.Fatal(err)
			}
			store.checkpoint = func(current string) error {
				if current == point {
					reached[point] = true
					return errors.New("interrupted")
				}
				return nil
			}
			if _, err := store.Renew(later, nil); err == nil {
				t.Fatal("interruption was not reported")
			}
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
			if err := RecoverPrivateState(platform, backend, later); err != nil {
				t.Fatal("interrupted renewal was not finished", err)
			}
			managed, err := LoadManagedRuntime(path.Join(snapshot.Runtime.StateDir, runtimeFile), platform, backend, RuntimeServe)
			if err != nil || managed.Config.TLS.LeafGeneration == 0 {
				t.Fatal("finished renewal cannot be loaded", err)
			}
		})
	}
	if len(reached) != 7 {
		t.Fatal("an interruption point was never reached", reached)
	}
}

func TestPortableStateRefusesReplacedAndForeignFiles(t *testing.T) {
	platform, backend, snapshot := portableInstallation(t)
	directory, err := backend.OpenPrivateDirectory(snapshot.Runtime.StateDir, platform.UserID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	if err := directory.Publish(WindowsRecordFile, []byte("{}"), nil); err == nil {
		t.Fatal("published without the lock")
	}
	if err := directory.Lock(false); err != nil {
		t.Fatal(err)
	}
	other, err := backend.OpenPrivateDirectory(snapshot.Runtime.StateDir, platform.UserID, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Lock(false); !errors.Is(err, ErrStateLocked) {
		t.Fatal("the lock was given twice", err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	if err := directory.Publish(WindowsRecordFile, []byte("one"), nil); err != nil {
		t.Fatal(err)
	}
	if err := directory.Publish(WindowsRecordFile, []byte("two"), nil); !errors.Is(err, ErrStateConflict) {
		t.Fatal("an existing file was overwritten", err)
	}
	stored, err := directory.Read(WindowsRecordFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := directory.Publish(WindowsRecordFile, []byte("two"), &stored.Stamp); err != nil {
		t.Fatal(err)
	}
	if err := directory.Publish(WindowsRecordFile, []byte("three"), &stored.Stamp); !errors.Is(err, ErrStateConflict) {
		t.Fatal("a stale writer won", err)
	}
	if _, err := directory.Read("../" + WindowsRecordFile); !errors.Is(err, ErrUnsafePath) {
		t.Fatal("left the private folder", err)
	}
	for _, name := range []string{"../auth/pairing.json", "auth/../../x", `auth\pairing.json`, "auth/pairing.json:stream", "", "."} {
		if err := directory.CheckPrivateFiles([]string{name}); !errors.Is(err, ErrUnsafePath) {
			t.Fatal("accepted a private file name", name, err)
		}
	}
	names, err := directory.Names()
	if err != nil || !slices.Contains(names, WindowsRecordFile) || slices.ContainsFunc(names, statePreparedName) {
		t.Fatal("unexpected private folder contents", names, err)
	}
	exposePrivateFile(t, path.Join(snapshot.Runtime.StateDir, WindowsRecordFile))
	if _, err := directory.Read(WindowsRecordFile); !errors.Is(err, ErrUnsafePath) {
		t.Fatal("read a file that others can open", err)
	}
	if _, err := directory.Names(); !errors.Is(err, ErrUnsafePath) {
		t.Fatal("accepted a folder with a file that others can open", err)
	}
}
