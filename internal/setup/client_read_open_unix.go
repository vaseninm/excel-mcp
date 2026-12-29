//go:build darwin || linux

package setup

import (
	"errors"

	"golang.org/x/sys/unix"
)

// Only descriptor opens for reading may be retried. In particular this helper
// cannot create/truncate a file or replay a publication/removal operation.
func openClientReadOnlyAt(parent int, name string, directory bool) (int, error) {
	return openClientReadOnlyAtWith(parent, name, directory, unix.Openat)
}

func openClientReadOnlyAtWith(parent int, name string, directory bool, openAt func(int, string, int, uint32) (int, error)) (int, error) {
	flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	if directory {
		flags |= unix.O_DIRECTORY
	} else {
		flags |= unix.O_NONBLOCK
	}
	for attempt := 0; attempt < 8; attempt++ {
		fd, err := openAt(parent, name, flags, 0)
		if !errors.Is(err, unix.EINTR) {
			return fd, err
		}
	}
	return -1, unix.EINTR
}
