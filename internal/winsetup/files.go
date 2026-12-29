package winsetup

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"excel-mcp/internal/setup"
)

// LocalFiles works with ordinary files of the current user.
type LocalFiles struct{}

func (LocalFiles) Kind(name string) (Kind, error) {
	info, err := os.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Missing, nil
	case err != nil:
		return Other, err
	case info.Mode().IsRegular():
		return File, nil
	case info.IsDir():
		return Directory, nil
	}
	return Other, nil
}

func (LocalFiles) Names(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names, err
}

func (files LocalFiles) Read(name string) ([]byte, error) {
	kind, err := files.Kind(name)
	if err != nil {
		return nil, err
	}
	if kind == Missing {
		return nil, fs.ErrNotExist
	}
	if kind != File {
		return nil, errors.New("not an ordinary file")
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, setup.MaxClientConfigBytes+1))
	if err == nil && len(raw) > setup.MaxClientConfigBytes {
		err = errors.New("the file is too large")
	}
	return raw, err
}

func (files LocalFiles) unchanged(name string, before []byte) error {
	current, err := files.Read(name)
	if errors.Is(err, fs.ErrNotExist) {
		if before == nil {
			return nil
		}
		return ErrChanged
	}
	if err != nil {
		return err
	}
	if before == nil || !bytes.Equal(current, before) {
		return ErrChanged
	}
	return nil
}

func (files LocalFiles) Replace(name string, before, after []byte) (result error) {
	if err := files.unchanged(name, before); err != nil {
		return err
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	temporary := filepath.Join(filepath.Dir(name), ".excel-mcp-"+hex.EncodeToString(suffix[:])+".tmp")
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if result != nil {
			_ = os.Remove(temporary)
		}
	}()
	_, err = file.Write(after)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	// Someone who holds the file open may be saving it, so every attempt looks
	// at it again. Only the moment between the look and the move is left.
	return patiently(sharingPatience, func() error {
		if err := files.unchanged(name, before); err != nil {
			return err
		}
		if before != nil {
			return replaceFile(temporary, name)
		}
		if err := createFile(temporary, name); errors.Is(err, fs.ErrExist) {
			return ErrChanged
		} else {
			return err
		}
	}, busyFile)
}

const sharingPatience = 2 * time.Second

func patiently(limit time.Duration, act func() error, passing func(error) bool) error {
	deadline := time.Now().Add(limit)
	for {
		err := act()
		if err == nil || !passing(err) || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// setFolderAside and eraseFolder rename first: a folder which is still in use
// stays whole. A repeated erase also deletes what an earlier one has left.
func setFolderAside(folder string, now time.Time) error {
	return patiently(sharingPatience, func() error { return os.Rename(folder, folder+".unfinished-"+now.UTC().Format("20060102150405.000")) }, busyFile)
}

func eraseFolder(folder string, now time.Time) error {
	renamed := patiently(sharingPatience, func() error {
		err := os.Rename(folder, folder+".removed-"+now.UTC().Format("20060102150405.000"))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}, busyFile)
	if renamed != nil {
		return renamed
	}
	entries, err := os.ReadDir(filepath.Dir(folder))
	for _, entry := range entries {
		base := filepath.Base(folder)
		if strings.HasPrefix(entry.Name(), base+".unfinished-") || strings.HasPrefix(entry.Name(), base+".removed-") {
			name := filepath.Join(filepath.Dir(folder), entry.Name())
			err = errors.Join(err, patiently(sharingPatience, func() error { return os.RemoveAll(name) }, busyFile))
		}
	}
	return err
}

func (LocalFiles) MakeDirectory(name string) error { return os.Mkdir(name, 0o700) }
