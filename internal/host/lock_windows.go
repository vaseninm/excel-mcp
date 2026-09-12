//go:build windows

package host

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

func lockServeFile(file *os.File) error {
	overlapped := new(windows.Overlapped)
	err := windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, overlapped)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return ErrServeAlreadyRunning
	}
	if err != nil {
		return fmt.Errorf("lock serve state: %w", err)
	}
	return nil
}

func unlockServeFile(file *os.File) error {
	if err := windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, new(windows.Overlapped)); err != nil {
		return fmt.Errorf("unlock serve state: %w", err)
	}
	return nil
}
