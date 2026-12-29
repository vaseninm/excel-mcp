package setup

import (
	"context"
	"path"
	"reflect"
	"time"
)

// Internal read-only observer, never supplied by IPC. The public request is
// only an opt-in boolean; executable/config/argv come from protected state.
type DiagnosticStdioObserver interface {
	ObserveManagedCommand(context.Context, RuntimeConfig, Platform, Client) (Check, error)
}

type localDiagnosticStdio struct{}

func (localDiagnosticStdio) ObserveManagedCommand(ctx context.Context, runtime RuntimeConfig, platform Platform, client Client) (Check, error) {
	managed, err := LoadManagedRuntime(path.Join(runtime.StateDir, runtimeFile), platform, LocalStateBackend{}, RuntimeMCP)
	if err != nil || !reflect.DeepEqual(managed.Config, runtime) {
		return Check{}, ErrDiagnostic
	}
	return ProbeManagedStdio(ctx, path.Join(runtime.StateDir, runtimeFile), platform, client)
}

func diagnoseManagedCommands(ctx context.Context, env DiscoveryEnvironment, discovery Discovery, report Report) (Report, error) {
	if ctx == nil || ctx.Err() != nil || report.Validate() != nil {
		return Report{}, ErrDiagnostic
	}
	clock := env.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	observer := env.Diagnostics.Stdio
	if observer == nil {
		observer = localDiagnosticStdio{}
	}
	ctx, cancel := context.WithTimeout(ctx, stdioProbeTimeout)
	defer cancel()
	probed := false
	for _, client := range discovery.Clients {
		for _, check := range report.Checks {
			if check.Component == "client-command" && check.Client == client.Client {
				return Report{}, ErrInvalidModel
			}
		}
		if discovery.snapshot == nil || discovery.PrivateIssue != "" || !discovery.App.Present || discovery.App.Issue != "" || discovery.App.Path != discovery.snapshot.Runtime.AppBundle || !client.Application.Present || client.Application.Issue != "" || client.Issue != "" {
			check := Check{Component: "client-command", Client: client.Client, State: StateNotTested, Evidence: EvidenceNone, NextAction: "none", Code: "CHECK_UNAVAILABLE"}
			if discovery.PrivateIssue != "" {
				check.Code = discovery.privateCode
				if check.Code == "" {
					check.Code = "STATE_UNAVAILABLE"
				}
			}
			report.Checks = append(report.Checks, check)
			continue
		}
		if ctx.Err() != nil {
			return Report{}, ErrDiagnostic
		}
		// Sequential reads avoid competing for the installation lock. All
		// clients share one eight-second deadline, not a refreshed per-client TTL.
		probed = true
		check, err := observer.ObserveManagedCommand(ctx, discovery.snapshot.Runtime, env.Platform, client.Client)
		if err != nil || check.Validate() != nil || check.Component != "client-command" || check.Client != client.Client || check.State != StateVerified || check.Evidence != EvidenceStdioProbe {
			check = Check{Component: "client-command", Client: client.Client, State: StateFailed, Evidence: EvidenceNone, NextAction: "repair", Code: "CHECK_FAILED"}
		}
		report.Checks = append(report.Checks, check)
	}
	if ctx.Err() != nil {
		return Report{}, ErrDiagnostic
	} // Never publish cancellation/timeouts as success.
	if probed {
		state, err := OpenPrivateState(env.Platform, env.StateBackend, false)
		if err != nil {
			return Report{}, ErrDiagnostic
		}
		current, err := state.Load()
		closeErr := state.Close()
		if err != nil || closeErr != nil || !reflect.DeepEqual(current, *discovery.snapshot) {
			return Report{}, ErrDiagnostic
		}
	}
	report.GeneratedAt = clock()
	if report.Validate() != nil {
		return Report{}, ErrDiagnostic
	}
	return report, nil
}
