package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"
)

const LaunchAgentThrottleSeconds = 30

var (
	ErrServiceConflict    = errors.New("managed service ownership could not be proved; unrelated resources were not changed")
	ErrServiceRepair      = errors.New("managed service requires repair; no process was stopped or restarted")
	ErrServiceUnavailable = errors.New("user service manager is unavailable or returned unsupported evidence")
	ErrServiceOutcome     = errors.New("managed service outcome needs reconciliation; do not retry blindly")
)

// No client name, arbitrary argv, environment override or PID is accepted from
// setup IPC. All three clients derive this exact same installation-owned job.
type LaunchAgent struct {
	InstallationID string `json:"installation_id"`
	Label          string `json:"label"`
	Path           string `json:"path"`
	Domain         string `json:"domain"`
	Executable     string `json:"executable"`
	ConfigPath     string `json:"config_path"`
}

func ManagedLaunchAgent(runtime RuntimeConfig, platform Platform) (LaunchAgent, error) {
	if err := runtime.ValidatePlatform(platform); err != nil {
		return LaunchAgent{}, err
	}
	label := "local.excel-live-mcp." + strings.TrimPrefix(runtime.InstallationID, "install-v1.")
	return LaunchAgent{InstallationID: runtime.InstallationID, Label: label,
		Path:   path.Join(platform.HomeDir, "Library/LaunchAgents", label+".plist"),
		Domain: "gui/" + strconv.Itoa(platform.UserID), Executable: runtime.Executable,
		ConfigPath: path.Join(runtime.StateDir, runtimeFile)}, nil
}

func (agent LaunchAgent) valid() bool {
	return identity(agent.InstallationID) && agent.Label == "local.excel-live-mcp."+strings.TrimPrefix(agent.InstallationID, "install-v1.") &&
		absolutePath(agent.Path) && path.Base(agent.Path) == agent.Label+".plist" && path.Base(path.Dir(agent.Path)) == "LaunchAgents" &&
		absolutePath(agent.Executable) && path.Base(agent.Executable) == "excel-live-mcp" && absolutePath(agent.ConfigPath) && path.Base(agent.ConfigPath) == runtimeFile && validUserDomain(agent.Domain)
}

func validUserDomain(value string) bool {
	text := strings.TrimPrefix(value, "gui/")
	uid, err := strconv.Atoi(text)
	return err == nil && uid > 0 && value == "gui/"+strconv.Itoa(uid)
}

func (agent LaunchAgent) Target() string { return agent.Domain + "/" + agent.Label }

func LaunchAgentPlist(agent LaunchAgent) ([]byte, error) {
	if !agent.valid() {
		return nil, ErrInvalidModel
	}
	escape := func(value string) string {
		var out bytes.Buffer
		_ = xml.EscapeText(&out, []byte(value))
		return out.String()
	}
	// Crashed is NOT SuccessfulExit=false: ordinary validation/bind failures
	// exit normally and must not be respawned forever. Crash-signal recovery is
	// rate-bounded; no timer/PathState/unconditional KeepAlive is installed.
	value := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key><array><string>%s</string><string>serve</string><string>--config</string><string>%s</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><dict><key>Crashed</key><true/></dict>
  <key>ThrottleInterval</key><integer>%d</integer>
  <key>EnvironmentVariables</key><dict><key>GOTRACEBACK</key><string>crash</string></dict>
  <key>HardResourceLimits</key><dict><key>Core</key><integer>0</integer></dict>
  <key>ExitTimeOut</key><integer>10</integer>
  <key>Umask</key><integer>63</integer>
  <key>StandardOutPath</key><string>/dev/null</string>
  <key>StandardErrorPath</key><string>/dev/null</string>
</dict></plist>
`, escape(agent.Label), escape(agent.Executable), escape(agent.ConfigPath), LaunchAgentThrottleSeconds)
	if len(value) > MaxDocumentBytes {
		return nil, ErrInvalidModel
	}
	return []byte(value), nil
}

type LaunchAgentFile struct {
	Agent LaunchAgent
	Proof FileProof
	Data  []byte
}
type LaunchAgentFiles interface {
	Read(LaunchAgent) (LaunchAgentFile, error)
}

// Metadata is not authority. A positive PID is bound to the TLS + owner status
// response; missing/stale/foreign evidence never enables a stop/kill/restart.
type ServiceObservation struct {
	Loaded         bool `json:"loaded"`
	ProcessID      int  `json:"process_id"`
	LastExitStatus int  `json:"last_exit_status"`
}

func (value ServiceObservation) valid() bool {
	return value.ProcessID >= 0 && value.ProcessID <= 2147483647 && value.LastExitStatus >= -2147483648 && value.LastExitStatus <= 2147483647 && (value.Loaded || (value.ProcessID == 0 && value.LastExitStatus == 0))
}

type LaunchdAdapter interface {
	Inspect(context.Context, LaunchAgent) (ServiceObservation, error)
	Bootstrap(context.Context, LaunchAgent) error
}

// Stop authority is separate from discovery/start. No bare PID or label is
// accepted; the workflow must supply fresh authenticated ownership evidence.
type LaunchdStopAdapter interface {
	LaunchdAdapter
	Bootout(context.Context, LaunchAgentStatus) error
}
type LaunchAgentStatus struct {
	Agent   LaunchAgent
	File    FileProof
	Service ServiceObservation
	Ready   bool
}

func ownedAgentFile(snapshot Snapshot, agent LaunchAgent, file LaunchAgentFile) error {
	plist, err := LaunchAgentPlist(agent)
	if err != nil || file.Agent != agent || !file.Proof.Exists || file.Proof.validate(true) != nil || file.Proof.Mode != 0o600 || !bytes.Equal(file.Data, plist) || file.Proof.SHA256 != contentDigest(plist) {
		return ErrServiceConflict
	}
	found := false
	for _, resource := range snapshot.Installation.Resources {
		if resource.Kind == ResourceService {
			if found || resource.Client != "" || !matchesRecordedResource(resource.Stamp, ResourceStamp{Path: agent.Path, Identity: file.Proof.Identity, SHA256: file.Proof.SHA256}) {
				return ErrServiceConflict
			}
			found = true
		}
	}
	if !found {
		return ErrServiceConflict
	}
	return nil
}

func validateServiceSnapshot(snapshot Snapshot, platform Platform) (LaunchAgent, error) {
	if snapshot.Installation.Validate() != nil || snapshot.Runtime.InstallationID != snapshot.Installation.InstallationID ||
		snapshot.Runtime.Generation != snapshot.Installation.Generation {
		return LaunchAgent{}, ErrInvalidModel
	}
	raw, err := json.Marshal(snapshot.Runtime)
	if err != nil || contentDigest(raw) != snapshot.Installation.RuntimeSHA256 {
		return LaunchAgent{}, ErrInvalidModel
	}
	return ManagedLaunchAgent(snapshot.Runtime, platform)
}

// ObserveLaunchAgent is read-only, including when not running. Caller must load
// the trusted private Snapshot and release the installation write-phase lock
// before TLS verification. Neither a model nor matching plist bytes is consent.
func ObserveLaunchAgent(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd LaunchdAdapter, verifier RelayIdentityVerifier) (LaunchAgentStatus, error) {
	agent, err := validateServiceSnapshot(snapshot, platform)
	if err != nil {
		return LaunchAgentStatus{}, err
	}
	if ctx == nil || ctx.Err() != nil || files == nil || launchd == nil || verifier == nil {
		return LaunchAgentStatus{}, ErrInvalidModel
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	file, err := files.Read(agent)
	if err != nil || ownedAgentFile(snapshot, agent, file) != nil {
		return LaunchAgentStatus{}, ErrServiceConflict
	}
	status := LaunchAgentStatus{Agent: agent, File: file.Proof}
	status.Service, err = launchd.Inspect(ctx, agent)
	if err != nil || !status.Service.valid() || ctx.Err() != nil {
		return status, ErrServiceUnavailable
	}
	if !status.Service.Loaded || status.Service.ProcessID == 0 {
		return status, nil
	}
	identity, err := verifier.Verify(ctx, snapshot.Runtime)
	if err != nil || identity.InstallationID != snapshot.Runtime.InstallationID || identity.Generation != snapshot.Runtime.Generation ||
		identity.Origin != snapshot.Runtime.Origin || identity.ProcessID != status.Service.ProcessID {
		return status, ErrServiceConflict
	}
	// Detect plist replacement/service PID change during network verification.
	current, err := files.Read(agent)
	if err != nil || current.Proof != status.File || ownedAgentFile(snapshot, agent, current) != nil {
		return status, ErrServiceConflict
	}
	service, err := launchd.Inspect(ctx, agent)
	if err != nil || service != status.Service || ctx.Err() != nil {
		return status, ErrServiceConflict
	}
	status.Ready = true
	return status, nil
}

// The workflow supplies durable intent and commit callbacks. Intent must be
// persisted before bootstrap; lost success/commit receipts are UNKNOWN, never
// an automatic second bootstrap. Status/reconciliation may inspect afterwards.
type ServiceStartCheckpoints struct {
	Intent func(LaunchAgentStatus) error
	Commit func(LaunchAgentStatus) error
}

func StartLaunchAgent(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd LaunchdAdapter, verifier RelayIdentityVerifier, checkpoints ServiceStartCheckpoints) (LaunchAgentStatus, error) {
	if checkpoints.Intent == nil || checkpoints.Commit == nil {
		return LaunchAgentStatus{}, ErrInvalidModel
	}
	if ctx == nil || ctx.Err() != nil {
		return LaunchAgentStatus{}, ErrServiceUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	status, err := ObserveLaunchAgent(ctx, snapshot, platform, files, launchd, verifier)
	if err != nil {
		return status, err
	}
	if status.Ready {
		return status, nil
	} // One shared relay, no restart on client add.
	if status.Service.Loaded {
		return status, ErrServiceRepair
	} // Stale/failed job: separate explicit repair.
	if err := checkpoints.Intent(status); err != nil {
		return status, err
	}
	// Recheck after journal I/O; an unrelated registration may have won the race.
	check, err := ObserveLaunchAgent(ctx, snapshot, platform, files, launchd, verifier)
	if err != nil || check.File != status.File || check.Service != status.Service {
		return status, ErrServiceConflict
	}
	if err := launchd.Bootstrap(ctx, status.Agent); err != nil {
		return status, ErrServiceOutcome
	}
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for {
		observed, err := ObserveLaunchAgent(wait, snapshot, platform, files, launchd, verifier)
		if err == nil && observed.Ready {
			if err := checkpoints.Commit(observed); err != nil {
				return observed, ErrServiceOutcome
			}
			return observed, nil
		}
		if err != nil && !errors.Is(err, ErrServiceConflict) {
			return observed, ErrServiceOutcome
		}
		if observed.Service.Loaded && observed.Service.ProcessID == 0 && observed.Service.LastExitStatus != 0 {
			return observed, ErrServiceRepair
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-wait.Done():
			timer.Stop()
			return observed, ErrServiceOutcome
		case <-timer.C:
		}
	}
}
