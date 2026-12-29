//go:build darwin || linux

package setup

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func clientFilesFixture(t *testing.T, client Client, before []byte, mode os.FileMode) (*LocalClientFiles, ClientTarget) {
	t.Helper()
	platform := statePlatform(t)
	basename := map[Client]string{ClientCodex: "config.toml", ClientClaudeDesktop: "claude_desktop_config.json", ClientClaudeCode: ".claude.json", ClientGeminiCLI: "settings.json", ClientAntigravity: "mcp_config.json"}[client]
	target := ClientTarget{Client: client, Path: filepath.Join(platform.HomeDir, basename)}
	if before != nil {
		if err := os.WriteFile(target.Path, before, mode); err != nil {
			t.Fatal(err)
		}
	}
	files, err := NewLocalClientFiles(os.Getuid(), []ClientTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	return files, target
}

func TestClientFilesReadAndAtomicPublishPreserveModeAndGroup(t *testing.T) {
	for _, mode := range []os.FileMode{0o600, 0o640, 0o644} {
		files, target := clientFilesFixture(t, ClientClaudeDesktop, []byte(`{"unchanged":true}`), mode)
		before, err := files.Read(target)
		if err != nil || !before.Exists || before.Mode != uint32(mode) || before.Stamp.SHA256 != clientDigest(before.Data) {
			t.Fatal("read failed", err)
		}
		after, err := files.Publish(before, []byte(`{"unchanged":true,"mcpServers":{}}`))
		if err != nil || !after.Exists || after.Mode != before.Mode || after.Group != before.Group || after.Stamp.Identity == before.Stamp.Identity {
			t.Fatal("atomic publish failed", err)
		}
		data, err := os.ReadFile(target.Path)
		if err != nil || !bytes.Equal(data, after.Data) {
			t.Fatal("publication did not match read-back")
		}
		entries, _ := os.ReadDir(filepath.Dir(target.Path))
		if len(entries) != 1 {
			t.Fatal("publication temporary was not cleaned")
		}
	}
}

func TestClientFilesAbsentReadNeverCreatesAndNewFileIsPrivate(t *testing.T) {
	files, target := clientFilesFixture(t, ClientCodex, nil, 0)
	before, err := files.Read(target)
	if err != nil || before.Exists || before.Stamp != (FileStamp{}) || before.Data != nil {
		t.Fatal("missing config was adopted or created", err)
	}
	entries, _ := os.ReadDir(filepath.Dir(target.Path))
	if len(entries) != 0 {
		t.Fatal("read-only check wrote files")
	}
	after, err := files.Publish(before, []byte("model = 'keep'\n"))
	if err != nil || !after.Exists || after.Mode != 0o600 {
		t.Fatal("new config is not private", err)
	}
}

func TestClientFilesCASRejectsContentIdentityPermissionAndExistenceChanges(t *testing.T) {
	for _, mutate := range []func(*testing.T, ClientTarget){
		func(t *testing.T, target ClientTarget) {
			_ = os.WriteFile(target.Path, []byte(`{"changed":true}`), 0o600)
		},
		func(t *testing.T, target ClientTarget) {
			_ = os.Rename(target.Path, target.Path+".saved")
			_ = os.WriteFile(target.Path, []byte(`{}`), 0o600)
		},
		func(t *testing.T, target ClientTarget) { _ = os.Chmod(target.Path, 0o644) },
		func(t *testing.T, target ClientTarget) { _ = os.Rename(target.Path, target.Path+".saved") },
	} {
		files, target := clientFilesFixture(t, ClientClaudeDesktop, []byte(`{}`), 0o600)
		before, err := files.Read(target)
		if err != nil {
			t.Fatal(err)
		}
		mutate(t, target)
		if _, err := files.Publish(before, []byte(`{"ours":true}`)); !errors.Is(err, ErrClientFileConflict) {
			t.Fatal("concurrent change overwritten", err)
		}
	}
	files, target := clientFilesFixture(t, ClientClaudeDesktop, nil, 0)
	before, _ := files.Read(target)
	_ = os.WriteFile(target.Path, []byte(`{"foreign":true}`), 0o600)
	if _, err := files.Publish(before, []byte(`{"ours":true}`)); !errors.Is(err, ErrClientFileConflict) {
		t.Fatal("new foreign target overwritten", err)
	}
}

func TestClientFilesRefuseSymlinkHardlinkBadModeSpecialFileAndForeignCapability(t *testing.T) {
	for _, kind := range []string{"symlink", "hardlink", "world-write", "executable", "directory", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			files, target := clientFilesFixture(t, ClientClaudeDesktop, nil, 0)
			other := target.Path + ".other"
			_ = os.WriteFile(other, []byte(`{}`), 0o600)
			switch kind {
			case "symlink":
				_ = os.Symlink(other, target.Path)
			case "hardlink":
				_ = os.Link(other, target.Path)
			case "world-write":
				_ = os.WriteFile(target.Path, []byte(`{}`), 0o600)
				_ = os.Chmod(target.Path, 0o666)
			case "executable":
				_ = os.WriteFile(target.Path, []byte(`{}`), 0o700)
			case "directory":
				_ = os.Mkdir(target.Path, 0o700)
			case "fifo":
				_ = unix.Mkfifo(target.Path, 0o600)
			}
			if _, err := files.Read(target); !errors.Is(err, ErrUnsafePath) {
				t.Fatal("unsafe target accepted", err)
			}
		})
	}
	files, target := clientFilesFixture(t, ClientClaudeDesktop, []byte(`{}`), 0o600)
	if _, err := files.Read(ClientTarget{Client: ClientClaudeCode, Path: filepath.Join(filepath.Dir(target.Path), ".claude.json")}); !errors.Is(err, ErrUnsafePath) {
		t.Fatal("unselected client read")
	}
	files.userID++
	if _, err := files.Read(target); !errors.Is(err, ErrUnsafePath) {
		t.Fatal("foreign owner accepted")
	}
}

func TestClientFilesRefuseSymlinkOrWritableParentComponents(t *testing.T) {
	platform := statePlatform(t)
	real := filepath.Join(platform.HomeDir, "real")
	_ = os.Mkdir(real, 0o700)
	link := filepath.Join(platform.HomeDir, "alias")
	_ = os.Symlink(real, link)
	for _, directory := range []string{link, real} {
		if directory == real {
			_ = os.Chmod(real, 0o777)
		}
		target := ClientTarget{Client: ClientCodex, Path: filepath.Join(directory, "config.toml")}
		files, _ := NewLocalClientFiles(os.Getuid(), []ClientTarget{target})
		if _, err := files.Read(target); !errors.Is(err, ErrUnsafePath) {
			t.Fatal("unsafe parent accepted", err)
		}
	}
}
