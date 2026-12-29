//go:build darwin || linux

package setup

import (
	"errors"
	"fmt"
	"testing"

	"golang.org/x/sys/unix"
)

func TestClientReadOpenRetriesOnlyInterruptedReadDescriptors(t *testing.T) {
	for _, directory := range []bool{false, true} {
		for _, mode := range []string{"success", "interrupted", "wrapped-interruption", "interrupted-then-denied", "denied", "missing", "io", "symlink", "again", "persistent"} {
			t.Run(fmt.Sprintf("directory=%v/%s", directory, mode), func(t *testing.T) {
				calls := 0
				terminal := error(nil)
				switch mode {
				case "denied", "interrupted-then-denied":
					terminal = unix.EACCES
				case "missing":
					terminal = unix.ENOENT
				case "io":
					terminal = unix.EIO
				case "symlink":
					terminal = unix.ELOOP
				case "again":
					terminal = unix.EAGAIN
				case "persistent":
					terminal = unix.EINTR
				}
				fd, err := openClientReadOnlyAtWith(37, "owned-target", directory, func(parent int, name string, flags int, modeBits uint32) (int, error) {
					calls++
					if parent != 37 || name != "owned-target" || modeBits != 0 || flags&unix.O_ACCMODE != unix.O_RDONLY || flags&(unix.O_CREAT|unix.O_EXCL|unix.O_TRUNC|unix.O_APPEND) != 0 || flags&unix.O_NOFOLLOW == 0 || flags&unix.O_CLOEXEC == 0 {
						t.Fatal("read capability changed target, followed a link or acquired write flags")
					}
					if (flags&unix.O_DIRECTORY != 0) != directory || (flags&unix.O_NONBLOCK != 0) == directory {
						t.Fatal("directory/file read flags changed")
					}
					if calls == 1 && (mode == "interrupted" || mode == "interrupted-then-denied") {
						return -1, unix.EINTR
					}
					if calls <= 2 && mode == "wrapped-interruption" {
						return -1, fmt.Errorf("interrupted descriptor: %w", unix.EINTR)
					}
					if terminal != nil {
						return -1, terminal
					}
					return 91, nil
				})
				wantCalls := 1
				switch mode {
				case "interrupted", "interrupted-then-denied":
					wantCalls = 2
				case "wrapped-interruption":
					wantCalls = 3
				case "persistent":
					wantCalls = 8
				}
				if calls != wantCalls || !errors.Is(err, terminal) || terminal == nil && fd != 91 || terminal != nil && fd != -1 {
					t.Fatal("incorrect interrupted-read handling", calls, fd, err)
				}
			})
		}
	}
}
