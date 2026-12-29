package cli

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
	"testing"
	"time"
)

func TestRelayDialerWakesStoppedServiceAndBacksOff(t *testing.T) {
	now := time.Unix(1000, 0)
	up, wakes := false, 0
	startWorks := true
	dialer := &relayDialer{
		now: func() time.Time { return now },
		dial: func(context.Context, string, string) (net.Conn, error) {
			if !up {
				return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
			}
			client, server := net.Pipe()
			_ = server.Close()
			return client, nil
		},
		wake: func(context.Context) (bool, error) { wakes++; up = startWorks; return startWorks, nil },
	}
	dial := func() error {
		connection, err := dialer.DialContext(context.Background(), "tcp", "fixture")
		if err == nil {
			_ = connection.Close()
		}
		return err
	}
	if err := dial(); err != nil || wakes != 1 {
		t.Fatal("stopped service was not woken", wakes, err)
	}
	if err := dial(); err != nil || wakes != 1 {
		t.Fatal("running service was woken again", wakes, err)
	}
	up, startWorks = false, false
	now = now.Add(time.Hour)
	for range 5 {
		if err := dial(); !errors.Is(err, syscall.ECONNREFUSED) {
			t.Fatal(err)
		}
	}
	if wakes != 2 {
		t.Fatal("failed start was not rate bounded", wakes)
	}
	now = now.Add(wakeMinimumDelay)
	_ = dial()
	now = now.Add(wakeMinimumDelay)
	_ = dial()
	if wakes != 3 {
		t.Fatal("repeated failure did not back off", wakes)
	}
}

func TestRelayDialerLeavesOtherFailuresAlone(t *testing.T) {
	dialer := &relayDialer{now: time.Now,
		dial: func(context.Context, string, string) (net.Conn, error) { return nil, context.DeadlineExceeded },
		wake: func(context.Context) (bool, error) { t.Fatal("woke on an unrelated failure"); return false, nil }}
	if _, err := dialer.DialContext(context.Background(), "tcp", "fixture"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestEnsureServiceWaitsForListenerAndRejectsArguments(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	deps := dependencies{wakeService: func(context.Context) (string, bool, error) { return listener.Addr().String(), true, nil }}
	if code := run(context.Background(), []string{"ensure-service"}, io.Discard, io.Discard, deps); code != 0 {
		t.Fatal(code)
	}
	if code := run(context.Background(), []string{"ensure-service", "--restart"}, io.Discard, io.Discard, deps); code != 2 {
		t.Fatal("restart without its capability must not fall back to a wake", code)
	}
	restarts, updates := 0, 0
	deps.restartService = func(_ context.Context, onlyIfNeeded bool) (string, bool, error) {
		restarts++
		if onlyIfNeeded {
			updates++
		}
		return listener.Addr().String(), true, nil
	}
	if code := run(context.Background(), []string{"ensure-service", "--restart"}, io.Discard, io.Discard, deps); code != 0 || restarts != 1 || updates != 0 {
		t.Fatal(code, restarts)
	}
	if code := run(context.Background(), []string{"ensure-service", "other"}, io.Discard, io.Discard, deps); code != 2 {
		t.Fatal(code)
	}
}

func TestEnsureServiceRequestsASecondStartAfterARefusedRestart(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close() // The restarted service never listens.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	wakes := 0
	deps := dependencies{
		restartService: func(context.Context, bool) (string, bool, error) { return address, true, nil },
		wakeService:    func(context.Context) (string, bool, error) { wakes++; return address, true, nil },
	}
	if code := run(ctx, []string{"ensure-service", "--restart"}, io.Discard, io.Discard, deps); code != 1 || wakes != 1 {
		t.Fatal(code, wakes)
	}
}
