package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"path"
)

// WindowsRecord is what the Windows setup has done outside its private folder.
// An entry is written before the change it describes, so a crash can leave an
// entry without its change but never a change without its entry.
type WindowsRecord struct {
	Version int `json:"version"`
	// Runtime lets the uninstaller name its own entries when the rest of the
	// private folder can no longer be read.
	Runtime     RuntimeConfig       `json:"runtime"`
	Certificate *WindowsCertificate `json:"certificate,omitempty"`
	Manifest    *WindowsManifest    `json:"manifest,omitempty"`
	Autostart   string              `json:"autostart,omitempty"` // "task" or "run-key"
	Clients     []WindowsClient     `json:"clients,omitempty"`
	// Stopped keeps assistants from waking the service during an update or
	// after an uninstall has begun.
	Stopped bool `json:"stopped,omitempty"`
}

type WindowsCertificate struct {
	Fingerprint string `json:"fingerprint"`
	// Added is false when the same certificate was already trusted: then it is
	// not ours to remove.
	Added bool `json:"added"`
}

type WindowsManifest struct {
	AddinID  string `json:"addin_id"`
	Path     string `json:"path"`
	Revision uint16 `json:"revision"`
}

type WindowsClient struct {
	Client      Client `json:"client"`
	Path        string `json:"path"`
	EntrySHA256 string `json:"entry_sha256"`
	// Previous is the entry before an unfinished change of our own entry.
	Previous string `json:"previous_sha256,omitempty"`
}

const (
	WindowsAutostartTask   = "task"
	WindowsAutostartRunKey = "run-key"
)

func (record WindowsRecord) Validate() error {
	if version(record.Version) != nil || record.Runtime.Validate() != nil || !windowsPath(record.Runtime.StateDir) ||
		record.Autostart != "" && record.Autostart != WindowsAutostartTask && record.Autostart != WindowsAutostartRunKey ||
		record.Certificate != nil && !digest(record.Certificate.Fingerprint) || len(record.Clients) > MaxSetupClients {
		return ErrInvalidModel
	}
	if manifest := record.Manifest; manifest != nil {
		target := ManifestTarget{InstallationID: record.Runtime.InstallationID, AddinID: manifest.AddinID, Path: manifest.Path, Origin: record.Runtime.Origin}
		if !target.valid() || path.Dir(manifest.Path) != path.Join(record.Runtime.StateDir, windowsManifestDirectory) || manifest.Revision == 0 {
			return ErrInvalidModel
		}
	}
	seen := map[Client]bool{}
	for _, client := range record.Clients {
		if !client.Client.valid() || seen[client.Client] || !windowsPath(client.Path) || !digest(client.EntrySHA256) || client.Previous != "" && !digest(client.Previous) {
			return ErrInvalidModel
		}
		seen[client.Client] = true
	}
	return nil
}

// ErrServiceStopped: setup has stopped the service and has not started it yet.
var ErrServiceStopped = errors.New("the service is stopped by setup")

// WindowsRecords reads and replaces the record under the installation lock.
type WindowsRecords struct {
	Platform Platform
	Backend  StateBackend
}

func (store WindowsRecords) open() (StateDirectory, error) {
	if store.Platform.OS != "windows" || store.Platform.Validate() != nil {
		return nil, ErrUnsupportedPlatform
	}
	backend := store.Backend
	if backend == nil {
		backend = LocalStateBackend{}
	}
	directory, err := backend.OpenPrivateDirectory(path.Join(store.Platform.ConfigDir, "excel-live-mcp"), store.Platform.UserID, false)
	if err != nil {
		return nil, err
	}
	if err := directory.Lock(false); err != nil {
		_ = directory.Close()
		return nil, err
	}
	return directory, nil
}

func (store WindowsRecords) read(directory StateDirectory) (WindowsRecord, *FileStamp, error) {
	stored, err := directory.Read(WindowsRecordFile)
	if err != nil {
		return WindowsRecord{}, nil, err
	}
	var record WindowsRecord
	if decode(bytes.NewReader(stored.Data), &record) != nil || record.Validate() != nil || record.Runtime.ValidatePlatform(store.Platform) != nil {
		return WindowsRecord{}, nil, ErrStateCorrupt
	}
	return record, &stored.Stamp, nil
}

func (store WindowsRecords) Load() (WindowsRecord, error) {
	directory, err := store.open()
	if err != nil {
		return WindowsRecord{}, err
	}
	defer directory.Close()
	record, _, err := store.read(directory)
	return record, err
}

// Update applies one change to the current record, or starts the first one.
func (store WindowsRecords) Update(change func(*WindowsRecord) error) error {
	directory, err := store.open()
	if err != nil {
		return err
	}
	defer directory.Close()
	record, stamp, err := store.read(directory)
	if err != nil && !errors.Is(err, ErrStateMissing) {
		return err
	}
	record.Version = ModelVersion
	if err := change(&record); err != nil {
		return err
	}
	if record.Validate() != nil || record.Runtime.ValidatePlatform(store.Platform) != nil {
		return ErrInvalidModel
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return ErrInvalidModel
	}
	return directory.Publish(WindowsRecordFile, raw, stamp)
}
