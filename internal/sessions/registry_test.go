package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/relay"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func testRecoverySnapshot(snapshotID, token string) relay.RecoverySnapshotBinding {
	return relay.RecoverySnapshotBinding{
		OperationKind: "set_range", SnapshotID: snapshotID,
		SnapshotDigest:  "1111111111111111111111111111111111111111111111111111111111111111",
		FootprintDigest: "2222222222222222222222222222222222222222222222222222222222222222",
		RestoreToken:    token,
	}
}

func testRecoveryBaseline(snapshotID, digest string) relay.RecoveryBaselineBinding {
	snapshot := testRecoverySnapshot(snapshotID, "unused")
	return relay.RecoveryBaselineBinding{
		OperationKind: snapshot.OperationKind, SnapshotID: snapshotID,
		SnapshotDigest: snapshot.SnapshotDigest, FootprintDigest: snapshot.FootprintDigest,
		BaselineDigest: digest, BaselineAttestation: "baseline-v1.payload.signature",
	}
}

func testBaselineClaims(sourceOperationID, snapshotID, digest string) relay.BaselineAttestationClaims {
	binding := testRecoveryBaseline(snapshotID, digest)
	return relay.BaselineAttestationClaims{
		SessionID: "session-a", SourceOperationID: sourceOperationID, OperationKind: binding.OperationKind,
		SnapshotID: snapshotID, SnapshotDigest: binding.SnapshotDigest, FootprintDigest: binding.FootprintDigest,
		BaselineDigest: digest,
	}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(duration time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(duration)
	c.mu.Unlock()
}

type deliverySequence struct{ next atomic.Int64 }

func (s *deliverySequence) New() (relay.DeliveryID, error) {
	return relay.DeliveryID(fmt.Sprintf("replay-%d", s.next.Add(1))), nil
}

func newTestRegistry(t *testing.T, capacity int) (*Registry, *fakeClock) {
	t.Helper()
	clock := &fakeClock{now: time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)}
	sequence := &deliverySequence{}
	operationStore, err := operations.Open(operations.Config{Directory: filepath.Join(t.TempDir(), "operations"), Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := NewRegistry(Config{
		QueueCapacity:  capacity,
		ReconnectGrace: 20 * time.Second,
		AckReplayGrace: 5 * time.Second,
		Now:            clock.Now,
		NewDeliveryID:  sequence.New,
		OperationStore: operationStore,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	return registry, clock
}

func workbook(id, connection string) Workbook {
	return Workbook{ID: relay.SessionID(id), ConnectionID: ConnectionID(connection), Name: "Same Name.xlsx", ActiveSheet: "Sheet1"}
}

func request(clock *fakeClock, kind relay.RequestKind, requestID, sessionID, deliveryID string) Request {
	correlation := relay.Correlation{
		RequestID:  relay.RequestID(requestID),
		SessionID:  relay.SessionID(sessionID),
		Nonce:      relay.Nonce("nonce-" + requestID),
		DeliveryID: relay.DeliveryID(deliveryID),
	}
	if kind == relay.KindMutation {
		correlation.OperationID = relay.OperationID("operation-" + requestID)
	}
	return Request{
		Correlation: correlation,
		Kind:        kind,
		Payload:     []byte(`{"request":"` + requestID + `"}`),
		Tool:        "set_range",
		Arguments:   []byte(`{"operation_id":"operation-` + requestID + `"}`),
		Deadline:    clock.Now().Add(time.Minute),
	}
}

func completion(kind relay.RequestKind, execution relay.ExecutionState, payload []byte) relay.Completion {
	outcome := relay.MutationNotApplicable
	if kind == relay.KindMutation {
		switch execution {
		case relay.ExecutionSucceeded:
			outcome = relay.MutationApplied
		case relay.ExecutionFailed:
			outcome = relay.MutationUnknown
		}
	}
	return relay.Completion{Execution: execution, Outcome: outcome, PayloadDigest: PayloadDigest(payload)}
}

func TestExplicitTargetsAndBoundedPerSessionQueues(t *testing.T) {
	registry, clock := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(workbook("session-b", "connection-b")); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Enqueue(request(clock, relay.KindRead, "request-a", "session-a", "delivery-a")); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Enqueue(request(clock, relay.KindRead, "request-b", "session-b", "delivery-b")); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Enqueue(request(clock, relay.KindRead, "request-overflow", "session-a", "delivery-overflow")); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("overflow error = %v, want queue full", err)
	}

	deliveryB, err := registry.Next(context.Background(), "session-b", "connection-b")
	if err != nil {
		t.Fatal(err)
	}
	if deliveryB.Snapshot.Correlation.RequestID != "request-b" {
		t.Fatalf("session B received %q", deliveryB.Snapshot.Correlation.RequestID)
	}
	deliveryA, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	if deliveryA.Snapshot.Correlation.RequestID != "request-a" {
		t.Fatalf("session A received %q", deliveryA.Snapshot.Correlation.RequestID)
	}
	if _, err := registry.Next(cancelledContext(), "session-a", "connection-b"); !errors.Is(err, ErrSessionDisconnected) {
		t.Fatalf("wrong connection error = %v, want disconnected", err)
	}
}

func TestQueuedCancellationAtomicallyRemovesRequest(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	handle, err := registry.Enqueue(request(clock, relay.KindMutation, "request-a", "session-a", "delivery-a"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := handle.Wait(cancelledContext())
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("wait error = %v, want canceled", err)
	}
	if result.Snapshot.Transport != relay.TransportCancelled || result.Snapshot.Execution != relay.ExecutionNotStarted || result.Snapshot.Outcome != relay.MutationNotApplied {
		t.Fatalf("cancelled snapshot = %+v", result.Snapshot)
	}
	if _, err := registry.Snapshot("request-a"); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("snapshot error = %v, want request not found", err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("queued after cancellation = %d, want 0", got)
	}
}

func TestPostDispatchCancellationLeavesUnknownMutationTombstone(t *testing.T) {
	registry, clock := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindMutation, "request-a", "session-a", "delivery-a")
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	result, err := handle.Wait(cancelledContext())
	if !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("wait error = %v, want outcome unknown", err)
	}
	if result.Snapshot.Execution != relay.ExecutionUnknown || result.Snapshot.Outcome != relay.MutationUnknown {
		t.Fatalf("post-dispatch snapshot = %+v", result.Snapshot)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("mutation queued for redelivery: %d", got)
	}

	payload := []byte(`{"ok":true}`)
	disposition, err := registry.Complete(req.Correlation, completion(relay.KindMutation, relay.ExecutionSucceeded, payload), payload)
	if err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("late completion = (%v, %v)", disposition, err)
	}
	if disposition, err := registry.Complete(req.Correlation, completion(relay.KindMutation, relay.ExecutionSucceeded, payload), payload); err != nil || disposition != relay.CompletionDuplicate {
		t.Fatalf("duplicate completion = (%v, %v)", disposition, err)
	}
	different := []byte(`{"ok":false}`)
	wrongDigest := completion(relay.KindMutation, relay.ExecutionSucceeded, payload)
	if _, err := registry.Complete(req.Correlation, wrongDigest, different); !errors.Is(err, relay.ErrInvalidCompletion) {
		t.Fatalf("digest/body mismatch error = %v", err)
	}

	clock.Advance(2 * time.Minute)
	if cleaned, err := registry.CleanupExpired(clock.Now()); err != nil || cleaned != 1 {
		t.Fatalf("first cleanup = (%d, %v), want (1, nil)", cleaned, err)
	}
	if cleaned, err := registry.CleanupExpired(clock.Now()); err != nil || cleaned != 0 {
		t.Fatalf("second cleanup = (%d, %v), want (0, nil)", cleaned, err)
	}
	if _, err := registry.Enqueue(req); !errors.Is(err, ErrRequestExists) {
		t.Fatalf("terminal mutation tombstone reuse error = %v, want exists", err)
	}
}

func TestRecoverySnapshotRegistrationBindsCurrentDispatchAndPersistsPendingState(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindMutation, "request-a", "session-a", "delivery-a")
	req.Recovery = operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered)
	if _, err := registry.Enqueue(req); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterRecoverySnapshot(req.Correlation, "connection-a", testRecoverySnapshot("snapshot-before-dispatch", "restore-v1.payload.signature")); !errors.Is(err, relay.ErrCorrelationMismatch) {
		t.Fatalf("queued registration error = %v, want correlation mismatch", err)
	}
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	correlation := delivery.Snapshot.Correlation
	if err := registry.RegisterRecoverySnapshot(correlation, "connection-a", testRecoverySnapshot("snapshot-1", "restore-v1.payload.signature")); err != nil {
		t.Fatal(err)
	}
	// The exact HTTP retry is idempotent.
	if err := registry.RegisterRecoverySnapshot(correlation, "connection-a", testRecoverySnapshot("snapshot-1", "restore-v1.payload.signature")); err != nil {
		t.Fatalf("idempotent registration: %v", err)
	}
	status, err := registry.OperationStatus(correlation.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Recovery.State != "pending" || status.Record.Recovery.SnapshotID != "snapshot-1" || status.Record.Recovery.RestoreToken != "restore-v1.payload.signature" || status.Record.Recovery.Reason != operations.RecoveryReasonBaselinePending {
		t.Fatalf("durable recovery = %+v", status.Record.Recovery)
	}
	if err := registry.RegisterRecoverySnapshot(correlation, "connection-b", testRecoverySnapshot("snapshot-1", "restore-v1.payload.signature")); !errors.Is(err, ErrSessionDisconnected) {
		t.Fatalf("wrong connection error = %v, want disconnected", err)
	}
	stale := correlation
	stale.DeliveryID = "stale-delivery"
	if err := registry.RegisterRecoverySnapshot(stale, "connection-a", testRecoverySnapshot("snapshot-1", "restore-v1.payload.signature")); !errors.Is(err, relay.ErrCorrelationMismatch) {
		t.Fatalf("stale correlation error = %v, want mismatch", err)
	}
	if err := registry.RegisterRecoverySnapshot(correlation, "connection-a", testRecoverySnapshot("snapshot-2", "restore-v1.other.signature")); !errors.Is(err, relay.ErrCorrelationMismatch) {
		t.Fatalf("replacement registration error = %v, want mismatch", err)
	}
	if err := registry.RegisterRecoveryBaseline(correlation, "connection-b", testRecoveryBaseline("snapshot-1", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")); !errors.Is(err, ErrSessionDisconnected) {
		t.Fatalf("wrong-connection baseline error = %v, want disconnected", err)
	}
	if err := registry.RegisterRecoveryBaseline(stale, "connection-a", testRecoveryBaseline("snapshot-1", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")); !errors.Is(err, relay.ErrCorrelationMismatch) {
		t.Fatalf("stale baseline error = %v, want mismatch", err)
	}
	baselineDigest := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := registry.RegisterRecoveryBaseline(correlation, "connection-a", testRecoveryBaseline("snapshot-1", baselineDigest)); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterRecoveryBaseline(correlation, "connection-a", testRecoveryBaseline("snapshot-1", baselineDigest)); err != nil {
		t.Fatalf("idempotent baseline registration: %v", err)
	}
	if err := registry.RegisterRecoveryBaseline(correlation, "connection-a", testRecoveryBaseline("snapshot-1", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")); !errors.Is(err, operations.ErrOperationConflict) {
		t.Fatalf("conflicting baseline registration = %v", err)
	}
	status, err = registry.OperationStatus(correlation.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	wantReady := operations.Recovery{State: "ready", SnapshotID: "snapshot-1", RestoreToken: "restore-v1.payload.signature"}
	if status.Record.Recovery != wantReady || status.Record.BaselineDigest != baselineDigest {
		t.Fatalf("durable ready recovery = %+v", status.Record)
	}
}

func TestRecoveryBaselineCannotBeCapturedAfterSourceCompletesAndNextMutationStarts(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	source := request(clock, relay.KindMutation, "request-source-late-baseline", "session-a", "delivery-source")
	source.Recovery = operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered)
	if _, err := registry.Enqueue(source); err != nil {
		t.Fatal(err)
	}
	sourceDelivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	const token = "restore-v1.payload.signature"
	if err := registry.RegisterRecoverySnapshot(sourceDelivery.Snapshot.Correlation, "connection-a", testRecoverySnapshot("snapshot-1", token)); err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"code":"OFFICEJS_ERROR","message":"baseline capture failed"}`)
	blocked := operations.Recovery{
		State:        "blocked",
		SnapshotID:   "snapshot-1",
		RestoreToken: token,
		Reason:       operations.RecoveryReasonBaselineUnverified,
	}
	if _, err := registry.CompleteWithRecovery(sourceDelivery.Snapshot.Correlation, completion(relay.KindMutation, relay.ExecutionFailed, body), body, blocked); err != nil {
		t.Fatal(err)
	}

	next := request(clock, relay.KindMutation, "request-next", "session-a", "delivery-next")
	if _, err := registry.Enqueue(next); err != nil {
		t.Fatal(err)
	}
	nextDelivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	if nextDelivery.Snapshot.Correlation.OperationID != next.Correlation.OperationID {
		t.Fatalf("next delivery = %q, want %q", nextDelivery.Snapshot.Correlation.OperationID, next.Correlation.OperationID)
	}

	late := testRecoveryBaseline("snapshot-1", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	if err := registry.RegisterRecoveryBaseline(sourceDelivery.Snapshot.Correlation, "connection-a", late); !errors.Is(err, relay.ErrCorrelationMismatch) {
		t.Fatalf("late baseline registration error = %v, want correlation mismatch", err)
	}
	status, err := registry.OperationStatus(source.Correlation.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Recovery != blocked || status.Record.BaselineDigest != "" {
		t.Fatalf("late baseline changed blocked source = %+v", status.Record)
	}
}

func TestRestoreAuthorizationRequiresCurrentDeliveryAndDurableReadySource(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	source := request(clock, relay.KindMutation, "request-source", "session-a", "delivery-source")
	source.Recovery = operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered)
	if _, err := registry.Enqueue(source); err != nil {
		t.Fatal(err)
	}
	sourceDelivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	const token = "restore-v1.payload.signature"
	if err := registry.RegisterRecoverySnapshot(sourceDelivery.Snapshot.Correlation, "connection-a", testRecoverySnapshot("snapshot-1", token)); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterRecoveryBaseline(sourceDelivery.Snapshot.Correlation, "connection-a", testRecoveryBaseline("snapshot-1", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")); err != nil {
		t.Fatal(err)
	}
	ready := operations.Recovery{State: "ready", SnapshotID: "snapshot-1", RestoreToken: token}
	sourceBody := json.RawMessage(`{"written":true}`)
	if _, err := registry.CompleteWithRecovery(sourceDelivery.Snapshot.Correlation, completion(relay.KindMutation, relay.ExecutionSucceeded, sourceBody), sourceBody, ready); err != nil {
		t.Fatal(err)
	}

	restore := request(clock, relay.KindMutation, "request-restore", "session-a", "delivery-restore")
	restore.Tool = "restore_operation"
	restore.Arguments = json.RawMessage(`{"operation_id":"operation-request-restore","restore_token":"restore-v1.payload.signature"}`)
	if _, err := registry.Enqueue(restore); err != nil {
		t.Fatal(err)
	}
	restoreDelivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	claims := relay.RestoreTokenClaims{
		SessionID: "session-a", SourceOperationID: string(source.Correlation.OperationID), OperationKind: "set_range",
		SnapshotID: "snapshot-1", SnapshotDigest: testRecoverySnapshot("snapshot-1", token).SnapshotDigest,
	}
	if err := registry.AuthorizeRecoveryRestore(restoreDelivery.Snapshot.Correlation, "connection-b", claims, testBaselineClaims(claims.SourceOperationID, claims.SnapshotID, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), token); !errors.Is(err, ErrSessionDisconnected) {
		t.Fatalf("wrong connection authorization = %v", err)
	}
	if err := registry.AuthorizeRecoveryRestore(restoreDelivery.Snapshot.Correlation, "connection-a", claims, testBaselineClaims(claims.SourceOperationID, claims.SnapshotID, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), "different-token"); !errors.Is(err, relay.ErrCorrelationMismatch) {
		t.Fatalf("wrong delivered token authorization = %v", err)
	}
	if err := registry.AuthorizeRecoveryRestore(restoreDelivery.Snapshot.Correlation, "connection-a", claims, testBaselineClaims(claims.SourceOperationID, claims.SnapshotID, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), token); err != nil {
		t.Fatal(err)
	}
	if err := registry.MarkRecoveryRestored(restoreDelivery.Snapshot.Correlation, "connection-a", claims, token); err != nil {
		t.Fatal(err)
	}
	if err := registry.MarkRecoveryRestored(restoreDelivery.Snapshot.Correlation, "connection-a", claims, token); err != nil {
		t.Fatalf("idempotent restored registration = %v", err)
	}
	sourceStatus, err := registry.OperationStatus(source.Correlation.OperationID)
	if err != nil || sourceStatus.Record.Recovery != (operations.Recovery{State: "restored", SnapshotID: "snapshot-1"}) || sourceStatus.Record.BaselineDigest != "" {
		t.Fatalf("source status = (%+v, %v)", sourceStatus.Record, err)
	}
	restoreRecovery := operations.Recovery{State: "restored", SnapshotID: "snapshot-1"}
	restoreBody := json.RawMessage(`{"restored":true}`)
	if _, err := registry.CompleteWithRecovery(restoreDelivery.Snapshot.Correlation, completion(relay.KindMutation, relay.ExecutionSucceeded, restoreBody), restoreBody, restoreRecovery); err != nil {
		t.Fatal(err)
	}
}

func TestNextNeverDispatchesExpiredOrPreCancelledRequest(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	handle, err := registry.Enqueue(request(clock, relay.KindMutation, "request-a", "session-a", "delivery-a"))
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	type nextResult struct{ err error }
	nextDone := make(chan nextResult, 1)
	go func() {
		_, err := registry.Next(ctx, "session-a", "connection-a")
		nextDone <- nextResult{err: err}
	}()
	result, err := handle.Wait(context.Background())
	if !errors.Is(err, ErrRequestExpired) || result.Snapshot.Transport != relay.TransportCancelled {
		t.Fatalf("expired wait = (%+v, %v)", result.Snapshot, err)
	}
	cancel()
	if err := (<-nextDone).err; !errors.Is(err, context.Canceled) {
		t.Fatalf("Next error = %v, want canceled", err)
	}

	registry2, clock2 := newTestRegistry(t, 1)
	if err := registry2.Register(workbook("session-b", "connection-b")); err != nil {
		t.Fatal(err)
	}
	if _, err := registry2.Enqueue(request(clock2, relay.KindMutation, "request-b", "session-b", "delivery-b")); err != nil {
		t.Fatal(err)
	}
	if _, err := registry2.Next(cancelledContext(), "session-b", "connection-b"); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled Next error = %v", err)
	}
	snapshot, err := registry2.Snapshot("request-b")
	if err != nil || snapshot.Transport != relay.TransportQueued {
		t.Fatalf("pre-cancelled request snapshot = (%+v, %v)", snapshot, err)
	}
}

func TestLiveReplacementDelayedReplayAndStaleDisconnect(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-1")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindRead, "request-a", "session-a", "delivery-1")
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	first, err := registry.Next(context.Background(), "session-a", "connection-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Acknowledge(first.Snapshot.Correlation); err != nil {
		t.Fatal(err)
	}
	if err := registry.Reconnect(workbook("session-a", "connection-2")); err != nil {
		t.Fatal(err)
	}
	if err := registry.Disconnect("session-a", "connection-1"); err != nil {
		t.Fatal(err)
	}
	if sessions := registry.Sessions(); len(sessions) != 1 || !sessions[0].Connected || sessions[0].Workbook.ConnectionID != "connection-2" {
		t.Fatalf("stale disconnect changed session: %+v", sessions)
	}
	clock.Advance(4 * time.Second)
	if cleaned, err := registry.CleanupExpired(clock.Now()); err != nil || cleaned != 0 {
		t.Fatalf("early maintenance = (%d, %v)", cleaned, err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("read replayed before grace: queued=%d", got)
	}

	// A rapid replacement changes only the connection epoch, not the due time.
	if err := registry.Reconnect(workbook("session-a", "connection-3")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	replayed, err := registry.Next(context.Background(), "session-a", "connection-3")
	if err != nil {
		t.Fatal(err)
	}
	if replayed.Snapshot.Correlation.DeliveryID == first.Snapshot.Correlation.DeliveryID {
		t.Fatal("replay retained old delivery id")
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("rapid reconnect caused a second replay: queued=%d", got)
	}
	if err := registry.Acknowledge(first.Snapshot.Correlation); !errors.Is(err, relay.ErrStaleAcknowledgement) {
		t.Fatalf("old acknowledgement error = %v", err)
	}
	oldPayload := []byte(`{"old":true}`)
	if _, err := registry.Complete(first.Snapshot.Correlation, completion(relay.KindRead, relay.ExecutionSucceeded, oldPayload), oldPayload); !errors.Is(err, relay.ErrStaleCompletion) {
		t.Fatalf("old completion error = %v", err)
	}
	newPayload := []byte(`{"new":true}`)
	if _, err := registry.Complete(replayed.Snapshot.Correlation, completion(relay.KindRead, relay.ExecutionSucceeded, newPayload), newPayload); err != nil {
		t.Fatal(err)
	}
	result, err := handle.Wait(context.Background())
	if err != nil || string(result.Payload) != string(newPayload) {
		t.Fatalf("read result = (%s, %v)", result.Payload, err)
	}
}

func TestCompletionDuringReplayGraceCancelsReplay(t *testing.T) {
	registry, clock := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-1")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindRead, "request-a", "session-a", "delivery-1")
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := registry.Next(context.Background(), "session-a", "connection-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Reconnect(workbook("session-a", "connection-2")); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"ok":true}`)
	if _, err := registry.Complete(delivery.Snapshot.Correlation, completion(relay.KindRead, relay.ExecutionSucceeded, payload), payload); err != nil {
		t.Fatal(err)
	}
	clock.Advance(6 * time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("terminal read was replayed: queued=%d", got)
	}
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestMutationNeverReplaysAcrossReconnect(t *testing.T) {
	registry, clock := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-1")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindMutation, "request-a", "session-a", "delivery-1")
	if _, err := registry.Enqueue(req); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-1"); err != nil {
		t.Fatal(err)
	}
	if err := registry.Reconnect(workbook("session-a", "connection-2")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(10 * time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("mutation was replayed: queued=%d", got)
	}
	snapshot, err := registry.Snapshot(req.Correlation.RequestID)
	if err != nil || snapshot.Transport != relay.TransportPossiblyDispatched {
		t.Fatalf("mutation tombstone = (%+v, %v)", snapshot, err)
	}
}

func TestReplayGeneratorFailureDoesNotBlockIndependentExpiry(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)}
	replayErr := errors.New("random source unavailable")
	operationStore, err := operations.Open(operations.Config{Directory: filepath.Join(t.TempDir(), "operations"), Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := NewRegistry(Config{
		QueueCapacity:  3,
		ReconnectGrace: time.Minute,
		AckReplayGrace: time.Second,
		Now:            clock.Now,
		NewDeliveryID:  func() (relay.DeliveryID, error) { return "", replayErr },
		OperationStore: operationStore,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	if err := registry.Register(workbook("session-a", "connection-1")); err != nil {
		t.Fatal(err)
	}
	read := request(clock, relay.KindRead, "read", "session-a", "delivery-read")
	read.Deadline = clock.Now().Add(time.Minute)
	if _, err := registry.Enqueue(read); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-1"); err != nil {
		t.Fatal(err)
	}
	if err := registry.Reconnect(workbook("session-a", "connection-2")); err != nil {
		t.Fatal(err)
	}
	expired := request(clock, relay.KindMutation, "expired", "session-a", "delivery-expired")
	expired.Deadline = clock.Now().Add(500 * time.Millisecond)
	expiredHandle, err := registry.Enqueue(expired)
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Second)
	cleaned, err := registry.CleanupExpired(clock.Now())
	if cleaned != 1 || !errors.Is(err, replayErr) {
		t.Fatalf("maintenance = (%d, %v), want one cleanup plus replay error", cleaned, err)
	}
	if _, err := expiredHandle.Wait(context.Background()); !errors.Is(err, ErrRequestExpired) {
		t.Fatalf("unrelated expiry wait error = %v", err)
	}
	snapshot, err := registry.Snapshot("read")
	if err != nil || snapshot.Correlation.DeliveryID != "delivery-read" {
		t.Fatalf("failed replay mutated correlation = (%+v, %v)", snapshot, err)
	}
}

func TestCloseBroadcastsAllBlockedDeliveriesAndWaiters(t *testing.T) {
	registry, clock := newTestRegistry(t, 4)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	const waiters = 32
	var nextWG sync.WaitGroup
	nextWG.Add(waiters)
	errorsSeen := make(chan error, waiters)
	for range waiters {
		go func() {
			defer nextWG.Done()
			_, err := registry.Next(context.Background(), "session-a", "connection-a")
			errorsSeen <- err
		}()
	}
	// Ensure every goroutine has reached the empty queue before closing.
	time.Sleep(10 * time.Millisecond)
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	nextWG.Wait()
	close(errorsSeen)
	for err := range errorsSeen {
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("blocked Next error = %v, want closed", err)
		}
	}
	_ = clock
}

func TestConcurrentSessionsRace(t *testing.T) {
	registry, clock := newTestRegistry(t, 256)
	for i := 0; i < 4; i++ {
		if err := registry.Register(workbook(fmt.Sprintf("session-%d", i), fmt.Sprintf("connection-%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	const perSession = 100
	var producers sync.WaitGroup
	var consumers sync.WaitGroup
	for sessionIndex := 0; sessionIndex < 4; sessionIndex++ {
		sessionID := fmt.Sprintf("session-%d", sessionIndex)
		connectionID := ConnectionID(fmt.Sprintf("connection-%d", sessionIndex))
		consumers.Add(1)
		go func() {
			defer consumers.Done()
			for range perSession {
				delivery, err := registry.Next(context.Background(), relay.SessionID(sessionID), connectionID)
				if err != nil {
					errorsSeen := err
					t.Errorf("Next: %v", errorsSeen)
					return
				}
				payload := []byte(`{"ok":true}`)
				if _, err := registry.Complete(delivery.Snapshot.Correlation, completion(relay.KindRead, relay.ExecutionSucceeded, payload), payload); err != nil {
					t.Errorf("Complete: %v", err)
					return
				}
			}
		}()
		for requestIndex := 0; requestIndex < perSession; requestIndex++ {
			producers.Add(1)
			go func(index int) {
				defer producers.Done()
				requestID := fmt.Sprintf("%s-request-%d", sessionID, index)
				handle, err := registry.Enqueue(request(clock, relay.KindRead, requestID, sessionID, "delivery-"+requestID))
				if err != nil {
					t.Errorf("Enqueue: %v", err)
					return
				}
				if _, err := handle.Wait(context.Background()); err != nil {
					t.Errorf("Wait: %v", err)
				}
			}(requestIndex)
		}
	}
	producers.Wait()
	consumers.Wait()
}

func TestCurrentDisconnectExpiresOnlyTargetSession(t *testing.T) {
	registry, clock := newTestRegistry(t, 4)
	if err := registry.Register(workbook("session-a", "connection-a1")); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(workbook("session-b", "connection-b1")); err != nil {
		t.Fatal(err)
	}
	dispatched := request(clock, relay.KindMutation, "dispatched-a", "session-a", "delivery-a1")
	dispatchedHandle, err := registry.Enqueue(dispatched)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-a1"); err != nil {
		t.Fatal(err)
	}
	queuedHandle, err := registry.Enqueue(request(clock, relay.KindMutation, "queued-a", "session-a", "delivery-a2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Enqueue(request(clock, relay.KindRead, "queued-b", "session-b", "delivery-b")); err != nil {
		t.Fatal(err)
	}
	if err := registry.Disconnect("session-a", "connection-a1"); err != nil {
		t.Fatal(err)
	}
	clock.Advance(21 * time.Second)
	if cleaned, err := registry.CleanupExpired(clock.Now()); err != nil || cleaned != 2 {
		t.Fatalf("disconnect cleanup = (%d, %v), want (2, nil)", cleaned, err)
	}
	if result, err := dispatchedHandle.Wait(context.Background()); !errors.Is(err, ErrOutcomeUnknown) || result.Snapshot.Execution != relay.ExecutionUnknown {
		t.Fatalf("dispatched mutation = (%+v, %v)", result.Snapshot, err)
	}
	if result, err := queuedHandle.Wait(context.Background()); !errors.Is(err, ErrSessionDisconnected) || result.Snapshot.Transport != relay.TransportCancelled {
		t.Fatalf("queued mutation = (%+v, %v)", result.Snapshot, err)
	}
	if cleaned, err := registry.CleanupExpired(clock.Now()); err != nil || cleaned != 0 {
		t.Fatalf("repeated cleanup = (%d, %v), want (0, nil)", cleaned, err)
	}
	if got := registry.Sessions(); len(got) != 2 || got[0].Workbook.ID != "session-a" || got[0].Connected || got[1].Queued != 1 {
		t.Fatalf("cross-session snapshots = %+v", got)
	}
	deliveryB, err := registry.Next(context.Background(), "session-b", "connection-b1")
	if err != nil || deliveryB.Snapshot.Correlation.RequestID != "queued-b" {
		t.Fatalf("session B delivery = (%+v, %v)", deliveryB.Snapshot, err)
	}
	if err := registry.Reconnect(workbook("session-a", "connection-a2")); err != nil {
		t.Fatal(err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("mutation replayed after reconnect grace: queued=%d", got)
	}
}

func TestCurrentDisconnectWithinGraceReplaysReadByOriginalDeliveryAge(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a1")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindRead, "read-a", "session-a", "delivery-a1")
	if _, err := registry.Enqueue(req); err != nil {
		t.Fatal(err)
	}
	first, err := registry.Next(context.Background(), "session-a", "connection-a1")
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(3 * time.Second)
	if err := registry.Disconnect("session-a", "connection-a1"); err != nil {
		t.Fatal(err)
	}
	if err := registry.Reconnect(workbook("session-a", "connection-a2")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("replay used reconnect age instead of delivery age: queued=%d", got)
	}
	clock.Advance(time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	replayed, err := registry.Next(context.Background(), "session-a", "connection-a2")
	if err != nil {
		t.Fatal(err)
	}
	if replayed.Snapshot.Correlation.DeliveryID == first.Snapshot.Correlation.DeliveryID {
		t.Fatal("replay did not rotate delivery id")
	}
}

func TestReconnectAfterGraceExpiresInflightReadWithoutReplay(t *testing.T) {
	registry, clock := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-a1")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindRead, "read-a", "session-a", "delivery-a1")
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a1")
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Disconnect("session-a", "connection-a1"); err != nil {
		t.Fatal(err)
	}
	clock.Advance(21 * time.Second)
	// Reconnect itself performs elapsed-grace cleanup; it must not rely on a
	// periodic maintenance call having happened first.
	if err := registry.Reconnect(workbook("session-a", "connection-a2")); err != nil {
		t.Fatal(err)
	}
	if result, err := handle.Wait(context.Background()); !errors.Is(err, ErrSessionDisconnected) || result.Snapshot.Transport != relay.TransportPossiblyDispatched {
		t.Fatalf("expired inflight read = (%+v, %v)", result.Snapshot, err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("expired inflight read replayed: queued=%d", got)
	}
	payload := []byte(`{"late":true}`)
	if _, err := registry.Complete(delivery.Snapshot.Correlation, completion(relay.KindRead, relay.ExecutionSucceeded, payload), payload); !errors.Is(err, ErrRequestNotFound) {
		t.Fatalf("stale read completion after grace = %v, want request not found", err)
	}
}

func TestDisconnectBroadcastsAllBlockedNextCalls(t *testing.T) {
	registry, _ := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	const callers = 24
	start := make(chan struct{})
	results := make(chan error, callers)
	var ready sync.WaitGroup
	ready.Add(callers)
	for range callers {
		go func() {
			ready.Done()
			<-start
			_, err := registry.Next(context.Background(), "session-a", "connection-a")
			results <- err
		}()
	}
	ready.Wait()
	close(start)
	if err := registry.Disconnect("session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	for range callers {
		if err := <-results; !errors.Is(err, ErrSessionDisconnected) {
			t.Fatalf("blocked Next error = %v", err)
		}
	}
}

func TestCancellationClearsScheduledReplay(t *testing.T) {
	registry, clock := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-a1")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindRead, "read-a", "session-a", "delivery-a1")
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-a1"); err != nil {
		t.Fatal(err)
	}
	if err := registry.Reconnect(workbook("session-a", "connection-a2")); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Wait(cancelledContext()); !errors.Is(err, context.Canceled) {
		t.Fatalf("detached read wait = %v", err)
	}
	clock.Advance(6 * time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("detached read replayed: queued=%d", got)
	}
	payload := []byte(`{"late":true}`)
	if disposition, err := registry.Complete(req.Correlation, completion(relay.KindRead, relay.ExecutionSucceeded, payload), payload); err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("late completion after detach = (%v, %v)", disposition, err)
	}
}

func TestCloseReleasesPayloadsAndWakesNextAndHandle(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(workbook("session-b", "connection-b")); err != nil {
		t.Fatal(err)
	}
	handle, err := registry.Enqueue(request(clock, relay.KindMutation, "queued-b", "session-b", "delivery-b"))
	if err != nil {
		t.Fatal(err)
	}
	entry := handle.entry
	nextDone := make(chan error, 1)
	waitDone := make(chan error, 1)
	go func() {
		_, nextErr := registry.Next(context.Background(), "session-a", "connection-a")
		nextDone <- nextErr
	}()
	go func() {
		_, waitErr := handle.Wait(context.Background())
		waitDone <- waitErr
	}()
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-nextDone; !errors.Is(err, ErrClosed) {
		t.Fatalf("blocked Next error = %v", err)
	}
	if err := <-waitDone; !errors.Is(err, ErrClosed) {
		t.Fatalf("blocked Handle.Wait error = %v", err)
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if len(registry.requests) != 0 || len(registry.sessions["session-b"].queue) != 0 || entry.payload != nil || entry.result != nil {
		t.Fatalf("close retained state: requests=%d queue=%d payload=%d resultNil=%v", len(registry.requests), len(registry.sessions["session-b"].queue), len(entry.payload), entry.result == nil)
	}
}

func TestTerminalMutationTombstoneDoesNotRetainBodies(t *testing.T) {
	registry, clock := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindMutation, "mutation", "session-a", "delivery")
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"large":"terminal-body"}`)
	if _, err := registry.Complete(delivery.Snapshot.Correlation, completion(relay.KindMutation, relay.ExecutionSucceeded, payload), payload); err != nil {
		t.Fatal(err)
	}
	registry.mu.Lock()
	entry := registry.requests[req.Correlation.RequestID]
	retainedPayload := len(entry.payload)
	retainedChannel := entry.result != nil
	registry.mu.Unlock()
	if retainedPayload != 0 || retainedChannel {
		t.Fatalf("terminal tombstone retained payload=%d resultChannel=%v", retainedPayload, retainedChannel)
	}
	if result, err := handle.Wait(context.Background()); err != nil || string(result.Payload) != string(payload) {
		t.Fatalf("handle did not retain its own result = (%s, %v)", result.Payload, err)
	}
	clock.Advance(2 * time.Minute)
	if cleaned, err := registry.CleanupExpired(clock.Now()); err != nil || cleaned != 1 {
		t.Fatalf("terminal mutation cleanup = (%d, %v)", cleaned, err)
	}
	if _, err := registry.Snapshot(req.Correlation.RequestID); err != nil {
		t.Fatalf("terminal mutation tombstone missing: %v", err)
	}
}

func TestHandleABADoesNotCancelReusedRequestID(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	oldHandle, err := registry.Enqueue(request(clock, relay.KindRead, "same-id", "session-a", "old-delivery"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oldHandle.Wait(cancelledContext()); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	newRequest := request(clock, relay.KindRead, "same-id", "session-a", "new-delivery")
	newRequest.Correlation.Nonce = "new-nonce"
	if _, err := registry.Enqueue(newRequest); err != nil {
		t.Fatal(err)
	}
	if _, err := oldHandle.Wait(cancelledContext()); !errors.Is(err, context.Canceled) {
		t.Fatalf("old handle second wait = %v", err)
	}
	snapshot, err := registry.Snapshot("same-id")
	if err != nil || snapshot.Transport != relay.TransportQueued || snapshot.Correlation.Nonce != "new-nonce" {
		t.Fatalf("reused request changed by old handle = (%+v, %v)", snapshot, err)
	}
}

func TestBufferedResultWinsCancellationAfterCleanup(t *testing.T) {
	registry, clock := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	req := request(clock, relay.KindRead, "read", "session-a", "delivery")
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"ok":true}`)
	if _, err := registry.Complete(delivery.Snapshot.Correlation, completion(relay.KindRead, relay.ExecutionSucceeded, payload), payload); err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Minute)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	result, err := handle.Wait(cancelledContext())
	if err != nil || string(result.Payload) != string(payload) {
		t.Fatalf("buffered result lost to cancellation = (%s, %v)", result.Payload, err)
	}
}

func TestMutationCancellationRacesDispatchConservatively(t *testing.T) {
	const iterations = 200
	for iteration := 0; iteration < iterations; iteration++ {
		registry, clock := newTestRegistry(t, 1)
		if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
			t.Fatal(err)
		}
		req := request(clock, relay.KindMutation, fmt.Sprintf("request-%d", iteration), "session-a", "delivery")
		handle, err := registry.Enqueue(req)
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		nextCtx, cancelNext := context.WithCancel(context.Background())
		waitCtx, cancelWait := context.WithCancel(context.Background())
		type deliveryResult struct {
			delivery Delivery
			err      error
		}
		type waiterResult struct {
			result Result
			err    error
		}
		nextDone := make(chan deliveryResult, 1)
		waitDone := make(chan waiterResult, 1)
		go func() {
			<-start
			delivery, nextErr := registry.Next(nextCtx, "session-a", "connection-a")
			nextDone <- deliveryResult{delivery: delivery, err: nextErr}
		}()
		go func() {
			<-start
			result, waitErr := handle.Wait(waitCtx)
			waitDone <- waiterResult{result: result, err: waitErr}
		}()
		close(start)
		cancelWait()
		waited := <-waitDone
		cancelNext()
		delivered := <-nextDone
		switch {
		case errors.Is(waited.err, context.Canceled):
			if !errors.Is(delivered.err, context.Canceled) {
				t.Fatalf("iteration %d: queued cancellation also delivered: %+v", iteration, delivered)
			}
			if _, err := registry.Snapshot(req.Correlation.RequestID); !errors.Is(err, ErrRequestNotFound) {
				t.Fatalf("iteration %d: canceled request remains: %v", iteration, err)
			}
		case errors.Is(waited.err, ErrOutcomeUnknown):
			if delivered.err != nil || delivered.delivery.Snapshot.Transport != relay.TransportPossiblyDispatched || waited.result.Snapshot.Execution != relay.ExecutionUnknown {
				t.Fatalf("iteration %d: unsafe dispatched result: delivery=%+v wait=(%+v,%v)", iteration, delivered, waited.result.Snapshot, waited.err)
			}
			payload := []byte(`{"late":true}`)
			if _, err := registry.Complete(delivered.delivery.Snapshot.Correlation, completion(relay.KindMutation, relay.ExecutionSucceeded, payload), payload); err != nil {
				t.Fatalf("iteration %d: late completion: %v", iteration, err)
			}
		default:
			t.Fatalf("iteration %d: unexpected wait error %v", iteration, waited.err)
		}
		_ = registry.Close()
	}
}

func cancelledContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}
