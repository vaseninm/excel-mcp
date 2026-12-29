//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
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

func privateEnrollmentFixture(t *testing.T) (PrivateEnrollmentStore, Snapshot) {
	t.Helper()
	platform, state, snapshot := newState(t)
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"auth", "recovery"} {
		if err := os.Mkdir(filepath.Join(snapshot.Runtime.StateDir, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(snapshot.Runtime.StateDir, folder, "fixture-retained-key"), []byte("opaque existing "+folder+" key"))
	}
	return PrivateEnrollmentStore{Platform: platform, Expected: snapshot.Runtime}, snapshot
}

func privateEnrollmentRegistry(t *testing.T, store PrivateEnrollmentStore) *EnrollmentRegistry {
	t.Helper()
	registry, err := NewEnrollmentRegistry(store, store.Expected, testNow, bytes.NewReader(bytes.Repeat([]byte{7}, 64)))
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestPrivateEnrollmentStoreDurableDigestOnlyAndPreservedKeys(t *testing.T) {
	store, snapshot := privateEnrollmentFixture(t)
	registry := privateEnrollmentRegistry(t, store)
	if _, err := store.Load(context.Background()); err == nil {
		t.Fatal("missing registry accepted")
	}
	if _, err := os.Stat(filepath.Join(snapshot.Runtime.StateDir, "auth/bootstrap")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read-only created bootstrap directory")
	}
	if err := registry.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	secret, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Load(context.Background())
	if err != nil || len(loaded.Document.Invitations) != 1 {
		t.Fatal("restart could not load committed registry", err)
	}
	for name, mode := range map[string]os.FileMode{"": 0o700, lockFile: 0o600, enrollmentFile: 0o600, enrollmentPublicationFile: 0o600} {
		file := filepath.Join(snapshot.Runtime.StateDir, "auth/bootstrap", name)
		info, err := os.Lstat(file)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatal("private mode mismatch", err)
		}
		if name != "" {
			raw, err := os.ReadFile(file)
			if err != nil || bytes.Contains(raw, []byte(secret.Reveal())) || bytes.Contains(raw, []byte(InvitationPrefix)) || bytes.Contains(raw, []byte(AddinCredentialPrefix)) {
				t.Fatal("authority storage leaked raw secret")
			}
		}
	}
	for _, folder := range []string{"auth", "recovery"} {
		data, err := os.ReadFile(filepath.Join(snapshot.Runtime.StateDir, folder, "fixture-retained-key"))
		if err != nil || string(data) != "opaque existing "+folder+" key" {
			t.Fatal("owner/recovery key changed")
		}
	}
	state, err := OpenPrivateState(store.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	after, err := state.Load()
	if err != nil || !reflect.DeepEqual(after, snapshot) {
		t.Fatal("registry changed protected installation pair", err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	if err := registry.CancelPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	next := cloneEnrollment(loaded.Document)
	next.Sequence++
	next.Invitations[0].Phase = InvitationCancelled
	if _, err := store.Publish(context.Background(), &loaded, next); !errors.Is(err, ErrEnrollmentConflict) {
		t.Fatal("stale CAS accepted", err)
	}
}

func TestPrivateEnrollmentStoreRequiresPrivateExistingAuthAndNoAdoption(t *testing.T) {
	for _, kind := range []string{"missing-auth", "auth-mode", "orphan-lock", "manual-file", "unknown-file"} {
		t.Run(kind, func(t *testing.T) {
			store, snapshot := privateEnrollmentFixture(t)
			auth := filepath.Join(snapshot.Runtime.StateDir, "auth")
			root := filepath.Join(auth, "bootstrap")
			if kind == "missing-auth" {
				if err := os.Rename(auth, auth+"-retained"); err != nil {
					t.Fatal(err)
				}
			} else if kind == "auth-mode" {
				if err := os.Chmod(auth, 0o755); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.Mkdir(root, 0o700); err != nil {
					t.Fatal(err)
				}
				name := enrollmentFile
				if kind == "orphan-lock" {
					name = lockFile
				}
				if kind == "unknown-file" {
					name = "foreign"
				}
				writeFixture(t, filepath.Join(root, name), []byte("retain exact manual bytes"))
			}
			if err := privateEnrollmentRegistry(t, store).Initialize(context.Background()); err == nil {
				t.Fatal("unsafe/missing/manual auth adopted")
			}
			if kind == "missing-auth" {
				if _, err := os.Stat(auth); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("auth parent regenerated")
				}
			} else if kind != "auth-mode" {
				entries, err := os.ReadDir(root)
				if err != nil || len(entries) != 1 {
					t.Fatal("manual/orphan registry changed")
				}
			}
		})
	}
}

func TestPrivateEnrollmentRevocationPersistsAcrossRegistryRestart(t *testing.T) {
	store, _ := privateEnrollmentFixture(t)
	registry := privateEnrollmentRegistry(t, store)
	if err := registry.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	invitation, err := registry.Issue(context.Background(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	credential, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 11))
	credentialDigest := enrollmentDigest(store.Expected.InstallationID, store.Expected.Origin, credential)
	if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
		t.Fatal(err)
	}
	if err := registry.Revoke(context.Background(), credentialDigest); err != nil {
		t.Fatal(err)
	}
	restarted := privateEnrollmentRegistry(t, store)
	restarted.random = bytes.NewReader(bytes.Repeat([]byte{13}, 32))
	if err := restarted.Revoke(context.Background(), credentialDigest); err != nil {
		t.Fatal("restart forgot revoked identity", err)
	}
	revoked, err := store.Load(context.Background())
	if err != nil || revoked.Document.Credentials[0].RevokedAt == nil {
		t.Fatal("revoke did not persist")
	}
	if _, err := restarted.Issue(context.Background(), time.Minute); err != nil {
		t.Fatal("refresh after revoke failed", err)
	}
	after, err := store.Load(context.Background())
	if err != nil || !reflect.DeepEqual(after.Document.Credentials, revoked.Document.Credentials) {
		t.Fatal("refresh replaced/reactivated revoked identity")
	}
}

func TestPrivateEnrollmentStoreRejectsCorruptionDeletionAndFileSubstitution(t *testing.T) {
	for _, kind := range []string{"malformed", "unknown-fields", "missing-authority", "missing-ledger", "missing-both", "same-bytes-new-inode", "symlink", "hardlink", "file-mode", "directory-mode", "foreign-origin", "intent"} {
		t.Run(kind, func(t *testing.T) {
			store, snapshot := privateEnrollmentFixture(t)
			registry := privateEnrollmentRegistry(t, store)
			if err := registry.Initialize(context.Background()); err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(snapshot.Runtime.StateDir, "auth/bootstrap")
			file := filepath.Join(root, enrollmentFile)
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "malformed":
				writeFixture(t, file, []byte("not JSON"))
			case "unknown-fields":
				writeFixture(t, file, bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"unknown":1`), 1))
			case "foreign-origin":
				writeFixture(t, file, bytes.Replace(raw, []byte(store.Expected.Origin), []byte("https://127.0.0.1:4020"), 1))
			case "missing-authority", "missing-both":
				if err := os.Rename(file, filepath.Join(store.Platform.HomeDir, "retained-authority")); err != nil {
					t.Fatal(err)
				}
			case "same-bytes-new-inode":
				writeFixture(t, file+"-new", raw)
				if err := os.Rename(file+"-new", file); err != nil {
					t.Fatal(err)
				}
			case "symlink", "hardlink":
				retained := filepath.Join(store.Platform.HomeDir, "retained-authority")
				if err := os.Rename(file, retained); err != nil {
					t.Fatal(err)
				}
				if kind == "symlink" {
					err = os.Symlink(retained, file)
				} else {
					err = os.Link(retained, file)
				}
				if err != nil {
					t.Fatal(err)
				}
			case "file-mode":
				if err := os.Chmod(file, 0o644); err != nil {
					t.Fatal(err)
				}
			case "directory-mode":
				if err := os.Chmod(root, 0o755); err != nil {
					t.Fatal(err)
				}
			case "intent":
				ledger := filepath.Join(root, enrollmentPublicationFile)
				data, err := os.ReadFile(ledger)
				if err != nil {
					t.Fatal(err)
				}
				writeFixture(t, ledger, bytes.Replace(data, []byte(`"phase":"committed"`), []byte(`"phase":"intent"`), 1))
			}
			if kind == "missing-ledger" || kind == "missing-both" {
				if err := os.Rename(filepath.Join(root, enrollmentPublicationFile), filepath.Join(store.Platform.HomeDir, "retained-ledger")); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := store.Load(context.Background()); err == nil {
				t.Fatal("unsafe authority loaded")
			}
			if _, err := privateEnrollmentRegistry(t, store).Issue(context.Background(), time.Minute); err == nil {
				t.Fatal("unsafe authority issued invite")
			}
			if err := privateEnrollmentRegistry(t, store).Initialize(context.Background()); err == nil {
				t.Fatal("corruption regenerated registry")
			}
		})
	}
}

type enrollmentFaultBackend struct {
	stage     string
	crash     bool
	fired     bool
	committed bool
}

func (backend *enrollmentFaultBackend) OpenPrivateDirectory(name string, uid int, create bool) (StateDirectory, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(name, uid, create)
	if err != nil {
		return nil, err
	}
	if filepath.Base(name) != "bootstrap" {
		return directory, nil
	}
	return &enrollmentFaultDirectory{CheckpointStateDirectory: directory.(CheckpointStateDirectory), backend: backend}, nil
}

type enrollmentFaultDirectory struct {
	CheckpointStateDirectory
	backend *enrollmentFaultBackend
}

func (directory *enrollmentFaultDirectory) boundary(stage string) error {
	if directory.backend.stage != stage || directory.backend.fired {
		return nil
	}
	directory.backend.fired = true
	if directory.backend.crash {
		os.Exit(93)
	}
	return ErrStateDurability
}

func (directory *enrollmentFaultDirectory) Publish(name string, raw []byte, before *FileStamp) error {
	var record EnrollmentPublication
	if name != enrollmentPublicationFile || json.Unmarshal(raw, &record) != nil {
		return directory.CheckpointStateDirectory.Publish(name, raw, before)
	}
	stage := "intent"
	if record.Prepared != nil {
		stage = "prepared"
	}
	if record.Phase == EffectCommitted {
		stage = "commit"
	}
	if err := directory.boundary(stage + "-before"); err != nil {
		return err
	}
	if err := directory.CheckpointStateDirectory.Publish(name, raw, before); err != nil {
		return err
	}
	if record.Phase == EffectCommitted {
		directory.backend.committed = true
	}
	return directory.boundary(stage + "-after")
}

func (directory *enrollmentFaultDirectory) PublishCheckpoint(name string, raw []byte, before *FileStamp, checkpoint StateFileCheckpoint) error {
	if err := directory.CheckpointStateDirectory.PublishCheckpoint(name, raw, before, checkpoint); err != nil {
		return err
	}
	return directory.boundary("authority-after")
}

func (directory *enrollmentFaultDirectory) Close() error {
	err := directory.CheckpointStateDirectory.Close()
	if directory.backend.committed {
		if fault := directory.boundary("close-after"); fault != nil {
			return fault
		}
	}
	return err
}

func TestPrivateEnrollmentPublicationFailuresDoNotExposeOrReplayAuthority(t *testing.T) {
	for _, stage := range []string{"intent-before", "intent-after", "prepared-before", "prepared-after", "authority-after", "commit-before", "commit-after", "close-after"} {
		t.Run(stage, func(t *testing.T) {
			store, _ := privateEnrollmentFixture(t)
			if err := privateEnrollmentRegistry(t, store).Initialize(context.Background()); err != nil {
				t.Fatal(err)
			}
			before, err := store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			fault := &enrollmentFaultBackend{stage: stage}
			broken := store
			broken.Backend = fault
			registry := privateEnrollmentRegistry(t, broken)
			secret, err := registry.Issue(context.Background(), time.Minute)
			if err == nil || secret.Reveal() != "" || !fault.fired {
				t.Fatal("failure ignored/secret returned", err)
			}
			if _, err := registry.Issue(context.Background(), time.Minute); err == nil {
				t.Fatal("ambiguous publication blindly retried")
			}
			after, err := store.Load(context.Background())
			if stage == "intent-before" {
				if err != nil || !reflect.DeepEqual(before, after) {
					t.Fatal("pre-intent failure changed authority", err)
				}
			} else if stage == "commit-after" || stage == "close-after" {
				if err != nil || after.Document.Sequence != before.Document.Sequence+1 {
					t.Fatal("durable commit lost on restart", err)
				}
			} else if !errors.Is(err, ErrEnrollmentOutcome) {
				t.Fatal("unresolved intent enabled ordinary reads", err)
			}
			state, err := OpenPrivateState(store.Platform, nil, false)
			if err != nil {
				t.Fatal("failure leaked installation lock", err)
			}
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEnrollmentPublicationCrashHelper(t *testing.T) {
	stage := os.Getenv("EXCEL_SETUP_ENROLLMENT_CRASH")
	if stage == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_ENROLLMENT_UID"))
	if err != nil {
		t.Fatal(err)
	}
	base := os.Getenv("EXCEL_SETUP_ENROLLMENT_HOME")
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: base, ConfigDir: base, UserID: uid}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	store := PrivateEnrollmentStore{Platform: platform, Expected: snapshot.Runtime, Backend: &enrollmentFaultBackend{stage: stage, crash: true}}
	if os.Getenv("EXCEL_SETUP_ENROLLMENT_CLOSE") == "1" {
		err = privateEnrollmentRegistry(t, store).CloseBootstrap(context.Background())
	} else {
		_, err = privateEnrollmentRegistry(t, store).Issue(context.Background(), time.Minute)
	}
	t.Fatal("crash boundary not reached", err)
}

func TestPrivateEnrollmentIntentFailClosedAfterRealWriterExit(t *testing.T) {
	for _, stage := range []string{"intent-after", "prepared-after", "authority-after", "commit-before", "commit-after"} {
		t.Run(stage, func(t *testing.T) {
			store, snapshot := privateEnrollmentFixture(t)
			if err := privateEnrollmentRegistry(t, store).Initialize(context.Background()); err != nil {
				t.Fatal(err)
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, binary, "-test.run=^TestEnrollmentPublicationCrashHelper$")
			command.WaitDelay = 250 * time.Millisecond
			command.Env = []string{"EXCEL_SETUP_ENROLLMENT_CRASH=" + stage, "EXCEL_SETUP_ENROLLMENT_HOME=" + store.Platform.HomeDir,
				"EXCEL_SETUP_ENROLLMENT_UID=" + strconv.Itoa(store.Platform.UserID), "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 93 {
				t.Fatalf("unexpected crash: %v %s", err, output)
			}
			loaded, err := store.Load(context.Background())
			if stage == "commit-after" {
				if err != nil || len(loaded.Document.Invitations) != 1 {
					t.Fatal("durable post-crash state lost", err)
				}
			} else if !errors.Is(err, ErrEnrollmentOutcome) {
				t.Fatal("uncommitted authority enabled after crash", err)
			}
			state, err := OpenPrivateState(store.Platform, nil, false)
			if err != nil {
				t.Fatal("OS did not release writer lock", err)
			}
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, snapshot) {
				t.Fatal("writer exit changed core identity", err)
			}
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
			for _, folder := range []string{"auth", "recovery"} {
				data, err := os.ReadFile(filepath.Join(snapshot.Runtime.StateDir, folder, "fixture-retained-key"))
				if err != nil || string(data) != "opaque existing "+folder+" key" {
					t.Fatal("writer changed keys")
				}
			}
		})
	}
}
