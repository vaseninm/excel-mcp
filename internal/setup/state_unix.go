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
	"time"

	"golang.org/x/sys/unix"
)

type localStateDirectory struct {
	file   *os.File
	lock   *os.File
	userID int
	path   string
}

func (LocalStateBackend) OpenPrivateDirectory(directory string, userID int, create bool) (StateDirectory, error) {
	if !absolutePath(directory) || userID != os.Getuid() || userID <= 0 {
		return nil, ErrUnsafePath
	}
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrStateIO
	}
	failed := true
	defer func() {
		if failed {
			_ = unix.Close(fd)
		}
	}()
	parts := strings.Split(strings.TrimPrefix(directory, "/"), "/")
	for index, part := range parts {
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil && errors.Is(err, unix.ENOENT) && create && index == len(parts)-1 {
			if mkdirErr := unix.Mkdirat(fd, part, 0o700); mkdirErr != nil && !errors.Is(mkdirErr, unix.EEXIST) {
				return nil, ErrStateIO
			}
			if err := unix.Fsync(fd); err != nil {
				return nil, ErrStateDurability
			}
			next, err = unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		}
		if err != nil {
			if errors.Is(err, unix.ENOENT) {
				return nil, ErrStateMissing
			}
			return nil, ErrUnsafePath
		}
		var stat unix.Stat_t
		if err := unix.Fstat(next, &stat); err != nil {
			_ = unix.Close(next)
			return nil, ErrStateIO
		}
		private := index == len(parts)-1
		if (stat.Uid != uint32(userID) && stat.Uid != 0) || stat.Mode&0o022 != 0 ||
			(private && (stat.Uid != uint32(userID) || stat.Mode&0o7777 != 0o700)) {
			_ = unix.Close(next)
			return nil, ErrUnsafePath
		}
		_ = unix.Close(fd)
		fd = next
	}
	failed = false
	return &localStateDirectory{file: os.NewFile(uintptr(fd), "setup-private-directory"), userID: userID, path: directory}, nil
}

// Descriptor-relative I/O cannot follow substituted symlinks. Also check the
// current absolute path so moving/replacing the anchored root cannot result in
// reporting successful publication to a no-longer-active installation.
func (directory *localStateDirectory) validateDirectory() error {
	current, err := (LocalStateBackend{}).OpenPrivateDirectory(directory.path, directory.userID, false)
	if err != nil {
		return ErrUnsafePath
	}
	defer current.Close()
	other := current.(*localStateDirectory)
	var before, after unix.Stat_t
	if unix.Fstat(int(directory.file.Fd()), &before) != nil || unix.Fstat(int(other.file.Fd()), &after) != nil {
		return ErrStateIO
	}
	if before.Dev != after.Dev || before.Ino != after.Ino {
		return ErrStateConflict
	}
	if directory.lock != nil {
		var held, active unix.Stat_t
		if unix.Fstat(int(directory.lock.Fd()), &held) != nil ||
			unix.Fstatat(int(directory.file.Fd()), lockFile, &active, unix.AT_SYMLINK_NOFOLLOW) != nil {
			return ErrStateConflict
		}
		if held.Dev != active.Dev || held.Ino != active.Ino || held.Nlink != 1 ||
			active.Mode&unix.S_IFMT != unix.S_IFREG || active.Uid != uint32(directory.userID) || active.Mode&0o7777 != 0o600 {
			return ErrStateConflict
		}
	}
	return nil
}

func (directory *localStateDirectory) Names() ([]string, error) {
	if err := directory.validateDirectory(); err != nil {
		return nil, err
	}
	// Opening "." creates an independent directory cursor; dup would share the
	// same cursor and repeated scans could mistakenly report an empty directory.
	fd, err := unix.Openat(int(directory.file.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrStateIO
	}
	file := os.NewFile(uintptr(fd), "setup-directory-list")
	defer file.Close()
	entries, err := file.ReadDir(128)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, ErrStateIO
	}
	if len(entries) == 128 {
		return nil, ErrStateCorrupt
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		var stat unix.Stat_t
		if err := unix.Fstatat(int(directory.file.Fd()), entry.Name(), &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, ErrStateIO
		}
		kind := stat.Mode & unix.S_IFMT
		if stat.Uid != uint32(directory.userID) ||
			(kind == unix.S_IFDIR && stat.Mode&0o7777 != 0o700) ||
			(kind == unix.S_IFREG && (stat.Mode&0o7777 != 0o600 || stat.Nlink != 1)) ||
			(kind != unix.S_IFDIR && kind != unix.S_IFREG) {
			return nil, ErrUnsafePath
		}
		names = append(names, entry.Name())
	}
	return names, nil
}

// The service, assistants and the wizard each hold this lock for moments while
// they reread the installation. That overlap is normal, so wait briefly before
// reporting it; a longer setup operation is still reported as busy.
const stateLockWait = time.Second

func waitStateLock(fd int) error {
	deadline := time.Now().Add(stateLockWait)
	for {
		err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
			return ErrStateIO
		}
		if !time.Now().Before(deadline) {
			return ErrStateLocked
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (directory *localStateDirectory) Lock(create bool) error {
	if err := directory.validateDirectory(); err != nil {
		return err
	}
	flags := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	if create {
		flags |= unix.O_CREAT | unix.O_EXCL
	}
	fd, err := unix.Openat(int(directory.file.Fd()), lockFile, flags, 0o600)
	if err != nil {
		if errors.Is(err, unix.EEXIST) {
			return ErrStateLocked
		}
		if errors.Is(err, unix.ENOENT) {
			return ErrStateCorrupt
		}
		return ErrUnsafePath
	}
	file := os.NewFile(uintptr(fd), "setup-installation-lock")
	failed := true
	defer func() {
		if failed {
			_ = file.Close()
		}
	}()
	if _, err := directory.fileStamp(file); err != nil {
		return err
	}
	if err := waitStateLock(fd); err != nil {
		return err
	}
	// The path may have been replaced while another process held the lock.
	if err := directory.validateDirectory(); err != nil {
		return err
	}
	if create {
		if err := file.Sync(); err != nil {
			return ErrStateDurability
		}
		if err := directory.file.Sync(); err != nil {
			return ErrStateDurability
		}
	}
	directory.lock = file
	failed = false
	return nil
}

func (directory *localStateDirectory) Read(name string) (StoredFile, error) {
	if err := directory.validateDirectory(); err != nil {
		return StoredFile{}, err
	}
	if name != installationFile && name != runtimeFile && name != journalFile && name != initialPublicationFile && name != enrollmentFile && name != enrollmentPublicationFile && name != tlsInitialFile && name != tlsLeafPublicationFile && !anchorLeafJournalName(name) && !historicalAnchorTrustRemovalNameAllowed(name) && !anchorGenerationReceiptName(name) && name != tlsAnchorPublicationFile && name != tlsAnchorSSLTrustFile && name != tlsAnchorSelectionFile && name != initialListenerFile && name != anchorListenerFile && name != sslTrustRemovalFile && name != recoveryErasureFile {
		return StoredFile{}, ErrUnsafePath
	}
	fd, err := unix.Openat(int(directory.file.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, unix.ENOENT) {
			return StoredFile{}, ErrStateMissing
		}
		return StoredFile{}, ErrUnsafePath
	}
	file := os.NewFile(uintptr(fd), "setup-private-file")
	defer file.Close()
	stamp, err := directory.fileStamp(file)
	if err != nil {
		return StoredFile{}, err
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxDocumentBytes+1))
	if err != nil {
		return StoredFile{}, ErrStateIO
	}
	if len(data) > MaxDocumentBytes {
		return StoredFile{}, ErrStateCorrupt
	}
	stamp.SHA256 = contentDigest(data)
	return StoredFile{Data: data, Stamp: stamp}, nil
}

func (directory *localStateDirectory) fileStamp(file *os.File) (FileStamp, error) {
	var stat unix.Stat_t
	if err := unix.Fstat(int(file.Fd()), &stat); err != nil {
		return FileStamp{}, ErrStateIO
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Uid != uint32(directory.userID) ||
		stat.Mode&0o7777 != 0o600 || stat.Nlink != 1 || stat.Size > MaxDocumentBytes {
		return FileStamp{}, ErrUnsafePath
	}
	return FileStamp{Identity: fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)}, nil
}

func (directory *localStateDirectory) CheckPrivateFiles(relativeNames []string) error {
	if len(relativeNames) > 16 {
		return ErrUnsafePath
	}
	if err := directory.validateDirectory(); err != nil {
		return err
	}
	for _, name := range relativeNames {
		if name == "" || path.IsAbs(name) || path.Clean(name) != name || strings.HasPrefix(name, "..") || strings.ContainsRune(name, '\\') {
			return ErrUnsafePath
		}
		parts := strings.Split(name, "/")
		fd, err := unix.Openat(int(directory.file.Fd()), ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			return ErrStateIO
		}
		for index, part := range parts {
			flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
			if index < len(parts)-1 {
				flags |= unix.O_DIRECTORY
			}
			next, err := unix.Openat(fd, part, flags, 0)
			_ = unix.Close(fd)
			if err != nil {
				if errors.Is(err, unix.ENOENT) {
					return ErrStateMissing
				}
				return ErrUnsafePath
			}
			file := os.NewFile(uintptr(next), "setup-private-path-check")
			if index == len(parts)-1 {
				_, err := directory.fileStamp(file)
				_ = file.Close()
				if err != nil {
					return err
				}
			} else {
				var stat unix.Stat_t
				if unix.Fstat(next, &stat) != nil {
					_ = file.Close()
					return ErrStateIO
				}
				if stat.Uid != uint32(directory.userID) || stat.Mode&0o7777 != 0o700 {
					_ = file.Close()
					return ErrUnsafePath
				}
				fd, err = unix.Dup(next)
				_ = file.Close()
				if err != nil {
					return ErrStateIO
				}
				unix.CloseOnExec(fd)
			}
		}
	}
	return nil
}

func (directory *localStateDirectory) matches(name string, before *FileStamp) error {
	actual, err := directory.Read(name)
	if before == nil {
		if errors.Is(err, ErrStateMissing) {
			return nil
		}
		if err != nil {
			return err
		}
		return ErrStateConflict
	}
	if err != nil {
		if errors.Is(err, ErrStateMissing) {
			return ErrStateConflict
		}
		return err
	}
	if actual.Stamp != *before {
		return ErrStateConflict
	}
	return nil
}

func (directory *localStateDirectory) Publish(name string, data []byte, before *FileStamp) error {
	return directory.PublishCheckpoint(name, data, before, func(StatePreparedFile) error { return nil })
}

func (directory *localStateDirectory) PublishCheckpoint(name string, data []byte, before *FileStamp, checkpoint StateFileCheckpoint) error {
	if checkpoint == nil || directory.lock == nil || (name != installationFile && name != runtimeFile && name != journalFile && name != initialPublicationFile && name != enrollmentFile && name != enrollmentPublicationFile && name != tlsInitialFile && name != tlsLeafPublicationFile && !anchorLeafJournalName(name) && !historicalAnchorTrustRemovalNameAllowed(name) && !anchorGenerationReceiptName(name) && name != tlsAnchorPublicationFile && name != tlsAnchorSSLTrustFile && name != tlsAnchorSelectionFile && name != initialListenerFile && name != anchorListenerFile && name != sslTrustRemovalFile && name != recoveryErasureFile) || len(data) > MaxDocumentBytes {
		return ErrUnsafePath
	}
	if err := directory.matches(name, before); err != nil {
		return err
	}
	var suffix [16]byte
	if _, err := io.ReadFull(rand.Reader, suffix[:]); err != nil {
		return ErrStateIO
	}
	temporary := ".setup-publish-" + hex.EncodeToString(suffix[:])
	root := int(directory.file.Fd())
	fd, err := unix.Openat(root, temporary, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return ErrStateIO
	}
	file := os.NewFile(uintptr(fd), "setup-private-publication")
	created, err := directory.fileStamp(file)
	if err != nil {
		_ = file.Close()
		return err
	}
	var cleanupProof *FileProof
	defer func() {
		_ = file.Close()
		var current unix.Stat_t
		if unix.Fstatat(root, temporary, &current, unix.AT_SYMLINK_NOFOLLOW) == nil && fmt.Sprintf("%d:%d", current.Dev, current.Ino) == created.Identity {
			if cleanupProof != nil {
				observed, err := directory.readProofAt(temporary)
				if err != nil || observed != *cleanupProof {
					return
				}
			}
			_ = unix.Unlinkat(root, temporary, 0)
		}
	}()
	if err := file.Chmod(0o600); err != nil {
		return ErrStateIO
	}
	if _, err := file.Write(data); err != nil {
		return ErrStateIO
	}
	if err := file.Sync(); err != nil {
		return ErrStateDurability
	}
	if err := file.Close(); err != nil {
		return ErrStateIO
	}
	if directory.file.Sync() != nil {
		return ErrStateDurability
	}
	preparedProof, err := directory.readProofAt(temporary)
	if err != nil || preparedProof.Identity != created.Identity || preparedProof.SHA256 != contentDigest(data) {
		return ErrStateDurability
	}
	prepared := StatePreparedFile{Name: temporary, Proof: preparedProof}
	cleanupProof = &preparedProof
	if err := checkpoint(prepared); err != nil {
		return err
	}
	// Advisory locks coordinate setup masters, not arbitrary external writers.
	if err := directory.matches(name, before); err != nil {
		return err
	}
	currentPrepared, err := directory.readProofAt(temporary)
	if err != nil || currentPrepared != preparedProof {
		return ErrStateConflict
	}
	if before == nil {
		if err := unix.Linkat(root, temporary, root, name, 0); err != nil {
			if errors.Is(err, unix.EEXIST) {
				return ErrStateConflict
			}
			return ErrStateIO
		}
		if err := unix.Unlinkat(root, temporary, 0); err != nil {
			return ErrStateDurability
		}
	} else if err := unix.Renameat(root, temporary, root, name); err != nil {
		return ErrStateIO
	}
	if err := directory.file.Sync(); err != nil {
		return ErrStateDurability
	}
	observed, err := directory.ReadProof(name)
	if err != nil || observed != preparedProof {
		return ErrStateDurability
	}
	return nil
}

func (directory *localStateDirectory) ReadProof(name string) (FileProof, error) {
	// Exact bounded prepared names may be inspected by the TLS-only auth view;
	// this read-only operation grants no publication or cleanup authority.
	if name != runtimeFile && name != installationFile && name != initialPublicationFile && name != journalFile && name != enrollmentFile && name != enrollmentPublicationFile && name != tlsInitialFile && name != tlsLeafPublicationFile && !anchorLeafJournalName(name) && !historicalAnchorTrustRemovalNameAllowed(name) && !anchorGenerationReceiptName(name) && name != tlsAnchorPublicationFile && name != tlsAnchorSSLTrustFile && name != tlsAnchorSelectionFile && name != initialListenerFile && name != anchorListenerFile && name != sslTrustRemovalFile && name != recoveryErasureFile && !statePreparedName(name) {
		return FileProof{}, ErrUnsafePath
	}
	return directory.readProofAt(name)
}

func (directory *localStateDirectory) readProofAt(name string) (FileProof, error) {
	if err := directory.validateDirectory(); err != nil {
		return FileProof{}, err
	}
	files := &LocalClientFiles{userID: directory.userID}
	file, err := files.readAt(directory.file, ClientTarget{Path: path.Join(directory.path, name)})
	if err != nil {
		return FileProof{}, err
	}
	if !file.Exists {
		return FileProof{}, nil
	}
	if len(file.Data) > MaxDocumentBytes || file.Mode != 0o600 {
		return FileProof{}, ErrUnsafePath
	}
	proof := FileProof{Exists: true, Identity: file.Stamp.Identity, SHA256: file.Stamp.SHA256, Mode: file.Mode, Group: file.Group, MetadataSHA256: file.MetadataSHA256}
	if err := directory.validateDirectory(); err != nil {
		return FileProof{}, err
	}
	return proof, nil
}

func (directory *localStateDirectory) CleanupPrepared(prepared StatePreparedFile) error {
	if prepared.Validate() != nil || directory.lock == nil {
		return ErrInvalidModel
	}
	current, err := directory.readProofAt(prepared.Name)
	if err != nil {
		return err
	}
	if !current.Exists {
		return nil
	}
	if current != prepared.Proof {
		return ErrStateConflict
	}
	if unix.Unlinkat(int(directory.file.Fd()), prepared.Name, 0) != nil {
		return ErrStateIO
	}
	if directory.file.Sync() != nil {
		return ErrStateDurability
	}
	return directory.validateDirectory()
}

// Only the native root coordinator can promote an already journalled private
// pair inode. No public path/JSON or generic recovery exposes this operation.
func (directory *localStateDirectory) publishPreparedAnchorPair(name string, prepared StatePreparedFile, before FileProof, checkpoint func() error) error {
	if directory.lock == nil || checkpoint == nil || (name != runtimeFile && name != installationFile) || prepared.Validate() != nil || before.validate(true) != nil || !before.Exists || before.Mode != 0o600 {
		return ErrUnsafePath
	}
	check := func() error {
		current, err := directory.ReadProof(name)
		staged, stagedErr := directory.ReadProof(prepared.Name)
		if err != nil || stagedErr != nil || current != before || staged != prepared.Proof {
			return ErrStateConflict
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	if err := checkpoint(); err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	root := int(directory.file.Fd())
	if unix.Renameat(root, prepared.Name, root, name) != nil {
		return ErrStateIO
	}
	if directory.file.Sync() != nil {
		return ErrStateDurability
	}
	actual, err := directory.ReadProof(name)
	if err != nil || actual != prepared.Proof {
		return ErrStateDurability
	}
	return nil
}

func (directory *localStateDirectory) Close() error {
	var failed bool
	if directory.lock != nil {
		failed = unix.Flock(int(directory.lock.Fd()), unix.LOCK_UN) != nil
		failed = directory.lock.Close() != nil || failed
		directory.lock = nil
	}
	if directory.file != nil {
		failed = directory.file.Close() != nil || failed
		directory.file = nil
	}
	if failed {
		return ErrStateIO
	}
	return nil
}
