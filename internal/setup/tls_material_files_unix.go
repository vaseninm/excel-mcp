//go:build darwin || linux

package setup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"runtime"

	"golang.org/x/sys/unix"
)

type localTLSMaterialFiles struct {
	root *localStateDirectory
	// Only package-private coordinators derive these names from protected
	// receipts. Empty names retain the original initial-publication paths.
	installedName string
	stageName     string
	beforeWrite   func() error
	beforeCreate  func() error
	beforePublish func() error
}

func (files *localTLSMaterialFiles) names() (string, string) {
	if files.installedName == "" && files.stageName == "" {
		return "tls", tlsStageDirectory
	}
	return files.installedName, files.stageName
}

func newTLSMaterialFiles(state *PrivateState) (tlsMaterialFiles, error) {
	root, ok := state.directory.(*localStateDirectory)
	if !ok {
		return portableMaterialFiles(state)
	}
	return &localTLSMaterialFiles{root: root}, nil
}

func (files *localTLSMaterialFiles) presence() (bool, bool, error) {
	if err := files.root.validateDirectory(); err != nil {
		return false, false, err
	}
	exists := func(name string) (bool, error) {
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
	installedName, stageName := files.names()
	installed, err := exists(installedName)
	if err != nil {
		return false, false, err
	}
	staged, err := exists(stageName)
	return installed, staged, err
}

func (files *localTLSMaterialFiles) open(staged bool) (*localStateDirectory, error) {
	if err := files.root.validateDirectory(); err != nil {
		return nil, err
	}
	name, stageName := files.names()
	if staged {
		name = stageName
	}
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(files.root.path, name), files.root.userID, false)
	if err != nil {
		return nil, err
	}
	return directory.(*localStateDirectory), nil
}

func tlsDirectoryProof(directory *localStateDirectory) (DirectoryProof, error) {
	if err := directory.validateDirectory(); err != nil {
		return DirectoryProof{}, err
	}
	var stat unix.Stat_t
	if unix.Fstat(int(directory.file.Fd()), &stat) != nil {
		return DirectoryProof{}, ErrStateIO
	}
	metadata, err := clientMetadata(int(directory.file.Fd()), stat)
	if err != nil {
		return DirectoryProof{}, ErrUnsafePath
	}
	proof := DirectoryProof{Exists: true, Identity: fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), Mode: uint32(stat.Mode & 0o777), Group: stat.Gid, MetadataSHA256: metadata}
	if !proof.valid() || proof.Mode != 0o700 {
		return DirectoryProof{}, ErrUnsafePath
	}
	return proof, nil
}

func (files *localTLSMaterialFiles) createStage() (DirectoryProof, error) {
	installed, staged, err := files.presence()
	if err != nil {
		return DirectoryProof{}, err
	}
	if installed || staged {
		return DirectoryProof{}, ErrStateConflict
	}
	_, stageName := files.names()
	if files.beforeCreate != nil {
		if err := files.beforeCreate(); err != nil {
			return DirectoryProof{}, err
		}
		installed, staged, err := files.presence()
		if err != nil {
			return DirectoryProof{}, err
		}
		if installed || staged {
			return DirectoryProof{}, ErrStateConflict
		}
	}
	if err := unix.Mkdirat(int(files.root.file.Fd()), stageName, 0o700); err != nil {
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

func (files *localTLSMaterialFiles) writeStage(material *TLSMaterial, checkpoint func(string) error) (map[string]FileProof, error) {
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
	for _, name := range tlsMaterialNames {
		if files.beforeWrite != nil {
			if err := files.beforeWrite(); err != nil {
				return nil, err
			}
		}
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
		file := os.NewFile(uintptr(fd), "setup-private-tls-write")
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
		if err = checkpoint("file:" + name); err != nil {
			return nil, err
		}
	}
	if directory.file.Sync() != nil || files.root.file.Sync() != nil {
		return nil, ErrStateDurability
	}
	return proofs, nil
}

func (files *localTLSMaterialFiles) verify(record TLSInitialPublication, staged bool) (*TLSMaterial, error) {
	if record.Validate() != nil || record.Files == nil {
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
	var deviceChange deviceRenumbering
	if !staged && record.Phase == EffectCommitted {
		deviceChange = observedDeviceRenumbering(runtime.GOOS, record.Directory.Identity, proof.Identity)
	}
	recordedDirectory := *record.Directory
	if !deviceChange.matches(recordedDirectory.Identity, proof.Identity) {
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
	if len(names) != len(tlsMaterialNames) {
		return nil, ErrTLSMaterial
	}
	contents := map[string][]byte{}
	for _, name := range tlsMaterialNames {
		observed, err := directory.readProofAt(name)
		if err != nil {
			return nil, err
		}
		recorded := record.Files[name]
		if !deviceChange.matchesFile(recorded, observed) ||
			deviceChange.recorded != "" && !deviceChange.renumbers(recorded.Identity, observed.Identity) {
			return nil, ErrStateConflict
		}
		fd, err := unix.Openat(int(directory.file.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, ErrUnsafePath
		}
		file := os.NewFile(uintptr(fd), "setup-private-tls-read")
		data, readErr := io.ReadAll(io.LimitReader(file, MaxDocumentBytes+1))
		closed := file.Close()
		if readErr != nil || closed != nil || len(data) > MaxDocumentBytes {
			return nil, ErrStateIO
		}
		again, err := directory.readProofAt(name)
		if err != nil || again != observed || contentDigest(data) != observed.SHA256 {
			return nil, ErrStateConflict
		}
		contents[name] = data
	}
	current, err := tlsDirectoryProof(directory)
	if err != nil || current != proof {
		return nil, ErrStateConflict
	}
	return &TLSMaterial{installationID: record.InstallationID, caPEM: contents["ca.pem"], caKeyPEM: contents["ca-key.pem"], chainPEM: contents["server-chain.pem"], serverKeyPEM: contents["server-key.pem"]}, nil
}

func (files *localTLSMaterialFiles) publish(record TLSInitialPublication) error {
	installed, staged, err := files.presence()
	if err != nil {
		return err
	}
	if installed || !staged {
		return ErrStateConflict
	}
	if _, err := files.verify(record, true); err != nil {
		return err
	}
	if err := files.root.validateDirectory(); err != nil {
		return err
	}
	installedName, stageName := files.names()
	if files.beforePublish != nil {
		if err := files.beforePublish(); err != nil {
			return err
		}
		if _, err := files.verify(record, true); err != nil {
			return err
		}
	}
	if err := renameTLSBundleDirectory(int(files.root.file.Fd()), stageName, installedName); err != nil {
		if errors.Is(err, unix.EEXIST) || errors.Is(err, unix.ENOTEMPTY) {
			return ErrStateConflict
		}
		return ErrStateIO
	}
	if files.root.file.Sync() != nil {
		return ErrStateDurability
	}
	material, err := files.verify(record, false)
	if err != nil || material == nil {
		return ErrStateDurability
	}
	installed, staged, err = files.presence()
	if err != nil || !installed || staged {
		return ErrStateDurability
	}
	return nil
}
