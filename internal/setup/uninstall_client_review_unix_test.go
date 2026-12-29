//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func uninstallReviewFixture(t *testing.T, client Client) (*PrivateState, Snapshot, *LocalClientFiles, *PrivateFileEffectJournal, ClientTarget, FileEffect) {
	t.Helper()
	_, state, snapshot, files, backups, store, before, edit, clock := resourceClientFixture(t, client)
	published, err := ApplyJournalledClientEdit(files, backups, store, snapshot.Runtime, before, edit, clientEffectFixtureID, clock)
	if err != nil {
		t.Fatal(err)
	}
	owned, err := PublishCommittedFileResources(context.Background(), state, snapshot, []string{clientEffectFixtureID}, ResourceFileEvidence{Clients: files, Backups: backups}, clock())
	if err != nil {
		t.Fatal(err)
	}
	return state, owned, files, store, before.Target, published.Journal.Journal.Effects[0]
}

func changedUnrelatedClientData(t *testing.T, client Client, data []byte) []byte {
	t.Helper()
	if client == ClientCodex {
		return append([]byte("new_global = 'DO-NOT-DISPLAY'\n"), data...)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil {
		t.Fatal("invalid fixture JSON")
	}
	object["new_unrelated"] = json.RawMessage(`"DO-NOT-DISPLAY"`)
	after, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	return after
}

func TestUninstallClientReviewProvesSubtreeAfterUnrelatedEditsWithoutWrites(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		for _, replaced := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/replaced=%t", client, replaced), func(t *testing.T) {
				state, snapshot, files, store, target, _ := uninstallReviewFixture(t, client)
				current, _ := files.Read(target)
				after := changedUnrelatedClientData(t, client, current.Data)
				if replaced {
					if err := os.Rename(target.Path, target.Path+".user-owned"); err != nil {
						t.Fatal(err)
					}
				}
				writeFixture(t, target.Path, after)
				before, _ := files.Read(target)
				head, _ := store.Load()
				review, err := ObserveUninstallClients(context.Background(), state)
				if err != nil || !review.derived || len(review.items) != 1 || review.items[0].State != "owned-entry" || len(review.candidates) != 1 {
					t.Fatal("recorded subtree was not proven", err, review.Items())
				}
				candidate := review.candidates[0]
				if !candidate.edit.Changed || !sameClientFile(candidate.before, before) || !bytes.Contains(candidate.edit.After, []byte("DO-NOT-DISPLAY")) {
					t.Fatal("preview would lose unrelated settings")
				}
				_, present, err := discoveryEntry(client, candidate.edit.After)
				if err != nil || present {
					t.Fatal("pure removal preview retained own entry", err)
				}
				actual, _ := files.Read(target)
				loaded, _ := state.Load()
				journal, _ := store.Load()
				if !sameClientFile(before, actual) || !reflect.DeepEqual(loaded, snapshot) || !reflect.DeepEqual(journal, head) {
					t.Fatal("read-only review wrote external/private state")
				}
				public, _ := json.Marshal(review)
				if strings.Contains(string(public), "DO-NOT-DISPLAY") || strings.Contains(fmt.Sprintf("%#v", review), "DO-NOT-DISPLAY") {
					t.Fatal("private config leaked from review")
				}
				items := review.Items()
				items[0].State = "tampered"
				if review.items[0].State != "owned-entry" {
					t.Fatal("public metadata aliases native review")
				}
			})
		}
	}
}

func TestUninstallClientReviewPreservesEditedManagedEntryAndUnknownResources(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		t.Run(string(client), func(t *testing.T) {
			state, snapshot, files, store, target, _ := uninstallReviewFixture(t, client)
			current, _ := files.Read(target)
			var edited []byte
			if client == ClientCodex {
				edited = append(current.Data, []byte("disabled = true\n")...)
			} else {
				var root map[string]json.RawMessage
				_ = json.Unmarshal(current.Data, &root)
				var servers map[string]json.RawMessage
				_ = json.Unmarshal(root["mcpServers"], &servers)
				var entry map[string]json.RawMessage
				_ = json.Unmarshal(servers[ManagedServerName], &entry)
				entry["disabled"] = json.RawMessage("true")
				servers[ManagedServerName], _ = json.Marshal(entry)
				root["mcpServers"], _ = json.Marshal(servers)
				edited, _ = json.Marshal(root)
			}
			writeFixture(t, target.Path, edited)
			before, _ := files.Read(target)
			head, _ := store.Load()
			review, err := ObserveUninstallClients(context.Background(), state)
			if err != nil || len(review.candidates) != 0 || len(review.items) != 1 || review.items[0].State != "review-required" {
				t.Fatal("edited entry gained removal authority", err)
			}
			actual, _ := files.Read(target)
			loaded, _ := state.Load()
			journal, _ := store.Load()
			if !sameClientFile(before, actual) || !reflect.DeepEqual(loaded, snapshot) || !reflect.DeepEqual(journal, head) {
				t.Fatal("edited resource was rewritten")
			}
		})
	}
}

func TestUninstallClientReviewMissingAndUnsafeTargetsAreNotCreatedOrAdopted(t *testing.T) {
	for _, failure := range []string{"file-missing", "entry-missing", "symlink", "foreign-backup", "missing-backup", "corrupt-backup", "unsafe-backup", "corrupt-record"} {
		t.Run(failure, func(t *testing.T) {
			state, snapshot, files, store, target, receipt := uninstallReviewFixture(t, ClientCodex)
			backup := filepath.Join(snapshot.Runtime.StateDir, "backups/clients", receipt.Backup.ID)
			switch failure {
			case "file-missing":
				if os.Remove(target.Path) != nil {
					t.Fatal("fixture removal")
				}
			case "entry-missing":
				writeFixture(t, target.Path, []byte("# user removed only the entry\nmodel = 'keep'\n"))
			case "symlink":
				if os.Rename(target.Path, target.Path+".saved") != nil || os.Symlink(target.Path+".saved", target.Path) != nil {
					t.Fatal("fixture symlink")
				}
			case "foreign-backup":
				if os.Rename(backup, backup+".saved") != nil || os.Symlink(backup+".saved", backup) != nil {
					t.Fatal("fixture backup symlink")
				}
			case "missing-backup":
				if os.Rename(backup, backup+".saved") != nil {
					t.Fatal("fixture backup move")
				}
			case "corrupt-backup":
				writeFixture(t, filepath.Join(backup, "before.conf"), []byte("private fixture changed"))
			case "unsafe-backup":
				if os.Chmod(filepath.Join(backup, "before.conf"), 0o644) != nil {
					t.Fatal("fixture mode")
				}
			case "corrupt-record":
				writeFixture(t, filepath.Join(backup, "record.json"), []byte(`{"version":1,"extra":"DO-NOT-DISPLAY"}`))
			}
			head, _ := store.Load()
			review, err := ObserveUninstallClients(context.Background(), state)
			expected := "review-required"
			if failure == "file-missing" || failure == "entry-missing" {
				expected = failure
			}
			if err != nil || len(review.candidates) != 0 || review.items[0].State != expected {
				t.Fatal("unsafe or missing target accepted", failure, err, review.Items())
			}
			loaded, _ := state.Load()
			journal, _ := store.Load()
			if !reflect.DeepEqual(loaded, snapshot) || !reflect.DeepEqual(journal, head) {
				t.Fatal("refusal changed metadata")
			}
			if failure == "file-missing" {
				if _, err := files.Read(target); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Lstat(target.Path); !os.IsNotExist(err) {
					t.Fatal("missing config created")
				}
			}
		})
	}
}

func TestUninstallClientReviewRequiresRecordedOwnershipAndNoPendingEffects(t *testing.T) {
	_, state, snapshot, files, backups, store, before, edit, clock := resourceClientFixture(t, ClientClaudeDesktop)
	if _, err := ApplyJournalledClientEdit(files, backups, store, snapshot.Runtime, before, edit, clientEffectFixtureID, clock); err != nil {
		t.Fatal(err)
	}
	review, err := ObserveUninstallClients(context.Background(), state)
	if err != nil || len(review.items) != 0 || len(review.candidates) != 0 {
		t.Fatal("matching unowned command adopted", err)
	}
	owned, err := PublishCommittedFileResources(context.Background(), state, snapshot, []string{clientEffectFixtureID}, ResourceFileEvidence{Clients: files, Backups: backups}, clock())
	if err != nil {
		t.Fatal(err)
	}
	current, _ := files.Read(before.Target)
	ownedEntry := &OwnedClientEntry{InstallationID: owned.Runtime.InstallationID, Client: ClientClaudeDesktop, EntrySHA256: edit.EntrySHA256}
	remove, err := EditClaudeDesktop(current.Data, owned.Runtime, ownedEntry, true)
	if err != nil {
		t.Fatal(err)
	}
	failing := &failingEffectStore{ClientEffectJournalAccess: store, fail: 2}
	if _, err := ApplyJournalledClientEdit(files, backups, failing, owned.Runtime, current, remove, manifestEffectFixtureID, clock); err == nil {
		t.Fatal("fixture did not interrupt")
	}
	if _, err := ObserveUninstallClients(context.Background(), state); err == nil {
		t.Fatal("unresolved removal intent became fresh approval")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ObserveUninstallClients(ctx, state); err == nil {
		t.Fatal("cancelled review accepted")
	}
}

func TestPrivateClientBackupReadAbsenceIsNilAndSourceNeverRestored(t *testing.T) {
	_, backups, files, before, runtime := clientPublicationFixture(t, ClientClaudeDesktop, nil)
	edit, _ := EditClaudeDesktop(nil, runtime, nil, false)
	result, err := ApplyClientEdit(files, backups, before, edit, testNow())
	if err != nil {
		t.Fatal(err)
	}
	data, err := backups.readVerifiedSource(result.Backup, FileProof{})
	if err != nil || data != nil {
		t.Fatal("absence backup forged present bytes", err)
	}
	if actual, _ := files.Read(before.Target); !sameClientFile(actual, result.File) {
		t.Fatal("backup source read restored target")
	}
}
