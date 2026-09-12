package relay

import (
	"errors"
	"testing"
)

func mutationCorrelation() Correlation {
	return Correlation{
		RequestID:   "request-1",
		SessionID:   "session-1",
		Nonce:       "nonce-1",
		DeliveryID:  "delivery-1",
		OperationID: "operation-1",
	}
}

func readCorrelation() Correlation {
	return Correlation{
		RequestID:  "request-1",
		SessionID:  "session-1",
		Nonce:      "nonce-1",
		DeliveryID: "delivery-1",
	}
}

func TestMutationLifecycleSeparatesTransportFromExecution(t *testing.T) {
	lifecycle, err := NewLifecycle(KindMutation, mutationCorrelation())
	if err != nil {
		t.Fatal(err)
	}
	assertSnapshot(t, lifecycle.Snapshot(), TransportQueued, ExecutionNotStarted, MutationNotApplied)

	if err := lifecycle.MarkPossiblyDispatched(); err != nil {
		t.Fatal(err)
	}
	assertSnapshot(t, lifecycle.Snapshot(), TransportPossiblyDispatched, ExecutionNotStarted, MutationUnknown)

	if err := lifecycle.Acknowledge(mutationCorrelation()); err != nil {
		t.Fatal(err)
	}
	assertSnapshot(t, lifecycle.Snapshot(), TransportAcknowledged, ExecutionRunning, MutationUnknown)

	completion := Completion{Execution: ExecutionSucceeded, Outcome: MutationApplied, PayloadDigest: "digest-1"}
	disposition, err := lifecycle.Complete(mutationCorrelation(), completion)
	if err != nil {
		t.Fatal(err)
	}
	if disposition != CompletionApplied {
		t.Fatalf("completion disposition = %v, want applied", disposition)
	}
	assertSnapshot(t, lifecycle.Snapshot(), TransportTerminal, ExecutionSucceeded, MutationApplied)
}

func TestQueuedMutationCanBeCancelledBeforeDispatchOnly(t *testing.T) {
	lifecycle, err := NewLifecycle(KindMutation, mutationCorrelation())
	if err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.CancelBeforeDispatch(); err != nil {
		t.Fatal(err)
	}
	assertSnapshot(t, lifecycle.Snapshot(), TransportCancelled, ExecutionNotStarted, MutationNotApplied)
	if err := lifecycle.MarkPossiblyDispatched(); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("dispatch after cancellation error = %v, want invalid transition", err)
	}
}

func TestPostDispatchMutationUnknownAcceptsLateCompletion(t *testing.T) {
	lifecycle, err := NewLifecycle(KindMutation, mutationCorrelation())
	if err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.MarkPossiblyDispatched(); err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.MarkUnknown(); err != nil {
		t.Fatal(err)
	}
	assertSnapshot(t, lifecycle.Snapshot(), TransportPossiblyDispatched, ExecutionUnknown, MutationUnknown)

	if err := lifecycle.Acknowledge(mutationCorrelation()); err != nil {
		t.Fatal(err)
	}
	assertSnapshot(t, lifecycle.Snapshot(), TransportAcknowledged, ExecutionUnknown, MutationUnknown)

	disposition, err := lifecycle.Complete(mutationCorrelation(), Completion{
		Execution:     ExecutionSucceeded,
		Outcome:       MutationApplied,
		PayloadDigest: "digest-1",
	})
	if err != nil || disposition != CompletionApplied {
		t.Fatalf("late complete = (%v, %v), want (applied, nil)", disposition, err)
	}
	assertSnapshot(t, lifecycle.Snapshot(), TransportTerminal, ExecutionSucceeded, MutationApplied)
}

func TestAcknowledgeRejectsStaleDelivery(t *testing.T) {
	lifecycle, err := NewLifecycle(KindMutation, mutationCorrelation())
	if err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.MarkPossiblyDispatched(); err != nil {
		t.Fatal(err)
	}
	stale := mutationCorrelation()
	stale.DeliveryID = "delivery-older"
	if err := lifecycle.Acknowledge(stale); !errors.Is(err, ErrStaleAcknowledgement) {
		t.Fatalf("stale acknowledgement error = %v, want stale acknowledgement", err)
	}
}

func TestCompletionIsIdempotentButRejectsConflict(t *testing.T) {
	lifecycle, err := NewLifecycle(KindMutation, mutationCorrelation())
	if err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.MarkPossiblyDispatched(); err != nil {
		t.Fatal(err)
	}
	completion := Completion{Execution: ExecutionFailed, Outcome: MutationApplied, PayloadDigest: "digest-1"}
	if _, err := lifecycle.Complete(mutationCorrelation(), completion); err != nil {
		t.Fatal(err)
	}
	if disposition, err := lifecycle.Complete(mutationCorrelation(), completion); err != nil || disposition != CompletionDuplicate {
		t.Fatalf("duplicate completion = (%v, %v), want (duplicate, nil)", disposition, err)
	}
	if _, err := lifecycle.Complete(mutationCorrelation(), Completion{
		Execution:     ExecutionFailed,
		Outcome:       MutationUnknown,
		PayloadDigest: "digest-1",
	}); !errors.Is(err, ErrConflictingCompletion) {
		t.Fatalf("outcome-conflicting completion error = %v, want conflict", err)
	}
	if _, err := lifecycle.Complete(mutationCorrelation(), Completion{
		Execution:     ExecutionFailed,
		Outcome:       MutationApplied,
		PayloadDigest: "other-digest",
	}); !errors.Is(err, ErrConflictingCompletion) {
		t.Fatalf("conflicting completion error = %v, want conflict", err)
	}
}

func TestReadReplayChangesDeliveryAndMakesOldMessagesStale(t *testing.T) {
	lifecycle, err := NewLifecycle(KindRead, readCorrelation())
	if err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.MarkPossiblyDispatched(); err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.Acknowledge(readCorrelation()); err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.ReplayRead("delivery-2"); err != nil {
		t.Fatal(err)
	}
	snapshot := lifecycle.Snapshot()
	assertSnapshot(t, snapshot, TransportQueued, ExecutionNotStarted, MutationNotApplicable)
	if snapshot.Correlation.DeliveryID != "delivery-2" {
		t.Fatalf("replayed delivery id = %q, want delivery-2", snapshot.Correlation.DeliveryID)
	}
	if err := lifecycle.Acknowledge(readCorrelation()); !errors.Is(err, ErrStaleAcknowledgement) {
		t.Fatalf("old delivery acknowledgement error = %v, want stale acknowledgement", err)
	}
	if _, err := lifecycle.Complete(readCorrelation(), Completion{
		Execution:     ExecutionSucceeded,
		Outcome:       MutationNotApplicable,
		PayloadDigest: "old-delivery-result",
	}); !errors.Is(err, ErrStaleCompletion) {
		t.Fatalf("old delivery completion error = %v, want stale completion", err)
	}
	if err := lifecycle.ReplayRead("delivery-3"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("rapid replay error = %v, want invalid transition", err)
	}
	if err := lifecycle.MarkPossiblyDispatched(); err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.Acknowledge(snapshot.Correlation); err != nil {
		t.Fatal(err)
	}
}

func TestReadCannotBecomeUnknownAndMutationCannotReplay(t *testing.T) {
	read, err := NewLifecycle(KindRead, readCorrelation())
	if err != nil {
		t.Fatal(err)
	}
	if err := read.MarkPossiblyDispatched(); err != nil {
		t.Fatal(err)
	}
	if err := read.MarkUnknown(); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("read unknown error = %v, want invalid transition", err)
	}

	mutation, err := NewLifecycle(KindMutation, mutationCorrelation())
	if err != nil {
		t.Fatal(err)
	}
	if err := mutation.ReplayRead("delivery-2"); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("mutation replay error = %v, want invalid transition", err)
	}
}

func TestCorrelationRequiresOperationOnlyForMutations(t *testing.T) {
	if _, err := NewLifecycle(KindMutation, readCorrelation()); !errors.Is(err, ErrInvalidCorrelation) {
		t.Fatalf("mutation without operation id error = %v, want invalid correlation", err)
	}
	withOperation := readCorrelation()
	withOperation.OperationID = "operation-1"
	if _, err := NewLifecycle(KindRead, withOperation); !errors.Is(err, ErrInvalidCorrelation) {
		t.Fatalf("read with operation id error = %v, want invalid correlation", err)
	}
}

func TestMutationFailureOutcomesRemainIndependentFromExecutionFailure(t *testing.T) {
	for _, outcome := range []MutationOutcome{MutationNotApplied, MutationApplied, MutationUnknown} {
		t.Run(string(outcome), func(t *testing.T) {
			lifecycle, err := NewLifecycle(KindMutation, mutationCorrelation())
			if err != nil {
				t.Fatal(err)
			}
			if err := lifecycle.MarkPossiblyDispatched(); err != nil {
				t.Fatal(err)
			}
			if _, err := lifecycle.Complete(mutationCorrelation(), Completion{
				Execution:     ExecutionFailed,
				Outcome:       outcome,
				PayloadDigest: "digest-" + string(outcome),
			}); err != nil {
				t.Fatalf("failed mutation with outcome %q: %v", outcome, err)
			}
			assertSnapshot(t, lifecycle.Snapshot(), TransportTerminal, ExecutionFailed, outcome)
		})
	}
}

func TestCompletionRejectsImpossibleOutcomeCombinations(t *testing.T) {
	tests := []Completion{
		{Execution: ExecutionSucceeded, Outcome: MutationUnknown, PayloadDigest: "success-unknown"},
		{Execution: ExecutionFailed, Outcome: MutationNotApplicable, PayloadDigest: "failed-na"},
	}
	for _, completion := range tests {
		lifecycle, err := NewLifecycle(KindMutation, mutationCorrelation())
		if err != nil {
			t.Fatal(err)
		}
		if err := lifecycle.MarkPossiblyDispatched(); err != nil {
			t.Fatal(err)
		}
		if _, err := lifecycle.Complete(mutationCorrelation(), completion); !errors.Is(err, ErrInvalidCompletion) {
			t.Fatalf("completion %+v error = %v, want invalid completion", completion, err)
		}
	}
}

func TestReadCompletionRequiresNotApplicableOutcome(t *testing.T) {
	lifecycle, err := NewLifecycle(KindRead, readCorrelation())
	if err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.MarkPossiblyDispatched(); err != nil {
		t.Fatal(err)
	}
	if _, err := lifecycle.Complete(readCorrelation(), Completion{
		Execution:     ExecutionSucceeded,
		Outcome:       MutationApplied,
		PayloadDigest: "read-result",
	}); !errors.Is(err, ErrInvalidCompletion) {
		t.Fatalf("read completion outcome error = %v, want invalid completion", err)
	}
}

func TestCompleteRejectsEachMismatchedCorrelationField(t *testing.T) {
	fields := []struct {
		name   string
		change func(*Correlation)
	}{
		{"request", func(c *Correlation) { c.RequestID = "other-request" }},
		{"session", func(c *Correlation) { c.SessionID = "other-session" }},
		{"nonce", func(c *Correlation) { c.Nonce = "other-nonce" }},
		{"operation", func(c *Correlation) { c.OperationID = "other-operation" }},
	}
	for _, field := range fields {
		t.Run(field.name, func(t *testing.T) {
			lifecycle, err := NewLifecycle(KindMutation, mutationCorrelation())
			if err != nil {
				t.Fatal(err)
			}
			if err := lifecycle.MarkPossiblyDispatched(); err != nil {
				t.Fatal(err)
			}
			correlation := mutationCorrelation()
			field.change(&correlation)
			if _, err := lifecycle.Complete(correlation, Completion{
				Execution:     ExecutionSucceeded,
				Outcome:       MutationApplied,
				PayloadDigest: "digest-1",
			}); !errors.Is(err, ErrCorrelationMismatch) {
				t.Fatalf("mismatched %s error = %v, want correlation mismatch", field.name, err)
			}
		})
	}
}

func assertSnapshot(t *testing.T, snapshot Snapshot, transport TransportState, execution ExecutionState, outcome MutationOutcome) {
	t.Helper()
	if snapshot.Transport != transport || snapshot.Execution != execution || snapshot.Outcome != outcome {
		t.Fatalf("snapshot = (%v, %v, %v), want (%v, %v, %v)", snapshot.Transport, snapshot.Execution, snapshot.Outcome, transport, execution, outcome)
	}
}
