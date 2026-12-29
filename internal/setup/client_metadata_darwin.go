//go:build darwin

package setup

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path"
	"runtime"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macOS records which application wrote a file here. It replaces the value on
// every copy, and neither keeps nor removes another one on request.
var clientOriginAttribute = "com.apple.provenance"

// Private fixture-only boundary: tests cannot choose the system's own stamp.
var clientCopyCreated = func(fd int) {}

func clientMetadata(fd int, stat unix.Stat_t) (string, error) {
	full, _, err := clientMetadataDigests(fd, stat)
	return full, err
}

// The second digest omits only the system origin stamp. It proves that a new
// copy kept everything else; receipts always record the first, exact digest.
func clientMetadataDigests(fd int, stat unix.Stat_t) (string, string, error) {
	count, err := unix.Flistxattr(fd, nil)
	if err != nil || count < 0 || count > 64*1024 || stat.Flags != 0 {
		return "", "", ErrClientMetadata
	}
	// Read only the descriptor's extended security attrreference. A nonzero
	// length denotes metadata we cannot preserve with a POSIX-only rename. The
	// SDK defines a 32-bit offset/length even on 64-bit Darwin. No ACL is changed.
	attributes := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	var buffer [12]byte
	_, _, errno := unix.Syscall6(unix.SYS_FGETATTRLIST, uintptr(fd), uintptr(unsafe.Pointer(&attributes)), uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0, 0)
	runtime.KeepAlive(attributes)
	runtime.KeepAlive(buffer)
	if errno != 0 || binary.LittleEndian.Uint32(buffer[:4]) != uint32(len(buffer)) || binary.LittleEndian.Uint32(buffer[8:12]) != 0 {
		return "", "", ErrClientMetadata
	}
	names := make([]byte, count)
	actual, err := unix.Flistxattr(fd, names)
	if err != nil || actual != count || (count > 0 && names[count-1] != 0) {
		return "", "", ErrClientMetadata
	}
	var keys []string
	if count > 0 {
		keys = strings.Split(string(names[:count-1]), "\x00")
	}
	if len(keys) > 128 {
		return "", "", ErrClientMetadata
	}
	sort.Strings(keys)
	var encoded, kept bytes.Buffer
	for _, key := range keys {
		if key == "" {
			return "", "", ErrClientMetadata
		}
		size, err := unix.Fgetxattr(fd, key, nil)
		if err != nil || size < 0 || size > 64*1024 || encoded.Len()+size+len(key)+8 > 64*1024 {
			return "", "", ErrClientMetadata
		}
		value := make([]byte, size)
		actual, err := unix.Fgetxattr(fd, key, value)
		if err != nil || actual != size {
			return "", "", ErrClientMetadata
		}
		start := encoded.Len()
		_ = binary.Write(&encoded, binary.LittleEndian, uint32(len(key)))
		encoded.WriteString(key)
		_ = binary.Write(&encoded, binary.LittleEndian, uint32(len(value)))
		encoded.Write(value)
		if key != clientOriginAttribute {
			kept.Write(encoded.Bytes()[start:])
		}
	}
	return clientDigest(encoded.Bytes()), clientDigest(kept.Bytes()), nil
}

// Native descriptor-based clone preserves opaque extended attributes such as
// macOS provenance. Do not replace it with a metadata-dropping copy fallback.
// ACL-bearing/flagged files are refused by clientMetadata before cloning.
func clientTemporary(parent int, name string, before ClientFileSnapshot) (int, error) {
	if !before.Exists {
		return unix.Openat(parent, name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	}
	return cloneClientSource(parent, parent, name, before)
}

func clientBackupTemporary(destination int, name string, before ClientFileSnapshot, files *LocalClientFiles) (int, error) {
	parent, err := files.openParent(before.Target)
	if err != nil {
		return -1, err
	}
	defer parent.Close()
	return cloneClientSource(int(parent.Fd()), destination, name, before)
}

func cloneClientSource(parent, destination int, name string, before ClientFileSnapshot) (int, error) {
	source, err := unix.Openat(parent, path.Base(before.Target.Path), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, ErrClientFileConflict
	}
	file := os.NewFile(uintptr(source), "setup-client-clone-source")
	defer file.Close()
	var stat unix.Stat_t
	if unix.Fstat(source, &stat) != nil || fmt.Sprintf("%d:%d", stat.Dev, stat.Ino) != before.Stamp.Identity || stat.Uid != uint32(os.Getuid()) || stat.Mode&unix.S_IFMT != unix.S_IFREG || uint32(stat.Mode&0o777) != before.Mode || stat.Gid != before.Group || stat.Nlink != 1 {
		return -1, ErrClientFileConflict
	}
	metadata, err := clientMetadata(source, stat)
	data, readErr := io.ReadAll(io.LimitReader(file, MaxClientConfigBytes+1))
	if err != nil || readErr != nil || metadata != before.MetadataSHA256 || clientDigest(data) != before.Stamp.SHA256 {
		return -1, ErrClientFileConflict
	}
	if err := unix.Fclonefileat(source, destination, name, 0); err != nil {
		return -1, ErrClientMetadata
	}
	fd, err := unix.Openat(destination, name, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = unix.Unlinkat(destination, name, 0)
		return -1, ErrClientFileIO
	}
	clientCopyCreated(fd)
	return fd, nil
}
