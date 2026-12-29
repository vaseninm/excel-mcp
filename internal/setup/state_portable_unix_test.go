//go:build darwin || linux

package setup

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

// portableStateFixture runs the Windows layout in a temporary folder: there
// "C:/Users/..." is an ordinary relative path.
func portableStateFixture(t *testing.T) (Platform, StateBackend) {
	t.Helper()
	t.Chdir(t.TempDir())
	platform := Platform{OS: "windows", Arch: "amd64", HomeDir: "C:/Users/Иван Петров", ConfigDir: "C:/Users/Иван Петров/AppData/Local", UserID: 1001}
	if err := os.MkdirAll(platform.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return platform, standInBackend{}
}

func exposePrivateFile(t *testing.T, name string) {
	t.Helper()
	if err := os.Chmod(name, 0o644); err != nil {
		t.Fatal(err)
	}
}

type standInBackend struct{}

func (standInBackend) OpenPrivateDirectory(name string, _ int, create bool) (StateDirectory, error) {
	directory, err := openPortableDirectory(standInFiles{}, name, create)
	if err != nil {
		return nil, err
	}
	return directory, nil
}

type standInFiles struct{}

func (standInFiles) Pin(name string) (io.Closer, error) { return os.Open(name) }

func (standInFiles) Inspect(name string) (privateEntry, error) {
	var stat unix.Stat_t
	if err := unix.Lstat(name, &stat); err != nil {
		return privateEntry{}, err
	}
	return privateEntry{Identity: fmt.Sprintf("%x:%x", stat.Dev, stat.Ino), Directory: stat.Mode&unix.S_IFMT == unix.S_IFDIR, Regular: stat.Mode&unix.S_IFMT == unix.S_IFREG,
		Private: stat.Mode&0o077 == 0, Links: uint32(stat.Nlink), Size: stat.Size}, nil
}

func (files standInFiles) Read(name string, limit int) ([]byte, privateEntry, error) {
	entry, err := files.Inspect(name)
	if err != nil || !entry.Regular {
		return nil, entry, err
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, entry, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)))
	return data, entry, err
}

func (standInFiles) List(name string, limit int) ([]string, error) {
	directory, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	names, err := directory.Readdirnames(limit)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return names, err
}

func (standInFiles) Create(name string, data []byte) error {
	file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return errors.Join(err, file.Close())
}

func (standInFiles) CreateDirectory(name string) error { return os.Mkdir(name, 0o700) }

func (standInFiles) Move(from, to string, replace bool) error {
	if _, err := os.Lstat(to); err == nil && !replace {
		return fs.ErrExist
	}
	return os.Rename(from, to)
}

func (standInFiles) Remove(name string) error { return os.Remove(name) }

func (standInFiles) Lock(name string, create bool) (io.Closer, error) {
	flags := os.O_RDWR
	if create {
		flags |= os.O_CREATE | os.O_EXCL
	}
	file, err := os.OpenFile(name, flags, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, ErrStateLocked
	}
	return file, nil
}
