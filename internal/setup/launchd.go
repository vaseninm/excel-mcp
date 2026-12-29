package setup

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const launchdOutputLimit = 128 * 1024

// The fixed current-user legacy list table is used only for PID/exit metadata.
// `launchctl print` is explicitly not an API and is never parsed. Unsupported
// list output fails closed. Label/PID alone are not ownership: ObserveLaunchAgent
// also requires unchanged private-recorded plist and owner-authenticated TLS PID.
type LocalLaunchd struct {
	platform Platform
	agent    LaunchAgent
}

func NewLocalLaunchd(config RuntimeConfig, platform Platform) (*LocalLaunchd, error) {
	if runtime.GOOS != "darwin" || platform.UserID != os.Getuid() {
		return nil, ErrUnsupportedPlatform
	}
	agent, err := ManagedLaunchAgent(config, platform)
	if err != nil {
		return nil, err
	}
	return &LocalLaunchd{platform: platform, agent: agent}, nil
}

func (adapter *LocalLaunchd) Inspect(ctx context.Context, agent LaunchAgent) (ServiceObservation, error) {
	if adapter == nil || agent != adapter.agent {
		return ServiceObservation{}, ErrInvalidModel
	}
	// The stable legacy list command targets its caller's bootstrap context.
	// Refuse SSH/background contexts instead of confusing user and GUI jobs.
	uid, err := adapter.command(ctx, "manageruid")
	if err != nil || strings.TrimSpace(string(uid)) != strconv.Itoa(adapter.platform.UserID) {
		return ServiceObservation{}, ErrServiceUnavailable
	}
	name, err := adapter.command(ctx, "managername")
	if err != nil || strings.TrimSpace(string(name)) != "Aqua" {
		return ServiceObservation{}, ErrServiceUnavailable
	}
	raw, err := adapter.command(ctx, "list")
	if err != nil {
		return ServiceObservation{}, err
	}
	return parseLaunchdList(raw, agent.Label)
}

func (adapter *LocalLaunchd) Bootstrap(ctx context.Context, agent LaunchAgent) error {
	if adapter == nil || agent != adapter.agent {
		return ErrInvalidModel
	}
	_, err := adapter.command(ctx, "bootstrap", agent.Domain, agent.Path)
	return err
}

func (adapter *LocalLaunchd) Bootout(ctx context.Context, expected LaunchAgentStatus) error {
	if adapter == nil || ctx == nil || ctx.Err() != nil || runtime.GOOS != "darwin" || adapter.platform.UserID != os.Getuid() || expected.Agent != adapter.agent || !expected.Ready || expected.File.validate(true) != nil || expected.File.Mode != 0o600 || !expected.Service.valid() || !expected.Service.Loaded || expected.Service.ProcessID == 0 {
		return ErrServiceConflict
	}
	target := ClientTarget{Path: adapter.agent.Path}
	files := &LocalClientFiles{userID: adapter.platform.UserID, targets: map[ClientTarget]bool{target: true}}
	file, err := files.Read(target)
	proof, proofErr := nativeFileProof(file)
	plist, plistErr := LaunchAgentPlist(adapter.agent)
	if err != nil || proofErr != nil || plistErr != nil || proof != expected.File || !bytes.Equal(file.Data, plist) {
		return ErrServiceConflict
	}
	observed, err := adapter.Inspect(ctx, adapter.agent)
	if err != nil || observed != expected.Service {
		return ErrServiceConflict
	}
	current, err := files.Read(target)
	currentProof, proofErr := nativeFileProof(current)
	if err != nil || proofErr != nil || currentProof != expected.File || !bytes.Equal(current.Data, plist) || ctx.Err() != nil {
		return ErrServiceConflict
	}
	command := exec.Command("/bin/launchctl", "bootout", adapter.agent.Target())
	command.Env = []string{"HOME=" + adapter.platform.HomeDir, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	_, err = runLaunchdCommand(ctx, command, 8*time.Second)
	return err
}

// Kickstart starts the registered job if it is stopped. Without -k launchd
// leaves a running relay and its workbook operations untouched.
func (adapter *LocalLaunchd) Kickstart(ctx context.Context, agent LaunchAgent) error {
	if adapter == nil || agent != adapter.agent {
		return ErrInvalidModel
	}
	_, err := adapter.command(ctx, "kickstart", agent.Target())
	return err
}

// Terminate sends SIGTERM to this job's current process and nothing else. The
// job stays registered; launchd kills it only after the plist's exit timeout.
func (adapter *LocalLaunchd) Terminate(ctx context.Context, agent LaunchAgent) error {
	if adapter == nil || agent != adapter.agent {
		return ErrInvalidModel
	}
	_, err := adapter.command(ctx, "kill", "SIGTERM", agent.Target())
	return err
}

// Reregister removes this stopped job from launchd and at once registers the
// same owned plist again, which also starts it. Once the job is removed, the
// registration is finished even if the caller gives up.
func (adapter *LocalLaunchd) Reregister(ctx context.Context, agent LaunchAgent) error {
	if adapter == nil || agent != adapter.agent {
		return ErrInvalidModel
	}
	target := ClientTarget{Path: agent.Path}
	files := &LocalClientFiles{userID: adapter.platform.UserID, targets: map[ClientTarget]bool{target: true}}
	file, err := files.Read(target)
	plist, plistErr := LaunchAgentPlist(agent)
	if err != nil || plistErr != nil || !bytes.Equal(file.Data, plist) {
		return ErrServiceConflict
	}
	service, err := adapter.Inspect(ctx, agent)
	if err != nil {
		return err
	}
	if !service.Loaded {
		return ErrServiceConflict
	}
	command := exec.Command("/bin/launchctl", "bootout", agent.Target())
	command.Env = []string{"HOME=" + adapter.platform.HomeDir, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	_, removeErr := runLaunchdCommand(ctx, command, 8*time.Second)
	// Even a failed removal may have happened; registering a job that is still
	// loaded changes nothing.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for {
		if adapter.Bootstrap(ctx, agent) == nil {
			return nil
		}
		if service, err := adapter.Inspect(ctx, agent); err == nil && service.Loaded && removeErr != nil {
			return ErrServiceUnavailable // Never removed: the old registration stands.
		}
		select {
		case <-ctx.Done():
			return ErrServiceOutcome
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Current compares the kernel's code hash of the process with this program's.
// The path or file dates do not tell: a replaced bundle keeps both.
func (adapter *LocalLaunchd) Current(processID int) (bool, error) {
	own, err := processCodeHash(os.Getpid())
	if err != nil {
		return false, ErrServiceUnavailable
	}
	running, err := processCodeHash(processID)
	if err != nil {
		return false, ErrServiceUnavailable
	}
	return own == running, nil
}

// Age is how long ago the process started.
func (adapter *LocalLaunchd) Age(processID int) (time.Duration, error) {
	started, err := processStart(processID)
	if err != nil {
		return 0, ErrServiceUnavailable
	}
	return time.Since(started), nil
}

// No SIGKILL, enable, arbitrary service target or kickstart -k capability exists.
func (adapter *LocalLaunchd) command(ctx context.Context, args ...string) ([]byte, error) {
	if ctx == nil || ctx.Err() != nil || adapter == nil || runtime.GOOS != "darwin" || adapter.platform.UserID != os.Getuid() {
		return nil, ErrServiceUnavailable
	}
	allowed := len(args) == 1 && (args[0] == "list" || args[0] == "manageruid" || args[0] == "managername") || len(args) == 3 && args[0] == "bootstrap" && args[1] == adapter.agent.Domain && args[2] == adapter.agent.Path ||
		len(args) == 2 && args[0] == "kickstart" && args[1] == adapter.agent.Target() ||
		len(args) == 3 && args[0] == "kill" && args[1] == "SIGTERM" && args[2] == adapter.agent.Target()
	if !allowed {
		return nil, ErrInvalidModel
	}
	command := exec.Command("/bin/launchctl", args...)
	command.Env = []string{"HOME=" + adapter.platform.HomeDir, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	return runLaunchdCommand(ctx, command, 3*time.Second)
}

func runLaunchdCommand(ctx context.Context, command *exec.Cmd, timeout time.Duration) ([]byte, error) {
	if ctx == nil || command == nil || timeout <= 0 || timeout > 8*time.Second {
		return nil, ErrInvalidModel
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	budget := &probeBudget{remaining: launchdOutputLimit, cancel: cancel}
	var output bytes.Buffer
	command.Stdout = &launchdOutput{Writer: &output, budget: budget}
	errorBudget := &probeBudget{remaining: 64 * 1024, cancel: cancel}
	command.Stderr = &probeDiscard{budget: errorBudget}
	command.WaitDelay = 250 * time.Millisecond
	if command.Start() != nil {
		return nil, ErrServiceUnavailable
	}
	stop := context.AfterFunc(ctx, func() { _ = command.Process.Kill() })
	defer stop()
	err := command.Wait()
	if err != nil || ctx.Err() != nil || budget.exceeded() || errorBudget.exceeded() {
		return nil, ErrServiceUnavailable
	}
	return output.Bytes(), nil
}

type launchdOutput struct {
	io.Writer
	budget *probeBudget
}

func (output *launchdOutput) Write(data []byte) (int, error) {
	if !output.budget.consume(len(data)) {
		return 0, ErrServiceUnavailable
	}
	return output.Writer.Write(data)
}

func parseLaunchdList(raw []byte, label string) (ServiceObservation, error) {
	if len(raw) > launchdOutputLimit || !utf8.Valid(raw) || strings.ContainsAny(string(raw), "\x00\r") {
		return ServiceObservation{}, ErrServiceUnavailable
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if len(lines) == 0 || len(lines) > 4097 || strings.Join(strings.Fields(lines[0]), " ") != "PID Status Label" {
		return ServiceObservation{}, ErrServiceUnavailable
	}
	seen := map[string]bool{}
	result := ServiceObservation{}
	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) != 3 || len(fields[2]) > 1024 || seen[fields[2]] {
			return ServiceObservation{}, ErrServiceUnavailable
		}
		seen[fields[2]] = true
		pid := 0
		if fields[0] != "-" {
			parsed, err := strconv.ParseInt(fields[0], 10, 32)
			if err != nil || parsed <= 0 || fields[0] != strconv.FormatInt(parsed, 10) {
				return ServiceObservation{}, ErrServiceUnavailable
			}
			pid = int(parsed)
		}
		exit, err := strconv.ParseInt(fields[1], 10, 32)
		if err != nil || fields[1] != strconv.FormatInt(exit, 10) {
			return ServiceObservation{}, ErrServiceUnavailable
		}
		if fields[2] == label {
			result = ServiceObservation{Loaded: true, ProcessID: pid, LastExitStatus: int(exit)}
		}
	}
	return result, nil
}
