//go:build darwin

package setup

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

// Only parses fixture XML through Apple's property-list parser. Never invokes
// launchctl or registers a job in the developer's real bootstrap domain.
func TestLaunchAgentPlistPassesNativeAppleParser(t *testing.T) {
	platform := statePlatform(t)
	config := stateRuntime(platform)
	agent, err := ManagedLaunchAgent(config, platform)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := LaunchAgentPlist(agent)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "/usr/bin/plutil", "-lint", "-")
	command.Stdin = bytes.NewReader(raw)
	if err := command.Run(); err != nil {
		t.Fatal("Apple plist parser rejected generated fixture", err)
	}
}

func TestLocalLaunchdRejectsUnselectedAndDestructiveCommandsBeforeExecution(t *testing.T) {
	platform := statePlatform(t)
	config := stateRuntime(platform)
	adapter, err := NewLocalLaunchd(config, platform)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"bootout", adapter.agent.Target()}, {"kickstart", "-k", adapter.agent.Target()}, {"enable", adapter.agent.Target()}, {"bootstrap", "system", adapter.agent.Path}, {"bootstrap", adapter.agent.Domain, "/tmp/foreign.plist"}, {"list", adapter.agent.Label}} {
		if _, err := adapter.command(context.Background(), args...); !errors.Is(err, ErrInvalidModel) {
			t.Fatal("unselected command reached execution", err)
		}
	}
	foreign := adapter.agent
	foreign.Path = "/tmp/foreign.plist"
	if err := adapter.Bootstrap(context.Background(), foreign); !errors.Is(err, ErrInvalidModel) {
		t.Fatal("foreign bootstrap accepted", err)
	}
	for _, status := range []LaunchAgentStatus{
		{Agent: foreign, Ready: true, Service: ServiceObservation{Loaded: true, ProcessID: 777}},
		{Agent: adapter.agent, Service: ServiceObservation{Loaded: true, ProcessID: 777}},
		{Agent: adapter.agent, Ready: true, Service: ServiceObservation{Loaded: true}},
		{Agent: adapter.agent, Ready: true, Service: ServiceObservation{Loaded: true, ProcessID: 777}},
	} {
		if err := adapter.Bootout(context.Background(), status); !errors.Is(err, ErrServiceConflict) {
			t.Fatal("unverified stop reached launchctl", err)
		}
	}
}
