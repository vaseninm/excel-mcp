//go:build darwin

package setup

import "golang.org/x/sys/unix"

func renameTLSDirectory(root int) error {
	return renameTLSBundleDirectory(root, tlsStageDirectory, "tls")
}

func renameTLSBundleDirectory(root int, stage, target string) error {
	return unix.RenameatxNp(root, stage, root, target, unix.RENAME_EXCL)
}
