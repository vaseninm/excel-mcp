package setup

import (
	"context"
	"errors"
	"time"
)

type ServiceStopCheckpoints struct {
	Intent func(LaunchAgentStatus) error
	Commit func(LaunchAgentStatus) error
}

// StopLaunchAgent removes exactly the authenticated installation job, allowing
// launchd's SIGTERM path to drain work. It never kills an arbitrary PID, force
// restarts, retries bootout, deletes a plist, or regenerates auth/recovery keys.
func StopLaunchAgent(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd LaunchdStopAdapter, verifier RelayIdentityVerifier, checkpoints ServiceStopCheckpoints) (LaunchAgentStatus, error) {
	if ctx == nil || ctx.Err() != nil || checkpoints.Intent == nil || checkpoints.Commit == nil {
		return LaunchAgentStatus{}, ErrInvalidModel
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	before, err := ObserveLaunchAgent(ctx, snapshot, platform, files, launchd, verifier)
	if err != nil {
		return before, err
	}
	if !before.Service.Loaded {
		return before, nil
	}
	if !before.Ready {
		return before, ErrServiceRepair
	}
	if err := checkpoints.Intent(before); err != nil {
		return before, err
	}
	check, err := ObserveLaunchAgent(ctx, snapshot, platform, files, launchd, verifier)
	if err != nil || !check.Ready || check != before {
		return before, ErrServiceConflict
	}
	if err := launchd.Bootout(ctx, check); err != nil {
		return before, ErrServiceOutcome
	}
	wait, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for {
		observed, err := ObserveLaunchAgent(wait, snapshot, platform, files, launchd, verifier)
		if err == nil && observed.File == before.File && observed.Service == (ServiceObservation{}) {
			if err := checkpoints.Commit(observed); err != nil {
				return observed, ErrServiceOutcome
			}
			return observed, nil
		}
		// The original process may stop accepting status requests before launchd
		// drops its PID. This permits only read-only waiting, never another signal.
		closingOriginal := errors.Is(err, ErrServiceConflict) && observed.Agent == before.Agent && observed.File == before.File && observed.Service == before.Service
		if err != nil && !closingOriginal || observed.File != before.File || (observed.Service.ProcessID != 0 && observed.Service.ProcessID != before.Service.ProcessID) {
			return observed, ErrServiceOutcome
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
