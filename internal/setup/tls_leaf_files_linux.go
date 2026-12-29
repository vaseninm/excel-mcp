//go:build linux

package setup

import "golang.org/x/sys/unix"

func renameTLSLeafDirectory(root int, target string) error {
	return unix.Renameat2(root, tlsLeafStageDirectory, root, target, unix.RENAME_NOREPLACE)
}
