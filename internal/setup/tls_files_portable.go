package setup

import (
	"bytes"
	"errors"
	"io/fs"
	"reflect"
	"time"
)

// portableTLSBundle publishes one immutable folder of keys: it is filled under
// a staging name, checked, and then renamed. Nothing is ever overwritten.
type portableTLSBundle struct {
	root             *portableStateDirectory
	installed, stage string
}

func (bundle portableTLSBundle) name(staged bool) string {
	if staged {
		return bundle.stage
	}
	return bundle.installed
}

func (bundle portableTLSBundle) exists(staged bool) (bool, error) {
	if err := bundle.root.validate(); err != nil {
		return false, err
	}
	entry, err := bundle.root.files.Inspect(bundle.root.join(bundle.name(staged)))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, ErrStateIO
	}
	if !entry.privateDirectory() {
		return false, ErrUnsafePath
	}
	return true, nil
}

func (bundle portableTLSBundle) presence() (installed, staged bool, err error) {
	if installed, err = bundle.exists(false); err != nil {
		return false, false, err
	}
	staged, err = bundle.exists(true)
	return installed, staged, err
}

func (bundle portableTLSBundle) open(staged bool) (*portableStateDirectory, error) {
	if err := bundle.root.validate(); err != nil {
		return nil, err
	}
	return openPortableDirectory(bundle.root.files, bundle.root.join(bundle.name(staged)), false)
}

func (bundle portableTLSBundle) createStage() (DirectoryProof, error) {
	installed, staged, err := bundle.presence()
	if err != nil {
		return DirectoryProof{}, err
	}
	if installed || staged {
		return DirectoryProof{}, ErrStateConflict
	}
	if err := bundle.root.files.CreateDirectory(bundle.root.join(bundle.stage)); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return DirectoryProof{}, ErrStateConflict
		}
		return DirectoryProof{}, ErrStateIO
	}
	directory, err := bundle.open(true)
	if err != nil {
		return DirectoryProof{}, err
	}
	defer directory.Close()
	return directory.directoryProof()
}

func (bundle portableTLSBundle) write(names []string, contents map[string][]byte, checkpoint func(string) error) (map[string]FileProof, error) {
	directory, err := bundle.open(true)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	present, err := directory.Names()
	if err != nil {
		return nil, err
	}
	if len(present) != 0 {
		return nil, ErrStateConflict
	}
	proofs := map[string]FileProof{}
	for _, name := range names {
		data := contents[name]
		if len(data) == 0 || len(data) > MaxDocumentBytes {
			return nil, ErrTLSMaterial
		}
		if err := directory.validate(); err != nil {
			return nil, err
		}
		if err := directory.files.Create(directory.join(name), data); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return nil, ErrStateConflict
			}
			return nil, ErrStateDurability
		}
		proof, err := directory.proof(name)
		if err != nil || proof.SHA256 != contentDigest(data) {
			return nil, ErrStateDurability
		}
		proofs[name] = proof
		if checkpoint("file:"+name) != nil {
			return nil, ErrStateDurability
		}
	}
	return proofs, nil
}

// read returns the files only if the folder and all of them are the very ones
// which were recorded.
func (bundle portableTLSBundle) read(staged bool, names []string, folder DirectoryProof, recorded map[string]FileProof) (map[string][]byte, error) {
	directory, err := bundle.open(staged)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	proof, err := directory.directoryProof()
	if err != nil {
		return nil, err
	}
	if proof != folder {
		return nil, ErrStateConflict
	}
	present, err := directory.Names()
	if err != nil {
		return nil, err
	}
	if len(present) != len(names) {
		return nil, ErrTLSMaterial
	}
	contents := map[string][]byte{}
	for _, name := range names {
		stored, err := directory.stored(name)
		if err != nil {
			return nil, err
		}
		if stored.Stamp.Identity != recorded[name].Identity || stored.Stamp.SHA256 != recorded[name].SHA256 {
			return nil, ErrStateConflict
		}
		contents[name] = stored.Data
	}
	return contents, directory.validate()
}

func (bundle portableTLSBundle) publish(verify func(staged bool) error) error {
	installed, staged, err := bundle.presence()
	if err != nil {
		return err
	}
	if installed || !staged {
		return ErrStateConflict
	}
	if err := verify(true); err != nil {
		return err
	}
	if err := bundle.root.files.Move(bundle.root.join(bundle.stage), bundle.root.join(bundle.installed), false); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return ErrStateConflict
		}
		return ErrStateIO
	}
	if verify(false) != nil {
		return ErrStateDurability
	}
	if installed, staged, err = bundle.presence(); err != nil || !installed || staged {
		return ErrStateDurability
	}
	return nil
}

type portableTLSMaterialFiles struct{ portableTLSBundle }

func portableMaterialFiles(state *PrivateState) (tlsMaterialFiles, error) {
	root, ok := state.directory.(*portableStateDirectory)
	if !ok {
		return nil, ErrUnsupportedPlatform
	}
	return portableTLSMaterialFiles{portableTLSBundle{root: root, installed: "tls", stage: tlsStageDirectory}}, nil
}

func (files portableTLSMaterialFiles) writeStage(material *TLSMaterial, checkpoint func(string) error) (map[string]FileProof, error) {
	return files.write(tlsMaterialNames, material.files(), checkpoint)
}

func (files portableTLSMaterialFiles) verify(record TLSInitialPublication, staged bool) (*TLSMaterial, error) {
	if record.Validate() != nil || record.Files == nil {
		return nil, ErrTLSMaterial
	}
	contents, err := files.read(staged, tlsMaterialNames, *record.Directory, record.Files)
	if err != nil {
		return nil, err
	}
	return &TLSMaterial{installationID: record.InstallationID, caPEM: contents["ca.pem"], caKeyPEM: contents["ca-key.pem"], chainPEM: contents["server-chain.pem"], serverKeyPEM: contents["server-key.pem"]}, nil
}

func (files portableTLSMaterialFiles) publish(record TLSInitialPublication) error {
	return files.portableTLSBundle.publish(func(staged bool) error {
		_, err := files.verify(record, staged)
		return err
	})
}

type portableTLSLeafFiles struct {
	portableTLSBundle
	installationID string
	generation     uint64
}

func portableLeafFiles(state *PrivateState, installationID string, generation uint64) (tlsLeafFiles, error) {
	root, ok := state.directory.(*portableStateDirectory)
	if !ok {
		return nil, ErrUnsupportedPlatform
	}
	return portableTLSLeafFiles{portableTLSBundle{root: root, installed: tlsLeafDirectoryName(generation), stage: tlsLeafStageDirectory}, installationID, generation}, nil
}

func portableNextLeafFiles(state *PrivateState, before Snapshot) (tlsLeafFiles, error) {
	current, err := state.load()
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(current, before) || before.Runtime.Generation == ^uint64(0) {
		return nil, ErrStateConflict
	}
	return portableLeafFiles(state, before.Runtime.InstallationID, before.Runtime.Generation+1)
}

func portableRecordedLeafFiles(state *PrivateState, record tlsLeafDirectoryRecord) (tlsLeafFiles, error) {
	if record.Validate() != nil {
		return nil, ErrTLSMaterial
	}
	return portableLeafFiles(state, record.InstallationID, record.Generation)
}

func (files portableTLSLeafFiles) writeStage(material *TLSMaterial, checkpoint func(string) error) (map[string]FileProof, error) {
	if material == nil || material.installationID != files.installationID || checkpoint == nil {
		return nil, ErrTLSMaterial
	}
	return files.write(tlsLeafNames, material.files(), checkpoint)
}

func (files portableTLSLeafFiles) verify(record tlsLeafDirectoryRecord, staged bool, anchor *TLSMaterial, now time.Time) (*TLSMaterial, error) {
	if record.Validate() != nil || record.InstallationID != files.installationID || record.Generation != files.generation ||
		anchor == nil || anchor.installationID != files.installationID {
		return nil, ErrTLSMaterial
	}
	contents, err := files.read(staged, tlsLeafNames, record.Directory, record.Files)
	if err != nil {
		return nil, err
	}
	material := &TLSMaterial{installationID: files.installationID, caPEM: bytes.Clone(anchor.caPEM), caKeyPEM: bytes.Clone(anchor.caKeyPEM),
		chainPEM: contents["server-chain.pem"], serverKeyPEM: contents["server-key.pem"]}
	if info, err := ValidateTLSMaterial(material, now); err != nil || info != record.Info {
		return nil, ErrTLSMaterial
	}
	return material, nil
}

func (files portableTLSLeafFiles) publish(record tlsLeafDirectoryRecord, anchor *TLSMaterial, now time.Time) error {
	return files.portableTLSBundle.publish(func(staged bool) error {
		_, err := files.verify(record, staged, anchor, now)
		return err
	})
}

// portableTrustCA reads only the public certificate out of the TLS folder.
func portableTrustCA(directory StateDirectory) (StoredFile, error) {
	local, ok := directory.(*portableStateDirectory)
	if !ok {
		return StoredFile{}, ErrUnsupportedPlatform
	}
	return local.stored("ca.pem")
}
