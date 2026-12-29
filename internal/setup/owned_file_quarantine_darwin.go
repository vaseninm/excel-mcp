//go:build darwin

package setup

import "golang.org/x/sys/unix"

func renameOwnedFileExclusive(source int, name string, destination int, retained string) error {
	return unix.RenameatxNp(source, name, destination, retained, unix.RENAME_EXCL)
}
