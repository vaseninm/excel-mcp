//go:build darwin || linux

package setup

import (
	"errors"
	"os"
	"testing"
	"time"
)

func journalledPublicationFixture(t *testing.T, client Client) (*PrivateFileEffectJournal, *PrivateClientBackups, *LocalClientFiles, ClientFileSnapshot, ClientEdit, FileEffectJournalSnapshot) {
	t.Helper()
	contents := []byte(`{"fixture":true}`)
	if client == ClientCodex {
		contents = []byte("# fixture\nmodel = 'untouched'\n")
	}
	state, backups, files, before, runtime := clientPublicationFixture(t, client, contents)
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
	proof, err := ClientFileProof(before)
	if err != nil {
		t.Fatal(err)
	}
	desired := proof
	desired.Identity = ""
	desired.SHA256 = clientDigest(edit.After)
	now := time.Now().UTC()
	effect := FileEffect{ID: "effect-v1.11111111111111111111111111111111", Generation: runtime.Generation, Kind: ResourceClient, Client: client, Path: before.Target.Path,
		Before: proof, Desired: desired, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
	journal := FileEffectJournal{Version: ModelVersion, InstallationID: runtime.InstallationID, Generation: runtime.Generation, Sequence: 1, UpdatedAt: now, Effects: []FileEffect{effect}}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	intent, err := store.Publish(nil, journal)
	if err != nil {
		t.Fatal(err)
	}
	return store, backups, files, before, edit, intent
}

func TestFileEffectJournalIntentPrecedesRealFixturePublicationAndPreservesLaterEdits(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		t.Run(string(client), func(t *testing.T) {
			store, backups, files, before, edit, intent := journalledPublicationFixture(t, client)
			readback, err := store.Load()
			if err != nil || readback.Stamp != intent.Stamp {
				t.Fatal("intent was not durable before publication")
			}
			published, err := ApplyClientEdit(files, backups, before, edit, time.Now().UTC())
			if err != nil {
				t.Fatal(err)
			}
			proof, err := ClientFileProof(published.File)
			if err != nil {
				t.Fatal(err)
			}
			next := nextJournal(intent)
			next.Effects[0], err = CommitFileEffect(next.Effects[0], proof, next.UpdatedAt)
			if err != nil {
				t.Fatal(err)
			}
			committed, err := store.Publish(&intent, next)
			if err != nil {
				t.Fatal(err)
			}
			decision, err := ReconcileFileEffect(committed.Journal.Effects[0], proof, next.UpdatedAt)
			if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe {
				t.Fatal("committed fixture could replay")
			}
			later := []byte(`{"external":"preserve"}`)
			if client == ClientCodex {
				later = []byte("# external: preserve\nmodel='changed'\n")
			}
			if err := os.WriteFile(before.Target.Path, later, os.FileMode(before.Mode)); err != nil {
				t.Fatal(err)
			}
			current, err := files.Read(before.Target)
			if err != nil {
				t.Fatal(err)
			}
			currentProof, err := ClientFileProof(current)
			if err != nil {
				t.Fatal(err)
			}
			decision, err = ReconcileFileEffect(committed.Journal.Effects[0], currentProof, next.UpdatedAt)
			if err != nil || decision.Phase != EffectConflict || decision.RetrySafe {
				t.Fatal("later edit overwritten/replayed")
			}
			actual, err := os.ReadFile(before.Target.Path)
			if err != nil || string(actual) != string(later) {
				t.Fatal("reconciler wrote target")
			}
		})
	}
}

type journalUnknownFiles struct {
	files  ClientFileAccess
	writes int
}

func (wrapper *journalUnknownFiles) Read(target ClientTarget) (ClientFileSnapshot, error) {
	return wrapper.files.Read(target)
}
func (wrapper *journalUnknownFiles) Publish(before ClientFileSnapshot, after []byte) (ClientFileSnapshot, error) {
	wrapper.writes++
	if _, err := wrapper.files.Publish(before, after); err != nil {
		return ClientFileSnapshot{}, err
	}
	return ClientFileSnapshot{}, ErrClientFileOutcome
}

func TestFileJournalLostPublishReceiptStaysUnknownAndBackupFailureIsNotApplied(t *testing.T) {
	for _, lostReceipt := range []bool{false, true} {
		store, backups, files, before, edit, intent := journalledPublicationFixture(t, ClientClaudeDesktop)
		var access ClientFileAccess = files
		var sink ClientBackupSink = backups
		unknown := &journalUnknownFiles{files: files}
		if lostReceipt {
			access = unknown
		} else {
			sink = &failingClientBackup{sink: backups, fail: true}
		}
		published, err := ApplyClientEdit(access, sink, before, edit, time.Now().UTC())
		if err == nil {
			t.Fatal("injected failure ignored")
		}
		current, readErr := files.Read(before.Target)
		if readErr != nil {
			t.Fatal(readErr)
		}
		proof, readErr := ClientFileProof(current)
		if readErr != nil {
			t.Fatal(readErr)
		}
		next := nextJournal(intent)
		decision, readErr := ReconcileFileEffect(next.Effects[0], proof, next.UpdatedAt)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if lostReceipt {
			if !errors.Is(err, ErrClientFileOutcome) || decision.Phase != EffectUnknown || decision.RetrySafe || unknown.writes != 1 || !backupIdentity(published.Backup.ID) {
				t.Fatal("lost outcome became retry permission")
			}
		} else if !errors.Is(err, ErrStateDurability) || decision.Phase != EffectNotApplied || !decision.RetrySafe {
			t.Fatal("backup failure changed target")
		}
		next.Effects[0].Phase = decision.Phase
		next.Effects[0].UpdatedAt = next.UpdatedAt
		if _, err := store.Publish(&intent, next); err != nil {
			t.Fatal("classification not durable", err)
		}
		if unknown.writes > 1 {
			t.Fatal("reconciler replayed write")
		}
	}
}
