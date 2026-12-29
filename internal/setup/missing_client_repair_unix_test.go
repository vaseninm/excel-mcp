//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

func missingClientRepairFixture(t *testing.T, client Client, missingFile bool) (*PrivateState, Snapshot, *LocalClientFiles, ClientTarget, *time.Time, EnrollmentSecret) {
	t.Helper()
	state, before, files, _, target, _ := uninstallReviewFixture(t, client)
	now := before.Installation.UpdatedAt.Add(time.Minute)
	current, err := files.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	if missingFile {
		if os.Rename(target.Path, target.Path+"-retained-fixture") != nil {
			t.Fatal("retain client fixture")
		}
	} else {
		backups, _ := NewPrivateClientBackups(state)
		store, _ := NewPrivateFileEffectJournal(state)
		journal, err := store.Load()
		if err != nil {
			t.Fatal(err)
		}
		owned, err := deriveRecordedClientEntry(state, before, journal.Journal, backups, before.Installation.Resources[0])
		if err != nil {
			t.Fatal(err)
		}
		edit, err := uninstallClientEdit(current.Data, before.Runtime, state.platform, target, &owned, true)
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, target.Path, changedUnrelatedClientData(t, client, edit.After))
	}
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("release client fixture")
	}
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: before.Runtime}, before.Runtime, func() time.Time { return now }, nil)
	if err != nil || registry.Initialize(context.Background()) != nil {
		t.Fatal("client fixture ledger", err)
	}
	invitation, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := ParseAddinCredential(AddinCredentialPrefix + strings.Repeat("c", 43))
	if err != nil || registry.Redeem(context.Background(), invitation, credential) != nil {
		t.Fatal("client fixture credential", err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	return state, before, files, target, &now, credential
}

func beginMissingClient(t *testing.T, state *PrivateState, client Client, now *time.Time) (*MissingClientRepairSession, MissingClientRepairPreview, string) {
	t.Helper()
	var policies ReadOnlyFS
	if googleClient(client) {
		policies = &discoveryCatalog{t: t, dir: t.TempDir(), files: map[string]string{}}
	}
	session, preview, digest, err := BeginMissingClientRepair(context.Background(), state, client, policies, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal("client repair preview", err)
	}
	return session, preview, digest
}

func TestMissingClientRepairAllClientsPreserveCurrentUnrelatedSettingsAndKeys(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode, ClientGeminiCLI, ClientAntigravity} {
		for _, missing := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/file-missing=%t", client, missing), func(t *testing.T) {
				state, before, files, target, now, credential := missingClientRepairFixture(t, client, missing)
				prior := maintenanceFixtureTree(t, state.platform.HomeDir)
				session, preview, digest := beginMissingClient(t, state, client, now)
				if preview.Scope != "missing-owned-client-entry-only" || preview.Path != target.Path || preview.Client != client {
					t.Fatal("wrong client repair scope")
				}
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
				raw, _ := json.Marshal(session)
				if string(raw) != `"missing client entry repair session [INTERNAL]"` {
					t.Fatal("native capability serialized")
				}
				preview.Path, preview.ExpiresAt, preview.Client = path.Join(state.platform.HomeDir, "foreign.json"), preview.ExpiresAt.Add(365*24*time.Hour), ClientClaudeDesktop
				choice := maintenanceChildChoice(preview.PlanID, digest)
				result, err := RepairApprovedMissingClient(context.Background(), state, session, choice)
				if err != nil || !result.FileCommitted || result.FilePending || result.OwnershipPending || result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 ||
					result.Snapshot.Runtime.Origin != before.Runtime.Origin || result.Snapshot.Runtime.TLS != before.Runtime.TLS {
					t.Fatal("client repair failed", result.FileCommitted, result.FilePending, err)
				}
				actual, err := files.Read(target)
				sha, present, entryErr := discoveryEntry(client, actual.Data)
				if err != nil || entryErr != nil || !present || sha != session.native.owned.EntrySHA256 || !missing && !bytes.Contains(actual.Data, []byte("DO-NOT-DISPLAY")) {
					t.Fatal("entry/unrelated settings lost", err, entryErr)
				}
				if result.Snapshot.Installation.Resources[0].Stamp != (ResourceStamp{Path: target.Path, Identity: actual.Stamp.Identity, SHA256: actual.Stamp.SHA256}) {
					t.Fatal("repair ownership missing")
				}
				store, _ := NewPrivateFileEffectJournal(state)
				journal, err := store.Load()
				if err != nil || len(journal.Journal.Effects) != 2 {
					t.Fatal("repair journal", err)
				}
				effect := journal.Journal.Effects[1]
				if effect.Repair == nil || effect.Repair.Resource != before.Installation.Resources[0] || effect.Prepared == nil || effect.After == nil || effect.Prepared.Proof != *effect.After ||
					effect.Backup == nil || session.native.backups.Verify(*effect.Backup, effect.Before) != nil {
					t.Fatal("repair source/current config backup proof lost")
				}
				if _, err := RepairApprovedMissingClient(context.Background(), state, session, choice); err == nil {
					t.Fatal("repair replayed")
				}
				after := maintenanceFixtureTree(t, state.platform.HomeDir)
				for name, node := range prior {
					if name == target.Path || name == path.Join(before.Runtime.StateDir, runtimeFile) || name == path.Join(before.Runtime.StateDir, installationFile) ||
						name == path.Join(before.Runtime.StateDir, initialPublicationFile) || name == path.Join(before.Runtime.StateDir, "setup", journalFile) {
						continue
					}
					current := after[name]
					if !os.SameFile(node.info, current.info) || node.info.Mode() != current.info.Mode() || !bytes.Equal(node.data, current.data) {
						t.Fatal("unrelated/key/old backup changed", path.Base(name))
					}
				}
				platform := state.platform
				if state.Close() != nil {
					t.Fatal("release repair")
				}
				registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: result.Snapshot.Runtime}, result.Snapshot.Runtime, func() time.Time { return *now }, nil)
				if status, err := registry.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
					t.Fatal("active credential lost", err)
				}
			})
		}
	}
}

func TestMissingClientRepairConsentAndNativeChangesRefuseBeforeEffects(t *testing.T) {
	for _, issue := range []string{"cancel", "digest", "expiry", "rewind", "context", "target-changed", "manual-entry", "generation", "journal-replaced", "backup-record-replaced", "backup-data-replaced", "closed-bootstrap"} {
		t.Run(issue, func(t *testing.T) {
			state, before, _, target, now, _ := missingClientRepairFixture(t, ClientCodex, false)
			session, preview, digest := beginMissingClient(t, state, ClientCodex, now)
			choice := maintenanceChildChoice(preview.PlanID, digest)
			ctx := context.Background()
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "digest":
				choice.PreviewSHA256 = contentDigest([]byte("untrusted"))
			case "expiry":
				*now = preview.ExpiresAt
			case "rewind":
				*now = now.Add(-time.Second)
			case "context":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "target-changed":
				writeFixture(t, target.Path, []byte("new_user_setting = true\n"))
			case "manual-entry":
				writeFixture(t, target.Path, session.native.edit.After)
			case "generation":
				runtime, installation := nextPrivatePair(t, before, *now)
				if _, err := state.PublishJournalled(before, runtime, installation, *now); err != nil {
					t.Fatal(err)
				}
			case "journal-replaced":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "setup", journalFile))
			case "backup-record-replaced":
				repairReplaceFixture(t, session.native.historicalBackup.record.Target.Path)
			case "backup-data-replaced":
				repairReplaceFixture(t, session.native.historicalBackup.data.Target.Path)
			case "closed-bootstrap":
				if state.Close() != nil {
					t.Fatal("release fixture")
				}
				registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: state.platform, Expected: before.Runtime}, before.Runtime, func() time.Time { return *now }, nil)
				if registry.CloseBootstrap(ctx) != nil {
					t.Fatal("close fixture ledger")
				}
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			result, err := RepairApprovedMissingClient(ctx, state, session, choice)
			if issue == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("cancel failed", err)
				}
			} else if err == nil || result.FileCommitted || result.FilePending {
				t.Fatal("unsafe client repair applied", err)
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func TestMissingClientRepairInterruptionRetainsReceiptsWithoutReplay(t *testing.T) {
	for _, stage := range []string{"before-journal-intent", "after-journal-intent", "after-journal-backup", "after-journal-prepared", "before-file-publish", "after-file-publish", "before-journal-commit", "after-journal-commit", "ownership:before-publication", "ownership:pair:intent", "ownership:pair:installation.json:after"} {
		t.Run(stage, func(t *testing.T) {
			state, _, files, target, now, _ := missingClientRepairFixture(t, ClientCodex, false)
			session, preview, digest := beginMissingClient(t, state, ClientCodex, now)
			beforeFile, _ := files.Read(target)
			session.native.checkpoint = func(point string) error {
				if point == stage {
					return errors.New("DO-NOT-ECHO fixture secret")
				}
				return nil
			}
			choice := maintenanceChildChoice(preview.PlanID, digest)
			result, err := RepairApprovedMissingClient(context.Background(), state, session, choice)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("interruption ignored/leaked", err)
			}
			actual, readErr := files.Read(target)
			if readErr != nil {
				t.Fatal(readErr)
			}
			wantChanged := stage == "after-file-publish" || strings.Contains(stage, "journal-commit") || strings.HasPrefix(stage, "ownership:")
			if sameClientFile(beforeFile, actual) == wantChanged {
				t.Fatal("incorrect native publication outcome", stage)
			}
			if result.FileCommitted != (stage == "after-journal-commit" || strings.HasPrefix(stage, "ownership:")) {
				t.Fatal("incorrect committed result", stage)
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			if _, err := RepairApprovedMissingClient(context.Background(), state, session, choice); err == nil {
				t.Fatal("old repair replayed")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func TestMissingClientRepairRefusesExistingEntryAndUnsupportedScope(t *testing.T) {
	state, _, _, _, now, _ := missingClientRepairFixture(t, ClientCodex, false)
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	for _, client := range []Client{ClientClaudeDesktop, Client("untrusted")} {
		if session, _, _, err := BeginMissingClientRepair(context.Background(), state, client, nil, func() time.Time { return *now }, nil); err == nil || session != nil {
			t.Fatal("unowned/unsupported client selected")
		}
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
	session, _, _ := beginMissingClient(t, state, ClientCodex, now)
	writeFixture(t, session.native.file.Target.Path, session.native.edit.After)
	if session, _, _, err := BeginMissingClientRepair(context.Background(), state, ClientCodex, nil, func() time.Time { return *now }, nil); err == nil || session != nil {
		t.Fatal("matching manual entry adopted")
	}
}

func TestMissingClientRepairRecordedConfigIsNeverRestoredWhole(t *testing.T) {
	state, _, files, target, now, _ := missingClientRepairFixture(t, ClientClaudeCode, false)
	session, preview, digest := beginMissingClient(t, state, ClientClaudeCode, now)
	current, _ := files.Read(target)
	var before map[string]json.RawMessage
	if json.Unmarshal(current.Data, &before) != nil {
		t.Fatal("fixture JSON")
	}
	result, err := RepairApprovedMissingClient(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
	if err != nil || !result.FileCommitted {
		t.Fatal(err)
	}
	afterFile, _ := files.Read(target)
	var after map[string]json.RawMessage
	if json.Unmarshal(afterFile.Data, &after) != nil {
		t.Fatal("result JSON")
	}
	delete(before, "mcpServers")
	delete(after, "mcpServers")
	if !reflect.DeepEqual(before, after) {
		t.Fatal("unrelated settings changed semantically")
	}
}
