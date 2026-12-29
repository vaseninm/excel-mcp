//go:build darwin || linux

package setup

import (
	"io"
	"os"
	"path"
	"reflect"

	"golang.org/x/sys/unix"
)

// Private read-only provenance input, never a restore operation or IPC payload.
// The caller retains the installation lock. Verify is deliberately unchanged;
// this stricter source read checks the open native directory/file and private
// snapshot before/after returning only the exact recorded bounded before-image.
func (backups *PrivateClientBackups) readVerifiedSource(ref ClientBackupRef, before FileProof) ([]byte, error) {
	if backups == nil || backups.state == nil {
		return nil, ErrStateClosed
	}
	state := backups.state
	state.mu.Lock()
	defer state.mu.Unlock()
	owned, err := state.load()
	if err != nil {
		return nil, err
	}
	if !backupIdentity(ref.ID) || ref.InstallationID != owned.Runtime.InstallationID || ref.Generation == 0 || ref.Generation > owned.Runtime.Generation || before.validate(true) != nil {
		return nil, ErrInvalidModel
	}
	name := path.Join(owned.Runtime.StateDir, "backups", "clients", ref.ID)
	record, err := readPrivateClientBackup(name, state.platform.UserID, ref.InstallationID)
	if err != nil || backupReference(record) != ref || record.BeforeExists != before.Exists || record.BeforeIdentity != before.Identity ||
		record.BeforeMode != before.Mode || record.BeforeGroup != before.Group || record.MetadataSHA256 != before.MetadataSHA256 ||
		before.Exists && record.BeforeSHA256 != before.SHA256 {
		return nil, ErrStateCorrupt
	}
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(name, state.platform.UserID, false)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	local, ok := directory.(*localStateDirectory)
	if !ok {
		return nil, ErrUnsupportedPlatform
	}
	var data []byte
	if before.Exists {
		fd, err := unix.Openat(int(local.file.Fd()), "before.conf", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, ErrStateCorrupt
		}
		file := os.NewFile(uintptr(fd), "setup-private-client-source")
		defer file.Close()
		var initial, final unix.Stat_t
		if unix.Fstat(fd, &initial) != nil || initial.Mode&unix.S_IFMT != unix.S_IFREG || initial.Uid != uint32(state.platform.UserID) ||
			initial.Mode&0o7777 != 0o600 || initial.Nlink != 1 || initial.Size != int64(record.Size) {
			return nil, ErrUnsafePath
		}
		metadata, err := clientMetadata(fd, initial)
		if err != nil || metadata != record.copyMetadata() {
			return nil, ErrStateCorrupt
		}
		data, err = io.ReadAll(io.LimitReader(file, MaxClientConfigBytes+1))
		if err != nil || len(data) != record.Size || clientDigest(data) != record.BeforeSHA256 || unix.Fstat(fd, &final) != nil ||
			initial.Dev != final.Dev || initial.Ino != final.Ino || initial.Mode != final.Mode || initial.Uid != final.Uid || initial.Gid != final.Gid ||
			initial.Size != final.Size || initial.Nlink != final.Nlink || initial.Mtim != final.Mtim || initial.Ctim != final.Ctim {
			return nil, ErrStateCorrupt
		}
		metadata, err = clientMetadata(fd, final)
		if err != nil || metadata != record.copyMetadata() {
			return nil, ErrStateCorrupt
		}
	}
	if local.validateDirectory() != nil {
		return nil, ErrStateConflict
	}
	currentRecord, err := readPrivateClientBackup(name, state.platform.UserID, ref.InstallationID)
	if err != nil || currentRecord != record {
		return nil, ErrStateCorrupt
	}
	current, err := state.load()
	if err != nil || !reflect.DeepEqual(current, owned) || local.validateDirectory() != nil {
		return nil, ErrStateConflict
	}
	return data, nil
}
