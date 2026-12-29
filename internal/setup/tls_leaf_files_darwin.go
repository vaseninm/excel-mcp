//go:build darwin

package setup

import "golang.org/x/sys/unix"

func renameTLSLeafDirectory(root int, target string) error {
	return unix.RenameatxNp(root, tlsLeafStageDirectory, root, target, unix.RENAME_EXCL)
}
