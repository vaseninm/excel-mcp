//go:build darwin || linux

package setup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

type crashCommitJournal struct{ ClientEffectJournalAccess }

func (store crashCommitJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	if next.Effects[len(next.Effects)-1].Phase == EffectCommitted {
		os.Exit(92)
	}
	return store.ClientEffectJournalAccess.Publish(before, next)
}

func TestClientEffectsCrashHelper(t *testing.T) {
	stage := os.Getenv("EXCEL_SETUP_FIXTURE_CRASH")
	if stage == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_FIXTURE_UID"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: os.Getenv("EXCEL_SETUP_FIXTURE_HOME"), ConfigDir: os.Getenv("EXCEL_SETUP_FIXTURE_CONFIG"), UserID: uid}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	owned, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	files, err := NewLocalClientFiles(uid, []ClientTarget{{Client: ClientClaudeDesktop, Path: os.Getenv("EXCEL_SETUP_FIXTURE_TARGET")}})
	if err != nil {
		t.Fatal(err)
	}
	before, err := files.Read(ClientTarget{Client: ClientClaudeDesktop, Path: os.Getenv("EXCEL_SETUP_FIXTURE_TARGET")})
	if err != nil {
		t.Fatal(err)
	}
	edit, err := EditClaudeDesktop(before.Data, owned.Runtime, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	var writer ClientEffectJournalAccess = store
	access := &interruptedCheckpointFiles{CheckpointClientFiles: files}
	if stage == "prepared" {
		access.afterCheckpoint = func(ClientPreparedFile) error { os.Exit(91); return nil }
	}
	if stage == "published" {
		writer = crashCommitJournal{store}
	}
	_, err = ApplyJournalledClientEdit(access, backups, writer, owned.Runtime, before, edit, clientEffectFixtureID, func() time.Time { return time.Now().UTC() })
	t.Fatal("crash fixture unexpectedly returned", err)
}

func TestJournalledClientRecoversAfterProcessExitBeforeAndAfterPublish(t *testing.T) {
	for _, stage := range []string{"prepared", "published"} {
		for _, missing := range []bool{false, true} {
			t.Run(stage+map[bool]string{false: "/existing", true: "/missing"}[missing], func(t *testing.T) {
				store, _, _, before, edit, _, clock := clientEffectFixture(t, ClientClaudeDesktop, missing)
				platform := store.state.platform
				if err := store.state.Close(); err != nil {
					t.Fatal(err)
				}
				binary, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				command := exec.Command(binary, "-test.run=^TestClientEffectsCrashHelper$")
				command.Env = []string{"EXCEL_SETUP_FIXTURE_CRASH=" + stage, "EXCEL_SETUP_FIXTURE_HOME=" + platform.HomeDir, "EXCEL_SETUP_FIXTURE_CONFIG=" + platform.ConfigDir,
					"EXCEL_SETUP_FIXTURE_TARGET=" + before.Target.Path, "EXCEL_SETUP_FIXTURE_UID=" + strconv.Itoa(platform.UserID), "GORACE=atexit_sleep_ms=0"}
				output, err := command.CombinedOutput()
				var exit *exec.ExitError
				wantedExit := 91
				if stage == "published" {
					wantedExit = 92
				}
				if !errors.As(err, &exit) || exit.ExitCode() != wantedExit {
					t.Fatalf("fixture did not crash at expected boundary: %v %s", err, output)
				}
				state, err := OpenPrivateState(platform, nil, false)
				if err != nil {
					t.Fatal("installation lock survived process exit", err)
				}
				defer state.Close()
				reopened, err := NewPrivateFileEffectJournal(state)
				if err != nil {
					t.Fatal(err)
				}
				backups, err := NewPrivateClientBackups(state)
				if err != nil {
					t.Fatal(err)
				}
				files, err := NewLocalClientFiles(platform.UserID, []ClientTarget{before.Target})
				if err != nil {
					t.Fatal(err)
				}
				intent, err := reopened.Load()
				if err != nil || intent.Journal.Sequence != 3 || intent.Journal.Effects[0].Phase != EffectIntent || intent.Journal.Effects[0].Prepared == nil {
					t.Fatal("lost durable prepared intent", err)
				}
				current, err := files.Read(before.Target)
				if err != nil {
					t.Fatal(err)
				}
				if stage == "prepared" && !sameClientFile(before, current) {
					t.Fatal("target changed before publication")
				}
				if stage == "published" && string(current.Data) != string(edit.After) {
					t.Fatal("published output lost")
				}
				_, decision, err := ReconcileJournalledClientEffect(files, backups, reopened, clientEffectFixtureID, clock())
				wanted := EffectNotApplied
				if stage == "published" {
					wanted = EffectCommitted
				}
				if err != nil || decision.Phase != wanted {
					t.Fatal("crash recovery failed", decision, err)
				}
				if err := CleanupReconciledClientPreparation(files, backups, reopened, clientEffectFixtureID); err != nil {
					t.Fatal(err)
				}
				prepared := intent.Journal.Effects[0].Prepared
				if _, err := os.Lstat(filepath.Join(filepath.Dir(before.Target.Path), prepared.Name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("owned staging file not cleaned")
				}
				if err := CleanupReconciledClientPreparation(files, backups, reopened, clientEffectFixtureID); err != nil {
					t.Fatal("cleanup is not idempotent", err)
				}
			})
		}
	}
}
