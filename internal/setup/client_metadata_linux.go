//go:build linux

package setup

import (
	"os"

	"golang.org/x/sys/unix"
)

func clientMetadata(fd int, _ unix.Stat_t) (string, error) {
	count, err := unix.Flistxattr(fd, nil)
	if err != nil || count != 0 {
		return "", ErrClientMetadata
	}
	return clientDigest(nil), nil
}

func clientMetadataDigests(fd int, stat unix.Stat_t) (string, string, error) {
	full, err := clientMetadata(fd, stat)
	return full, full, err
}

func clientTemporary(parent int, name string, _ ClientFileSnapshot) (int, error) {
	return unix.Openat(parent, name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
}

func clientBackupTemporary(parent int, name string, before ClientFileSnapshot, _ *LocalClientFiles) (int, error) {
	fd, err := clientTemporary(parent, name, before)
	if err != nil {
		return -1, ErrStateIO
	}
	file := os.NewFile(uintptr(fd), "setup-private-client-backup-copy")
	if _, err := file.Write(before.Data); err != nil {
		_ = file.Close()
		return -1, ErrStateIO
	}
	// Return the live descriptor without finalizing the os.File wrapper twice.
	duplicate, err := unix.Dup(fd)
	_ = file.Close()
	if err != nil {
		return -1, ErrStateIO
	}
	unix.CloseOnExec(duplicate)
	return duplicate, nil
}
