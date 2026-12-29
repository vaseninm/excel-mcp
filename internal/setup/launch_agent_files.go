package setup

import "context"

// LocalLaunchAgentFiles reuses the native anchored file publisher behind a
// separate exact-path capability. It never exposes client JSON/TOML editing,
// arbitrary paths or arbitrary plist bytes to the caller.
type LocalLaunchAgentFiles struct {
	platform Platform
	agent    LaunchAgent
	files    *LocalClientFiles
}

func (files *LocalLaunchAgentFiles) Agent() LaunchAgent {
	if files == nil {
		return LaunchAgent{}
	}
	return files.agent
}

func NewLocalLaunchAgentFiles(runtime RuntimeConfig, platform Platform) (*LocalLaunchAgentFiles, error) {
	agent, err := ManagedLaunchAgent(runtime, platform)
	if err != nil {
		return nil, err
	}
	target := ClientTarget{Path: agent.Path}
	return &LocalLaunchAgentFiles{platform: platform, agent: agent, files: &LocalClientFiles{userID: platform.UserID, targets: map[ClientTarget]bool{target: true}}}, nil
}

func (files *LocalLaunchAgentFiles) Read(agent LaunchAgent) (LaunchAgentFile, error) {
	if files == nil || agent != files.agent {
		return LaunchAgentFile{}, ErrUnsafePath
	}
	file, err := files.files.Read(ClientTarget{Path: agent.Path})
	if err != nil {
		return LaunchAgentFile{}, err
	}
	proof, err := nativeFileProof(file)
	if err != nil {
		return LaunchAgentFile{}, err
	}
	if proof.Exists && (proof.Mode != 0o600 || len(file.Data) > MaxDocumentBytes) {
		return LaunchAgentFile{}, ErrUnsafePath
	}
	return LaunchAgentFile{Agent: agent, Proof: proof, Data: file.Data}, nil
}

type AgentFileCheckpoints struct {
	Intent   func(LaunchAgent, FileProof) error
	Prepared func(LaunchAgent, ClientPreparedFile) error
	Commit   func(LaunchAgentFile) error
}

type AgentDirectoryCheckpoints struct {
	Intent func(DirectoryProof) error
	// Optional for legacy install callers; repair supplies a fresh consent and
	// cancellation check after the durable intent, immediately before mkdir.
	Check  func() error
	Commit func(DirectoryProof) error
}

// Install publishes a newly approved plist or leaves an unchanged proven-owned
// file untouched. Even identical existing bytes without private ownership are
// a collision. Deleted/edited owned files require separate repair, not adoption.
// Directory preparation is explicit and separate; read-only status never mkdirs.
func (files *LocalLaunchAgentFiles) Install(ctx context.Context, snapshot Snapshot, checkpoints AgentFileCheckpoints) (LaunchAgentFile, error) {
	if files == nil || ctx == nil || ctx.Err() != nil || checkpoints.Intent == nil || checkpoints.Prepared == nil || checkpoints.Commit == nil {
		return LaunchAgentFile{}, ErrInvalidModel
	}
	agent, err := validateServiceSnapshot(snapshot, files.platform)
	if err != nil || agent != files.agent {
		return LaunchAgentFile{}, ErrInvalidModel
	}
	before, err := files.Read(agent)
	if err != nil {
		return LaunchAgentFile{}, err
	}
	if before.Proof.Exists {
		if ownedAgentFile(snapshot, agent, before) != nil {
			return before, ErrServiceConflict
		}
		return before, nil
	}
	for _, resource := range snapshot.Installation.Resources {
		if resource.Kind == ResourceService {
			return before, ErrServiceConflict
		}
	}
	data, err := LaunchAgentPlist(agent)
	if err != nil {
		return before, err
	}
	if err := checkpoints.Intent(agent, before.Proof); err != nil {
		return before, err
	}
	if ctx.Err() != nil {
		return before, ErrServiceUnavailable
	}
	publication, err := files.files.PublishCheckpoint(ClientFileSnapshot{Target: ClientTarget{Path: agent.Path}}, data, func(prepared ClientPreparedFile) error {
		if ctx.Err() != nil {
			return ErrServiceUnavailable
		}
		return checkpoints.Prepared(agent, prepared)
	})
	if err != nil {
		return before, ErrServiceOutcome
	}
	proof, err := nativeFileProof(publication)
	if err != nil {
		return before, ErrServiceOutcome
	}
	after := LaunchAgentFile{Agent: agent, Proof: proof, Data: publication.Data}
	if ctx.Err() != nil || checkpoints.Commit(after) != nil {
		return after, ErrServiceOutcome
	}
	return after, nil
}
