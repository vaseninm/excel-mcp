//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"time"
)

type serviceRestartPreview struct {
	Version        int       `json:"version"`
	Scope          string    `json:"scope"`
	PlanID         string    `json:"plan_id"`
	InstallationID string    `json:"installation_id"`
	Generation     uint64    `json:"generation"`
	Origin         string    `json:"origin"`
	CreatedAt      time.Time `json:"created_at"`
	ExpiresAt      time.Time `json:"expires_at"`
}

// The JSON preview cannot recreate this capability. Actual effects retain the
// existing service journal, fresh owner HTTPS/PID and unchanged plist checks.
func prepareServiceRestart(ctx context.Context, env DiscoveryEnvironment, boundary maintenanceBoundary) (serviceRestartPreview, string, func(context.Context, SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error), error) {
	var preview serviceRestartPreview
	if ctx == nil || ctx.Err() != nil || env.Clock == nil {
		return preview, "", nil, ErrSetupApproval
	}
	state, err := OpenPrivateState(env.Platform, env.StateBackend, false)
	if err != nil {
		return preview, "", nil, err
	}
	snapshot, err := state.Load()
	closeErr := state.Close()
	if err != nil || closeErr != nil {
		return preview, "", nil, ErrStateConflict
	}
	journal, err := NewPrivateServiceEffectJournal(env.Platform, env.StateBackend, snapshot)
	if err != nil {
		return preview, "", nil, err
	}
	beforeJournal, err := journal.Load()
	if err != nil {
		return preview, "", nil, err
	}
	files, err := NewLocalLaunchAgentFiles(snapshot.Runtime, env.Platform)
	if err != nil {
		return preview, "", nil, err
	}
	var adapter LaunchdStopAdapter
	if boundary.resource.launchd != nil {
		adapter, _ = boundary.resource.launchd.(LaunchdStopAdapter)
	} else if boundary.service != nil {
		adapter, err = boundary.service(env.Platform, snapshot)
	} else {
		adapter, err = NewLocalLaunchd(snapshot.Runtime, env.Platform)
	}
	if err != nil || adapter == nil {
		return preview, "", nil, ErrServiceUnavailable
	}
	verifier := boundary.resource.verifier
	if verifier == nil && boundary.verifier != nil {
		verifier = boundary.verifier(env.Platform)
	}
	if verifier == nil {
		verifier = LocalRelayIdentityVerifier{Platform: env.Platform, Backend: env.StateBackend}
	}
	status, err := ObserveLaunchAgent(ctx, snapshot, env.Platform, files, adapter, verifier)
	if err != nil || !status.Ready {
		return preview, "", nil, ErrServiceConflict
	}
	id, err := NewIdentity(env.Random)
	if err != nil {
		return preview, "", nil, err
	}
	stopID, err := NewIdentity(env.Random)
	if err != nil {
		return preview, "", nil, err
	}
	startID, err := NewIdentity(env.Random)
	if err != nil {
		return preview, "", nil, err
	}
	stopID = strings.Replace(stopID, "install-v1.", "effect-v1.", 1)
	startID = strings.Replace(startID, "install-v1.", "effect-v1.", 1)
	created := env.Clock()
	if ctx.Err() != nil || !timestamp(created) {
		return preview, "", nil, ErrSetupApproval
	}
	preview = serviceRestartPreview{Version: ModelVersion, Scope: "owned-service-restart-only", PlanID: id, InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation, Origin: snapshot.Runtime.Origin, CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}
	raw, _ := json.Marshal(preview)
	digest := contentDigest(raw)
	apply := func(ctx context.Context, choice SetupResourceRepairChoice) (bool, SetupResourceRepairOutcome, error) {
		outcome := SetupResourceRepairOutcome{}
		if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.Kind != "service-restart" || choice.PlanID != preview.PlanID || choice.PreviewSHA256 != digest {
			return false, outcome, ErrSetupApproval
		}
		if choice.Action == "cancel" {
			return true, outcome, nil
		}
		last := created
		clock := func() time.Time {
			now := env.Clock()
			if !timestamp(now) || now.Before(last) || !now.Before(preview.ExpiresAt) || ctx.Err() != nil {
				return time.Time{}
			}
			last = now
			return now
		}
		if !timestamp(clock()) {
			return false, outcome, ErrSetupApproval
		}
		current, err := journal.Load()
		if err != nil || !reflect.DeepEqual(current, beforeJournal) {
			return false, outcome, ErrStateConflict
		}
		fresh, err := ObserveLaunchAgent(ctx, snapshot, env.Platform, files, adapter, verifier)
		if err != nil || fresh != status || !timestamp(clock()) {
			return false, outcome, ErrServiceConflict
		}
		bounded, cancel := context.WithTimeout(ctx, preview.ExpiresAt.Sub(last))
		defer cancel()
		result, err := RestartJournalledLaunchAgent(bounded, snapshot, env.Platform, files, adapter, verifier, journal, stopID, startID, clock)
		outcome.ServiceReady = result.Start.Status.Ready
		outcome.ServiceCommitted = err == nil && result.Start.Status.Ready
		outcome.EffectPending = err != nil
		return false, outcome, err
	}
	return preview, digest, apply, nil
}
