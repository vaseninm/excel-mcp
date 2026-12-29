//go:build linux

package setup

import "golang.org/x/sys/unix"

func renameOwnedFileExclusive(source int, name string, destination int, retained string) error {
	return unix.Renameat2(source, name, destination, retained, unix.RENAME_NOREPLACE)
}
