//go:build darwin || linux

package setup

import (
	"errors"
	"testing"
	"time"
)

func TestPrivateStateWaitsForABriefHolderButStillReportsALongOne(t *testing.T) {
	environment, _, _, _, _, _, _ := setupPairFixture(t)
	holder, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if state, err := OpenPrivateState(environment.Platform, nil, false); !errors.Is(err, ErrStateLocked) {
		_ = state.Close()
		t.Fatal("two owners of one installation", err)
	}
	if waited := time.Since(started); waited > 10*stateLockWait {
		t.Fatal("wait is not bounded", waited)
	}
	released := make(chan error, 1)
	go func() { time.Sleep(stateLockWait / 5); released <- holder.Close() }()
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal("a brief status read was reported as a problem", err)
	}
	if err := errors.Join(<-released, state.Close()); err != nil {
		t.Fatal(err)
	}
}
