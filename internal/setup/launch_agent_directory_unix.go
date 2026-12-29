//go:build darwin || linux

package setup

import (
	"errors"
	"fmt"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

func (files *LocalLaunchAgentFiles) directoryParent() (*LocalClientFiles, ClientTarget, *os.File, error) {
	if files == nil {
		return nil, ClientTarget{}, nil, ErrInvalidModel
	}
	probe := ClientTarget{Path: path.Join(files.platform.HomeDir, "Library/.excel-mcp-directory-probe")}
	access := &LocalClientFiles{userID: files.platform.UserID, targets: map[ClientTarget]bool{probe: true}}
	parent, err := access.openParent(probe)
	return access, probe, parent, err
}

func (files *LocalLaunchAgentFiles) readDirectoryAt(parent *os.File) (DirectoryProof, error) {
	fd, err := unix.Openat(int(parent.Fd()), "LaunchAgents", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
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
		return DirectoryProof{}, ErrServiceConflict
	}
	check, err := clientMetadata(fd, after)
	if err != nil || check != metadata {
		return DirectoryProof{}, ErrServiceConflict
	}
	return DirectoryProof{Exists: true, Identity: fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), Mode: uint32(stat.Mode & 0o777), Group: stat.Gid, MetadataSHA256: metadata}, nil
}

// ReadDirectory never mkdirs, chmods or repairs shared state.
func (files *LocalLaunchAgentFiles) ReadDirectory() (DirectoryProof, error) {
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
		return DirectoryProof{}, ErrServiceConflict
	}
	return proof, nil
}

// Repair additionally binds the safe Library parent inode across its consent
// boundary. Library is a prerequisite, never a mkdir target in this scope.
func (files *LocalLaunchAgentFiles) readRepairDirectoryEvidence() (DirectoryProof, DirectoryProof, error) {
	access, probe, parent, err := files.directoryParent()
	if err != nil {
		return DirectoryProof{}, DirectoryProof{}, err
	}
	defer parent.Close()
	beforeParent, err := readNativeClientDirectory(int(parent.Fd()), files.platform.UserID)
	if err != nil {
		return DirectoryProof{}, DirectoryProof{}, err
	}
	directory, err := files.readDirectoryAt(parent)
	if err != nil || access.validateParent(parent, probe) != nil {
		return DirectoryProof{}, DirectoryProof{}, ErrServiceConflict
	}
	afterParent, err := readNativeClientDirectory(int(parent.Fd()), files.platform.UserID)
	check, checkErr := files.readDirectoryAt(parent)
	if err != nil || checkErr != nil || beforeParent != afterParent || check != directory {
		return DirectoryProof{}, DirectoryProof{}, ErrServiceConflict
	}
	return beforeParent, directory, nil
}

// Compatibility entry point; workflow uses both durable checkpoints below.
func (files *LocalLaunchAgentFiles) PrepareDirectory(intent func() error) error {
	if intent == nil {
		return ErrInvalidModel
	}
	_, err := files.PrepareDirectoryCheckpoint(AgentDirectoryCheckpoints{Intent: func(DirectoryProof) error { return intent() }, Commit: func(DirectoryProof) error { return nil }})
	return err
}

// Creates only the exact final directory. Existing safe shared directories are
// unchanged and get no installation ownership claim or artificial intent.
// If mkdir/receipt is interrupted, reconciliation cannot adopt the directory
// from matching mode alone, nor remove it to repeat mkdir.
func (files *LocalLaunchAgentFiles) PrepareDirectoryCheckpoint(checkpoints AgentDirectoryCheckpoints) (DirectoryProof, error) {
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
		return before, err
	}
	if err = access.validateParent(parent, probe); err != nil {
		return before, err
	}
	check, err := files.readDirectoryAt(parent)
	if err != nil || check != before {
		return before, ErrServiceConflict
	}
	if checkpoints.Check != nil {
		if err := checkpoints.Check(); err != nil {
			return before, err
		}
		// The callback can yield to another process. Revalidate the anchored
		// parent and exact absence afterwards, without adopting EEXIST.
		check, err = files.readDirectoryAt(parent)
		if err != nil || check != before || access.validateParent(parent, probe) != nil {
			return before, ErrServiceConflict
		}
	}
	if unix.Mkdirat(int(parent.Fd()), "LaunchAgents", 0o700) != nil {
		return before, ErrServiceOutcome
	}
	if parent.Sync() != nil {
		return before, ErrServiceOutcome
	}
	if access.validateParent(parent, probe) != nil {
		return before, ErrServiceOutcome
	}
	after, err := files.ReadDirectory()
	if err != nil || !after.Exists || after.Mode != 0o700 || checkpoints.Commit(after) != nil {
		return after, ErrServiceOutcome
	}
	return after, nil
}
