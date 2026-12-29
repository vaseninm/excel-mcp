package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/relay"
)

func waitDraining(t *testing.T, registry *Registry) {
	t.Helper()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for {
		registry.mu.Lock()
		draining := registry.draining
		registry.mu.Unlock()
		if draining {
			return
		}
		select {
		case <-deadline.C:
			t.Fatal("drain did not close admission")
		case <-time.After(time.Millisecond):
		}
	}
}

func TestDrainCancelsQueuedButKeepsCompletionAndRecoveryAlive(t *testing.T) {
	registry, clock := newTestRegistry(t, 4)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindMutation, "running", "session-a", "delivery-a")
	req.Recovery = operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered)
	active, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.Next(context.Background(), "session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	queued, err := registry.Enqueue(request(clock, relay.KindMutation, "queued", "session-a", "delivery-b"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- registry.Drain(ctx) }()
	waitDraining(t, registry)
	if _, err := queued.Wait(ctx); !errors.Is(err, ErrClosed) {
		t.Fatal("queued work was not cancelled", err)
	}
	if _, err := registry.Enqueue(request(clock, relay.KindRead, "new", "session-a", "delivery-new")); !errors.Is(err, ErrClosed) {
		t.Fatal("admitted new work", err)
	}
	if err := registry.Register(workbook("new", "new")); !errors.Is(err, ErrClosed) {
		t.Fatal("admitted session", err)
	}
	if err := registry.Reconnect(workbook("session-a", "connection-b")); !errors.Is(err, ErrClosed) {
		t.Fatal("admitted read replay", err)
	}
	if _, err := registry.CleanupExpired(clock.Now().Add(time.Hour)); !errors.Is(err, ErrClosed) {
		t.Fatal("maintenance replayed during drain", err)
	}
	if err := registry.Acknowledge(req.Correlation); err != nil {
		t.Fatal("ACK rejected during drain", err)
	}
	if err := registry.RegisterRecoverySnapshot(req.Correlation, "connection-a", testRecoverySnapshot("snapshot-a", "restore-v1.payload.signature")); err != nil {
		t.Fatal("recovery write rejected during drain", err)
	}
	body := json.RawMessage(`{"done":true}`)
	if _, err := registry.Complete(req.Correlation, completion(relay.KindMutation, relay.ExecutionSucceeded, body), body); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := active.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if !registry.Sessions()[0].Connected {
		t.Fatal("SSE session disconnected before result receipt")
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	status, err := registry.OperationStatus(req.Correlation.OperationID)
	if err != nil || status.Record.Execution != relay.ExecutionSucceeded || status.Record.Recovery.SnapshotID != "snapshot-a" {
		t.Fatal("completion/recovery lost", status, err)
	}
}

func TestDrainTimeoutPersistsUnknownAndRestartNeverReplaysMutation(t *testing.T) {
	clock := &fakeClock{now: testDrainNow()}
	directory := filepath.Join(t.TempDir(), "operations")
	store, err := operations.Open(operations.Config{Directory: directory, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := NewRegistry(Config{OperationStore: store, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindMutation, "running", "session-a", "delivery-a")
	req.Recovery = operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered)
	if _, err := registry.Enqueue(req); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterRecoverySnapshot(req.Correlation, "connection-a", testRecoverySnapshot("snapshot-a", "restore-v1.payload.signature")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := registry.Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := operations.Open(operations.Config{Directory: directory, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	status, err := reopened.Status(req.Correlation.OperationID)
	if err != nil || status.Record.Execution != relay.ExecutionUnknown || status.Record.Recovery.SnapshotID != "snapshot-a" {
		t.Fatal("UNKNOWN/recovery lost", status, err)
	}
	after, err := NewRegistry(Config{OperationStore: reopened, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	if err := after.Register(workbook("session-a", "connection-b")); err != nil {
		t.Fatal(err)
	}
	req.Correlation.RequestID, req.Correlation.DeliveryID = "new-request", "new-delivery"
	if _, err := after.Enqueue(req); !errors.Is(err, ErrOperationKnown) || after.Sessions()[0].Queued != 0 {
		t.Fatal("mutation replayed after restart", err)
	}
}

func testDrainNow() time.Time { return time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC) }

func TestDrainKeepsBlockedNextUntilClose(t *testing.T) {
	registry, _ := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	if err := registry.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := registry.Next(ctx, "session-a", "connection-a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("SSE closed prematurely", err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-a"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}
