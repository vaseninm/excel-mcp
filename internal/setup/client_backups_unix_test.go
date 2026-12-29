//go:build darwin || linux

package setup

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func clientPublicationFixture(t *testing.T, client Client, contents []byte) (*PrivateState, *PrivateClientBackups, *LocalClientFiles, ClientFileSnapshot, RuntimeConfig) {
	t.Helper()
	platform, store, snapshot := newState(t)
	target := ClientTarget{Client: client, Path: filepath.Join(platform.HomeDir, map[Client]string{ClientCodex: "config.toml", ClientClaudeDesktop: "claude_desktop_config.json", ClientClaudeCode: ".claude.json", ClientGeminiCLI: ".gemini/settings.json", ClientAntigravity: ".gemini/config/mcp_config.json"}[client])}
	if googleClient(client) {
		if err := os.MkdirAll(filepath.Dir(target.Path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if contents != nil {
		if err := os.WriteFile(target.Path, contents, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := NewLocalClientFiles(os.Getuid(), []ClientTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	before, err := files.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	backups, err := NewPrivateClientBackups(store)
	if err != nil {
		t.Fatal(err)
	}
	return store, backups, files, before, snapshot.Runtime
}

func TestPrivateClientBackupsAndPublicationAcrossAllAdapters(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode, ClientGeminiCLI, ClientAntigravity} {
		t.Run(string(client), func(t *testing.T) {
			contents := []byte(`{"unknown":"fixture-only","mcpServers":{"other":{"command":"keep"}}}`)
			if client == ClientCodex {
				contents = []byte("# keep\nmodel = 'fixture-only'\n[mcp_servers.other]\ncommand = 'keep'\n")
			}
			_, backups, files, before, runtime := clientPublicationFixture(t, client, contents)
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
			result, err := ApplyClientEdit(files, backups, before, edit, testNow())
			if err != nil || !result.Changed || result.File.Mode != before.Mode || result.File.MetadataSHA256 != before.MetadataSHA256 {
				t.Fatal("publication failed", err)
			}
			backupDir := filepath.Join(runtime.StateDir, "backups/clients", result.Backup.ID)
			record, err := readPrivateClientBackup(backupDir, os.Getuid(), runtime.InstallationID)
			if err != nil || record.BeforeSHA256 != before.Stamp.SHA256 || record.TargetPath != before.Target.Path || record.BeforeIdentity != before.Stamp.Identity || record.BeforeMode != before.Mode {
				t.Fatal("backup metadata mismatch", err)
			}
			data, err := os.ReadFile(filepath.Join(backupDir, "before.conf"))
			if err != nil || !bytes.Equal(data, contents) {
				t.Fatal("backup did not preserve exact original contents")
			}
			for _, directory := range []string{filepath.Join(runtime.StateDir, "backups"), filepath.Join(runtime.StateDir, "backups/clients"), backupDir} {
				info, _ := os.Stat(directory)
				if info.Mode().Perm() != 0o700 {
					t.Fatal("backup directory is not private")
				}
			}
			for _, name := range []string{"before.conf", "record.json"} {
				info, _ := os.Stat(filepath.Join(backupDir, name))
				if info.Mode().Perm() != 0o600 {
					t.Fatal("backup file is not private")
				}
			}
		})
	}
}

func TestClientPublicationMissingConfigBackupRecordsAbsenceNotEmptyFile(t *testing.T) {
	_, backups, files, before, runtime := clientPublicationFixture(t, ClientClaudeDesktop, nil)
	edit, _ := EditClaudeDesktop(nil, runtime, nil, false)
	result, err := ApplyClientEdit(files, backups, before, edit, testNow())
	if err != nil || !result.Changed || result.File.Mode != 0o600 || result.Backup.BeforeExists {
		t.Fatal("new config publication failed", err)
	}
	backupDir := filepath.Join(runtime.StateDir, "backups/clients", result.Backup.ID)
	entries, _ := os.ReadDir(backupDir)
	if len(entries) != 1 || entries[0].Name() != "record.json" {
		t.Fatal("absence backup forged an empty existing file")
	}
}

type failingClientBackup struct {
	sink   ClientBackupSink
	fail   bool
	during func()
}

func (backup *failingClientBackup) Save(before ClientFileSnapshot, now time.Time) (ClientBackupRef, error) {
	if backup.fail {
		return ClientBackupRef{}, ErrStateDurability
	}
	ref, err := backup.sink.Save(before, now)
	if err == nil && backup.during != nil {
		backup.during()
	}
	return ref, err
}

func TestClientPublicationBackupFailureAndConcurrentEditNeverClobber(t *testing.T) {
	for _, fail := range []bool{true, false} {
		_, backups, files, before, runtime := clientPublicationFixture(t, ClientClaudeDesktop, []byte(`{}`))
		edit, _ := EditClaudeDesktop(before.Data, runtime, nil, false)
		sink := &failingClientBackup{sink: backups, fail: fail, during: func() {
			if err := os.WriteFile(before.Target.Path, []byte(`{"concurrent":true}`), 0o644); err != nil {
				t.Fatal(err)
			}
		}}
		result, err := ApplyClientEdit(files, sink, before, edit, testNow())
		if fail {
			if !errors.Is(err, ErrStateDurability) || result.Changed {
				t.Fatal("backup failure ignored", err)
			}
		} else if !errors.Is(err, ErrClientFileConflict) || result.Changed || !backupIdentity(result.Backup.ID) {
			t.Fatal("concurrent edit ignored or backup lost", err)
		}
		actual, _ := os.ReadFile(before.Target.Path)
		expected := before.Data
		if !fail {
			expected = []byte(`{"concurrent":true}`)
		}
		if !bytes.Equal(actual, expected) {
			t.Fatal("clobbered client file")
		}
	}
}

func TestClientPublicationNoopDoesNotCreateBackupOrTouchUnselectedClients(t *testing.T) {
	_, backups, files, before, runtime := clientPublicationFixture(t, ClientClaudeDesktop, []byte(`{}`))
	unselected := filepath.Join(filepath.Dir(before.Target.Path), ".claude.json")
	data := []byte(`{"opaqueCredential":"fixture-only","projects":{}}`)
	if err := os.WriteFile(unselected, data, 0o600); err != nil {
		t.Fatal(err)
	}
	edit := ClientEdit{BeforeExists: true, BeforeSHA256: before.Stamp.SHA256, After: bytes.Clone(before.Data)}
	result, err := ApplyClientEdit(files, backups, before, edit, testNow())
	if err != nil || result.Changed || result.Backup.ID != "" {
		t.Fatal("no-op created effect", err)
	}
	if _, err := os.Lstat(filepath.Join(runtime.StateDir, "backups")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("no-op wrote backup directory")
	}
	actual, _ := os.ReadFile(unselected)
	if !bytes.Equal(actual, data) {
		t.Fatal("unselected profile touched")
	}
}

func TestPrivateClientBackupsBoundedAndCorruptionFailsClosed(t *testing.T) {
	_, backups, _, before, runtime := clientPublicationFixture(t, ClientClaudeDesktop, []byte(`{}`))
	for index := 0; index < MaxClientBackups; index++ {
		if _, err := backups.Save(before, testNow().Add(time.Duration(index)*time.Second)); err != nil {
			t.Fatal("bounded save failed", err)
		}
	}
	if _, err := backups.Save(before, testNow()); !errors.Is(err, ErrClientBackupFull) {
		t.Fatal("backup bound ignored", err)
	}
	entries, _ := os.ReadDir(filepath.Join(runtime.StateDir, "backups/clients"))
	if len(entries) != MaxClientBackups {
		t.Fatal("limit wrote extra backup or deleted retained one")
	}
	if err := os.WriteFile(filepath.Join(runtime.StateDir, "backups/clients", entries[0].Name(), "before.conf"), []byte(`{"tampered":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backups.Save(before, testNow()); !errors.Is(err, ErrStateCorrupt) {
		t.Fatal("corrupt backup trusted", err)
	}
}

func TestPrivateClientBackupsUnknownPartialAndSymlinkResourcesAreNotAdopted(t *testing.T) {
	for _, kind := range []string{"unknown", "partial", "symlink", "changed-mode"} {
		_, backups, _, before, runtime := clientPublicationFixture(t, ClientClaudeDesktop, []byte(`{}`))
		ref, err := backups.Save(before, testNow())
		if err != nil {
			t.Fatal(err)
		}
		base := filepath.Join(runtime.StateDir, "backups/clients")
		switch kind {
		case "unknown":
			_ = os.WriteFile(filepath.Join(base, "unknown"), []byte("fixture-only"), 0o600)
		case "partial":
			_ = os.Mkdir(filepath.Join(base, "backup-v1."+strings.Repeat("f", 32)), 0o700)
		case "symlink":
			record := filepath.Join(base, ref.ID, "record.json")
			_ = os.Rename(record, record+".saved")
			_ = os.Symlink(record+".saved", record)
		case "changed-mode":
			_ = os.Chmod(filepath.Join(base, ref.ID, "before.conf"), 0o644)
		}
		if _, err := backups.Save(before, testNow()); err == nil {
			t.Fatal("unsafe backup adopted", kind)
		}
	}
}

func TestClientOwnedRemovalAfterUserEntryChangeBlocksBeforeBackup(t *testing.T) {
	_, backups, files, before, runtime := clientPublicationFixture(t, ClientClaudeDesktop, nil)
	edit, _ := EditClaudeDesktop(nil, runtime, nil, false)
	first, err := ApplyClientEdit(files, backups, before, edit, testNow())
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(first.File.Data, []byte(`"command":`), []byte(`"disabled":true,"command":`), 1)
	if err := os.WriteFile(before.Target.Path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	current, err := files.Read(before.Target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EditClaudeDesktop(current.Data, runtime, ownedJSONEntry(runtime, ClientClaudeDesktop, edit), true); !errors.Is(err, ErrClientOwnership) {
		t.Fatal("edited managed entry removed", err)
	}
	actual, _ := os.ReadFile(before.Target.Path)
	if !bytes.Equal(actual, changed) {
		t.Fatal("user entry clobbered")
	}
}

func TestClientOwnedRemovalIsAtomicBackedUpAndPreservesUnselectedSettings(t *testing.T) {
	_, backups, files, before, runtime := clientPublicationFixture(t, ClientClaudeDesktop, []byte(`{"unknown":true,"mcpServers":{"other":{"command":"keep"}}}`))
	unselected := filepath.Join(filepath.Dir(before.Target.Path), ".claude.json")
	untouched := []byte(`{"projects":{"p":{"disabledMcpServers":["excel-live-mcp"],"hasTrustDialogAccepted":false}}}`)
	_ = os.WriteFile(unselected, untouched, 0o600)
	edit, _ := EditClaudeDesktop(before.Data, runtime, nil, false)
	first, err := ApplyClientEdit(files, backups, before, edit, testNow())
	if err != nil {
		t.Fatal(err)
	}
	remove, err := EditClaudeDesktop(first.File.Data, runtime, ownedJSONEntry(runtime, ClientClaudeDesktop, edit), true)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := ApplyClientEdit(files, backups, first.File, remove, testNow())
	if err != nil || !removed.Changed || removed.Backup.ID == first.Backup.ID {
		t.Fatal("remove not separately backed up", err)
	}
	root, _ := jsonObject(removed.File.Data)
	servers, _ := jsonObject(root["mcpServers"])
	if len(servers) != 1 || servers["other"] == nil || root["unknown"] == nil {
		t.Fatal("remove clobbered unrelated fields")
	}
	backup, _ := os.ReadFile(filepath.Join(runtime.StateDir, "backups/clients", removed.Backup.ID, "before.conf"))
	if !bytes.Equal(backup, first.File.Data) {
		t.Fatal("remove backup lost exact original settings")
	}
	actual, _ := os.ReadFile(unselected)
	if !bytes.Equal(actual, untouched) {
		t.Fatal("selected write touched unselected profile")
	}
}

type uncertainClientFiles struct{ ClientFileAccess }

func (files uncertainClientFiles) Publish(before ClientFileSnapshot, after []byte) (ClientFileSnapshot, error) {
	if _, err := files.ClientFileAccess.Publish(before, after); err != nil {
		return ClientFileSnapshot{}, err
	}
	return ClientFileSnapshot{}, ErrClientFileOutcome
}

func TestClientPublicationUnknownOutcomeRetainsBackupWithoutBlindReplay(t *testing.T) {
	_, backups, files, before, runtime := clientPublicationFixture(t, ClientClaudeDesktop, []byte(`{}`))
	edit, _ := EditClaudeDesktop(before.Data, runtime, nil, false)
	result, err := ApplyClientEdit(uncertainClientFiles{files}, backups, before, edit, testNow())
	if !errors.Is(err, ErrClientFileOutcome) || result.Changed || !backupIdentity(result.Backup.ID) {
		t.Fatal("unknown outcome treated as definite success/failure", err)
	}
	actual, _ := os.ReadFile(before.Target.Path)
	if !bytes.Equal(actual, edit.After) {
		t.Fatal("fixture did not publish before injected failure")
	}
	if _, err := ApplyClientEdit(files, backups, before, edit, testNow()); !errors.Is(err, ErrClientFileConflict) {
		t.Fatal("unknown publication blindly replayed", err)
	}
}

func TestClientReadOnlyChoicePreservedWithoutBackupOrPermissionChange(t *testing.T) {
	_, backups, files, before, runtime := clientPublicationFixture(t, ClientClaudeDesktop, []byte(`{}`))
	_ = os.Chmod(before.Target.Path, 0o400)
	before, err := files.Read(before.Target)
	if err != nil {
		t.Fatal(err)
	}
	edit, _ := EditClaudeDesktop(before.Data, runtime, nil, false)
	if _, err := ApplyClientEdit(files, backups, before, edit, testNow()); !errors.Is(err, ErrClientReadOnly) {
		t.Fatal("read-only choice bypassed", err)
	}
	if _, err := os.Lstat(filepath.Join(runtime.StateDir, "backups")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read-only refusal created a backup")
	}
	info, _ := os.Stat(before.Target.Path)
	if info.Mode().Perm() != 0o400 {
		t.Fatal("read-only permissions changed")
	}
}
