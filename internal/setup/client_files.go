package setup

import (
	"errors"
	"path"
	"time"
)

var (
	ErrClientFileConflict = errors.New("client configuration identity, content or permissions changed; replan before writing")
	ErrClientFileIO       = errors.New("client configuration I/O failed; existing backup is retained")
	ErrClientFileOutcome  = errors.New("client configuration publication outcome needs reconciliation; do not retry blindly")
	ErrClientMetadata     = errors.New("extended client file metadata requires manual review; configuration was not changed")
	ErrClientBackupFull   = errors.New("private client backup limit reached; review retained backups before another write")
	ErrClientReadOnly     = errors.New("client configuration is read-only; permissions were not changed")
)

type ClientTarget struct {
	Client Client
	Path   string
}

func (target ClientTarget) Validate() error {
	basenames := map[Client]string{ClientCodex: "config.toml", ClientClaudeDesktop: "claude_desktop_config.json", ClientClaudeCode: ".claude.json", ClientGeminiCLI: "settings.json", ClientAntigravity: "mcp_config.json"}
	if !target.Client.valid() || !absolutePath(target.Path) || path.Base(target.Path) != basenames[target.Client] {
		return ErrClientProfile
	}
	return nil
}

// Snapshot bytes may contain unrelated credentials. They are internal effect
// data, never diagnostic IPC, command arguments or a user-visible preview.
type ClientFileSnapshot struct {
	Target         ClientTarget
	Exists         bool
	Stamp          FileStamp
	Mode           uint32
	Group          uint32
	MetadataSHA256 string
	Data           []byte
}

type ClientFileAccess interface {
	Read(ClientTarget) (ClientFileSnapshot, error)
	Publish(ClientFileSnapshot, []byte) (ClientFileSnapshot, error)
}

type ClientBackupRef struct {
	ID             string `json:"id"`
	Client         Client `json:"client"`
	BeforeSHA256   string `json:"before_sha256"`
	BeforeExists   bool   `json:"before_exists"`
	InstallationID string `json:"installation_id"`
	Generation     uint64 `json:"generation"`
	TargetPath     string `json:"target_path"`
}

// Checkpoint runs after the staging file and directory have been synced, but
// before the target is changed. Returning an error prevents target publication.
// Implementations must revalidate both the source and prepared file afterwards.
type ClientFileCheckpoint func(ClientPreparedFile) error

type CheckpointClientFiles interface {
	ClientFileAccess
	PublishCheckpoint(ClientFileSnapshot, []byte, ClientFileCheckpoint) (ClientFileSnapshot, error)
}

type ClientPreparedFile struct {
	Name  string    `json:"name"`
	Proof FileProof `json:"proof"`
	// Set only when the system's origin stamp is the sole metadata difference
	// from the replaced file. It names that file's metadata digest.
	SourceMetadataSHA256 string `json:"source_metadata_sha256,omitempty"`
}

func (prepared ClientPreparedFile) Validate() error {
	const prefix = ".excel-mcp-client-"
	if len(prepared.Name) != len(prefix)+32 || prepared.Name[:len(prefix)] != prefix ||
		!lowerHex(prepared.Name[len(prefix):], 32) || !prepared.Proof.Exists || prepared.Proof.validate(true) != nil ||
		prepared.SourceMetadataSHA256 != "" && (!digest(prepared.SourceMetadataSHA256) || prepared.SourceMetadataSHA256 == prepared.Proof.MetadataSHA256) {
		return ErrInvalidModel
	}
	return nil
}

type ClientBackupSink interface {
	Save(ClientFileSnapshot, time.Time) (ClientBackupRef, error)
}

type ClientPublication struct {
	File    ClientFileSnapshot
	Backup  ClientBackupRef
	Changed bool
}

// ApplyClientEdit is a low-level, selected-target effect. The workflow must
// rederive the edit locally under the installation lock, obtain effect consent
// and durably journal intent before calling it. A ClientEdit/JSON plan alone is
// never authorization. This boundary cannot choose or modify other clients.
func ApplyClientEdit(files ClientFileAccess, backups ClientBackupSink, before ClientFileSnapshot, edit ClientEdit, now time.Time) (ClientPublication, error) {
	if files == nil || backups == nil || before.Target.Validate() != nil || !timestamp(now) ||
		edit.BeforeExists != before.Exists || edit.BeforeSHA256 != clientDigest(before.Data) ||
		len(before.Data) > MaxClientConfigBytes || len(edit.After) > MaxClientConfigBytes ||
		(before.Exists && (!safeLabel(before.Stamp.Identity) || before.Stamp.SHA256 != edit.BeforeSHA256 || !digest(before.MetadataSHA256))) ||
		(!before.Exists && (before.Stamp != (FileStamp{}) || len(before.Data) != 0 || before.Mode != 0 || before.Group != 0 || before.MetadataSHA256 != "")) {
		return ClientPublication{}, ErrInvalidModel
	}
	current, err := files.Read(before.Target)
	if err != nil {
		return ClientPublication{}, err
	}
	if !sameClientFile(before, current) {
		return ClientPublication{}, ErrClientFileConflict
	}
	if !edit.Changed {
		if clientDigest(edit.After) != edit.BeforeSHA256 {
			return ClientPublication{}, ErrInvalidModel
		}
		return ClientPublication{File: current}, nil
	}
	if before.Exists && before.Mode&0o200 == 0 {
		return ClientPublication{}, ErrClientReadOnly
	}
	// Never create a write from malformed or cross-client output. Ownership and
	// exact expected command still belong to the locally rederived pure adapter.
	if before.Target.Client == ClientCodex {
		if _, err := readCodexTOML(edit.After); err != nil {
			return ClientPublication{}, err
		}
	} else if validateClientConfiguration(before.Target.Client, edit.After) != nil {
		return ClientPublication{}, ErrClientConfig
	}
	backup, err := backups.Save(before, now)
	if err != nil {
		return ClientPublication{}, err
	}
	result := ClientPublication{Backup: backup}
	if !backup.Client.valid() || backup.Client != before.Target.Client || backup.BeforeSHA256 != edit.BeforeSHA256 || backup.BeforeExists != before.Exists || !identity(backup.InstallationID) || !backupIdentity(backup.ID) {
		return result, ErrInvalidModel
	}
	// A backup may take time. Catch an external write during it instead of
	// restoring that backup over a newly changed live configuration.
	current, err = files.Read(before.Target)
	if err != nil {
		return result, err
	}
	if !sameClientFile(before, current) {
		return result, ErrClientFileConflict
	}
	result.File, err = files.Publish(before, edit.After)
	if err != nil {
		return result, err
	}
	if !result.File.Exists || result.File.Target != before.Target || result.File.Stamp.SHA256 != clientDigest(edit.After) {
		return result, ErrClientFileOutcome
	}
	result.Changed = true
	return result, nil
}

func sameClientFile(left, right ClientFileSnapshot) bool {
	return left.Target == right.Target && left.Exists == right.Exists && left.Stamp == right.Stamp &&
		left.Mode == right.Mode && left.Group == right.Group && left.MetadataSHA256 == right.MetadataSHA256 && clientDigest(left.Data) == clientDigest(right.Data)
}

func backupIdentity(value string) bool {
	return len(value) == len("backup-v1.")+32 && value[:len("backup-v1.")] == "backup-v1." && lowerHex(value[len("backup-v1."):], 32)
}

// LocalClientFiles has an explicit capability allowlist, supplied by trusted
// discovery, not by an external plan. It has no ambient profile/environment read.
type LocalClientFiles struct {
	userID  int
	targets map[ClientTarget]bool
}

func NewLocalClientFiles(userID int, targets []ClientTarget) (*LocalClientFiles, error) {
	if userID <= 0 || len(targets) == 0 || len(targets) > MaxSetupClients {
		return nil, ErrClientProfile
	}
	result := &LocalClientFiles{userID: userID, targets: make(map[ClientTarget]bool)}
	clients := make(map[Client]bool)
	for _, target := range targets {
		if target.Validate() != nil || clients[target.Client] {
			return nil, ErrClientProfile
		}
		result.targets[target], clients[target.Client] = true, true
	}
	return result, nil
}
