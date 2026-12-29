//go:build darwin || linux

package setup

import (
	"io/fs"
	"syscall"
)

func discoveryDirectoryOwner(info fs.FileInfo, uid int, private bool) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && (stat.Uid == uint32(uid) || !private && stat.Uid == 0)
}
