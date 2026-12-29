package setup

import "time"

const MaxClientBackups = 12

func backupReference(record clientBackupRecord) ClientBackupRef {
	return ClientBackupRef{ID: record.ID, Client: record.Client, BeforeSHA256: record.BeforeSHA256, BeforeExists: record.BeforeExists,
		InstallationID: record.InstallationID, Generation: record.Generation, TargetPath: record.TargetPath}
}

type clientBackupRecord struct {
	Version        int       `json:"version"`
	ID             string    `json:"id"`
	InstallationID string    `json:"installation_id"`
	Generation     uint64    `json:"generation"`
	Client         Client    `json:"client"`
	TargetPath     string    `json:"target_path"`
	BeforeExists   bool      `json:"before_exists"`
	BeforeIdentity string    `json:"before_identity"`
	BeforeSHA256   string    `json:"before_sha256"`
	BeforeMode     uint32    `json:"before_mode"`
	BeforeGroup    uint32    `json:"before_group"`
	MetadataSHA256 string    `json:"metadata_sha256"`
	Size           int       `json:"size"`
	CreatedAt      time.Time `json:"created_at"`
	// Metadata of the private copy, when the system's origin stamp makes it
	// differ from the original's.
	CopyMetadataSHA256 string `json:"copy_metadata_sha256,omitempty"`
}

func (record clientBackupRecord) copyMetadata() string {
	if record.CopyMetadataSHA256 != "" {
		return record.CopyMetadataSHA256
	}
	return record.MetadataSHA256
}

func (record clientBackupRecord) validate() error {
	if version(record.Version) != nil || !backupIdentity(record.ID) || !identity(record.InstallationID) || record.Generation == 0 ||
		(ClientTarget{Client: record.Client, Path: record.TargetPath}).Validate() != nil || !digest(record.BeforeSHA256) || !timestamp(record.CreatedAt) ||
		record.Size < 0 || record.Size > MaxClientConfigBytes {
		return ErrStateCorrupt
	}
	if record.CopyMetadataSHA256 != "" && (!record.BeforeExists || !digest(record.CopyMetadataSHA256)) {
		return ErrStateCorrupt
	}
	if record.BeforeExists {
		if !safeLabel(record.BeforeIdentity) || !digest(record.MetadataSHA256) || record.BeforeMode&0o7111 != 0 || record.BeforeMode&0o022 != 0 || record.BeforeMode > 0o777 {
			return ErrStateCorrupt
		}
	} else if record.Size != 0 || record.BeforeIdentity != "" || record.BeforeMode != 0 || record.BeforeGroup != 0 || record.MetadataSHA256 != "" || record.BeforeSHA256 != clientDigest(nil) {
		return ErrStateCorrupt
	}
	return nil
}

// The store is scoped to an already loaded/locked private installation. Saves
// are bounded and read-back verified before a client write. No retention sweep
// deletes old backups silently; reaching the limit requires explicit review.
type PrivateClientBackups struct {
	state *PrivateState
}

func NewPrivateClientBackups(state *PrivateState) (*PrivateClientBackups, error) {
	if _, err := state.Load(); err != nil {
		return nil, err
	}
	return &PrivateClientBackups{state: state}, nil
}
