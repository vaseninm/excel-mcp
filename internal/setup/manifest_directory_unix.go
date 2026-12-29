//go:build darwin || linux

package setup

import (
	"errors"
	"fmt"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

func (files *LocalManifestFiles) directoryParent() (*LocalClientFiles, ClientTarget, *os.File, error) {
	if files == nil {
		return nil, ClientTarget{}, nil, ErrInvalidModel
	}
	probe := ClientTarget{Path: path.Join(path.Dir(path.Dir(files.target.Path)), ".excel-mcp-directory-probe")}
	access := &LocalClientFiles{userID: files.platform.UserID, targets: map[ClientTarget]bool{probe: true}}
	parent, err := access.openParent(probe)
	return access, probe, parent, err
}

func (files *LocalManifestFiles) readDirectoryAt(parent *os.File) (DirectoryProof, error) {
	fd, err := unix.Openat(int(parent.Fd()), "wef", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return DirectoryProof{}, nil
	}
	if err != nil {
		return DirectoryProof{}, ErrUnsafePath
	}
	defer unix.Close(fd)
	var stat, after unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Uid != uint32(files.platform.UserID) || stat.Mode&0o7022 != 0 || stat.Mode&0o500 != 0o500 {
		return DirectoryProof{}, ErrUnsafePath
	}
	metadata, err := clientMetadata(fd, stat)
	if err != nil {
		return DirectoryProof{}, err
	}
	if unix.Fstat(fd, &after) != nil || stat.Dev != after.Dev || stat.Ino != after.Ino || stat.Mode != after.Mode || stat.Uid != after.Uid || stat.Gid != after.Gid {
		return DirectoryProof{}, ErrManifestConflict
	}
	check, err := clientMetadata(fd, after)
	if err != nil || check != metadata {
		return DirectoryProof{}, ErrManifestConflict
	}
	return DirectoryProof{Exists: true, Identity: fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), Mode: uint32(stat.Mode & 0o777), Group: stat.Gid, MetadataSHA256: metadata}, nil
}

// ReadDirectory never mkdirs, chmods or repairs shared state.
func (files *LocalManifestFiles) ReadDirectory() (DirectoryProof, error) {
	access, probe, parent, err := files.directoryParent()
	if err != nil {
		return DirectoryProof{}, err
	}
	defer parent.Close()
	proof, err := files.readDirectoryAt(parent)
	if err != nil {
		return DirectoryProof{}, err
	}
	if err = access.validateParent(parent, probe); err != nil {
		return DirectoryProof{}, err
	}
	check, err := files.readDirectoryAt(parent)
	if err != nil || check != proof {
		return DirectoryProof{}, ErrManifestConflict
	}
	return proof, nil
}

func (files *LocalManifestFiles) readDirectoryEvidence() (DirectoryProof, DirectoryProof, error) {
	access, probe, parent, err := files.directoryParent()
	if err != nil {
		return DirectoryProof{}, DirectoryProof{}, err
	}
	defer parent.Close()
	parentProof, err := readNativeClientDirectory(int(parent.Fd()), files.platform.UserID)
	if err != nil {
		return DirectoryProof{}, DirectoryProof{}, err
	}
	proof, err := files.readDirectoryAt(parent)
	if err != nil || access.validateParent(parent, probe) != nil {
		return DirectoryProof{}, DirectoryProof{}, ErrManifestConflict
	}
	checkParent, parentErr := readNativeClientDirectory(int(parent.Fd()), files.platform.UserID)
	check, err := files.readDirectoryAt(parent)
	if err != nil || parentErr != nil || check != proof || checkParent != parentProof {
		return DirectoryProof{}, DirectoryProof{}, ErrManifestConflict
	}
	return parentProof, proof, nil
}

// Creates only the exact final directory. Existing safe shared directories are
// unchanged and get no installation ownership claim or artificial intent.
// If mkdir/receipt is interrupted, reconciliation cannot adopt the directory
// from matching mode alone, nor remove it to repeat mkdir.
func (files *LocalManifestFiles) PrepareDirectoryCheckpoint(checkpoints ManifestDirectoryCheckpoints) (DirectoryProof, error) {
	if checkpoints.Intent == nil || checkpoints.Commit == nil {
		return DirectoryProof{}, ErrInvalidModel
	}
	access, probe, parent, err := files.directoryParent()
	if err != nil {
		return DirectoryProof{}, err
	}
	defer parent.Close()
	before, err := files.ReadDirectory()
	if err != nil || before.Exists {
		return before, err
	}
	if err = checkpoints.Intent(before); err != nil {
		return before, ErrManifestUnavailable
	}
	if checkpoints.Check != nil && checkpoints.Check() != nil {
		return before, ErrManifestOutcome
	}
	if err = access.validateParent(parent, probe); err != nil {
		return before, err
	}
	check, err := files.readDirectoryAt(parent)
	if err != nil || check != before {
		return before, ErrManifestConflict
	}
	if unix.Mkdirat(int(parent.Fd()), "wef", 0o700) != nil {
		return before, ErrManifestOutcome
	}
	if parent.Sync() != nil {
		return before, ErrManifestOutcome
	}
	if access.validateParent(parent, probe) != nil {
		return before, ErrManifestOutcome
	}
	after, err := files.ReadDirectory()
	if err != nil || !after.Exists || after.Mode != 0o700 || checkpoints.Commit(after) != nil {
		return after, ErrManifestOutcome
	}
	return after, nil
}
