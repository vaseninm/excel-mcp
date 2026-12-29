//go:build !darwin && !linux

package setup

import "io/fs"

func discoveryDirectoryOwner(fs.FileInfo, int, bool) bool { return false }
