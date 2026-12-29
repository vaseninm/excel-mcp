package setup

import (
	"context"
	"time"
)

func StopJournalledLaunchAgent(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd LaunchdStopAdapter, verifier RelayIdentityVerifier, journal ServiceEffectJournalAccess, id string, clock func() time.Time) (JournalledServicePublication, error) {
	var result JournalledServicePublication
	if ctx == nil || ctx.Err() != nil || files == nil || launchd == nil || verifier == nil {
		return result, ErrInvalidModel
	}
	operation, err := newServiceOperation(snapshot, platform, journal, id, clock, &result)
	if err != nil {
		return result, err
	}
	result.Status, err = StopLaunchAgent(ctx, snapshot, platform, files, launchd, verifier, ServiceStopCheckpoints{
		Intent: func(before LaunchAgentStatus) error {
			if before.Agent != operation.agent || !before.Ready {
				return ErrServiceConflict
			}
			return operation.begin(ServiceEffect{Action: ServiceStop, BeforeFile: &before.File, BeforeService: &before.Service})
		},
		Commit: func(after LaunchAgentStatus) error {
			if after.Agent != operation.agent || after.Ready || after.Service != (ServiceObservation{}) {
				return ErrServiceConflict
			}
			proof := ServiceProof{File: after.File, Service: after.Service}
			return operation.advance(func(effect *ServiceEffect) { effect.AfterService, effect.Phase = &proof, EffectCommitted })
		},
	})
	return result, err
}

type JournalledServiceRestart struct {
	Stop  JournalledServicePublication
	Start JournalledServicePublication
}

// Explicit restart is two separate durable effects, never replayed as a batch.
// A lost stop receipt blocks bootstrap until read-only reconciliation and a new
// explicit invocation. Preflight both fresh IDs/capacity before stopping a job.
func RestartJournalledLaunchAgent(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd LaunchdStopAdapter, verifier RelayIdentityVerifier, journal ServiceEffectJournalAccess, stopID, startID string, clock func() time.Time) (JournalledServiceRestart, error) {
	var result JournalledServiceRestart
	if ctx == nil || ctx.Err() != nil || files == nil || launchd == nil || verifier == nil || !effectIdentity(startID) || stopID == startID {
		return result, ErrInvalidModel
	}
	operation, err := newServiceOperation(snapshot, platform, journal, stopID, clock, &result.Stop)
	if err != nil {
		return result, err
	}
	if previous := operation.result.Journal; previous != nil {
		if previous.Journal.effectCount()+2 > MaxFileEffects {
			return result, ErrInvalidModel
		}
		ids := uninstallJournalIDs(previous.Journal)
		if ids[stopID] || ids[startID] {
			return result, ErrStateConflict
		}
	}
	result.Stop, err = StopJournalledLaunchAgent(ctx, snapshot, platform, files, launchd, verifier, journal, stopID, clock)
	if err != nil {
		return result, err
	}
	result.Start, err = StartJournalledLaunchAgent(ctx, snapshot, platform, files, launchd, verifier, journal, startID, clock)
	return result, err
}
