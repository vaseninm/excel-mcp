//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"
)

type fakeWaker struct {
	fakeLaunchd
	kicks int
}

func (fake *fakeWaker) Kickstart(context.Context, LaunchAgent) error { fake.kicks++; return nil }

func TestWakeStartsOnlyTheOwnedRegisteredStoppedService(t *testing.T) {
	for name, test := range map[string]struct {
		service ServiceObservation
		kicks   int
	}{
		"killed":      {ServiceObservation{Loaded: true, LastExitStatus: -9}, 1},
		"running":     {ServiceObservation{Loaded: true, ProcessID: 777}, 0},
		"uninstalled": {ServiceObservation{}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			platform, snapshot, files, _, _, _ := installedAgent(t)
			waker := &fakeWaker{fakeLaunchd: fakeLaunchd{observation: test.service}}
			started, err := WakeStoppedLaunchAgent(context.Background(), snapshot, platform, files, waker)
			if err != nil || started != (test.kicks == 1) || waker.kicks != test.kicks || waker.bootstraps != 0 {
				t.Fatal("unexpected start", started, waker.kicks, waker.bootstraps, err)
			}
		})
	}
	t.Run("edited plist", func(t *testing.T) {
		platform, snapshot, files, file, _, _ := installedAgent(t)
		if err := os.WriteFile(file.Agent.Path, append(file.Data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		waker := &fakeWaker{fakeLaunchd: fakeLaunchd{observation: ServiceObservation{Loaded: true}}}
		if _, err := WakeStoppedLaunchAgent(context.Background(), snapshot, platform, files, waker); !errors.Is(err, ErrServiceConflict) || waker.kicks != 0 {
			t.Fatal("started a service it does not own", err)
		}
	})
}

// fakeRestarter replays one observation per Inspect call and records effects.
type fakeRestarter struct {
	seen  []ServiceObservation
	age   time.Duration
	calls []string
	// current lists the processes of this version; nil means it cannot be told.
	current map[int]bool
}

func (fake *fakeRestarter) Inspect(context.Context, LaunchAgent) (ServiceObservation, error) {
	current := fake.seen[0]
	if len(fake.seen) > 1 {
		fake.seen = fake.seen[1:]
	}
	return current, nil
}
func (fake *fakeRestarter) Kickstart(context.Context, LaunchAgent) error {
	fake.calls = append(fake.calls, "start")
	return nil
}
func (fake *fakeRestarter) Terminate(context.Context, LaunchAgent) error {
	fake.calls = append(fake.calls, "stop")
	return nil
}
func (fake *fakeRestarter) Reregister(context.Context, LaunchAgent) error {
	fake.calls = append(fake.calls, "register")
	return nil
}
func (fake *fakeRestarter) Current(processID int) (bool, error) {
	if fake.current == nil {
		return false, ErrServiceUnavailable
	}
	return fake.current[processID], nil
}
func (fake *fakeRestarter) Age(int) (time.Duration, error) { return fake.age, nil }

func TestRestartReplacesOnlyTheOwnedRegisteredService(t *testing.T) {
	old, stopped, woken := ServiceObservation{Loaded: true, ProcessID: 777}, ServiceObservation{Loaded: true}, ServiceObservation{Loaded: true, ProcessID: 778}
	outdated, latest := map[int]bool{778: true}, map[int]bool{777: true}
	for name, test := range map[string]struct {
		seen    []ServiceObservation
		age     time.Duration
		current map[int]bool
		force   bool
		silent  bool
		calls   []string
		started bool
		err     error
	}{
		"same version":          {seen: []ServiceObservation{old}, age: time.Hour, current: latest},
		"same but silent":       {seen: []ServiceObservation{old, old, stopped}, age: time.Hour, current: latest, silent: true, calls: []string{"stop", "register"}, started: true},
		"same, still starting":  {seen: []ServiceObservation{old}, age: time.Second, current: latest, silent: true},
		"same but asked":        {seen: []ServiceObservation{old, stopped}, age: time.Second, current: latest, force: true, calls: []string{"stop", "register"}, started: true},
		"other version":         {seen: []ServiceObservation{old, old, stopped}, age: time.Hour, current: outdated, calls: []string{"stop", "register"}, started: true},
		"other, just started":   {seen: []ServiceObservation{old, stopped}, age: time.Second, current: outdated, calls: []string{"stop", "register"}, started: true},
		"unknown version":       {seen: []ServiceObservation{old, stopped}, age: time.Hour, calls: []string{"stop", "register"}, started: true},
		"unknown, just started": {seen: []ServiceObservation{old}, age: 20 * time.Second},
		"woken by a client":     {seen: []ServiceObservation{old, old, woken}, age: time.Hour, current: outdated, calls: []string{"stop"}, started: true},
		"woken but refused":     {seen: []ServiceObservation{old, old, {Loaded: true, ProcessID: 779}, stopped}, age: time.Hour, current: outdated, calls: []string{"stop", "register"}, started: true},
		"stopped":               {seen: []ServiceObservation{stopped}, calls: []string{"register"}, started: true},
		"uninstalled":           {seen: []ServiceObservation{{}}},
		"removed while closing": {seen: []ServiceObservation{old, {}}, age: time.Hour, calls: []string{"stop"}, err: ErrServiceConflict},
		"does not stop":         {seen: []ServiceObservation{old}, age: time.Hour, calls: []string{"stop"}, err: ErrServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			platform, snapshot, files, _, _, _ := installedAgent(t)
			fake := &fakeRestarter{seen: test.seen, age: test.age, current: test.current}
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			healthy := func(context.Context) bool { return !test.silent }
			if test.force {
				healthy = nil
			}
			started, err := RestartLaunchAgent(ctx, snapshot, platform, files, fake, healthy)
			if started != test.started || !errors.Is(err, test.err) || !reflect.DeepEqual(fake.calls, test.calls) {
				t.Fatal("unexpected restart", started, fake.calls, err)
			}
		})
	}
	t.Run("edited plist", func(t *testing.T) {
		platform, snapshot, files, file, _, _ := installedAgent(t)
		if err := os.WriteFile(file.Agent.Path, append(file.Data, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		fake := &fakeRestarter{seen: []ServiceObservation{old}, age: time.Hour}
		if _, err := RestartLaunchAgent(context.Background(), snapshot, platform, files, fake, nil); !errors.Is(err, ErrServiceConflict) || fake.calls != nil {
			t.Fatal("restarted a service it does not own", err)
		}
	})
}
