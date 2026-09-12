package sessions_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/sessions"
)

type externalClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *externalClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *externalClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type externalDeliveryIDs struct {
	mu   sync.Mutex
	next int
}

func (s *externalDeliveryIDs) New() (relay.DeliveryID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	return relay.DeliveryID(fmt.Sprintf("replacement-%d", s.next)), nil
}

func newExternalRegistry(t *testing.T, capacity int) (*sessions.Registry, *externalClock) {
	t.Helper()
	clock := &externalClock{now: time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)}
	ids := &externalDeliveryIDs{}
	operationStore, err := operations.Open(operations.Config{Directory: filepath.Join(t.TempDir(), "operations"), Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := sessions.NewRegistry(sessions.Config{
		QueueCapacity:  capacity,
		ReconnectGrace: 20 * time.Second,
		AckReplayGrace: 5 * time.Second,
		Now:            clock.Now,
		NewDeliveryID:  ids.New,
		OperationStore: operationStore,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	return registry, clock
}

func externalWorkbook(id, connection string) sessions.Workbook {
	return sessions.Workbook{
		ID:           relay.SessionID(id),
		ConnectionID: sessions.ConnectionID(connection),
		Name:         "same-display-name.xlsx",
		ActiveSheet:  "Sheet1",
	}
}

func externalRequest(clock *externalClock, kind relay.RequestKind, id, sessionID, deliveryID string) sessions.Request {
	correlation := relay.Correlation{
		RequestID:  relay.RequestID(id),
		SessionID:  relay.SessionID(sessionID),
		Nonce:      relay.Nonce("nonce-" + id),
		DeliveryID: relay.DeliveryID(deliveryID),
	}
	if kind == relay.KindMutation {
		correlation.OperationID = relay.OperationID("operation-" + id)
	}
	return sessions.Request{
		Correlation: correlation,
		Kind:        kind,
		Payload:     []byte(`{"id":"` + id + `"}`),
		Tool:        "set_range",
		Arguments:   []byte(`{"operation_id":"operation-` + id + `"}`),
		Deadline:    clock.Now().Add(time.Minute),
	}
}

func externalCompletion(kind relay.RequestKind, execution relay.ExecutionState, payload []byte) relay.Completion {
	outcome := relay.MutationNotApplicable
	if kind == relay.KindMutation {
		outcome = relay.MutationApplied
	}
	return relay.Completion{Execution: execution, Outcome: outcome, PayloadDigest: sessions.PayloadDigest(payload)}
}

func TestDurableResumeKeepsTwoSameNamedWorkbooksDistinct(t *testing.T) {
	stateRoot := t.TempDir()
	clock := &externalClock{now: time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)}
	openRegistry := func() *sessions.Registry {
		continuity, err := sessions.OpenResumeStore(sessions.ResumeStoreConfig{
			Directory: filepath.Join(stateRoot, "sessions"),
			Now:       clock.Now,
		})
		if err != nil {
			t.Fatal(err)
		}
		registry, err := sessions.NewRegistry(sessions.Config{
			QueueCapacity:   4,
			ReconnectGrace:  time.Minute,
			Now:             clock.Now,
			ContinuityStore: continuity,
		})
		if err != nil {
			t.Fatal(err)
		}
		return registry
	}

	beforeRestart := openRegistry()
	bookA, credentialA, err := beforeRestart.RegisterNew("connection-a1", "Same Name.xlsx", "Sheet A")
	if err != nil {
		t.Fatal(err)
	}
	bookB, credentialB, err := beforeRestart.RegisterNew("connection-b1", "Same Name.xlsx", "Sheet B")
	if err != nil {
		t.Fatal(err)
	}
	if bookA.ID == bookB.ID || credentialA == credentialB {
		t.Fatalf("same-named workbooks shared identity: A=%+v B=%+v", bookA, bookB)
	}
	durableState, err := os.ReadFile(filepath.Join(stateRoot, "sessions", "sessions.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(durableState), "Same Name.xlsx") || strings.Contains(string(durableState), string(credentialA)) || strings.Contains(string(durableState), string(credentialB)) {
		t.Fatalf("durable continuity state contains display name or raw credential: %s", durableState)
	}
	if err := beforeRestart.Register(externalWorkbook("claimed-by-name", "connection-unsafe")); !errors.Is(err, sessions.ErrResumeRequired) {
		t.Fatalf("durable registry accepted unproved session: %v", err)
	}
	if err := beforeRestart.Close(); err != nil {
		t.Fatal(err)
	}

	afterRestart := openRegistry()
	defer afterRestart.Close()
	// Resume in the opposite order. Equal names cannot influence identity.
	resumedB, err := afterRestart.Resume(credentialB, "connection-b2", "Same Name.xlsx", "Sheet B2")
	if err != nil {
		t.Fatal(err)
	}
	resumedA, err := afterRestart.Resume(credentialA, "connection-a2", "Same Name.xlsx", "Sheet A2")
	if err != nil {
		t.Fatal(err)
	}
	if resumedA.ID != bookA.ID || resumedB.ID != bookB.ID {
		t.Fatalf("resume identities crossed: A=%s/%s B=%s/%s", resumedA.ID, bookA.ID, resumedB.ID, bookB.ID)
	}
	if _, err := afterRestart.Resume("", "connection-no-proof", "Same Name.xlsx", "Sheet1"); !errors.Is(err, sessions.ErrResumeCredentialInvalid) {
		t.Fatalf("resume without proof = %v", err)
	}
	if err := afterRestart.Reconnect(sessions.Workbook{ID: bookA.ID, ConnectionID: "connection-unproved", Name: "Same Name.xlsx"}); !errors.Is(err, sessions.ErrResumeRequired) {
		t.Fatalf("direct reconnect bypass = %v", err)
	}

	newRuntimeBook, _, err := afterRestart.RegisterNew("connection-c1", "Same Name.xlsx", "Sheet C")
	if err != nil {
		t.Fatal(err)
	}
	if newRuntimeBook.ID == bookA.ID || newRuntimeBook.ID == bookB.ID {
		t.Fatalf("new Add-in runtime inherited old session by name: %s", newRuntimeBook.ID)
	}
	if got := afterRestart.Sessions(); len(got) != 3 {
		t.Fatalf("sessions after resume/new runtime = %+v", got)
	}

	requestA := externalRequest(clock, relay.KindRead, "resume-a", string(bookA.ID), "delivery-a")
	requestB := externalRequest(clock, relay.KindRead, "resume-b", string(bookB.ID), "delivery-b")
	if _, err := afterRestart.Enqueue(requestA); err != nil {
		t.Fatal(err)
	}
	if _, err := afterRestart.Enqueue(requestB); err != nil {
		t.Fatal(err)
	}
	if _, err := afterRestart.Next(context.Background(), bookA.ID, "connection-b2"); !errors.Is(err, sessions.ErrSessionDisconnected) {
		t.Fatalf("cross-session connection accepted: %v", err)
	}
	deliveryA, err := afterRestart.Next(context.Background(), bookA.ID, "connection-a2")
	if err != nil || deliveryA.Snapshot.Correlation.RequestID != requestA.Correlation.RequestID {
		t.Fatalf("delivery A = (%+v, %v)", deliveryA, err)
	}
	deliveryB, err := afterRestart.Next(context.Background(), bookB.ID, "connection-b2")
	if err != nil || deliveryB.Snapshot.Correlation.RequestID != requestB.Correlation.RequestID {
		t.Fatalf("delivery B = (%+v, %v)", deliveryB, err)
	}
}

func cancelledExternalContext() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestRegistryExternalRoutesExplicitSessionsAndBoundsEachQueue(t *testing.T) {
	registry, clock := newExternalRegistry(t, 1)
	if err := registry.Register(externalWorkbook("a", "a-1")); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(externalWorkbook("b", "b-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Enqueue(externalRequest(clock, relay.KindRead, "for-a", "a", "delivery-a")); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Enqueue(externalRequest(clock, relay.KindRead, "for-b", "b", "delivery-b")); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Enqueue(externalRequest(clock, relay.KindRead, "overflow", "a", "overflow")); !errors.Is(err, sessions.ErrQueueFull) {
		t.Fatalf("overflow = %v, want ErrQueueFull", err)
	}
	if _, err := registry.Enqueue(externalRequest(clock, relay.KindRead, "missing", "no-such-session", "missing")); !errors.Is(err, sessions.ErrSessionNotFound) {
		t.Fatalf("missing target = %v, want ErrSessionNotFound", err)
	}

	b, err := registry.Next(context.Background(), "b", "b-1")
	if err != nil || b.Snapshot.Correlation.RequestID != "for-b" {
		t.Fatalf("session b delivery = (%+v, %v)", b.Snapshot, err)
	}
	a, err := registry.Next(context.Background(), "a", "a-1")
	if err != nil || a.Snapshot.Correlation.RequestID != "for-a" {
		t.Fatalf("session a delivery = (%+v, %v)", a.Snapshot, err)
	}
	if _, err := registry.Next(cancelledExternalContext(), "a", "b-1"); !errors.Is(err, sessions.ErrSessionDisconnected) {
		t.Fatalf("wrong connection must not receive another session's work: %v", err)
	}
}

func TestRegistryExternalCancellationAndLateMutationCompletion(t *testing.T) {
	registry, clock := newExternalRegistry(t, 2)
	if err := registry.Register(externalWorkbook("a", "a-1")); err != nil {
		t.Fatal(err)
	}
	queued := externalRequest(clock, relay.KindMutation, "queued", "a", "queued-delivery")
	queuedHandle, err := registry.Enqueue(queued)
	if err != nil {
		t.Fatal(err)
	}
	if result, err := queuedHandle.Wait(cancelledExternalContext()); !errors.Is(err, context.Canceled) || result.Snapshot.Transport != relay.TransportCancelled || result.Snapshot.Execution != relay.ExecutionNotStarted {
		t.Fatalf("queued cancellation = (%+v, %v)", result.Snapshot, err)
	}
	if _, err := registry.Snapshot(queued.Correlation.RequestID); !errors.Is(err, sessions.ErrRequestNotFound) {
		t.Fatalf("queued request remains routable: %v", err)
	}

	dispatched := externalRequest(clock, relay.KindMutation, "dispatched", "a", "sent-delivery")
	handle, err := registry.Enqueue(dispatched)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "a", "a-1"); err != nil {
		t.Fatal(err)
	}
	if result, err := handle.Wait(cancelledExternalContext()); !errors.Is(err, sessions.ErrOutcomeUnknown) || result.Snapshot.Execution != relay.ExecutionUnknown || result.Snapshot.Outcome != relay.MutationUnknown {
		t.Fatalf("post-dispatch cancellation = (%+v, %v)", result.Snapshot, err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("possibly dispatched mutation replayed: queued=%d", got)
	}
	payload := []byte(`{"late":true}`)
	if disposition, err := registry.Complete(dispatched.Correlation, externalCompletion(relay.KindMutation, relay.ExecutionSucceeded, payload), payload); err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("late completion = (%v, %v)", disposition, err)
	}
}

func TestRegistryExternalReconnectReplaysFreshReadOnce(t *testing.T) {
	registry, clock := newExternalRegistry(t, 2)
	if err := registry.Register(externalWorkbook("a", "a-1")); err != nil {
		t.Fatal(err)
	}
	req := externalRequest(clock, relay.KindRead, "read", "a", "first-delivery")
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	first, err := registry.Next(context.Background(), "a", "a-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Acknowledge(first.Snapshot.Correlation); err != nil {
		t.Fatal(err)
	}
	if err := registry.Reconnect(externalWorkbook("a", "a-2")); err != nil {
		t.Fatal(err)
	}
	if err := registry.Disconnect("a", "a-1"); err != nil {
		t.Fatal(err)
	}
	if got := registry.Sessions(); len(got) != 1 || !got[0].Connected || got[0].Workbook.ConnectionID != "a-2" {
		t.Fatalf("stale disconnect replaced new connection: %+v", got)
	}
	clock.Advance(4 * time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("read replayed before acknowledgement grace: queued=%d", got)
	}
	if err := registry.Reconnect(externalWorkbook("a", "a-3")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second)
	if _, err := registry.CleanupExpired(clock.Now()); err != nil {
		t.Fatal(err)
	}
	replayed, err := registry.Next(context.Background(), "a", "a-3")
	if err != nil {
		t.Fatal(err)
	}
	if replayed.Snapshot.Correlation.DeliveryID == first.Snapshot.Correlation.DeliveryID {
		t.Fatal("replay reused stale delivery id")
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("rapid reconnect produced more than one replay: queued=%d", got)
	}
	if err := registry.Acknowledge(first.Snapshot.Correlation); !errors.Is(err, relay.ErrStaleAcknowledgement) {
		t.Fatalf("old acknowledgement = %v, want stale", err)
	}
	oldPayload := []byte(`{"old":true}`)
	if _, err := registry.Complete(first.Snapshot.Correlation, externalCompletion(relay.KindRead, relay.ExecutionSucceeded, oldPayload), oldPayload); !errors.Is(err, relay.ErrStaleCompletion) {
		t.Fatalf("old completion = %v, want stale", err)
	}
	payload := []byte(`{"fresh":true}`)
	if _, err := registry.Complete(replayed.Snapshot.Correlation, externalCompletion(relay.KindRead, relay.ExecutionSucceeded, payload), payload); err != nil {
		t.Fatal(err)
	}
	if result, err := handle.Wait(context.Background()); err != nil || string(result.Payload) != string(payload) {
		t.Fatalf("fresh replay result = (%s, %v)", result.Payload, err)
	}
}

func TestRegistryExternalDoesNotReplayReadAfterDeadline(t *testing.T) {
	registry, clock := newExternalRegistry(t, 1)
	if err := registry.Register(externalWorkbook("a", "a-1")); err != nil {
		t.Fatal(err)
	}
	req := externalRequest(clock, relay.KindRead, "expired-read", "a", "delivery")
	req.Deadline = clock.Now().Add(4 * time.Second)
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Next(context.Background(), "a", "a-1"); err != nil {
		t.Fatal(err)
	}
	if err := registry.Reconnect(externalWorkbook("a", "a-2")); err != nil {
		t.Fatal(err)
	}
	clock.Advance(5 * time.Second)
	if cleaned, err := registry.CleanupExpired(clock.Now()); err != nil || cleaned != 1 {
		t.Fatalf("expiry maintenance = (%d, %v)", cleaned, err)
	}
	if result, err := handle.Wait(context.Background()); !errors.Is(err, sessions.ErrRequestExpired) || result.Snapshot.Transport == relay.TransportQueued {
		t.Fatalf("expired read result = (%+v, %v)", result.Snapshot, err)
	}
	if got := registry.Sessions()[0].Queued; got != 0 {
		t.Fatalf("expired read replayed: queued=%d", got)
	}
}

func TestRegistryExternalCurrentDisconnectExpiresAfterReconnectGrace(t *testing.T) {
	registry, clock := newExternalRegistry(t, 1)
	if err := registry.Register(externalWorkbook("a", "a-1")); err != nil {
		t.Fatal(err)
	}
	req := externalRequest(clock, relay.KindRead, "disconnected-read", "a", "delivery")
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Disconnect("a", "a-1"); err != nil {
		t.Fatal(err)
	}
	if got := registry.Sessions(); len(got) != 1 || got[0].Connected || got[0].Queued != 1 {
		t.Fatalf("current disconnect state = %+v", got)
	}
	clock.Advance(21 * time.Second)
	if cleaned, err := registry.CleanupExpired(clock.Now()); err != nil || cleaned != 1 {
		t.Fatalf("reconnect grace cleanup = (%d, %v)", cleaned, err)
	}
	if result, err := handle.Wait(context.Background()); !errors.Is(err, sessions.ErrSessionDisconnected) || result.Snapshot.Transport != relay.TransportCancelled {
		t.Fatalf("disconnected queued result = (%+v, %v)", result.Snapshot, err)
	}
	if got := registry.Sessions(); len(got) != 1 || got[0].Queued != 0 || got[0].Active != 0 {
		t.Fatalf("expired disconnected session retained active work: %+v", got)
	}
}

func TestRegistryExternalExpiryBeforeNextAndPayloadDigest(t *testing.T) {
	registry, clock := newExternalRegistry(t, 1)
	if err := registry.Register(externalWorkbook("a", "a-1")); err != nil {
		t.Fatal(err)
	}
	req := externalRequest(clock, relay.KindMutation, "deadline", "a", "delivery")
	req.Deadline = clock.Now().Add(time.Second)
	handle, err := registry.Enqueue(req)
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Second)
	nextContext, cancelNext := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelNext()
	if _, err := registry.Next(nextContext, "a", "a-1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired command delivered: %v", err)
	}
	if result, err := handle.Wait(context.Background()); !errors.Is(err, sessions.ErrRequestExpired) || result.Snapshot.Execution != relay.ExecutionNotStarted {
		t.Fatalf("deadline before Next = (%+v, %v)", result.Snapshot, err)
	}

	valid := externalRequest(clock, relay.KindRead, "digest", "a", "second-delivery")
	valid.Deadline = clock.Now().Add(time.Minute)
	if _, err := registry.Enqueue(valid); err != nil {
		t.Fatal(err)
	}
	delivery, err := registry.Next(context.Background(), "a", "a-1")
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"actual":true}`)
	wrong := externalCompletion(relay.KindRead, relay.ExecutionSucceeded, []byte(`{"different":true}`))
	if _, err := registry.Complete(delivery.Snapshot.Correlation, wrong, payload); !errors.Is(err, relay.ErrInvalidCompletion) {
		t.Fatalf("payload digest mismatch = %v, want invalid completion", err)
	}
}

func TestRegistryExternalCloseUnblocksConcurrentWaiters(t *testing.T) {
	registry, clock := newExternalRegistry(t, 16)
	if err := registry.Register(externalWorkbook("a", "a-1")); err != nil {
		t.Fatal(err)
	}
	const callers = 16
	handles := make([]*sessions.Handle, 0, callers)
	for i := range callers {
		handle, err := registry.Enqueue(externalRequest(clock, relay.KindRead, fmt.Sprintf("wait-%d", i), "a", fmt.Sprintf("delivery-%d", i)))
		if err != nil {
			t.Fatal(err)
		}
		handles = append(handles, handle)
	}
	start := make(chan struct{})
	errs := make(chan error, callers)
	var ready sync.WaitGroup
	ready.Add(callers)
	for _, handle := range handles {
		go func(handle *sessions.Handle) {
			ready.Done()
			<-start
			_, err := handle.Wait(context.Background())
			errs <- err
		}(handle)
	}
	ready.Wait()
	close(start)
	if err := registry.Close(); err != nil {
		t.Fatal(err)
	}
	for range callers {
		if err := <-errs; !errors.Is(err, sessions.ErrClosed) {
			t.Fatalf("Wait after close = %v, want ErrClosed", err)
		}
	}
}
