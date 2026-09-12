//go:build !windows

package host

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func lockServeFile(file *os.File) error {
	err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
		return ErrServeAlreadyRunning
	}
	if err != nil {
		return fmt.Errorf("lock serve state: %w", err)
	}
	return nil
}

func unlockServeFile(file *os.File) error {
	if err := unix.Flock(int(file.Fd()), unix.LOCK_UN); err != nil {
		return fmt.Errorf("unlock serve state: %w", err)
	}
	return nil
}
