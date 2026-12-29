//go:build darwin || linux

package setup

import (
	"bytes"
	"errors"
	"os"
	"path"
	"reflect"
	goruntime "runtime"
	"time"

	"golang.org/x/sys/unix"
)

type localTLSLeafFiles struct {
	root           *localStateDirectory
	installationID string
	generation     uint64
}

// Internal capability only. The journalled renewal coordinator (not a public
// JSON request or CLI path) must own the installation lock while using it.
func newTLSLeafFiles(state *PrivateState, before Snapshot) (tlsLeafFiles, error) {
	if state == nil {
		return nil, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return newTLSLeafFilesLocked(state, before)
}

func newTLSLeafFilesLocked(state *PrivateState, before Snapshot) (tlsLeafFiles, error) {
	current, err := state.load()
	if err != nil {
		return nil, err
	}
	root, ok := state.directory.(*localStateDirectory)
	if !ok {
		return portableNextLeafFiles(state, before)
	}
	if !reflect.DeepEqual(current, before) || before.Runtime.Generation == ^uint64(0) {
		return nil, ErrStateConflict
	}
	return &localTLSLeafFiles{root: root, installationID: before.Runtime.InstallationID, generation: before.Runtime.Generation + 1}, nil
}

func tlsLeafFilesForRecord(state *PrivateState, record tlsLeafDirectoryRecord) (tlsLeafFiles, error) {
	root, ok := state.directory.(*localStateDirectory)
	if !ok {
		return portableRecordedLeafFiles(state, record)
	}
	if record.Validate() != nil {
		return nil, ErrTLSMaterial
	}
	return &localTLSLeafFiles{root: root, installationID: record.InstallationID, generation: record.Generation}, nil
}

func (files *localTLSLeafFiles) presence(name string) (bool, error) {
	if err := files.root.validateDirectory(); err != nil {
		return false, err
	}
	var stat unix.Stat_t
	err := unix.Fstatat(int(files.root.file.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, ErrStateIO
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Uid != uint32(files.root.userID) || stat.Mode&0o7777 != 0o700 {
		return false, ErrUnsafePath
	}
	return true, nil
}

func (files *localTLSLeafFiles) open(staged bool) (*localStateDirectory, error) {
	if err := files.root.validateDirectory(); err != nil {
		return nil, err
	}
	name := tlsLeafDirectoryName(files.generation)
	if staged {
		name = tlsLeafStageDirectory
	}
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(files.root.path, name), files.root.userID, false)
	if err != nil {
		return nil, err
	}
	return directory.(*localStateDirectory), nil
}

func (files *localTLSLeafFiles) createStage() (DirectoryProof, error) {
	for _, name := range []string{tlsLeafStageDirectory, tlsLeafDirectoryName(files.generation)} {
		exists, err := files.presence(name)
		if err != nil {
			return DirectoryProof{}, err
		}
		if exists {
			return DirectoryProof{}, ErrStateConflict
		}
	}
	if err := unix.Mkdirat(int(files.root.file.Fd()), tlsLeafStageDirectory, 0o700); err != nil {
		if errors.Is(err, unix.EEXIST) {
			return DirectoryProof{}, ErrStateConflict
		}
		return DirectoryProof{}, ErrStateIO
	}
	if files.root.file.Sync() != nil {
		return DirectoryProof{}, ErrStateDurability
	}
	directory, err := files.open(true)
	if err != nil {
		return DirectoryProof{}, err
	}
	defer directory.Close()
	return tlsDirectoryProof(directory)
}

func (files *localTLSLeafFiles) writeStage(material *TLSMaterial, checkpoint func(string) error) (map[string]FileProof, error) {
	if material == nil || material.installationID != files.installationID || checkpoint == nil {
		return nil, ErrTLSMaterial
	}
	directory, err := files.open(true)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	names, err := directory.Names()
	if err != nil {
		return nil, err
	}
	if len(names) != 0 {
		return nil, ErrStateConflict
	}
	contents := material.files()
	proofs := map[string]FileProof{}
	for _, name := range tlsLeafNames {
		data := contents[name]
		if len(data) == 0 || len(data) > MaxDocumentBytes {
			return nil, ErrTLSMaterial
		}
		if err := directory.validateDirectory(); err != nil {
			return nil, err
		}
		fd, err := unix.Openat(int(directory.file.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if err != nil {
			if errors.Is(err, unix.EEXIST) {
				return nil, ErrStateConflict
			}
			return nil, ErrStateIO
		}
		file := os.NewFile(uintptr(fd), "setup-private-leaf-write")
		_, err = file.Write(data)
		if err == nil {
			err = file.Sync()
		}
		closed := file.Close()
		if err != nil || closed != nil {
			return nil, ErrStateDurability
		}
		proof, err := directory.readProofAt(name)
		if err != nil || proof.Mode != 0o600 || proof.SHA256 != contentDigest(data) {
			return nil, ErrStateDurability
		}
		proofs[name] = proof
		if checkpoint("file:"+name) != nil {
			return nil, ErrStateDurability
		}
	}
	if directory.file.Sync() != nil || files.root.file.Sync() != nil {
		return nil, ErrStateDurability
	}
	return proofs, nil
}

func (files *localTLSLeafFiles) verify(record tlsLeafDirectoryRecord, staged bool, anchor *TLSMaterial, now time.Time) (*TLSMaterial, error) {
	if record.Validate() != nil || record.InstallationID != files.installationID || record.Generation != files.generation ||
		anchor == nil || anchor.installationID != files.installationID {
		return nil, ErrTLSMaterial
	}
	directory, err := files.open(staged)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	proof, err := tlsDirectoryProof(directory)
	if err != nil {
		return nil, err
	}
	// A staged pair is still pending and keeps exact proofs. A published one can
	// outlive a Darwin volume renumbering, but only as a whole.
	var change deviceRenumbering
	if !staged {
		change = observedDeviceRenumbering(goruntime.GOOS, record.Directory.Identity, proof.Identity)
	}
	recordedDirectory := record.Directory
	if !change.matches(recordedDirectory.Identity, proof.Identity) {
		return nil, ErrStateConflict
	}
	recordedDirectory.Identity = proof.Identity
	if proof != recordedDirectory {
		return nil, ErrStateConflict
	}
	names, err := directory.Names()
	if err != nil {
		return nil, err
	}
	if len(names) != len(tlsLeafNames) {
		return nil, ErrTLSMaterial
	}
	contents := map[string][]byte{}
	reader := &LocalClientFiles{userID: directory.userID}
	for _, name := range tlsLeafNames {
		file, err := reader.readAt(directory.file, ClientTarget{Path: path.Join(directory.path, name)})
		if err != nil {
			return nil, err
		}
		observed := FileProof{Exists: file.Exists, Identity: file.Stamp.Identity, SHA256: file.Stamp.SHA256,
			Mode: file.Mode, Group: file.Group, MetadataSHA256: file.MetadataSHA256}
		recorded := record.Files[name]
		if !change.matchesFile(recorded, observed) || change.recorded != "" && !change.renumbers(recorded.Identity, observed.Identity) || len(file.Data) > MaxDocumentBytes {
			return nil, ErrStateConflict
		}
		contents[name] = file.Data
	}
	current, err := tlsDirectoryProof(directory)
	if err != nil || current != proof {
		return nil, ErrStateConflict
	}
	material := &TLSMaterial{installationID: files.installationID, caPEM: bytes.Clone(anchor.caPEM), caKeyPEM: bytes.Clone(anchor.caKeyPEM),
		chainPEM: contents["server-chain.pem"], serverKeyPEM: contents["server-key.pem"]}
	info, err := ValidateTLSMaterial(material, now)
	if err != nil || info != record.Info {
		return nil, ErrTLSMaterial
	}
	return material, nil
}

func (files *localTLSLeafFiles) publish(record tlsLeafDirectoryRecord, anchor *TLSMaterial, now time.Time) error {
	if _, err := files.verify(record, true, anchor, now); err != nil {
		return err
	}
	if exists, err := files.presence(tlsLeafDirectoryName(files.generation)); err != nil {
		return err
	} else if exists {
		return ErrStateConflict
	}
	if err := files.root.validateDirectory(); err != nil {
		return err
	}
	if err := renameTLSLeafDirectory(int(files.root.file.Fd()), tlsLeafDirectoryName(files.generation)); err != nil {
		if errors.Is(err, unix.EEXIST) || errors.Is(err, unix.ENOTEMPTY) {
			return ErrStateConflict
		}
		return ErrStateIO
	}
	if files.root.file.Sync() != nil {
		return ErrStateDurability
	}
	if _, err := files.verify(record, false, anchor, now); err != nil {
		return ErrStateDurability
	}
	if staged, err := files.presence(tlsLeafStageDirectory); err != nil || staged {
		return ErrStateDurability
	}
	return nil
}
