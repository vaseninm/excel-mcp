package setup

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"
)

// privateFiles is the small set of native operations behind the private state
// folder on systems without descriptor-relative file calls (Windows). Every
// call names one entry, never follows a link, and creates entries which only
// their owner can open. A missing entry is reported as fs.ErrNotExist.
type privateFiles interface {
	// Pin keeps an existing folder from being renamed or deleted until closed.
	Pin(name string) (io.Closer, error)
	Inspect(name string) (privateEntry, error)
	// Read returns the bytes and the entry they came from, from one handle.
	Read(name string, limit int) ([]byte, privateEntry, error)
	List(name string, limit int) ([]string, error)
	// Create writes and flushes a new file; it fails if the name is taken.
	Create(name string, data []byte) error
	CreateDirectory(name string) error
	// Move is atomic. Without replace an occupied target gives fs.ErrExist.
	Move(from, to string, replace bool) error
	Remove(name string) error
	// Lock takes the exclusive lock without waiting, or returns ErrStateLocked.
	Lock(name string, create bool) (io.Closer, error)
}

type privateEntry struct {
	Identity  string // stable while the entry exists, also when it is renamed
	Directory bool
	Regular   bool
	Private   bool // only the owner and the system itself can open it
	Links     uint32
	Size      int64
}

func (entry privateEntry) privateFile() bool {
	return entry.Regular && !entry.Directory && entry.Private && entry.Links == 1 && safeLabel(entry.Identity)
}

func (entry privateEntry) privateDirectory() bool {
	return entry.Directory && !entry.Regular && entry.Private && safeLabel(entry.Identity)
}

// Access is checked at every use, so receipts only record that it was private.
var portableMetadata = contentDigest([]byte("excel-live-mcp/private-entry-v1"))

type portableStateDirectory struct {
	files    privateFiles
	path     string
	identity string
	pin      io.Closer
	lock     io.Closer
}

func openPortableDirectory(files privateFiles, name string, create bool) (*portableStateDirectory, error) {
	if !installedPath(name) {
		return nil, ErrUnsafePath
	}
	entry, err := files.Inspect(name)
	if errors.Is(err, fs.ErrNotExist) && create {
		if parent, parentErr := files.Inspect(path.Dir(name)); parentErr != nil || !parent.Directory {
			return nil, ErrUnsafePath
		}
		if err := files.CreateDirectory(name); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, ErrStateIO
		}
		entry, err = files.Inspect(name)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrStateMissing
	}
	if err != nil {
		return nil, ErrStateIO
	}
	if !entry.privateDirectory() {
		return nil, ErrUnsafePath
	}
	pin, err := files.Pin(name)
	if err != nil {
		return nil, ErrStateIO
	}
	directory := &portableStateDirectory{files: files, path: name, identity: entry.Identity, pin: pin}
	if err := directory.validate(); err != nil {
		_ = pin.Close()
		return nil, err
	}
	return directory, nil
}

func (directory *portableStateDirectory) validate() error {
	if directory.pin == nil {
		return ErrStateClosed
	}
	entry, err := directory.files.Inspect(directory.path)
	if err != nil || !entry.privateDirectory() {
		return ErrUnsafePath
	}
	if entry.Identity != directory.identity {
		return ErrStateConflict
	}
	return nil
}

func (directory *portableStateDirectory) join(name string) string {
	return path.Join(directory.path, name)
}

func (directory *portableStateDirectory) Names() ([]string, error) {
	if err := directory.validate(); err != nil {
		return nil, err
	}
	const limit = 128
	names, err := directory.files.List(directory.path, limit)
	if err != nil {
		return nil, ErrStateIO
	}
	if len(names) >= limit {
		return nil, ErrStateCorrupt
	}
	for _, name := range names {
		entry, err := directory.files.Inspect(directory.join(name))
		if err != nil {
			return nil, ErrStateIO
		}
		if !entry.privateFile() && !entry.privateDirectory() {
			return nil, ErrUnsafePath
		}
	}
	return names, nil
}

func (directory *portableStateDirectory) Lock(create bool) error {
	if err := directory.validate(); err != nil {
		return err
	}
	deadline := time.Now().Add(portableLockWait)
	for {
		lock, err := directory.files.Lock(directory.join(lockFile), create)
		if err == nil {
			directory.lock = lock
			break
		}
		switch {
		case errors.Is(err, fs.ErrExist):
			return ErrStateLocked
		case errors.Is(err, fs.ErrNotExist):
			return ErrStateCorrupt
		case !errors.Is(err, ErrStateLocked):
			return ErrUnsafePath
		}
		// The service, assistants and the setup window each hold it for moments.
		if !time.Now().Before(deadline) {
			return ErrStateLocked
		}
		time.Sleep(10 * time.Millisecond)
	}
	entry, err := directory.files.Inspect(directory.join(lockFile))
	if err != nil || !entry.privateFile() {
		_ = directory.lock.Close()
		directory.lock = nil
		return ErrUnsafePath
	}
	return nil
}

const portableLockWait = time.Second

func portableStateName(name string) bool {
	switch name {
	case installationFile, runtimeFile, initialPublicationFile, enrollmentFile, enrollmentPublicationFile,
		tlsInitialFile, tlsLeafPublicationFile, WindowsRecordFile,
		// These belong to the Mac setup and are never written here, but shared
		// code asks whether they exist.
		journalFile, tlsAnchorPublicationFile, tlsAnchorSSLTrustFile, tlsAnchorSelectionFile,
		initialListenerFile, anchorListenerFile, sslTrustRemovalFile, recoveryErasureFile:
		return true
	}
	return false
}

func (directory *portableStateDirectory) read(name string) ([]byte, privateEntry, error) {
	if err := directory.validate(); err != nil {
		return nil, privateEntry{}, err
	}
	data, entry, err := directory.files.Read(directory.join(name), MaxDocumentBytes+1)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, privateEntry{}, ErrStateMissing
	}
	if err != nil {
		return nil, privateEntry{}, ErrStateIO
	}
	if !entry.privateFile() || entry.Size > MaxDocumentBytes {
		return nil, privateEntry{}, ErrUnsafePath
	}
	if len(data) > MaxDocumentBytes {
		return nil, privateEntry{}, ErrStateCorrupt
	}
	return data, entry, nil
}

func (directory *portableStateDirectory) Read(name string) (StoredFile, error) {
	if !portableStateName(name) {
		return StoredFile{}, ErrUnsafePath
	}
	return directory.stored(name)
}

func (directory *portableStateDirectory) stored(name string) (StoredFile, error) {
	data, entry, err := directory.read(name)
	if err != nil {
		return StoredFile{}, err
	}
	return StoredFile{Data: data, Stamp: FileStamp{Identity: entry.Identity, SHA256: contentDigest(data)}}, nil
}

func (directory *portableStateDirectory) ReadProof(name string) (FileProof, error) {
	if !portableStateName(name) && !statePreparedName(name) {
		return FileProof{}, ErrUnsafePath
	}
	return directory.proof(name)
}

func (directory *portableStateDirectory) proof(name string) (FileProof, error) {
	stored, err := directory.stored(name)
	if errors.Is(err, ErrStateMissing) {
		return FileProof{}, nil
	}
	if err != nil {
		return FileProof{}, err
	}
	return FileProof{Exists: true, Identity: stored.Stamp.Identity, SHA256: stored.Stamp.SHA256, Mode: 0o600, MetadataSHA256: portableMetadata}, nil
}

func (directory *portableStateDirectory) CheckPrivateFiles(relativeNames []string) error {
	if len(relativeNames) > 16 {
		return ErrUnsafePath
	}
	if err := directory.validate(); err != nil {
		return err
	}
	for _, name := range relativeNames {
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, `\:`) {
			return ErrUnsafePath
		}
		parts := strings.Split(name, "/")
		for index := range parts {
			entry, err := directory.files.Inspect(directory.join(path.Join(parts[:index+1]...)))
			if errors.Is(err, fs.ErrNotExist) {
				return ErrStateMissing
			}
			if err != nil {
				return ErrStateIO
			}
			if index == len(parts)-1 && !entry.privateFile() || index < len(parts)-1 && !entry.privateDirectory() {
				return ErrUnsafePath
			}
		}
	}
	return nil
}

func (directory *portableStateDirectory) matches(name string, before *FileStamp) error {
	actual, err := directory.Read(name)
	if errors.Is(err, ErrStateMissing) {
		if before == nil {
			return nil
		}
		return ErrStateConflict
	}
	if err != nil {
		return err
	}
	if before == nil || actual.Stamp != *before {
		return ErrStateConflict
	}
	return nil
}

func (directory *portableStateDirectory) Publish(name string, data []byte, before *FileStamp) error {
	return directory.PublishCheckpoint(name, data, before, func(StatePreparedFile) error { return nil })
}

func (directory *portableStateDirectory) PublishCheckpoint(name string, data []byte, before *FileStamp, checkpoint StateFileCheckpoint) error {
	if checkpoint == nil || directory.lock == nil || !portableStateName(name) || len(data) > MaxDocumentBytes {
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
	if err := directory.files.Create(directory.join(temporary), data); err != nil {
		return ErrStateIO
	}
	prepared, err := directory.proof(temporary)
	if err != nil || !prepared.Exists || prepared.SHA256 != contentDigest(data) {
		return ErrStateDurability // The unexpected file is left for review.
	}
	published := false
	defer func() {
		if published {
			return
		}
		if current, err := directory.proof(temporary); err == nil && current == prepared {
			_ = directory.files.Remove(directory.join(temporary))
		}
	}()
	if err := checkpoint(StatePreparedFile{Name: temporary, Proof: prepared}); err != nil {
		return err
	}
	// The lock coordinates setup processes, not arbitrary other writers.
	if err := directory.matches(name, before); err != nil {
		return err
	}
	if current, err := directory.proof(temporary); err != nil || current != prepared {
		return ErrStateConflict
	}
	if err := directory.files.Move(directory.join(temporary), directory.join(name), before != nil); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return ErrStateConflict
		}
		return ErrStateIO
	}
	published = true
	if observed, err := directory.proof(name); err != nil || observed != prepared {
		return ErrStateDurability
	}
	return nil
}

func (directory *portableStateDirectory) CleanupPrepared(prepared StatePreparedFile) error {
	if prepared.Validate() != nil || directory.lock == nil {
		return ErrInvalidModel
	}
	current, err := directory.proof(prepared.Name)
	if err != nil {
		return err
	}
	if !current.Exists {
		return nil
	}
	if current != prepared.Proof {
		return ErrStateConflict
	}
	if directory.files.Remove(directory.join(prepared.Name)) != nil {
		return ErrStateIO
	}
	return directory.validate()
}

func (directory *portableStateDirectory) Close() error {
	failed := false
	if directory.lock != nil {
		failed = directory.lock.Close() != nil
		directory.lock = nil
	}
	if directory.pin != nil {
		failed = directory.pin.Close() != nil || failed
		directory.pin = nil
	}
	if failed {
		return ErrStateIO
	}
	return nil
}

func (directory *portableStateDirectory) directoryProof() (DirectoryProof, error) {
	if err := directory.validate(); err != nil {
		return DirectoryProof{}, err
	}
	return DirectoryProof{Exists: true, Identity: directory.identity, Mode: 0o700, MetadataSHA256: portableMetadata}, nil
}
