package relay

import (
	"errors"
	"fmt"
	"sync"
)

var (
	// ErrInvalidCorrelation indicates a missing or category-incompatible
	// correlation identifier.
	ErrInvalidCorrelation = errors.New("invalid request correlation")
	// ErrInvalidTransition indicates an event that cannot occur in the current
	// lifecycle state.
	ErrInvalidTransition = errors.New("invalid lifecycle transition")
	// ErrCorrelationMismatch indicates a message for another request, session,
	// nonce, or operation.
	ErrCorrelationMismatch = errors.New("correlation mismatch")
	// ErrStaleAcknowledgement indicates an acknowledgement for an obsolete or
	// already settled delivery.
	ErrStaleAcknowledgement = errors.New("stale acknowledgement")
	// ErrStaleCompletion indicates a result for an obsolete delivery.
	ErrStaleCompletion = errors.New("stale completion")
	// ErrConflictingCompletion indicates a terminal completion whose outcome or
	// payload fingerprint differs from the original terminal completion.
	ErrConflictingCompletion = errors.New("conflicting completion")
	// ErrInvalidCompletion indicates a completion that is not terminal or lacks
	// a stable payload fingerprint.
	ErrInvalidCompletion = errors.New("invalid completion")
)

type (
	RequestID   string
	SessionID   string
	Nonce       string
	DeliveryID  string
	OperationID string
)

// RequestKind distinguishes replayable reads from mutations that must not be
// re-delivered after possible dispatch.
type RequestKind string

const (
	KindRead     RequestKind = "read"
	KindMutation RequestKind = "mutation"
)

// TransportState records delivery lifecycle independently of the observed
// Office execution outcome.
type TransportState string

const (
	TransportQueued             TransportState = "queued"
	TransportPossiblyDispatched TransportState = "possibly_dispatched"
	TransportAcknowledged       TransportState = "acknowledged"
	TransportTerminal           TransportState = "terminal"
	TransportCancelled          TransportState = "cancelled"
)

// ExecutionState is intentionally conservative: a timeout after dispatch
// cannot prove that Excel did not apply a mutation.
type ExecutionState string

const (
	ExecutionNotStarted ExecutionState = "not_started"
	ExecutionRunning    ExecutionState = "running"
	ExecutionSucceeded  ExecutionState = "succeeded"
	ExecutionFailed     ExecutionState = "failed"
	ExecutionUnknown    ExecutionState = "unknown"
)

// MutationOutcome describes what is known about workbook effects independently
// of whether the handler returned success or failure. It is not applicable to
// reads.
type MutationOutcome string

const (
	MutationNotApplied    MutationOutcome = "not_applied"
	MutationApplied       MutationOutcome = "applied"
	MutationUnknown       MutationOutcome = "unknown"
	MutationNotApplicable MutationOutcome = "not_applicable"
)

// Correlation identifies exactly one currently deliverable request. A replayed
// read retains RequestID, SessionID, and Nonce but receives a new DeliveryID.
type Correlation struct {
	RequestID   RequestID
	SessionID   SessionID
	Nonce       Nonce
	DeliveryID  DeliveryID
	OperationID OperationID
}

// Completion contains the terminal execution outcome and a stable digest of
// the response payload. The lifecycle stores only the digest, never payload.
type Completion struct {
	Execution     ExecutionState
	Outcome       MutationOutcome
	PayloadDigest string
}

// CompletionDisposition tells callers whether an incoming terminal result was
// newly accepted or an idempotent repeat that should still be acknowledged.
type CompletionDisposition string

const (
	CompletionApplied   CompletionDisposition = "applied"
	CompletionDuplicate CompletionDisposition = "duplicate"
)

// Snapshot is an immutable view suitable for a registry or delivery queue.
type Snapshot struct {
	Correlation Correlation
	Kind        RequestKind
	Transport   TransportState
	Execution   ExecutionState
	Outcome     MutationOutcome
}

// Lifecycle is a small, concurrency-safe state machine. It owns no network
// connection, journal, queue, or result body.
type Lifecycle struct {
	mu          sync.RWMutex
	correlation Correlation
	kind        RequestKind
	transport   TransportState
	execution   ExecutionState
	outcome     MutationOutcome
	completion  *Completion
}

// NewLifecycle creates a queued request. kind is selected by trusted
// orchestration after protocol validation, never from an untrusted wire field.
// Mutations require an operation ID; reads must not claim one because they have
// no mutation deduplication identity.
func NewLifecycle(kind RequestKind, correlation Correlation) (*Lifecycle, error) {
	if err := validateCorrelation(kind, correlation); err != nil {
		return nil, err
	}
	outcome := MutationNotApplicable
	if kind == KindMutation {
		outcome = MutationNotApplied
	}
	return &Lifecycle{
		correlation: correlation,
		kind:        kind,
		transport:   TransportQueued,
		execution:   ExecutionNotStarted,
		outcome:     outcome,
	}, nil
}

// Snapshot returns the current lifecycle state without exposing mutable data.
func (l *Lifecycle) Snapshot() Snapshot {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return Snapshot{
		Correlation: l.correlation,
		Kind:        l.kind,
		Transport:   l.transport,
		Execution:   l.execution,
		Outcome:     l.outcome,
	}
}

// MarkPossiblyDispatched records the conservative transition before network
// delivery. A mutation cannot be replayed after this point, even without ACK.
func (l *Lifecycle) MarkPossiblyDispatched() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.transport != TransportQueued {
		return transitionError(l.transport, "possibly dispatched")
	}
	l.transport = TransportPossiblyDispatched
	if l.kind == KindMutation {
		l.outcome = MutationUnknown
	}
	return nil
}

// CancelBeforeDispatch removes only a queued request. Cancellation after
// possible dispatch cancels a caller's wait outside this lifecycle instead.
func (l *Lifecycle) CancelBeforeDispatch() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.transport != TransportQueued {
		return transitionError(l.transport, "cancelled")
	}
	l.transport = TransportCancelled
	return nil
}

// Acknowledge records Add-in receipt for the current delivery. An ACK received
// after an unknown mutation outcome cannot make that outcome known again.
func (l *Lifecycle) Acknowledge(correlation Correlation) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.validateCurrentCorrelation(correlation, ErrStaleAcknowledgement); err != nil {
		return err
	}
	if l.transport != TransportPossiblyDispatched {
		return fmt.Errorf("%w: %s", ErrStaleAcknowledgement, l.transport)
	}
	l.transport = TransportAcknowledged
	if l.execution == ExecutionNotStarted {
		l.execution = ExecutionRunning
	}
	return nil
}

// MarkUnknown records that a dispatched mutation's outcome cannot yet be
// established. Its transport state stays live so a late terminal result remains
// legal and can settle the operation.
func (l *Lifecycle) MarkUnknown() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.kind != KindMutation || (l.transport != TransportPossiblyDispatched && l.transport != TransportAcknowledged) {
		return transitionError(l.transport, "unknown")
	}
	l.execution = ExecutionUnknown
	return nil
}

// ReplayRead abandons a read's old delivery after reconnect grace. It preserves
// request/session/nonce identity, replaces delivery ID, and returns to queued;
// late messages for the former delivery are rejected as stale.
func (l *Lifecycle) ReplayRead(deliveryID DeliveryID) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.kind != KindRead || (l.transport != TransportPossiblyDispatched && l.transport != TransportAcknowledged) {
		return transitionError(l.transport, "replay read")
	}
	if deliveryID == "" || deliveryID == l.correlation.DeliveryID {
		return fmt.Errorf("%w: replay delivery id", ErrInvalidCorrelation)
	}
	l.correlation.DeliveryID = deliveryID
	l.transport = TransportQueued
	l.execution = ExecutionNotStarted
	return nil
}

// Complete accepts terminal Add-in output from either a possibly dispatched or
// acknowledged request. Repeated identical output is an idempotent duplicate;
// different output for the same correlation is rejected without overwriting it.
func (l *Lifecycle) Complete(correlation Correlation, completion Completion) (CompletionDisposition, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.validateCurrentCorrelation(correlation, ErrStaleCompletion); err != nil {
		return "", err
	}
	if err := validateCompletion(l.kind, completion); err != nil {
		return "", err
	}
	if l.transport == TransportTerminal {
		if *l.completion == completion {
			return CompletionDuplicate, nil
		}
		return "", fmt.Errorf("%w: terminal result differs", ErrConflictingCompletion)
	}
	if l.transport != TransportPossiblyDispatched && l.transport != TransportAcknowledged {
		return "", transitionError(l.transport, "terminal completion")
	}
	l.transport = TransportTerminal
	l.execution = completion.Execution
	l.outcome = completion.Outcome
	l.completion = &completion
	return CompletionApplied, nil
}

func validateCorrelation(kind RequestKind, correlation Correlation) error {
	if correlation.RequestID == "" || correlation.SessionID == "" || correlation.Nonce == "" || correlation.DeliveryID == "" {
		return fmt.Errorf("%w: request, session, nonce, and delivery ids are required", ErrInvalidCorrelation)
	}
	switch kind {
	case KindMutation:
		if correlation.OperationID == "" {
			return fmt.Errorf("%w: mutation operation id is required", ErrInvalidCorrelation)
		}
	case KindRead:
		if correlation.OperationID != "" {
			return fmt.Errorf("%w: read must not have operation id", ErrInvalidCorrelation)
		}
	default:
		return fmt.Errorf("%w: request kind %q", ErrInvalidCorrelation, kind)
	}
	return nil
}

func validateCompletion(kind RequestKind, completion Completion) error {
	if completion.PayloadDigest == "" {
		return fmt.Errorf("%w: payload digest is required", ErrInvalidCompletion)
	}
	if completion.Execution != ExecutionSucceeded && completion.Execution != ExecutionFailed {
		return fmt.Errorf("%w: execution state %q is not terminal", ErrInvalidCompletion, completion.Execution)
	}
	if kind == KindRead {
		if completion.Outcome != MutationNotApplicable {
			return fmt.Errorf("%w: read outcome %q", ErrInvalidCompletion, completion.Outcome)
		}
		return nil
	}
	if completion.Execution == ExecutionSucceeded && completion.Outcome != MutationApplied {
		return fmt.Errorf("%w: successful mutation outcome %q", ErrInvalidCompletion, completion.Outcome)
	}
	if completion.Outcome != MutationNotApplied && completion.Outcome != MutationApplied && completion.Outcome != MutationUnknown {
		return fmt.Errorf("%w: failed mutation outcome %q", ErrInvalidCompletion, completion.Outcome)
	}
	return nil
}

func (l *Lifecycle) validateCurrentCorrelation(correlation Correlation, stale error) error {
	if l.correlation.RequestID != correlation.RequestID ||
		l.correlation.SessionID != correlation.SessionID ||
		l.correlation.Nonce != correlation.Nonce ||
		l.correlation.OperationID != correlation.OperationID {
		return fmt.Errorf("%w: request/session/nonce/operation differ", ErrCorrelationMismatch)
	}
	if l.correlation.DeliveryID != correlation.DeliveryID {
		return fmt.Errorf("%w: delivery id", stale)
	}
	return nil
}

func transitionError(current TransportState, event string) error {
	return fmt.Errorf("%w: cannot %s from %s", ErrInvalidTransition, event, current)
}
