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
	"strconv"
	"testing"
	"time"
)

func TestPrivateEnrollmentClosureRetainsOwnerRecoveryKeysAndSurvivesRestart(t *testing.T) {
	store, before := privateEnrollmentFixture(t)
	registry := privateEnrollmentRegistry(t, store)
	if registry.Initialize(context.Background()) != nil {
		t.Fatal("fixture initialize")
	}
	invitation, err := registry.Issue(context.Background(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	credential, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 8))
	if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
		t.Fatal(err)
	}
	if err := registry.CloseBootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	committed, err := store.Load(context.Background())
	if err != nil || committed.Document.ClosedAt == nil {
		t.Fatal("durable closure missing", err)
	}
	fresh := privateEnrollmentRegistry(t, store)
	if fresh.ValidateBearer(context.Background(), credential.Reveal()) {
		t.Fatal("restart granted revoked authority")
	}
	if secret, err := fresh.Issue(context.Background(), time.Minute); err == nil || secret.Reveal() != "" {
		t.Fatal("restart reopened bootstrap")
	}
	if err := fresh.CloseBootstrap(context.Background()); err != nil {
		t.Fatal("read-only closure verification failed", err)
	}
	after, err := store.Load(context.Background())
	if err != nil || !reflect.DeepEqual(after, committed) {
		t.Fatal("restart replayed closure or changed publication", err)
	}
	for _, name := range []string{"auth", "recovery"} {
		raw, err := os.ReadFile(filepath.Join(before.Runtime.StateDir, name, "fixture-retained-key"))
		if err != nil || string(raw) != "opaque existing "+name+" key" {
			t.Fatal("closure changed retained key", err)
		}
	}
	for _, name := range []string{enrollmentFile, enrollmentPublicationFile} {
		raw, err := os.ReadFile(filepath.Join(before.Runtime.StateDir, "auth/bootstrap", name))
		if err != nil || bytes.Contains(raw, []byte(invitation.Reveal())) || bytes.Contains(raw, []byte(credential.Reveal())) {
			t.Fatal("closure persisted secret", err)
		}
	}
	state, err := OpenPrivateState(store.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	loaded, err := state.Load()
	if err != nil || !reflect.DeepEqual(loaded, before) {
		t.Fatal("closure altered installation identity", err)
	}
}

func TestPrivateEnrollmentCloseCrashNeverReopensOrRotatesKeys(t *testing.T) {
	for _, stage := range []string{"intent-after", "prepared-after", "authority-after", "commit-before", "commit-after"} {
		t.Run(stage, func(t *testing.T) {
			store, before, invitation, credential := privateRedemptionFixture(t)
			registry := privateEnrollmentRegistry(t, store)
			if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
				t.Fatal(err)
			}
			prior, err := store.Load(context.Background())
			if err != nil {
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
				"EXCEL_SETUP_ENROLLMENT_UID=" + strconv.Itoa(store.Platform.UserID), "EXCEL_SETUP_ENROLLMENT_CLOSE=1", "GORACE=atexit_sleep_ms=0"}
			_, err = command.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 93 {
				t.Fatal("expected fixture crash did not occur")
			}
			fresh := privateEnrollmentRegistry(t, store)
			if fresh.ValidateBearer(context.Background(), credential.Reveal()) {
				t.Fatal("crash reopened old bearer authority")
			}
			if secret, err := fresh.Issue(context.Background(), time.Minute); err == nil || secret.Reveal() != "" {
				t.Fatal("crash issued new invitation")
			}
			loaded, err := store.Load(context.Background())
			if stage == "commit-after" {
				if err != nil || loaded.Document.ClosedAt == nil || loaded.Document.Sequence != prior.Document.Sequence+1 {
					t.Fatal("committed closure lost after crash", err)
				}
				if fresh.CloseBootstrap(context.Background()) != nil {
					t.Fatal("committed closure readback failed")
				}
			} else {
				if !errors.Is(err, ErrEnrollmentOutcome) || fresh.CloseBootstrap(context.Background()) == nil {
					t.Fatal("pending closure resumed without explicit reconciliation", err)
				}
			}
			assertRedemptionPrivateStateRetained(t, store, before, invitation, credential)
		})
	}
}
