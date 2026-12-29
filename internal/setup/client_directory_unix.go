//go:build darwin || linux

package setup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"syscall"

	"golang.org/x/sys/unix"
)

func discoveryClientDirectoryAnchor(name string, info fs.FileInfo) (clientDirectoryAnchor, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !absolutePath(name) || !info.IsDir() {
		return clientDirectoryAnchor{}, ErrClientProfile
	}
	return clientDirectoryAnchor{Path: name, Identity: fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), Mode: uint32(info.Mode().Perm()), Group: stat.Gid}, nil
}

func readNativeClientDirectory(fd int, uid int) (DirectoryProof, error) {
	var stat, after unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Uid != uint32(uid) || stat.Mode&0o7022 != 0 || stat.Mode&0o500 != 0o500 {
		return DirectoryProof{}, ErrUnsafePath
	}
	metadata, err := clientMetadata(fd, stat)
	if err != nil {
		return DirectoryProof{}, err
	}
	if unix.Fstat(fd, &after) != nil || stat.Dev != after.Dev || stat.Ino != after.Ino || stat.Mode != after.Mode || stat.Uid != after.Uid || stat.Gid != after.Gid {
		return DirectoryProof{}, ErrClientFileConflict
	}
	check, err := clientMetadata(fd, after)
	if err != nil || check != metadata {
		return DirectoryProof{}, ErrClientFileConflict
	}
	return DirectoryProof{Exists: true, Identity: fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), Mode: uint32(stat.Mode & 0o777), Group: stat.Gid, MetadataSHA256: metadata}, nil
}

func (files *LocalClientFiles) clientDirectoryParent(target ClientTarget, directory string) (*LocalClientFiles, ClientTarget, *os.File, error) {
	if files == nil || !files.targets[target] || !clientDirectoryPath(target, directory) {
		return nil, ClientTarget{}, nil, ErrUnsafePath
	}
	probe := ClientTarget{Path: path.Join(path.Dir(directory), ".excel-mcp-directory-probe")}
	access := &LocalClientFiles{userID: files.userID, targets: map[ClientTarget]bool{probe: true}}
	parent, err := access.openParent(probe)
	return access, probe, parent, err
}

func (files *LocalClientFiles) clientDirectoryAt(parent *os.File, directory string) (DirectoryProof, error) {
	fd, err := unix.Openat(int(parent.Fd()), path.Base(directory), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return DirectoryProof{}, nil
	}
	if err != nil {
		return DirectoryProof{}, ErrUnsafePath
	}
	defer unix.Close(fd)
	return readNativeClientDirectory(fd, files.userID)
}

func (files *LocalClientFiles) readClientDirectory(target ClientTarget, directory string) (DirectoryProof, DirectoryProof, error) {
	access, probe, parent, err := files.clientDirectoryParent(target, directory)
	if err != nil {
		return DirectoryProof{}, DirectoryProof{}, err
	}
	defer parent.Close()
	beforeParent, err := readNativeClientDirectory(int(parent.Fd()), files.userID)
	if err != nil {
		return DirectoryProof{}, DirectoryProof{}, err
	}
	proof, err := files.clientDirectoryAt(parent, directory)
	if err != nil {
		return DirectoryProof{}, DirectoryProof{}, err
	}
	if err = access.validateParent(parent, probe); err != nil {
		return DirectoryProof{}, DirectoryProof{}, err
	}
	afterParent, err := readNativeClientDirectory(int(parent.Fd()), files.userID)
	if err != nil || beforeParent != afterParent {
		return DirectoryProof{}, DirectoryProof{}, ErrClientFileConflict
	}
	check, err := files.clientDirectoryAt(parent, directory)
	if err != nil || check != proof {
		return DirectoryProof{}, DirectoryProof{}, ErrClientFileConflict
	}
	return beforeParent, proof, nil
}

// No recursive mkdir/chmod. The workflow passes each exact missing component
// from the approved preview in ancestor order, with a durable checkpoint pair.
func (files *LocalClientFiles) prepareClientDirectory(target ClientTarget, directory string, checkpoints clientDirectoryCheckpoints) (DirectoryProof, error) {
	if checkpoints.Intent == nil || checkpoints.Check == nil || checkpoints.Commit == nil {
		return DirectoryProof{}, ErrInvalidModel
	}
	access, probe, parent, err := files.clientDirectoryParent(target, directory)
	if err != nil {
		return DirectoryProof{}, err
	}
	defer parent.Close()
	beforeParent, before, err := files.readClientDirectory(target, directory)
	if err != nil {
		return before, err
	}
	if before.Exists {
		return before, ErrClientFileConflict
	} // A changed preview never adopts an existing directory.
	if beforeParent.Mode&0o200 == 0 {
		return before, ErrClientReadOnly
	}
	if err = checkpoints.Intent(beforeParent); err != nil {
		return before, err
	}
	checkParent, check, err := files.readClientDirectory(target, directory)
	if err != nil || check != before || checkParent != beforeParent || access.validateParent(parent, probe) != nil {
		return before, ErrClientFileConflict
	}
	if err := checkpoints.Check(); err != nil {
		return before, err
	}
	if err = unix.Mkdirat(int(parent.Fd()), path.Base(directory), 0o700); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return before, ErrClientFileConflict
		}
		return before, ErrClientDirectoryOutcome
	}
	if parent.Sync() != nil || access.validateParent(parent, probe) != nil {
		return before, ErrClientDirectoryOutcome
	}
	afterParent, after, err := files.readClientDirectory(target, directory)
	if err != nil || afterParent != beforeParent || !after.Exists || after.Mode != 0o700 || checkpoints.Commit(after) != nil {
		return after, ErrClientDirectoryOutcome
	}
	return after, nil
}
