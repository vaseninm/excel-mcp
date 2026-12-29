//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

type diagnosticStdioFixture struct {
	observe func(context.Context, RuntimeConfig, Platform, Client) (Check, error)
	calls   []Client
}

func (f *diagnosticStdioFixture) ObserveManagedCommand(ctx context.Context, runtime RuntimeConfig, platform Platform, client Client) (Check, error) {
	f.calls = append(f.calls, client)
	return f.observe(ctx, runtime, platform, client)
}

func TestSetupStatusManagedCommandProbeUsesActualBoundedChildAndPreservesClientEvidence(t *testing.T) {
	env, request, _ := discoveryFixture(t)
	state, err := OpenPrivateState(env.Platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := state.InitializeJournalled(stateRuntime(env.Platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	if state.Close() != nil {
		t.Fatal("close")
	}
	env.Clock = func() time.Time { return time.Now().UTC() }
	observer := &diagnosticStdioFixture{observe: func(ctx context.Context, runtime RuntimeConfig, platform Platform, client Client) (Check, error) {
		if runtime != snapshot.Runtime || platform != env.Platform {
			t.Fatal("probe used untrusted runtime")
		}
		return probeStdioCommand(ctx, testProbeCommand(t, "healthy"), client, 3*time.Second)
	}}
	env.Diagnostics.Stdio = observer
	response, err := RunSetupRead(context.Background(), "status", env, SetupReadRequest{Version: 1, Discovery: request, ProbeCommand: true}, nil)
	if err != nil || response.Report == nil || response.Report.Validate() != nil || len(observer.calls) != 3 {
		t.Fatal("public command diagnostics failed", err)
	}
	for _, client := range request.Clients {
		if check := diagnosticCheck(t, *response.Report, "client-command", client); check.State != StateVerified || check.Evidence != EvidenceStdioProbe {
			t.Fatal("probe not separately verified", check)
		}
		if check := diagnosticCheck(t, *response.Report, "client-connection", client); check.State == StateVerified || check.Evidence != EvidenceNone {
			t.Fatal("probe became a real client", check)
		}
	}
	var output bytes.Buffer
	if WriteSetupReadResponse(&output, response) != nil || strings.Contains(output.String(), "DO-NOT-ECHO") {
		t.Fatal("unsafe report")
	}
	reopened, err := OpenPrivateState(env.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	current, err := reopened.Load()
	_ = reopened.Close()
	if err != nil || !reflect.DeepEqual(current, snapshot) {
		t.Fatal("probe changed installation")
	}
	observer.calls = nil
	if _, err := RunSetupRead(context.Background(), "status", env, SetupReadRequest{Version: 1, Discovery: request}, nil); err != nil || len(observer.calls) != 0 {
		t.Fatal("legacy status acquired opt-in effects")
	}
}

func TestSetupStatusManagedProbeUnavailableFailureCancellationAndStateChange(t *testing.T) {
	for _, mode := range []string{"missing", "private-review", "failure", "wrong-component", "cancel", "state-change"} {
		t.Run(mode, func(t *testing.T) {
			platform := statePlatform(t)
			state, err := OpenPrivateState(platform, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			before, err := state.InitializeJournalled(stateRuntime(platform), testNow())
			if err != nil {
				t.Fatal(err)
			}
			if state.Close() != nil {
				t.Fatal("close")
			}
			d := Discovery{snapshot: &before, App: PackageDiscovery{Path: before.Runtime.AppBundle, Present: true}, Clients: []ClientDiscovery{{Client: ClientCodex, Application: PackageDiscovery{Path: "/Applications/Codex.app", Present: mode != "missing"}}}}
			if mode == "private-review" {
				d.PrivateIssue = "reconcile-effects"
			}
			report, err := DiscoveryStatus(d, testNow())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			observer := &diagnosticStdioFixture{observe: func(_ context.Context, _ RuntimeConfig, _ Platform, client Client) (Check, error) {
				if mode == "failure" {
					return Check{}, errors.New("DO-NOT-ECHO")
				}
				if mode == "cancel" {
					cancel()
				}
				if mode == "state-change" {
					opened, err := OpenPrivateState(platform, nil, false)
					if err != nil {
						t.Fatal(err)
					}
					runtime, installation := nextPrivatePair(t, before, testNow().Add(time.Second))
					_, err = opened.PublishJournalled(before, runtime, installation, testNow().Add(time.Second))
					_ = opened.Close()
					if err != nil {
						t.Fatal(err)
					}
				}
				now := testNow()
				component := "client-command"
				if mode == "wrong-component" {
					component = "client-connection"
				}
				return Check{Component: component, Client: client, State: StateVerified, Evidence: EvidenceStdioProbe, ObservedAt: &now, NextAction: "none"}, nil
			}}
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: testNow}, Diagnostics: DiagnosticObservers{Stdio: observer}}
			result, err := diagnoseManagedCommands(ctx, env, d, report)
			if mode == "cancel" || mode == "state-change" {
				if err == nil {
					t.Fatal("stale/cancelled evidence published")
				}
				return
			}
			if err != nil || result.Validate() != nil {
				t.Fatal(err)
			}
			check := diagnosticCheck(t, result, "client-command", ClientCodex)
			if check.Evidence != EvidenceNone || check.State == StateVerified || (mode == "missing" || mode == "private-review") && len(observer.calls) != 0 {
				t.Fatal("unavailable/failure fabricated success", check)
			}
			if mode == "private-review" && (check.State != StateNotTested || check.NextAction != "none" || check.Code != "STATE_UNAVAILABLE") {
				t.Fatal("private review suggested a new install")
			}
		})
	}
	if _, err := ReadSetupReadRequest(strings.NewReader(`{"version":1,"discovery":{"clients":[]},"probe_managed_command":1}`)); err == nil {
		t.Fatal("numeric opt-in")
	}
	if _, err := RunSetupRead(context.Background(), "plan", DiscoveryEnvironment{}, SetupReadRequest{Version: 1, ProbeCommand: true}, nil); err == nil {
		t.Fatal("probe permitted in plan")
	}
}
