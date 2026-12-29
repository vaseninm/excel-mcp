//go:build darwin || linux

package setup

import (
	"errors"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// Dedicated fixed-name read capability. Do not widen the private state/journal
// publisher's allowlist to certificate paths or accept an arbitrary filename.
func readPrivateTrustCA(directory StateDirectory) (StoredFile, error) {
	if _, ok := directory.(*portableStateDirectory); ok {
		return portableTrustCA(directory)
	}
	return readPrivateTrustCertificate(directory, "ca.pem")
}

func readPrivateTrustCertificate(directory StateDirectory, name string) (StoredFile, error) {
	if name != "ca.pem" && name != "server-chain.pem" {
		return StoredFile{}, ErrInvalidModel
	}
	local, ok := directory.(*localStateDirectory)
	if !ok {
		return StoredFile{}, ErrUnsupportedPlatform
	}
	if err := local.validateDirectory(); err != nil {
		return StoredFile{}, err
	}
	fd, err := unix.Openat(int(local.file.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return StoredFile{}, ErrStateMissing
		}
		return StoredFile{}, ErrUnsafePath
	}
	file := os.NewFile(uintptr(fd), "setup-private-trust-ca")
	defer file.Close()
	stamp, err := local.fileStamp(file)
	if err != nil {
		return StoredFile{}, err
	}
	initial, err := file.Stat()
	if err != nil {
		return StoredFile{}, ErrStateIO
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxDocumentBytes+1))
	if err != nil {
		return StoredFile{}, ErrStateIO
	}
	if len(data) > MaxDocumentBytes {
		return StoredFile{}, ErrStateCorrupt
	}
	second, err := local.fileStamp(file)
	if err != nil || stamp != second {
		return StoredFile{}, ErrStateConflict
	}
	final, err := file.Stat()
	if err != nil || final.Size() != initial.Size() || final.ModTime() != initial.ModTime() || final.Mode() != initial.Mode() {
		return StoredFile{}, ErrStateConflict
	}
	var opened, current unix.Stat_t
	if unix.Fstat(fd, &opened) != nil || unix.Fstatat(int(local.file.Fd()), name, &current, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		opened.Mode&unix.S_IFMT != unix.S_IFREG || opened.Mode&0o7777 != 0o600 || opened.Uid != uint32(local.userID) || opened.Nlink != 1 ||
		opened.Dev != current.Dev || opened.Ino != current.Ino || opened.Size != current.Size || opened.Mode != current.Mode || opened.Uid != current.Uid || opened.Nlink != current.Nlink {
		return StoredFile{}, ErrStateConflict
	}
	if _, err := clientMetadata(fd, opened); err != nil {
		return StoredFile{}, ErrUnsafePath // ACL/flags may override the apparent private mode.
	}
	if err := local.validateDirectory(); err != nil {
		return StoredFile{}, err
	}
	stamp.SHA256 = contentDigest(data)
	return StoredFile{Data: data, Stamp: stamp}, nil
}
