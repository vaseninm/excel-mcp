package sessions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

func TestOperationIDDeduplicatesAcrossTransportRequests(t *testing.T) {
	registry, clock := newTestRegistry(t, 1)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	first := request(clock, relay.KindMutation, "request-first", "session-a", "delivery-first")
	first.Correlation.OperationID = "shared-operation"
	first.Arguments = json.RawMessage(`{"operation_id":"shared-operation","range":"A1","values":[[1]]}`)
	firstHandle, err := registry.Enqueue(first)
	if err != nil {
		t.Fatal(err)
	}
	duplicate := first
	duplicate.Correlation.RequestID = "request-duplicate"
	duplicate.Correlation.Nonce = "nonce-duplicate"
	duplicate.Correlation.DeliveryID = "delivery-duplicate"
	duplicate.Payload = json.RawMessage(`{"transport":"duplicate"}`)
	if _, err := registry.Enqueue(duplicate); !errors.Is(err, ErrOperationKnown) {
		t.Fatalf("duplicate enqueue error = %v, want operation known", err)
	}
	if got := registry.Sessions()[0].Queued; got != 1 {
		t.Fatalf("queued deliveries = %d, want exactly one", got)
	}
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"written":1}`)
	if _, err := registry.Complete(delivery.Snapshot.Correlation, completion(relay.KindMutation, relay.ExecutionSucceeded, body), body); err != nil {
		t.Fatal(err)
	}
	if _, err := firstHandle.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := registry.Disconnect("session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	_, err = registry.Enqueue(duplicate)
	var known *OperationKnownError
	if !errors.As(err, &known) || !known.Status.ResultAvailable || string(known.Status.Body) != string(body) {
		t.Fatalf("terminal duplicate = (%T, %v), status=%+v", err, err, known)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("terminal duplicate created %d deliveries", got)
	}
}

func TestOperationIDConflictNeverQueuesDelivery(t *testing.T) {
	registry, clock := newTestRegistry(t, 4)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	first := request(clock, relay.KindMutation, "request-first", "session-a", "delivery-first")
	first.Correlation.OperationID = "shared-operation"
	first.Arguments = json.RawMessage(`{"range":"A1"}`)
	if _, err := registry.Enqueue(first); err != nil {
		t.Fatal(err)
	}
	conflict := first
	conflict.Correlation.RequestID = "request-conflict"
	conflict.Correlation.Nonce = "nonce-conflict"
	conflict.Correlation.DeliveryID = "delivery-conflict"
	conflict.Arguments = json.RawMessage(`{"range":"B1"}`)
	if _, err := registry.Enqueue(conflict); !errors.Is(err, operations.ErrOperationConflict) {
		t.Fatalf("conflict error = %v, want operation conflict", err)
	}
	if got := registry.Sessions()[0].Queued; got != 1 {
		t.Fatalf("conflict changed queue length to %d", got)
	}
}

func TestQueuedTimeoutRemainsDurablyNotStarted(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	mutation := request(clock, relay.KindMutation, "request-timeout", "session-a", "delivery-timeout")
	mutation.Deadline = clock.Now().Add(time.Second)
	handle, err := registry.Enqueue(mutation)
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Second)
	if cleaned, err := registry.CleanupExpired(clock.Now()); err != nil || cleaned != 1 {
		t.Fatalf("cleanup = (%d, %v)", cleaned, err)
	}
	if _, err := handle.Wait(context.Background()); !errors.Is(err, ErrRequestExpired) {
		t.Fatalf("wait error = %v", err)
	}
	status, err := registry.OperationStatus(mutation.Correlation.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Execution != relay.ExecutionNotStarted || status.Record.Outcome != relay.MutationNotApplied {
		t.Fatalf("status = %+v, want not_started/not_applied", status.Record)
	}
	repeat := mutation
	repeat.Correlation.RequestID = "request-timeout-repeat"
	repeat.Correlation.Nonce = "nonce-timeout-repeat"
	repeat.Correlation.DeliveryID = "delivery-timeout-repeat"
	repeat.Deadline = clock.Now().Add(time.Second)
	if _, err := registry.Enqueue(repeat); !errors.Is(err, ErrOperationKnown) {
		t.Fatalf("repeat error = %v, want saved status", err)
	}
}

func TestLostAckBecomesUnknownAndNeverReplays(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	mutation := request(clock, relay.KindMutation, "request-lost-ack", "session-a", "delivery-one")
	mutation.Deadline = clock.Now().Add(time.Second)
	if _, err := registry.Enqueue(mutation); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	status, err := registry.OperationStatus(mutation.Correlation.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Execution != relay.ExecutionUnknown || status.Record.Outcome != relay.MutationUnknown {
		t.Fatalf("status = %+v, want unknown", status.Record)
	}
	if err := registry.Reconnect(workbook("session-a", "connection-b")); err != nil {
		t.Fatal(err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("possibly dispatched mutation replayed: queued=%d", got)
	}
	repeat := mutation
	repeat.Correlation.RequestID = "request-lost-ack-repeat"
	repeat.Correlation.Nonce = "nonce-lost-ack-repeat"
	repeat.Correlation.DeliveryID = "delivery-lost-ack-repeat"
	repeat.Deadline = clock.Now().Add(time.Second)
	if _, err := registry.Enqueue(repeat); !errors.Is(err, ErrOperationKnown) {
		t.Fatalf("repeat error = %v, want unknown status", err)
	}
}

func TestLateResultAfterRestartSettlesUnknownWithoutDelivery(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "operations")
	clock := &fakeClock{now: time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)}
	store, err := operations.Open(operations.Config{Directory: directory, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := NewRegistry(Config{QueueCapacity: 2, ReconnectGrace: time.Minute, AckReplayGrace: time.Second, Now: clock.Now, OperationStore: store})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	mutation := request(clock, relay.KindMutation, "request-restart", "session-a", "delivery-restart")
	if _, err := registry.Enqueue(mutation); err != nil {
		t.Fatal(err)
	}
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	restartedStore, err := operations.Open(operations.Config{Directory: directory, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := NewRegistry(Config{QueueCapacity: 2, ReconnectGrace: time.Minute, AckReplayGrace: time.Second, Now: clock.Now, OperationStore: restartedStore})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close() })
	if err := restarted.Register(workbook("session-a", "connection-b")); err != nil {
		t.Fatal(err)
	}
	status, err := restarted.OperationStatus(mutation.Correlation.OperationID)
	if err != nil || status.Record.Execution != relay.ExecutionUnknown {
		t.Fatalf("recovered status = (%+v, %v)", status.Record, err)
	}
	repeat := mutation
	repeat.Correlation.RequestID = "request-after-restart"
	repeat.Correlation.Nonce = "nonce-after-restart"
	repeat.Correlation.DeliveryID = "delivery-after-restart"
	if _, err := restarted.Enqueue(repeat); !errors.Is(err, ErrOperationKnown) {
		t.Fatalf("repeat after restart error = %v, want durable known status", err)
	}
	if got := restarted.Sessions()[0].Queued; got != 0 {
		t.Fatalf("repeat after restart queued %d deliveries", got)
	}
	body := json.RawMessage(`{"written":true}`)
	if _, err := restarted.CompleteRecoveredOperation(delivery.Snapshot.Correlation, completion(relay.KindMutation, relay.ExecutionSucceeded, body), body, operations.Recovery{}); err != nil {
		t.Fatal(err)
	}
	status, err = restarted.OperationStatus(mutation.Correlation.OperationID)
	if err != nil || status.Record.Execution != relay.ExecutionSucceeded || !status.ResultAvailable {
		t.Fatalf("late status = (%+v, %v)", status, err)
	}
	if got := restarted.Sessions()[0].Queued; got != 0 {
		t.Fatalf("late completion queued %d deliveries", got)
	}
}

func TestRestartBeforeDispatchKeepsNotStartedWithoutAutoQueue(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "operations")
	clock := &fakeClock{now: time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)}
	store, err := operations.Open(operations.Config{Directory: directory, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := NewRegistry(Config{QueueCapacity: 2, Now: clock.Now, OperationStore: store})
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	mutation := request(clock, relay.KindMutation, "request-before-dispatch", "session-a", "delivery-before-dispatch")
	if _, err := registry.Enqueue(mutation); err != nil {
		t.Fatal(err)
	}
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}

	restartedStore, err := operations.Open(operations.Config{Directory: directory, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	status, err := restartedStore.Status(mutation.Correlation.OperationID)
	if err != nil || status.Record.Execution != relay.ExecutionNotStarted || status.Record.Outcome != relay.MutationNotApplied {
		t.Fatalf("restarted queued status = (%+v, %v)", status.Record, err)
	}
	restarted, err := NewRegistry(Config{QueueCapacity: 2, Now: clock.Now, OperationStore: restartedStore})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.Close() })
	if err := restarted.Register(workbook("session-a", "connection-b")); err != nil {
		t.Fatal(err)
	}
	repeat := mutation
	repeat.Correlation.RequestID = "request-before-dispatch-repeat"
	repeat.Correlation.Nonce = "nonce-before-dispatch-repeat"
	repeat.Correlation.DeliveryID = "delivery-before-dispatch-repeat"
	if _, err := restarted.Enqueue(repeat); !errors.Is(err, ErrOperationKnown) {
		t.Fatalf("repeat error = %v, want existing not-started status", err)
	}
	if got := restarted.Sessions()[0].Queued; got != 0 {
		t.Fatalf("restart automatically queued %d deliveries", got)
	}
}

func TestLateResultAfterTimeoutSettlesOriginalOperation(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	mutation := request(clock, relay.KindMutation, "request-late", "session-a", "delivery-late")
	mutation.Deadline = clock.Now().Add(time.Second)
	handle, err := registry.Enqueue(mutation)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Wait(context.Background()); !errors.Is(err, ErrOutcomeUnknown) {
		t.Fatalf("timeout wait = %v, want unknown", err)
	}
	unknown, err := registry.OperationStatus(mutation.Correlation.OperationID)
	if err != nil || unknown.Record.Execution != relay.ExecutionUnknown {
		t.Fatalf("unknown status = (%+v, %v)", unknown.Record, err)
	}
	body := json.RawMessage(`{"late":true}`)
	if _, err := registry.Complete(delivery.Snapshot.Correlation, completion(relay.KindMutation, relay.ExecutionSucceeded, body), body); err != nil {
		t.Fatal(err)
	}
	settled, err := registry.OperationStatus(mutation.Correlation.OperationID)
	if err != nil || settled.Record.Execution != relay.ExecutionSucceeded || !settled.ResultAvailable {
		t.Fatalf("settled status = (%+v, %v)", settled, err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("late result queued %d deliveries", got)
	}
}

func TestOperationStatusDoesNotConsumeQueuedDelivery(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	mutation := request(clock, relay.KindMutation, "request-status-only", "session-a", "delivery-status-only")
	if _, err := registry.Enqueue(mutation); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 3; index++ {
		status, err := registry.OperationStatus(mutation.Correlation.OperationID)
		if err != nil || status.Record.Execution != relay.ExecutionNotStarted {
			t.Fatalf("status query %d = (%+v, %v)", index, status.Record, err)
		}
	}
	snapshot := registry.Sessions()[0]
	if snapshot.Queued != 1 || snapshot.Active != 1 {
		t.Fatalf("status query changed delivery state: %+v", snapshot)
	}
}

func TestPartialFailurePersistsOutcomeAndRecovery(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	mutation := request(clock, relay.KindMutation, "request-partial", "session-a", "delivery-partial")
	mutation.Recovery = operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered)
	if _, err := registry.Enqueue(mutation); err != nil {
		t.Fatal(err)
	}
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"code":"OFFICEJS_ERROR","message":"formatting failed after values sync"}`)
	failed := relay.Completion{Execution: relay.ExecutionFailed, Outcome: relay.MutationUnknown, PayloadDigest: PayloadDigest(body)}
	recovery := operations.Recovery{State: "ready", SnapshotID: "snapshot-1", RestoreToken: "restore-token-1"}
	if err := registry.RegisterRecoverySnapshot(delivery.Snapshot.Correlation, "connection-a", testRecoverySnapshot(recovery.SnapshotID, recovery.RestoreToken)); err != nil {
		t.Fatal(err)
	}
	baselineDigest := sha256.Sum256([]byte("actual post-failure baseline"))
	if err := registry.RegisterRecoveryBaseline(delivery.Snapshot.Correlation, "connection-a", testRecoveryBaseline(recovery.SnapshotID, hex.EncodeToString(baselineDigest[:]))); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.CompleteWithRecovery(delivery.Snapshot.Correlation, failed, body, recovery); err != nil {
		t.Fatal(err)
	}
	status, err := registry.OperationStatus(mutation.Correlation.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err := protocol.ValidateOperationStatus(encoded); err != nil {
		t.Fatalf("status schema = %v\n%s", err, encoded)
	}
	if status.Record.Execution != relay.ExecutionFailed || status.Record.Outcome != relay.MutationUnknown || status.Record.Recovery != recovery {
		t.Fatalf("partial failure status = %+v", status.Record)
	}
}

func TestJournalFailurePreventsMutationDelivery(t *testing.T) {
	store := &failingDispatchStore{err: errors.New("disk full")}
	registry, err := NewRegistry(Config{QueueCapacity: 1, OperationStore: store})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	clock := &fakeClock{now: time.Now()}
	mutation := request(clock, relay.KindMutation, "request-disk-full", "session-a", "delivery-disk-full")
	handle, err := registry.Enqueue(mutation)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-a"); !errors.Is(err, ErrJournalUnavailable) {
		t.Fatalf("next error = %v", err)
	}
	if _, err := handle.Wait(context.Background()); !errors.Is(err, ErrJournalUnavailable) {
		t.Fatalf("wait error = %v", err)
	}
	if got := registry.Sessions()[0].Active; got != 0 {
		t.Fatalf("active requests after journal failure = %d", got)
	}
}

func TestTransientTerminalJournalFailureLeavesLifecycleRetryable(t *testing.T) {
	clock := &fakeClock{now: time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)}
	realStore, err := operations.Open(operations.Config{Directory: filepath.Join(t.TempDir(), "operations"), Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	store := &failOnceCompleteStore{Store: realStore, err: errors.New("temporary fsync failure"), fail: true}
	registry, err := NewRegistry(Config{QueueCapacity: 1, Now: clock.Now, OperationStore: store})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	mutation := request(clock, relay.KindMutation, "request-result-retry", "session-a", "delivery-result-retry")
	handle, err := registry.Enqueue(mutation)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := registry.Next(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"written":true}`)
	terminal := completion(relay.KindMutation, relay.ExecutionSucceeded, body)
	if _, err := registry.Complete(delivery.Snapshot.Correlation, terminal, body); !errors.Is(err, ErrJournalUnavailable) {
		t.Fatalf("first complete error = %v, want journal unavailable", err)
	}
	snapshot, err := registry.Snapshot(mutation.Correlation.RequestID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Transport == relay.TransportTerminal {
		t.Fatalf("undurable completion published terminal lifecycle: %+v", snapshot)
	}
	if disposition, err := registry.Complete(delivery.Snapshot.Correlation, terminal, body); err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("retried completion = (%s, %v)", disposition, err)
	}
	result, err := handle.Wait(context.Background())
	if err != nil || result.Snapshot.Transport != relay.TransportTerminal {
		t.Fatalf("wait after retry = (%+v, %v)", result, err)
	}
}

type failingDispatchStore struct {
	err error
}

func (s *failingDispatchStore) Lookup(operations.Identity) (operations.Status, bool, error) {
	return operations.Status{}, false, nil
}
func (s *failingDispatchStore) Reserve(identity operations.Identity) (operations.Status, bool, error) {
	return operations.Status{Record: operations.Record{OperationID: identity.OperationID}}, true, nil
}
func (s *failingDispatchStore) MarkPossiblyDispatched(relay.OperationID, relay.Correlation) error {
	return s.err
}
func (s *failingDispatchStore) RegisterSnapshot(relay.OperationID, relay.Correlation, relay.RecoverySnapshotBinding) error {
	return fmt.Errorf("unexpected snapshot registration")
}
func (s *failingDispatchStore) RegisterBaseline(relay.OperationID, relay.Correlation, relay.RecoveryBaselineBinding) error {
	return fmt.Errorf("unexpected baseline registration")
}
func (s *failingDispatchStore) RecoveryBaselineAttestation(relay.OperationID, relay.SessionID, string, string) (string, error) {
	return "", fmt.Errorf("unexpected baseline attestation lookup")
}
func (s *failingDispatchStore) AuthorizeRestore(relay.OperationID, relay.Correlation, relay.OperationID, relay.BaselineAttestationClaims, string, string) error {
	return fmt.Errorf("unexpected restore authorization")
}
func (s *failingDispatchStore) MarkRestored(relay.OperationID, string, string, relay.OperationID, relay.Correlation) error {
	return fmt.Errorf("unexpected restored transition")
}
func (s *failingDispatchStore) MarkUnknown(relay.OperationID) error { return nil }
func (s *failingDispatchStore) Complete(relay.OperationID, relay.Correlation, relay.Completion, json.RawMessage, operations.Recovery) (relay.CompletionDisposition, error) {
	return "", fmt.Errorf("unexpected completion")
}
func (s *failingDispatchStore) Status(relay.OperationID) (operations.Status, error) {
	return operations.Status{}, fmt.Errorf("not implemented")
}

var _ operations.Store = (*failingDispatchStore)(nil)

type failOnceCompleteStore struct {
	operations.Store
	mu   sync.Mutex
	err  error
	fail bool
}

func (s *failOnceCompleteStore) Complete(operationID relay.OperationID, correlation relay.Correlation, completion relay.Completion, body json.RawMessage, recovery operations.Recovery) (relay.CompletionDisposition, error) {
	s.mu.Lock()
	if s.fail {
		s.fail = false
		s.mu.Unlock()
		return "", s.err
	}
	s.mu.Unlock()
	return s.Store.Complete(operationID, correlation, completion, body, recovery)
}

func TestConcurrentOperationReserveCreatesOneRecord(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "operations")
	journal, err := operations.Open(operations.Config{Directory: directory})
	if err != nil {
		t.Fatal(err)
	}
	identity := operations.Identity{
		OperationID: "operation-concurrent",
		SessionID:   "session-a",
		Tool:        "modify_structure",
		Arguments:   json.RawMessage(`{"action":"insert","count":1}`),
		Correlation: relay.Correlation{OperationID: "operation-concurrent", SessionID: "session-a", RequestID: "request-first", Nonce: "nonce-first", DeliveryID: "delivery-first"},
	}
	const callers = 64
	var created int
	var mu sync.Mutex
	var wait sync.WaitGroup
	errorsSeen := make(chan error, callers)
	for index := 0; index < callers; index++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			candidate := identity
			candidate.Correlation.RequestID = relay.RequestID(fmt.Sprintf("request-%d", index))
			candidate.Correlation.Nonce = relay.Nonce(fmt.Sprintf("nonce-%d", index))
			candidate.Correlation.DeliveryID = relay.DeliveryID(fmt.Sprintf("delivery-%d", index))
			_, wasCreated, err := journal.Reserve(candidate)
			if err != nil {
				errorsSeen <- err
				return
			}
			if wasCreated {
				mu.Lock()
				created++
				mu.Unlock()
			}
		}(index)
	}
	wait.Wait()
	close(errorsSeen)
	for err := range errorsSeen {
		t.Fatal(err)
	}
	if created != 1 || len(journal.Records()) != 1 {
		t.Fatalf("created=%d records=%d, want one", created, len(journal.Records()))
	}
}

func TestConcurrentRegistryEnqueueCreatesOneDelivery(t *testing.T) {
	registry, clock := newTestRegistry(t, 128)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	base := request(clock, relay.KindMutation, "request-base", "session-a", "delivery-base")
	base.Correlation.OperationID = "operation-concurrent-registry"
	base.Arguments = json.RawMessage(`{"action":"insert","count":1,"operation_id":"operation-concurrent-registry"}`)
	const callers = 64
	var created int
	var known int
	var mu sync.Mutex
	var wait sync.WaitGroup
	errorsSeen := make(chan error, callers)
	for index := 0; index < callers; index++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			candidate := base
			candidate.Correlation.RequestID = relay.RequestID(fmt.Sprintf("request-concurrent-%d", index))
			candidate.Correlation.Nonce = relay.Nonce(fmt.Sprintf("nonce-concurrent-%d", index))
			candidate.Correlation.DeliveryID = relay.DeliveryID(fmt.Sprintf("delivery-concurrent-%d", index))
			_, err := registry.Enqueue(candidate)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				created++
			case errors.Is(err, ErrOperationKnown):
				known++
			default:
				errorsSeen <- err
			}
		}(index)
	}
	wait.Wait()
	close(errorsSeen)
	for err := range errorsSeen {
		t.Fatal(err)
	}
	if created != 1 || known != callers-1 {
		t.Fatalf("created=%d known=%d, want 1/%d", created, known, callers-1)
	}
	if got := registry.Sessions()[0].Queued; got != 1 {
		t.Fatalf("queued=%d, want one delivery", got)
	}
	if _, err := registry.Next(context.Background(), "session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := registry.Next(ctx, "session-a", "connection-a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second delivery error = %v, want deadline", err)
	}
}
