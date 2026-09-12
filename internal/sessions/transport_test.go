package sessions

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/relay"
)

func TestTransportBackendDrivesRegistryLifecycle(t *testing.T) {
	registry, clock := newTestRegistry(t, 2)
	if err := registry.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	queued := request(clock, relay.KindRead, "request-a", "session-a", "delivery-a")
	handle, err := registry.Enqueue(queued)
	if err != nil {
		t.Fatal(err)
	}
	backend := TransportBackend{Registry: registry}
	delivery, err := backend.NextDelivery(context.Background(), "session-a", "connection-a")
	if err != nil {
		t.Fatal(err)
	}
	if delivery.Snapshot.Correlation != queued.Correlation || string(delivery.Payload) != string(queued.Payload) {
		t.Fatalf("delivery = %+v payload %q", delivery.Snapshot, delivery.Payload)
	}
	if err := backend.AcknowledgeDelivery(queued.Correlation); err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"version":"1.0.0","ok":true}`)
	terminal := relay.Completion{
		Execution:     relay.ExecutionSucceeded,
		Outcome:       relay.MutationNotApplicable,
		PayloadDigest: PayloadDigest(payload),
	}
	if disposition, err := backend.CompleteDelivery(queued.Correlation, terminal, payload, relay.TransportRecovery{}); err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("CompleteDelivery = (%q, %v), want applied", disposition, err)
	}
	result, err := handle.Wait(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if result.Snapshot.Transport != relay.TransportTerminal || string(result.Payload) != string(payload) {
		t.Fatalf("wait result = %+v payload %q", result.Snapshot, result.Payload)
	}
	if err := backend.DisconnectStream("session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	if registry.Sessions()[0].Connected {
		t.Fatal("stream disconnect did not mark current session disconnected")
	}
}

func TestTransportBackendMapsCorrelationErrors(t *testing.T) {
	registry, _ := newTestRegistry(t, 1)
	backend := TransportBackend{Registry: registry}
	if err := backend.AcknowledgeDelivery(relay.Correlation{RequestID: "missing"}); !errors.Is(err, relay.ErrTransportNotFound) {
		t.Fatalf("missing acknowledgement error = %v, want not found", err)
	}
	if err := (TransportBackend{}).DisconnectStream("session-a", "connection-a"); !errors.Is(err, relay.ErrTransportUnavailable) {
		t.Fatalf("nil registry error = %v, want unavailable", err)
	}
}

func TestTransportBackendAcceptsLateMutationResultAfterRestart(t *testing.T) {
	stateDirectory := t.TempDir()
	now := time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)
	openRegistry := func() *Registry {
		store, err := operations.Open(operations.Config{Directory: filepath.Join(stateDirectory, "operations"), Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		registry, err := NewRegistry(Config{OperationStore: store, Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		return registry
	}

	first := openRegistry()
	if err := first.Register(workbook("session-a", "connection-a")); err != nil {
		t.Fatal(err)
	}
	correlation := relay.Correlation{
		RequestID:   "request-a",
		SessionID:   "session-a",
		Nonce:       "nonce-a",
		DeliveryID:  "delivery-a",
		OperationID: "operation-a",
	}
	_, err := first.Enqueue(Request{
		Correlation: correlation,
		Kind:        relay.KindMutation,
		Payload:     []byte(`{"version":"1.0.0"}`),
		Tool:        "set_range",
		Arguments:   []byte(`{"operation_id":"operation-a"}`),
		Deadline:    now.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Next(context.Background(), "session-a", "connection-a"); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second := openRegistry()
	t.Cleanup(func() { _ = second.Close() })
	payload := []byte(`{"version":"1.0.0","ok":true}`)
	completion := relay.Completion{
		Execution:     relay.ExecutionSucceeded,
		Outcome:       relay.MutationApplied,
		PayloadDigest: PayloadDigest(payload),
	}
	disposition, err := (TransportBackend{Registry: second}).CompleteDelivery(correlation, completion, payload, relay.TransportRecovery{})
	if err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("late CompleteDelivery = (%q, %v), want applied", disposition, err)
	}
	status, err := second.OperationStatus("operation-a")
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Execution != relay.ExecutionSucceeded || status.Record.Outcome != relay.MutationApplied {
		t.Fatalf("late status = %s/%s", status.Record.Execution, status.Record.Outcome)
	}
}
