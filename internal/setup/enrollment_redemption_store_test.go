//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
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

func privateRedemptionFixture(t *testing.T) (PrivateEnrollmentStore, Snapshot, EnrollmentSecret, EnrollmentSecret) {
	t.Helper()
	store, snapshot := privateEnrollmentFixture(t)
	registry := privateEnrollmentRegistry(t, store)
	if err := registry.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	invitation, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 11))
	if err != nil {
		t.Fatal(err)
	}
	return store, snapshot, invitation, credential
}

func assertRedemptionPrivateStateRetained(t *testing.T, store PrivateEnrollmentStore, snapshot Snapshot, secrets ...EnrollmentSecret) {
	t.Helper()
	state, err := OpenPrivateState(store.Platform, nil, false)
	if err != nil {
		t.Fatal("enrollment left the installation locked", err)
	}
	after, err := state.Load()
	closeErr := state.Close()
	if err != nil || closeErr != nil || !reflect.DeepEqual(after, snapshot) {
		t.Fatal("redemption changed installation identity/runtime", err, closeErr)
	}
	for _, folder := range []string{"auth", "recovery"} {
		data, err := os.ReadFile(filepath.Join(snapshot.Runtime.StateDir, folder, "fixture-retained-key"))
		if err != nil || string(data) != "opaque existing "+folder+" key" {
			t.Fatal("redemption changed an owner/recovery key", err)
		}
	}
	root := filepath.Join(snapshot.Runtime.StateDir, "auth/bootstrap")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := filepath.Join(root, entry.Name())
		info, err := os.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Fatal("redemption weakened private file modes", err)
		}
		raw, err := os.ReadFile(name)
		if err != nil || bytes.Contains(raw, []byte(InvitationPrefix)) || bytes.Contains(raw, []byte(AddinCredentialPrefix)) {
			t.Fatal("redemption wrote raw token material", err)
		}
		for _, secret := range secrets {
			if secret.Reveal() != "" && bytes.Contains(raw, []byte(secret.Reveal())) {
				t.Fatal("redemption persisted a raw secret")
			}
		}
	}
}

func TestPrivateEnrollmentRedemptionSurvivesLostResponseAndRestart(t *testing.T) {
	store, snapshot, invitation, credential := privateRedemptionFixture(t)
	registry := privateEnrollmentRegistry(t, store)
	if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
		t.Fatal(err)
	}
	before, err := store.Load(context.Background())
	if err != nil || len(before.Document.Credentials) != 1 || before.Document.Invitations[0].Phase != InvitationConsumed {
		t.Fatal("consume was not durable", err)
	}
	// The response is deliberately not used to recover; prove possession of the
	// key persisted by the taskpane before POST, with a fresh registry/store.
	restarted, err := NewEnrollmentRegistry(store, store.Expected, func() time.Time { return testNow().Add(time.Hour) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if status, err := restarted.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
		t.Fatal("committed identity could not recover the lost response", err)
	}
	other, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 12))
	if status, err := restarted.Status(context.Background(), other); !errors.Is(err, ErrEnrollmentDenied) || status != "" {
		t.Fatal("different claimant learned an identity status")
	}
	for _, candidate := range []EnrollmentSecret{credential, other} {
		if err := restarted.Redeem(context.Background(), invitation, candidate); !errors.Is(err, ErrEnrollmentDenied) {
			t.Fatal("restart replayed a consumed invitation", err)
		}
	}
	after, err := store.Load(context.Background())
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("status/replay changed durable authority", err)
	}
	assertRedemptionPrivateStateRetained(t, store, snapshot, invitation, credential)
}

func TestPrivateEnrollmentUnusableInvitationsRemainUnusableAfterRestart(t *testing.T) {
	for _, action := range []string{"cancel", "replace", "expire", "consume", "revoke"} {
		t.Run(action, func(t *testing.T) {
			store, snapshot, invitation, credential := privateRedemptionFixture(t)
			registry := privateEnrollmentRegistry(t, store)
			now := testNow()
			switch action {
			case "cancel":
				if err := registry.CancelPending(context.Background()); err != nil {
					t.Fatal(err)
				}
			case "replace":
				registry.random = bytes.NewReader(bytes.Repeat([]byte{13}, 32))
				if _, err := registry.Issue(context.Background(), time.Minute); err != nil {
					t.Fatal(err)
				}
			case "expire":
				now = now.Add(MaxInvitationLifetime)
			case "consume", "revoke":
				if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
					t.Fatal(err)
				}
				if action == "revoke" {
					if err := registry.Revoke(context.Background(), enrollmentDigest(store.Expected.InstallationID, store.Expected.Origin, credential)); err != nil {
						t.Fatal(err)
					}
				}
			}
			before, err := store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			restarted, err := NewEnrollmentRegistry(store, store.Expected, func() time.Time { return now }, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := restarted.Redeem(context.Background(), invitation, credential); !errors.Is(err, ErrEnrollmentDenied) {
				t.Fatal("restart revived an unusable invitation", err)
			}
			status, statusErr := restarted.Status(context.Background(), credential)
			if action == "consume" {
				if statusErr != nil || status != EnrollmentValid {
					t.Fatal("restart lost the enrolled identity", statusErr)
				}
			} else if action == "revoke" {
				if statusErr != nil || status != EnrollmentRevoked {
					t.Fatal("restart forgot irreversible revocation", statusErr)
				}
			} else if !errors.Is(statusErr, ErrEnrollmentDenied) || status != "" {
				t.Fatal("uncommitted candidate received a status", statusErr)
			}
			after, err := store.Load(context.Background())
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("denied enrollment/status changed private authority", err)
			}
			assertRedemptionPrivateStateRetained(t, store, snapshot, invitation, credential)
		})
	}
}

func TestPrivateEnrollmentRedemptionFailuresWithholdSuccessAndCrossInstanceAuthority(t *testing.T) {
	for _, stage := range []string{"intent-before", "intent-after", "prepared-before", "prepared-after", "authority-after", "commit-before", "commit-after", "close-after"} {
		t.Run(stage, func(t *testing.T) {
			store, snapshot, invitation, credential := privateRedemptionFixture(t)
			before, err := store.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			fault := &enrollmentFaultBackend{stage: stage}
			broken := store
			broken.Backend = fault
			registry := privateEnrollmentRegistry(t, broken)
			if err := registry.Redeem(context.Background(), invitation, credential); !errors.Is(err, ErrEnrollmentOutcome) || !fault.fired {
				t.Fatal("durability failure acknowledged success", err)
			}
			if err := registry.Redeem(context.Background(), invitation, credential); err == nil {
				t.Fatal("failed instance blindly retried redemption")
			}
			if status, err := registry.Status(context.Background(), credential); err == nil || status != "" {
				t.Fatal("failed instance authenticated uncertain authority")
			}
			// Use an independent non-faulting registry: in-memory failure state
			// alone is not enough to prevent a half-published token authenticating.
			restarted := privateEnrollmentRegistry(t, store)
			status, statusErr := restarted.Status(context.Background(), credential)
			after, loadErr := store.Load(context.Background())
			switch stage {
			case "intent-before":
				if !errors.Is(statusErr, ErrEnrollmentDenied) || status != "" || loadErr != nil || !reflect.DeepEqual(before, after) {
					t.Fatal("pre-intent failure created authority", statusErr, loadErr)
				}
				if err := restarted.Redeem(context.Background(), invitation, credential); err != nil {
					t.Fatal("unchanged committed invitation was not retryable", err)
				}
			case "commit-after", "close-after":
				if statusErr != nil || status != EnrollmentValid || loadErr != nil || len(after.Document.Credentials) != 1 {
					t.Fatal("durable lost acknowledgement was not recoverable", statusErr, loadErr)
				}
				if err := restarted.Redeem(context.Background(), invitation, credential); !errors.Is(err, ErrEnrollmentDenied) {
					t.Fatal("committed invitation could be replayed", err)
				}
			default:
				if statusErr == nil || status != "" || !errors.Is(loadErr, ErrEnrollmentOutcome) {
					t.Fatal("unresolved intent enabled cross-instance authentication", statusErr, loadErr)
				}
				if err := restarted.Redeem(context.Background(), invitation, credential); err == nil {
					t.Fatal("unresolved intent replayed on restart")
				}
			}
			assertRedemptionPrivateStateRetained(t, store, snapshot, invitation, credential)
		})
	}
}

func TestEnrollmentRedemptionCrashHelper(t *testing.T) {
	stage := os.Getenv("EXCEL_SETUP_REDEEM_CRASH")
	if stage == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_REDEEM_UID"))
	if err != nil {
		t.Fatal(err)
	}
	base := os.Getenv("EXCEL_SETUP_REDEEM_HOME")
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
	// Fixed fixture tokens, not secrets passed through process argv/environment.
	invitation, _ := ParseInvitation(enrollmentToken(InvitationPrefix, 7))
	credential, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 11))
	err = privateEnrollmentRegistry(t, store).Redeem(context.Background(), invitation, credential)
	t.Fatal("crash boundary not reached", err)
}

func TestPrivateEnrollmentRedemptionAfterRealWriterExit(t *testing.T) {
	for _, stage := range []string{"intent-after", "prepared-after", "authority-after", "commit-before", "commit-after"} {
		t.Run(stage, func(t *testing.T) {
			store, snapshot, invitation, credential := privateRedemptionFixture(t)
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, binary, "-test.run=^TestEnrollmentRedemptionCrashHelper$")
			command.WaitDelay = 250 * time.Millisecond
			command.Env = []string{"EXCEL_SETUP_REDEEM_CRASH=" + stage, "EXCEL_SETUP_REDEEM_HOME=" + store.Platform.HomeDir,
				"EXCEL_SETUP_REDEEM_UID=" + strconv.Itoa(store.Platform.UserID), "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 93 {
				t.Fatalf("unexpected crash exit: %v %s", err, output)
			}
			registry := privateEnrollmentRegistry(t, store)
			status, statusErr := registry.Status(context.Background(), credential)
			loaded, loadErr := store.Load(context.Background())
			if stage == "commit-after" {
				if statusErr != nil || status != EnrollmentValid || loadErr != nil || len(loaded.Document.Credentials) != 1 {
					t.Fatal("durable consumed identity lost after process exit", statusErr, loadErr)
				}
				if err := registry.Redeem(context.Background(), invitation, credential); !errors.Is(err, ErrEnrollmentDenied) {
					t.Fatal("consumed invitation replayed after process exit", err)
				}
			} else {
				if statusErr == nil || status != "" || !errors.Is(loadErr, ErrEnrollmentOutcome) {
					t.Fatal("uncommitted authority enabled after process exit", statusErr, loadErr)
				}
				if err := registry.Redeem(context.Background(), invitation, credential); err == nil {
					t.Fatal("writer exit led to blind replay")
				}
			}
			assertRedemptionPrivateStateRetained(t, store, snapshot, invitation, credential)
		})
	}
}
