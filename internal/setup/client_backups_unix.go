//go:build darwin || linux

package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"time"

	"golang.org/x/sys/unix"
)

func (backups *PrivateClientBackups) Save(before ClientFileSnapshot, now time.Time) (ClientBackupRef, error) {
	if backups == nil || backups.state == nil {
		return ClientBackupRef{}, ErrStateClosed
	}
	state := backups.state
	state.mu.Lock()
	defer state.mu.Unlock()
	snapshot, err := state.load()
	if err != nil {
		return ClientBackupRef{}, err
	}
	if _, supported := state.directory.(*localStateDirectory); !supported {
		return ClientBackupRef{}, ErrUnsupportedPlatform
	}
	identifier, err := NewIdentity(nil)
	if err != nil {
		return ClientBackupRef{}, err
	}
	record := clientBackupRecord{Version: ModelVersion, ID: "backup-v1." + identifier[len("install-v1."):], InstallationID: snapshot.Runtime.InstallationID,
		Generation: snapshot.Runtime.Generation, Client: before.Target.Client, TargetPath: before.Target.Path, BeforeExists: before.Exists,
		BeforeIdentity: before.Stamp.Identity, BeforeSHA256: clientDigest(before.Data), BeforeMode: before.Mode, BeforeGroup: before.Group,
		MetadataSHA256: before.MetadataSHA256, Size: len(before.Data), CreatedAt: now}
	if err := record.validate(); err != nil || (before.Exists && before.Stamp.SHA256 != record.BeforeSHA256) {
		return ClientBackupRef{}, ErrInvalidModel
	}
	// Create only these two fixed private descendants of the owned state. No
	// arbitrary externally supplied backup path is accepted.
	base := path.Join(snapshot.Runtime.StateDir, "backups")
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(base, state.platform.UserID, true)
	if err != nil {
		return ClientBackupRef{}, err
	}
	_ = directory.Close()
	base = path.Join(base, "clients")
	directory, err = (LocalStateBackend{}).OpenPrivateDirectory(base, state.platform.UserID, true)
	if err != nil {
		return ClientBackupRef{}, err
	}
	defer directory.Close()
	local := directory.(*localStateDirectory)
	names, err := directory.Names()
	if err != nil {
		return ClientBackupRef{}, err
	}
	for _, name := range names {
		if !backupIdentity(name) {
			return ClientBackupRef{}, ErrStateCorrupt
		}
		if _, err := readPrivateClientBackup(path.Join(base, name), state.platform.UserID, snapshot.Runtime.InstallationID); err != nil {
			return ClientBackupRef{}, err
		}
	}
	if len(names) >= MaxClientBackups {
		return ClientBackupRef{}, ErrClientBackupFull
	}
	if err := unix.Mkdirat(int(local.file.Fd()), record.ID, 0o700); err != nil {
		return ClientBackupRef{}, ErrStateIO
	}
	// Interrupted directories are retained, not automatically used as committed
	// backups or removed. Journal reconciliation must review partial records.
	childPath := path.Join(base, record.ID)
	child, err := (LocalStateBackend{}).OpenPrivateDirectory(childPath, state.platform.UserID, false)
	if err != nil {
		return ClientBackupRef{}, err
	}
	defer child.Close()
	childLocal := child.(*localStateDirectory)
	if before.Exists {
		metadata, err := cloneClientBackup(childLocal.file, before, state.platform.UserID)
		if err != nil {
			return ClientBackupRef{}, err
		}
		if metadata != before.MetadataSHA256 {
			record.CopyMetadataSHA256 = metadata
		}
	}
	encoded, err := json.Marshal(record)
	if err != nil || len(encoded) > MaxDocumentBytes {
		return ClientBackupRef{}, ErrInvalidModel
	}
	if err := writeClientBackupRecord(childLocal.file, encoded, state.platform.UserID); err != nil {
		return ClientBackupRef{}, err
	}
	if err := childLocal.file.Sync(); err != nil {
		return ClientBackupRef{}, ErrStateDurability
	}
	if err := local.file.Sync(); err != nil {
		return ClientBackupRef{}, ErrStateDurability
	}
	if _, err := state.load(); err != nil {
		return ClientBackupRef{}, err
	}
	readback, err := readPrivateClientBackup(childPath, state.platform.UserID, snapshot.Runtime.InstallationID)
	if err != nil || readback != record {
		return ClientBackupRef{}, ErrStateCorrupt
	}
	return backupReference(record), nil
}

// Verify reads only the explicitly referenced private backup. It never restores
// a whole client configuration or accepts an arbitrary backup path.
func (backups *PrivateClientBackups) Verify(ref ClientBackupRef, before FileProof) error {
	if backups == nil || backups.state == nil {
		return ErrStateClosed
	}
	state := backups.state
	state.mu.Lock()
	defer state.mu.Unlock()
	owned, err := state.load()
	if err != nil {
		return err
	}
	if !backupIdentity(ref.ID) || ref.InstallationID != owned.Runtime.InstallationID || ref.Generation == 0 || ref.Generation > owned.Runtime.Generation || before.validate(true) != nil {
		return ErrInvalidModel
	}
	record, err := readPrivateClientBackup(path.Join(owned.Runtime.StateDir, "backups", "clients", ref.ID), state.platform.UserID, ref.InstallationID)
	if err != nil {
		return err
	}
	if backupReference(record) != ref || record.BeforeExists != before.Exists ||
		record.BeforeIdentity != before.Identity || record.BeforeMode != before.Mode || record.BeforeGroup != before.Group || record.MetadataSHA256 != before.MetadataSHA256 ||
		(before.Exists && record.BeforeSHA256 != before.SHA256) {
		return ErrStateCorrupt
	}
	return nil
}

func cloneClientBackup(directory *os.File, before ClientFileSnapshot, userID int) (string, error) {
	files, err := NewLocalClientFiles(userID, []ClientTarget{before.Target})
	if err != nil {
		return "", err
	}
	current, err := files.Read(before.Target)
	if err != nil {
		return "", err
	}
	if !sameClientFile(before, current) {
		return "", ErrClientFileConflict
	}
	// Darwin clones the source descriptor with all bounded native attributes.
	// Linux fixtures accept only metadata-free files and copy their bytes.
	fd, err := clientBackupTemporary(int(directory.Fd()), "before.conf", before, files)
	if err != nil {
		return "", err
	}
	file := os.NewFile(uintptr(fd), "setup-private-client-backup")
	defer file.Close()
	if err := file.Chmod(0o600); err != nil {
		return "", ErrStateIO
	}
	if err := file.Sync(); err != nil {
		return "", ErrStateDurability
	}
	current, err = files.Read(before.Target)
	if err != nil || !sameClientFile(before, current) {
		return "", ErrClientFileConflict
	}
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil {
		return "", ErrStateIO
	}
	metadata, kept, err := clientMetadataDigests(fd, stat)
	if err != nil {
		return "", err
	}
	if metadata != before.MetadataSHA256 {
		parent, err := files.openParent(before.Target)
		if err != nil {
			return "", err
		}
		defer parent.Close()
		source, err := files.keptMetadata(parent, before)
		if err != nil {
			return "", err
		}
		if kept != source {
			return "", ErrClientMetadata
		}
	}
	return metadata, nil
}

func writeClientBackupRecord(directory *os.File, data []byte, userID int) error {
	fd, err := unix.Openat(int(directory.Fd()), "record.json", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return ErrStateIO
	}
	file := os.NewFile(uintptr(fd), "setup-client-backup-record")
	defer file.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Uid != uint32(userID) || stat.Mode&0o7777 != 0o600 || stat.Nlink != 1 {
		return ErrUnsafePath
	}
	if _, err := clientMetadata(fd, stat); err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		return ErrStateIO
	}
	if file.Sync() != nil {
		return ErrStateDurability
	}
	return nil
}

func readPrivateClientBackup(directoryPath string, userID int, installationID string) (clientBackupRecord, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(directoryPath, userID, false)
	if err != nil {
		return clientBackupRecord{}, err
	}
	defer directory.Close()
	names, err := directory.Names()
	if err != nil {
		return clientBackupRecord{}, err
	}
	local := directory.(*localStateDirectory)
	read := func(name string, limit int) ([]byte, string, error) {
		fd, err := unix.Openat(int(local.file.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, "", ErrStateCorrupt
		}
		file := os.NewFile(uintptr(fd), "setup-private-client-backup-read")
		defer file.Close()
		var stat unix.Stat_t
		if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Uid != uint32(userID) || stat.Mode&0o7777 != 0o600 || stat.Nlink != 1 || stat.Size < 0 || stat.Size > int64(limit) {
			return nil, "", ErrUnsafePath
		}
		metadata, err := clientMetadata(fd, stat)
		if err != nil {
			return nil, "", err
		}
		data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
		if err != nil || len(data) > limit {
			return nil, "", ErrStateIO
		}
		return data, metadata, nil
	}
	data, _, err := read("record.json", MaxDocumentBytes)
	if err != nil {
		return clientBackupRecord{}, err
	}
	var record clientBackupRecord
	if decode(bytes.NewReader(data), &record) != nil || record.validate() != nil || record.InstallationID != installationID || record.ID != path.Base(directoryPath) {
		return clientBackupRecord{}, ErrStateCorrupt
	}
	if record.BeforeExists {
		if len(names) != 2 {
			return clientBackupRecord{}, ErrStateCorrupt
		}
		before, metadata, err := read("before.conf", MaxClientConfigBytes)
		if err != nil || len(before) != record.Size || clientDigest(before) != record.BeforeSHA256 || metadata != record.copyMetadata() {
			return clientBackupRecord{}, ErrStateCorrupt
		}
	} else if len(names) != 1 {
		return clientBackupRecord{}, ErrStateCorrupt
	}
	if err := local.validateDirectory(); err != nil && !errors.Is(err, ErrStateMissing) {
		return clientBackupRecord{}, err
	}
	return record, nil
}
