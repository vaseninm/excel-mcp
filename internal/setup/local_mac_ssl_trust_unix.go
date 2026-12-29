//go:build darwin || linux

package setup

import (
	"io"
	"os"
	"path"
	"strconv"

	"golang.org/x/sys/unix"
)

func macTrustHelperStamp(filename string, userID int) (ResourceStamp, error) {
	// Native executable and its bundle directories are not writable by other
	// users; root-owned /Applications installations are allowed.
	for _, name := range []string{path.Dir(path.Dir(path.Dir(filename))), path.Dir(path.Dir(filename)), path.Dir(filename)} {
		info, err := discoveryPath(LocalReadOnlyFS{}, name)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0o022 != 0 || !discoveryDirectoryOwner(info, userID, false) {
			return ResourceStamp{}, ErrUnsafePath
		}
		fd, err := unix.Open(name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return ResourceStamp{}, ErrUnsafePath
		}
		var opened, current unix.Stat_t
		statErr := unix.Fstat(fd, &opened)
		_, metadataErr := clientMetadata(fd, opened)
		pathErr := unix.Lstat(name, &current)
		unix.Close(fd)
		if statErr != nil || metadataErr != nil || pathErr != nil || opened.Mode&unix.S_IFMT != unix.S_IFDIR ||
			opened.Mode&0o022 != 0 || opened.Uid != 0 && opened.Uid != uint32(userID) ||
			opened.Dev != current.Dev || opened.Ino != current.Ino || opened.Mode != current.Mode || opened.Uid != current.Uid {
			return ResourceStamp{}, ErrUnsafePath
		}
	}
	if _, err := discoveryPath(LocalReadOnlyFS{}, filename); err != nil {
		return ResourceStamp{}, ErrUnsafePath
	}
	fd, err := unix.Open(filename, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return ResourceStamp{}, ErrUnsafePath
	}
	file := os.NewFile(uintptr(fd), "setup-trust-helper")
	defer file.Close()
	var before, after, current unix.Stat_t
	if unix.Fstat(fd, &before) != nil || !safeMacTrustHelperStat(before, userID) {
		return ResourceStamp{}, ErrUnsafePath
	}
	metadata, err := clientMetadata(fd, before)
	if err != nil {
		return ResourceStamp{}, ErrUnsafePath
	}
	initial, err := file.Stat()
	if err != nil {
		return ResourceStamp{}, ErrUnsafePath
	}
	data, err := io.ReadAll(io.LimitReader(file, 8*1024*1024+1))
	if err != nil || int64(len(data)) != before.Size || unix.Fstat(fd, &after) != nil ||
		before.Dev != after.Dev || before.Ino != after.Ino || before.Size != after.Size || before.Mode != after.Mode ||
		before.Uid != after.Uid || before.Gid != after.Gid || before.Nlink != after.Nlink ||
		unix.Lstat(filename, &current) != nil || current.Dev != before.Dev || current.Ino != before.Ino || current.Mode != before.Mode || current.Size != before.Size {
		return ResourceStamp{}, ErrTrustConflict
	}
	final, err := file.Stat()
	finalMetadata, metaErr := clientMetadata(fd, after)
	if err != nil || metaErr != nil || finalMetadata != metadata || !final.ModTime().Equal(initial.ModTime()) {
		return ResourceStamp{}, ErrTrustConflict
	}
	return ResourceStamp{Path: filename, Identity: strconv.FormatUint(uint64(before.Dev), 10) + ":" + strconv.FormatUint(before.Ino, 10), SHA256: contentDigest(data)}, nil
}

func safeMacTrustHelperStat(info unix.Stat_t, userID int) bool {
	return info.Mode&unix.S_IFMT == unix.S_IFREG && info.Mode&0o022 == 0 &&
		info.Mode&0o100 != 0 && info.Mode&0o7000 == 0 && info.Nlink == 1 &&
		(info.Uid == 0 || info.Uid == uint32(userID)) && info.Size > 0 && info.Size <= 8*1024*1024
}

func readMacTrustPublicBundle(platform Platform, snapshot Snapshot, target TrustTarget) ([]byte, []byte, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Dir(snapshot.Runtime.TLS.CA), platform.UserID, false)
	if err != nil {
		return nil, nil, err
	}
	defer directory.Close()
	ca, err := readPrivateTrustCertificate(directory, "ca.pem")
	if err != nil {
		return nil, nil, err
	}
	// Renewal keeps the CA in place but selects a leaf in its own directory.
	leafDirectory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Dir(snapshot.Runtime.TLS.Certificate), platform.UserID, false)
	if err != nil {
		return nil, nil, err
	}
	defer leafDirectory.Close()
	chain, err := readPrivateTrustCertificate(leafDirectory, "server-chain.pem")
	if err != nil {
		return nil, nil, err
	}
	return validateMacTrustPublicBundle(ca, chain, target)
}
