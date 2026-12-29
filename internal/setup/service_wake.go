package setup

import (
	"context"
	"time"
)

// ServiceWaker can only start a job launchd already holds. It cannot register,
// stop, replace or force-restart one, so an uninstalled service stays removed.
type ServiceWaker interface {
	Inspect(context.Context, LaunchAgent) (ServiceObservation, error)
	Kickstart(context.Context, LaunchAgent) error
}

// ServiceRestarter can also ask the running job to finish and register the same
// stopped job again. An uninstalled service still stays removed.
type ServiceRestarter interface {
	ServiceWaker
	Terminate(context.Context, LaunchAgent) error
	Reregister(context.Context, LaunchAgent) error
	Age(processID int) (time.Duration, error)
	// Current reports whether the process runs exactly this program's code. An
	// error means it cannot be told, for example for an unsigned build.
	Current(processID int) (bool, error)
}

// serviceStartGrace is how long a new relay may take before it answers.
const serviceStartGrace = 31 * time.Second

// WakeStoppedLaunchAgent starts this installation's registered but stopped job.
// launchd restarts only crashes; macOS may also kill the relay, for example when
// its application bundle is replaced. It reports whether a start was requested.
func WakeStoppedLaunchAgent(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd ServiceWaker) (bool, error) {
	if launchd == nil {
		return false, ErrInvalidModel
	}
	agent, service, err := inspectOwnedAgent(ctx, snapshot, platform, files, launchd)
	if err != nil {
		return false, err
	}
	if !service.Loaded || service.ProcessID != 0 {
		return false, nil
	}
	if err := launchd.Kickstart(ctx, agent); err != nil {
		return false, ErrServiceUnavailable
	}
	return true, nil
}

// RestartLaunchAgent replaces this installation's running relay, or starts it
// when stopped. SIGTERM lets the relay finish dispatched workbook commands. With
// healthy set, a relay that already runs this version and answers is left alone,
// so workbooks keep their connection; nil always restarts. It reports whether a
// new process was requested.
//
// The job is registered again rather than just started: launchd holds back a
// start within ThrottleInterval of the previous one, and macOS refuses a
// replaced binary for a job it loaded at login with the old one.
func RestartLaunchAgent(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd ServiceRestarter, healthy func(context.Context) bool) (bool, error) {
	if launchd == nil {
		return false, ErrInvalidModel
	}
	agent, before, err := inspectOwnedAgent(ctx, snapshot, platform, files, launchd)
	if err != nil {
		return false, err
	}
	if !before.Loaded {
		return false, nil
	}
	if before.ProcessID != 0 {
		if healthy != nil {
			current, versionErr := launchd.Current(before.ProcessID)
			age, err := launchd.Age(before.ProcessID)
			if err != nil {
				return false, ErrServiceUnavailable
			}
			starting := age <= serviceStartGrace && (current || versionErr != nil)
			if starting || versionErr == nil && current && healthy(ctx) {
				return false, nil
			}
		}
		if err := launchd.Terminate(ctx, agent); err != nil {
			return false, ErrServiceUnavailable
		}
	}
	for {
		service, err := launchd.Inspect(ctx, agent)
		if err != nil || !service.valid() {
			return false, ErrServiceUnavailable
		}
		if !service.Loaded {
			return false, ErrServiceConflict
		}
		if service.ProcessID == 0 {
			if err := launchd.Reregister(ctx, agent); err != nil {
				return false, err
			}
			return true, nil
		}
		if service.ProcessID != before.ProcessID {
			// A waiting MCP client has already woken it. A start that macOS is
			// about to refuse is not this version yet and soon disappears.
			if current, err := launchd.Current(service.ProcessID); err != nil || current {
				return true, nil
			}
		}
		select {
		case <-ctx.Done():
			return false, ErrServiceUnavailable
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func inspectOwnedAgent(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd ServiceWaker) (LaunchAgent, ServiceObservation, error) {
	agent, err := validateServiceSnapshot(snapshot, platform)
	if err != nil {
		return LaunchAgent{}, ServiceObservation{}, err
	}
	if ctx == nil || ctx.Err() != nil || files == nil {
		return LaunchAgent{}, ServiceObservation{}, ErrInvalidModel
	}
	file, err := files.Read(agent)
	if err != nil || ownedAgentFile(snapshot, agent, file) != nil {
		return LaunchAgent{}, ServiceObservation{}, ErrServiceConflict
	}
	service, err := launchd.Inspect(ctx, agent)
	if err != nil || !service.valid() {
		return LaunchAgent{}, ServiceObservation{}, ErrServiceUnavailable
	}
	return agent, service, nil
}

// WakeInstalledService wakes the current user's installation. Pending or
// conflicting private state is left to explicit repair. The installation lock
// is released first because the starting relay needs it.
func WakeInstalledService(ctx context.Context) (RuntimeConfig, bool, error) {
	return withInstalledService(ctx, 6*time.Second, func(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd *LocalLaunchd) (bool, error) {
		return WakeStoppedLaunchAgent(ctx, snapshot, platform, files, launchd)
	})
}

// RestartInstalledService gives the current user's installation a new relay
// process; with onlyIfNeeded, a healthy relay of this version keeps running. The
// limit covers launchd's own ten-second exit timeout.
func RestartInstalledService(ctx context.Context, onlyIfNeeded bool) (RuntimeConfig, bool, error) {
	return withInstalledService(ctx, 16*time.Second, func(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd *LocalLaunchd) (bool, error) {
		var healthy func(context.Context) bool
		if onlyIfNeeded {
			healthy = func(ctx context.Context) bool {
				status, err := ObserveLaunchAgent(ctx, snapshot, platform, files, launchd, LocalRelayIdentityVerifier{Platform: platform})
				return err == nil && status.Ready
			}
		}
		return RestartLaunchAgent(ctx, snapshot, platform, files, launchd, healthy)
	})
}

func withInstalledService(ctx context.Context, timeout time.Duration, act func(context.Context, Snapshot, Platform, LaunchAgentFiles, *LocalLaunchd) (bool, error)) (RuntimeConfig, bool, error) {
	platform, err := CurrentPlatform()
	if err != nil {
		return RuntimeConfig{}, false, err
	}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		return RuntimeConfig{}, false, err
	}
	snapshot, err := state.Load()
	closeErr := state.Close()
	if err != nil {
		return RuntimeConfig{}, false, err
	}
	if closeErr != nil {
		return RuntimeConfig{}, false, closeErr
	}
	files, err := NewLocalLaunchAgentFiles(snapshot.Runtime, platform)
	if err != nil {
		return RuntimeConfig{}, false, err
	}
	launchd, err := NewLocalLaunchd(snapshot.Runtime, platform)
	if err != nil {
		return RuntimeConfig{}, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	started, err := act(ctx, snapshot, platform, files, launchd)
	return snapshot.Runtime, started, err
}
