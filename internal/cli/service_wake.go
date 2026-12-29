package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	wakeMinimumDelay = 30 * time.Second
	wakeMaximumDelay = 10 * time.Minute
	wakeReadyTimeout = 5 * time.Second
	wakePollInterval = 50 * time.Millisecond
)

type dialFunc func(context.Context, string, string) (net.Conn, error)

// relayDialer starts a stopped managed relay when its port refuses connections.
// No HTTP bytes have been sent at that point, so dialing again cannot repeat a
// workbook operation. A relay that keeps failing is retried ever more rarely.
type relayDialer struct {
	dial dialFunc
	wake func(context.Context) (bool, error)
	now  func() time.Time

	mu    sync.Mutex
	next  time.Time
	delay time.Duration
}

func (dialer *relayDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	connection, err := dialer.dial(ctx, network, address)
	if err == nil || !connectionRefused(err) {
		return connection, err
	}
	dialer.mu.Lock()
	defer dialer.mu.Unlock()
	// Another request may have finished waking it while this one waited.
	if connection, err = dialer.dial(ctx, network, address); err == nil {
		return connection, nil
	}
	if dialer.now().Before(dialer.next) {
		return nil, err
	}
	dialer.delay = min(max(2*dialer.delay, wakeMinimumDelay), wakeMaximumDelay)
	dialer.next = dialer.now().Add(dialer.delay)
	if started, wakeErr := dialer.wake(ctx); wakeErr != nil || !started {
		return nil, err
	}
	connection, err = waitForRelay(ctx, dialer.dial, network, address)
	if err == nil {
		dialer.delay = 0
	}
	return connection, err
}

func waitForRelay(ctx context.Context, dial dialFunc, network, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, wakeReadyTimeout)
	defer cancel()
	for {
		connection, err := dial(ctx, network, address)
		if err == nil {
			return connection, nil
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(wakePollInterval):
		}
	}
}

// runEnsureService lets the Mac app start a stopped relay. With --update it also
// replaces a relay of another version or one that does not answer; with --restart
// it always replaces it. It takes no target: only the current user's own
// installation.
func runEnsureService(ctx context.Context, arguments []string, stderr io.Writer, deps dependencies) int {
	act := deps.wakeService
	update := len(arguments) == 1 && arguments[0] == "--update"
	restart := update || len(arguments) == 1 && arguments[0] == "--restart"
	if restart {
		act, arguments = nil, nil
		if deps.restartService != nil {
			act = func(ctx context.Context) (string, bool, error) { return deps.restartService(ctx, update) }
		}
	}
	if len(arguments) != 0 || act == nil {
		fmt.Fprintln(stderr, "Usage: excel-live-mcp ensure-service [--update|--restart]")
		return 2
	}
	listen, started, err := act(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "excel-live-mcp ensure-service: %v\n", err)
		return 1
	}
	if !started {
		return 0
	}
	connection, err := waitForRelay(ctx, (&net.Dialer{}).DialContext, "tcp", listen)
	if err != nil && restart && deps.wakeService != nil {
		// If macOS still refused the replaced binary, the next start succeeds, but
		// launchd holds it back for its 30-second throttle; do not wait here.
		_, _, _ = deps.wakeService(ctx)
	}
	if err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp ensure-service: the service did not become ready")
		return 1
	}
	_ = connection.Close()
	return 0
}
