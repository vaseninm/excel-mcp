//go:build darwin || linux

package setup

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"golang.org/x/sys/unix"
)

func (files *LocalClientFiles) openParent(target ClientTarget) (*os.File, error) {
	if files == nil || !files.targets[target] || files.userID != os.Getuid() {
		return nil, ErrUnsafePath
	}
	fd, err := openClientReadOnlyAt(unix.AT_FDCWD, "/", true)
	if err != nil {
		return nil, ErrClientFileIO
	}
	for _, part := range strings.Split(strings.TrimPrefix(path.Dir(target.Path), "/"), "/") {
		next, err := openClientReadOnlyAt(fd, part, true)
		_ = unix.Close(fd)
		if err != nil {
			return nil, ErrUnsafePath
		}
		var stat unix.Stat_t
		if unix.Fstat(next, &stat) != nil {
			_ = unix.Close(next)
			return nil, ErrClientFileIO
		}
		if (stat.Uid != 0 && stat.Uid != uint32(files.userID)) || stat.Mode&0o022 != 0 {
			_ = unix.Close(next)
			return nil, ErrUnsafePath
		}
		fd = next
	}
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Uid != uint32(files.userID) {
		_ = unix.Close(fd)
		return nil, ErrUnsafePath
	}
	return os.NewFile(uintptr(fd), "setup-client-parent"), nil
}

func (files *LocalClientFiles) validateParent(parent *os.File, target ClientTarget) error {
	current, err := files.openParent(target)
	if err != nil {
		return err
	}
	defer current.Close()
	var old, next unix.Stat_t
	if unix.Fstat(int(parent.Fd()), &old) != nil || unix.Fstat(int(current.Fd()), &next) != nil {
		return ErrClientFileIO
	}
	if old.Dev != next.Dev || old.Ino != next.Ino {
		return ErrClientFileConflict
	}
	return nil
}

func (files *LocalClientFiles) Read(target ClientTarget) (ClientFileSnapshot, error) {
	parent, err := files.openParent(target)
	if err != nil {
		return ClientFileSnapshot{}, err
	}
	defer parent.Close()
	result, err := files.readAt(parent, target)
	if err != nil {
		return ClientFileSnapshot{}, err
	}
	if err := files.validateParent(parent, target); err != nil {
		return ClientFileSnapshot{}, err
	}
	return result, nil
}

func (files *LocalClientFiles) readAt(parent *os.File, target ClientTarget) (ClientFileSnapshot, error) {
	result := ClientFileSnapshot{Target: target}
	fd, err := openClientReadOnlyAt(int(parent.Fd()), path.Base(target.Path), false)
	if errors.Is(err, unix.ENOENT) {
		return result, nil
	}
	if err != nil {
		return ClientFileSnapshot{}, ErrUnsafePath
	}
	file := os.NewFile(uintptr(fd), "setup-client-config")
	defer file.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil {
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Uid != uint32(files.userID) || stat.Mode&0o7111 != 0 || stat.Mode&0o022 != 0 || stat.Nlink != 1 || stat.Size < 0 || stat.Size > MaxClientConfigBytes {
		return ClientFileSnapshot{}, ErrUnsafePath
	}
	metadata, err := clientMetadata(fd, stat)
	if err != nil {
		return ClientFileSnapshot{}, err
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxClientConfigBytes+1))
	if err != nil || len(data) > MaxClientConfigBytes {
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	// Detect in-place content/permission mutation during the read itself.
	var after unix.Stat_t
	if unix.Fstat(fd, &after) != nil || stat.Size != int64(len(data)) ||
		stat.Dev != after.Dev || stat.Ino != after.Ino || stat.Mode != after.Mode || stat.Uid != after.Uid || stat.Gid != after.Gid || stat.Size != after.Size || stat.Nlink != after.Nlink || stat.Mtim != after.Mtim || stat.Ctim != after.Ctim {
		return ClientFileSnapshot{}, ErrClientFileConflict
	}
	nextMetadata, err := clientMetadata(fd, after)
	if err != nil || nextMetadata != metadata {
		return ClientFileSnapshot{}, ErrClientFileConflict
	}
	result.Exists, result.Data, result.Mode, result.Group = true, data, uint32(stat.Mode&0o777), stat.Gid
	result.MetadataSHA256 = metadata
	result.Stamp = FileStamp{Identity: fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), SHA256: clientDigest(data)}
	return result, nil
}

// Returns the digest without the system origin stamp, but only for the exact
// already observed file. A changed target is a conflict, not a new baseline.
func (files *LocalClientFiles) keptMetadata(parent *os.File, before ClientFileSnapshot) (string, error) {
	fd, err := openClientReadOnlyAt(int(parent.Fd()), path.Base(before.Target.Path), false)
	if err != nil {
		return "", ErrClientFileConflict
	}
	defer unix.Close(fd)
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil {
		return "", ErrClientFileIO
	}
	full, kept, err := clientMetadataDigests(fd, stat)
	if err != nil {
		return "", err
	}
	if fmt.Sprintf("%d:%d", stat.Dev, stat.Ino) != before.Stamp.Identity || full != before.MetadataSHA256 {
		return "", ErrClientFileConflict
	}
	return kept, nil
}

func (files *LocalClientFiles) Publish(before ClientFileSnapshot, data []byte) (ClientFileSnapshot, error) {
	return files.PublishCheckpoint(before, data, func(ClientPreparedFile) error { return nil })
}

func (files *LocalClientFiles) PublishCheckpoint(before ClientFileSnapshot, data []byte, checkpoint ClientFileCheckpoint) (ClientFileSnapshot, error) {
	if checkpoint == nil {
		return ClientFileSnapshot{}, ErrInvalidModel
	}
	if len(data) > MaxClientConfigBytes {
		return ClientFileSnapshot{}, ErrClientConfig
	}
	if before.Exists && before.Mode&0o200 == 0 {
		return ClientFileSnapshot{}, ErrClientReadOnly
	}
	parent, err := files.openParent(before.Target)
	if err != nil {
		return ClientFileSnapshot{}, err
	}
	defer parent.Close()
	check := func() error {
		if err := files.validateParent(parent, before.Target); err != nil {
			return err
		}
		current, err := files.readAt(parent, before.Target)
		if err != nil {
			return err
		}
		if !sameClientFile(before, current) {
			return ErrClientFileConflict
		}
		return nil
	}
	if err := check(); err != nil {
		return ClientFileSnapshot{}, err
	}
	var random [16]byte
	if _, err := io.ReadFull(rand.Reader, random[:]); err != nil {
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	name := ".excel-mcp-client-" + hex.EncodeToString(random[:])
	root := int(parent.Fd())
	fd, err := clientTemporary(root, name, before)
	if err != nil {
		if errors.Is(err, ErrClientMetadata) || errors.Is(err, ErrClientFileConflict) || errors.Is(err, ErrUnsafePath) {
			return ClientFileSnapshot{}, err
		}
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	temporary := os.NewFile(uintptr(fd), "setup-client-publication")
	// Cleanup is restricted to the inode created by this invocation. Never
	// unlink a substituted staging path belonging to another writer.
	var stagedIdentity string
	var cleanupProof *FileProof
	defer func() {
		_ = temporary.Close()
		var current unix.Stat_t
		if unix.Fstatat(root, name, &current, unix.AT_SYMLINK_NOFOLLOW) == nil &&
			fmt.Sprintf("%d:%d", current.Dev, current.Ino) == stagedIdentity {
			if cleanupProof != nil {
				observed, err := files.readAt(parent, ClientTarget{Client: before.Target.Client, Path: path.Join(path.Dir(before.Target.Path), name)})
				if err != nil || !observed.Exists || observed.Stamp.SHA256 != cleanupProof.SHA256 || observed.Mode != cleanupProof.Mode || observed.Group != cleanupProof.Group || observed.MetadataSHA256 != cleanupProof.MetadataSHA256 {
					return
				}
			}
			_ = unix.Unlinkat(root, name, 0)
		}
	}()
	var created unix.Stat_t
	if unix.Fstat(fd, &created) != nil {
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	stagedIdentity = fmt.Sprintf("%d:%d", created.Dev, created.Ino)
	mode := uint32(0o600)
	if before.Exists {
		mode = before.Mode
		if unix.Fchown(fd, -1, int(before.Group)) != nil {
			return ClientFileSnapshot{}, ErrClientMetadata
		}
	}
	if err := temporary.Chmod(os.FileMode(mode)); err != nil {
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	if err := temporary.Truncate(0); err != nil {
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	if _, err := temporary.Write(data); err != nil {
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil {
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	metadata, kept, err := clientMetadataDigests(fd, stat)
	if err != nil {
		return ClientFileSnapshot{}, err
	}
	if before.Exists && metadata != before.MetadataSHA256 {
		source, err := files.keptMetadata(parent, before)
		if err != nil {
			return ClientFileSnapshot{}, err
		}
		if kept != source {
			return ClientFileSnapshot{}, ErrClientMetadata
		}
	}
	if err := temporary.Sync(); err != nil {
		return ClientFileSnapshot{}, ErrClientFileOutcome
	}
	if err := temporary.Close(); err != nil {
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	if parent.Sync() != nil {
		return ClientFileSnapshot{}, ErrClientFileOutcome
	}
	stagedTarget := before.Target
	stagedTarget.Path = path.Join(path.Dir(before.Target.Path), name)
	staged, err := files.readAt(parent, stagedTarget)
	if err != nil || !staged.Exists || staged.Stamp.Identity != stagedIdentity || staged.Stamp.SHA256 != clientDigest(data) || staged.Mode != mode ||
		staged.MetadataSHA256 != metadata || (before.Exists && staged.Group != before.Group) {
		return ClientFileSnapshot{}, ErrClientFileOutcome
	}
	prepared := ClientPreparedFile{Name: name, Proof: FileProof{Exists: true, Identity: staged.Stamp.Identity, SHA256: staged.Stamp.SHA256,
		Mode: staged.Mode, Group: staged.Group, MetadataSHA256: staged.MetadataSHA256}}
	if before.Exists && metadata != before.MetadataSHA256 {
		prepared.SourceMetadataSHA256 = before.MetadataSHA256
	}
	cleanupProof = &prepared.Proof
	if err := checkpoint(prepared); err != nil {
		return ClientFileSnapshot{}, err
	}
	if err := check(); err != nil {
		return ClientFileSnapshot{}, err
	}
	currentStaged, err := files.readAt(parent, stagedTarget)
	if err != nil || !sameClientFile(staged, currentStaged) {
		return ClientFileSnapshot{}, ErrClientFileConflict
	}
	if !before.Exists {
		if err := unix.Linkat(root, name, root, path.Base(before.Target.Path), 0); err != nil {
			if errors.Is(err, unix.EEXIST) {
				return ClientFileSnapshot{}, ErrClientFileConflict
			}
			return ClientFileSnapshot{}, ErrClientFileIO
		}
		if unix.Unlinkat(root, name, 0) != nil {
			return ClientFileSnapshot{}, ErrClientFileOutcome
		}
	} else if unix.Renameat(root, name, root, path.Base(before.Target.Path)) != nil {
		return ClientFileSnapshot{}, ErrClientFileIO
	}
	if parent.Sync() != nil || files.validateParent(parent, before.Target) != nil {
		return ClientFileSnapshot{}, ErrClientFileOutcome
	}
	result, err := files.readAt(parent, before.Target)
	if err != nil || !result.Exists || result.Stamp != staged.Stamp || result.Mode != staged.Mode || result.Group != staged.Group || result.MetadataSHA256 != staged.MetadataSHA256 {
		return ClientFileSnapshot{}, ErrClientFileOutcome
	}
	return result, nil
}

// CleanupPrepared removes only the recorded staging inode, never the target.
// Its workflow caller must first stop the old writer and durably reconcile the
// effect; path/name alone is not ownership or permission to remove a file.
func (files *LocalClientFiles) CleanupPrepared(target ClientTarget, prepared ClientPreparedFile) error {
	if prepared.Validate() != nil {
		return ErrInvalidModel
	}
	parent, err := files.openParent(target)
	if err != nil {
		return err
	}
	defer parent.Close()
	stagedTarget := target
	stagedTarget.Path = path.Join(path.Dir(target.Path), prepared.Name)
	current, err := files.readAt(parent, stagedTarget)
	if err != nil {
		return err
	}
	if !current.Exists {
		return files.validateParent(parent, target)
	}
	proof := FileProof{Exists: true, Identity: current.Stamp.Identity, SHA256: current.Stamp.SHA256, Mode: current.Mode, Group: current.Group, MetadataSHA256: current.MetadataSHA256}
	if proof != prepared.Proof {
		return ErrClientFileConflict
	}
	if err := files.validateParent(parent, target); err != nil {
		return err
	}
	if unix.Unlinkat(int(parent.Fd()), prepared.Name, 0) != nil {
		return ErrClientFileIO
	}
	if parent.Sync() != nil {
		return ErrClientFileOutcome
	}
	return files.validateParent(parent, target)
}
