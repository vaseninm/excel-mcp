//go:build darwin || linux

package setup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type failingEffectStore struct {
	ClientEffectJournalAccess
	fail, calls int
}

func (store *failingEffectStore) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	store.calls++
	if store.calls == store.fail {
		return FileEffectJournalSnapshot{}, ErrStateDurability
	}
	return store.ClientEffectJournalAccess.Publish(before, next)
}

type interruptedCheckpointFiles struct {
	CheckpointClientFiles
	afterCheckpoint func(ClientPreparedFile) error
	loseReceipt     bool
	writes          int
}

func (files *interruptedCheckpointFiles) PublishCheckpoint(before ClientFileSnapshot, data []byte, checkpoint ClientFileCheckpoint) (ClientFileSnapshot, error) {
	files.writes++
	published, err := files.CheckpointClientFiles.PublishCheckpoint(before, data, func(prepared ClientPreparedFile) error {
		if err := checkpoint(prepared); err != nil {
			return err
		}
		if files.afterCheckpoint != nil {
			return files.afterCheckpoint(prepared)
		}
		return nil
	})
	if err == nil && files.loseReceipt {
		return ClientFileSnapshot{}, ErrClientFileOutcome
	}
	return published, err
}

type verifiedFailingBackup struct{ VerifiedClientBackups }

func (*verifiedFailingBackup) Save(ClientFileSnapshot, time.Time) (ClientBackupRef, error) {
	return ClientBackupRef{}, ErrStateDurability
}

func clientEffectFixture(t *testing.T, client Client, missing bool) (*PrivateFileEffectJournal, *PrivateClientBackups, *LocalClientFiles, ClientFileSnapshot, ClientEdit, RuntimeConfig, func() time.Time) {
	t.Helper()
	data := []byte(`{"untouched":true}`)
	if client == ClientCodex {
		data = []byte("# keep this comment\nmodel='untouched'\n")
	}
	state, backups, files, before, runtime := clientPublicationFixture(t, client, data)
	if missing {
		if err := os.Rename(before.Target.Path, before.Target.Path+".fixture-retained"); err != nil {
			t.Fatal(err)
		}
		var err error
		before, err = files.Read(before.Target)
		if err != nil {
			t.Fatal(err)
		}
	}
	var edit ClientEdit
	var err error
	switch client {
	case ClientCodex:
		edit, err = EditCodex(before.Data, runtime, nil, false)
	case ClientClaudeDesktop:
		edit, err = EditClaudeDesktop(before.Data, runtime, nil, false)
	case ClientClaudeCode:
		edit, err = EditClaudeCode(before.Data, runtime, defaultClaudeProfile(), nil, false)
	case ClientGeminiCLI, ClientAntigravity:
		edit, err = editGoogleJSON(before.Data, runtime, client, nil, false)
	}
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	clock := func() time.Time { now = now.Add(time.Second); return now }
	return store, backups, files, before, edit, runtime, clock
}

const clientEffectFixtureID = "effect-v1.123456789abcdef0123456789abcdef0"

func TestJournalledClientPublicationExistingAndNewFilesAllClients(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode, ClientGeminiCLI, ClientAntigravity} {
		for _, missing := range []bool{false, true} {
			t.Run(string(client)+map[bool]string{false: "/existing", true: "/missing"}[missing], func(t *testing.T) {
				store, backups, files, before, edit, runtime, clock := clientEffectFixture(t, client, missing)
				result, err := ApplyJournalledClientEdit(files, backups, store, runtime, before, edit, clientEffectFixtureID, clock)
				if err != nil {
					t.Fatal(err)
				}
				if result.Journal == nil || result.Journal.Journal.Sequence != 4 || !result.Publication.Changed {
					t.Fatal("missing durable checkpoints")
				}
				effect := result.Journal.Journal.Effects[0]
				proof, err := ClientFileProof(result.Publication.File)
				if err != nil || effect.Phase != EffectCommitted || effect.Prepared == nil || effect.Prepared.Proof != proof || effect.Backup == nil {
					t.Fatal("unproven commit", err)
				}
				if err := backups.Verify(*effect.Backup, effect.Before); err != nil {
					t.Fatal(err)
				}
				if missing && (proof.Mode != 0o600 || proof.MetadataSHA256 == "") {
					t.Fatal("new metadata was guessed")
				}
				if _, err := os.Lstat(filepath.Join(filepath.Dir(before.Target.Path), effect.Prepared.Name)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("staging path retained after publish")
				}
				loaded, decision, err := ReconcileJournalledClientEffect(files, backups, store, clientEffectFixtureID, clock())
				if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe || loaded.Stamp != result.Journal.Stamp {
					t.Fatal("healthy commit changed/replayed", err)
				}
			})
		}
	}
}

func TestJournalledClientFailureCheckpointsDoNotBlindlyReplay(t *testing.T) {
	for _, stage := range []string{"intent", "backup", "backup-checkpoint", "prepared-checkpoint", "before-publish", "commit", "lost-receipt"} {
		for _, missing := range []bool{false, true} {
			t.Run(stage+map[bool]string{false: "/existing", true: "/missing"}[missing], func(t *testing.T) {
				store, backups, files, before, edit, runtime, clock := clientEffectFixture(t, ClientClaudeDesktop, missing)
				access := &interruptedCheckpointFiles{CheckpointClientFiles: files}
				writer := &failingEffectStore{ClientEffectJournalAccess: store}
				var sink VerifiedClientBackups = backups
				switch stage {
				case "intent":
					writer.fail = 1
				case "backup":
					sink = &verifiedFailingBackup{backups}
				case "backup-checkpoint":
					writer.fail = 2
				case "prepared-checkpoint":
					writer.fail = 3
				case "before-publish":
					access.afterCheckpoint = func(ClientPreparedFile) error { return ErrClientFileIO }
				case "commit":
					writer.fail = 4
				case "lost-receipt":
					access.loseReceipt = true
				}
				result, err := ApplyJournalledClientEdit(access, sink, writer, runtime, before, edit, clientEffectFixtureID, clock)
				if err == nil {
					t.Fatal("failure injection ignored")
				}
				current, err := files.Read(before.Target)
				if err != nil {
					t.Fatal(err)
				}
				wasPublished := stage == "commit" || stage == "lost-receipt"
				if !wasPublished && !sameClientFile(before, current) {
					t.Fatal("target changed before durable prepared checkpoint")
				}
				if stage == "intent" {
					if result.Journal != nil || access.writes != 0 {
						t.Fatal("publication before intent")
					}
					return
				}
				loaded, decision, err := ReconcileJournalledClientEffect(access, backups, store, clientEffectFixtureID, clock())
				if err != nil {
					t.Fatal(err)
				}
				if wasPublished {
					if decision.Phase != EffectCommitted || decision.RetrySafe || loaded.Journal.Effects[0].After == nil || access.writes != 1 {
						t.Fatal("lost receipt not proven by prepared inode")
					}
				} else if decision.Phase != EffectNotApplied || !decision.RetrySafe {
					t.Fatal("unpublished intent was misclassified")
				}
				if access.writes > 1 {
					t.Fatal("reconciliation replayed publication")
				}
			})
		}
	}
}

func TestJournalledClientConcurrentEditsAndPreparedSubstitutionArePreserved(t *testing.T) {
	for _, stage := range []string{"target", "prepared-content", "prepared-inode", "later-target", "backup-corrupt"} {
		t.Run(stage, func(t *testing.T) {
			store, backups, files, before, edit, runtime, clock := clientEffectFixture(t, ClientClaudeDesktop, false)
			access := &interruptedCheckpointFiles{CheckpointClientFiles: files}
			later := []byte(`{"user-edit":"preserve"}`)
			if stage != "later-target" && stage != "backup-corrupt" {
				access.afterCheckpoint = func(prepared ClientPreparedFile) error {
					filename := before.Target.Path
					if stage != "target" {
						filename = filepath.Join(filepath.Dir(filename), prepared.Name)
					}
					if stage == "prepared-inode" {
						if err := os.Rename(filename, filename+".fixture-retained"); err != nil {
							return err
						}
						return os.WriteFile(filename, edit.After, 0o600)
					}
					return os.WriteFile(filename, later, 0o600)
				}
			}
			result, err := ApplyJournalledClientEdit(access, backups, store, runtime, before, edit, clientEffectFixtureID, clock)
			if stage == "later-target" || stage == "backup-corrupt" {
				if err != nil {
					t.Fatal(err)
				}
			} else if !errors.Is(err, ErrClientFileConflict) {
				t.Fatal("substitution was published", err)
			}
			if stage == "later-target" {
				if err := os.WriteFile(before.Target.Path, later, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "backup-corrupt" {
				ref := result.Journal.Journal.Effects[0].Backup
				filename := filepath.Join(runtime.StateDir, "backups", "clients", ref.ID, "record.json")
				if err := os.WriteFile(filename, []byte(`{"invalid":true}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, decision, err := ReconcileJournalledClientEffect(files, backups, store, clientEffectFixtureID, clock())
			if stage == "backup-corrupt" {
				if err == nil {
					t.Fatal("corrupt backup trusted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wanted := EffectNotApplied
			if stage == "target" || stage == "later-target" {
				wanted = EffectConflict
			}
			if decision.Phase != wanted {
				t.Fatal("unsafe classification", decision)
			}
			actual, err := os.ReadFile(before.Target.Path)
			if err != nil {
				t.Fatal(err)
			}
			if wanted == EffectConflict && string(actual) != string(later) {
				t.Fatal("user edit clobbered")
			}
			if stage == "prepared-inode" || stage == "prepared-content" {
				prepared := result.Journal.Journal.Effects[0].Prepared
				actual, err := os.ReadFile(filepath.Join(filepath.Dir(before.Target.Path), prepared.Name))
				wanted := edit.After
				if stage == "prepared-content" {
					wanted = later
				}
				if err != nil || string(actual) != string(wanted) {
					t.Fatal("unowned staging replacement removed")
				}
				if err := CleanupReconciledClientPreparation(files, backups, store, clientEffectFixtureID); !errors.Is(err, ErrClientFileConflict) {
					t.Fatal("changed staging file removed during recovery", err)
				}
			}
		})
	}
}
