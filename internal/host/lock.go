package host

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

var (
	ErrServeAlreadyRunning = errors.New("serve already owns this state directory")
	ErrInvalidStateDir     = errors.New("invalid serve state directory")
)

type serveLock struct {
	file *os.File
}

func acquireServeLock(directory string) (*serveLock, error) {
	if directory == "" {
		return nil, fmt.Errorf("%w: path is required", ErrInvalidStateDir)
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, fmt.Errorf("create serve state directory: %w", err)
	}
	info, err := os.Lstat(directory)
	if err != nil {
		return nil, fmt.Errorf("stat serve state directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("%w: state path must be a regular directory", ErrInvalidStateDir)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%w: state directory permissions must be owner-only", ErrInvalidStateDir)
	}
	path := filepath.Join(directory, "serve.lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open serve lock: %w", err)
	}
	if err := lockServeFile(file); err != nil {
		_ = file.Close()
		return nil, err
	}
	return &serveLock{file: file}, nil
}

func (lock *serveLock) Close() error {
	if lock == nil || lock.file == nil {
		return nil
	}
	file := lock.file
	lock.file = nil
	unlockErr := unlockServeFile(file)
	closeErr := file.Close()
	return errors.Join(unlockErr, closeErr)
}
