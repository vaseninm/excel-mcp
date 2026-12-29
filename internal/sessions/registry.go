// Package sessions manages connected workbook sessions and their bounded,
// explicitly targeted delivery queues.
package sessions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/relay"
)

const defaultQueueCapacity = 64
const defaultAckReplayGrace = 5 * time.Second

var (
	ErrClosed              = errors.New("session registry closed")
	ErrInvalidSession      = errors.New("invalid workbook session")
	ErrSessionExists       = errors.New("workbook session already connected")
	ErrSessionNotFound     = errors.New("workbook session not found")
	ErrSessionDisconnected = errors.New("workbook session disconnected")
	ErrQueueFull           = errors.New("workbook delivery queue full")
	ErrRequestExists       = errors.New("request already exists")
	ErrRequestNotFound     = errors.New("request not found")
	ErrRequestExpired      = errors.New("request expired")
	ErrOutcomeUnknown      = errors.New("mutation outcome unknown")
	ErrJournalUnavailable  = errors.New("operation journal unavailable")
	ErrOperationKnown      = errors.New("operation already known")
	ErrResumeUnavailable   = errors.New("session continuity store unavailable")
	ErrResumeRequired      = errors.New("session resume credential required")
	ErrInsecurePermissions = errors.New("session state permissions are not owner-only")
)

// ConnectionID identifies one concrete Add-in connection. It prevents a stale
// stream teardown from disconnecting a newer connection for the same session.
type ConnectionID string

// Config controls bounded queues and reconnect behavior.
type Config struct {
	QueueCapacity   int
	ReconnectGrace  time.Duration
	AckReplayGrace  time.Duration
	Now             func() time.Time
	NewDeliveryID   func() (relay.DeliveryID, error)
	OperationStore  operations.Store
	ContinuityStore ContinuityStore
}

// Workbook identifies a connected Add-in workbook. Routing always uses ID;
// Name is display metadata and is never a fallback target.
type Workbook struct {
	ID           relay.SessionID
	ConnectionID ConnectionID
	Name         string
	ActiveSheet  string
}

// Request is an explicitly targeted command ready for queueing.
type Request struct {
	Correlation relay.Correlation
	Kind        relay.RequestKind
	Payload     json.RawMessage
	Tool        string
	Arguments   json.RawMessage
	Recovery    operations.Recovery
	Deadline    time.Time
}

// Delivery is returned only after the lifecycle has been conservatively marked
// possibly dispatched.
type Delivery struct {
	Snapshot relay.Snapshot
	Payload  json.RawMessage
}

// Result is the terminal state delivered to a waiting caller.
type Result struct {
	Snapshot relay.Snapshot
	Payload  json.RawMessage
}

// SessionSnapshot is an immutable registry view.
type SessionSnapshot struct {
	Workbook       Workbook
	Connected      bool
	DisconnectedAt time.Time
	Queued         int
	Active         int
}

// Registry owns no goroutines or timers. Callers drive delivery with Next and
// periodic expiry with CleanupExpired.
type Registry struct {
	mu              sync.Mutex
	queueCapacity   int
	reconnectGrace  time.Duration
	ackReplayGrace  time.Duration
	now             func() time.Time
	newDeliveryID   func() (relay.DeliveryID, error)
	operationStore  operations.Store
	continuityStore ContinuityStore
	sessions        map[relay.SessionID]*session
	requests        map[relay.RequestID]*entry
	closed          bool
	draining        bool
	drainChanged    chan struct{}
}

type session struct {
	workbook       Workbook
	connected      bool
	disconnectedAt time.Time
	graceExpired   bool
	queue          []*entry
	active         int
	wake           chan struct{}
	epoch          uint64
}

type entry struct {
	lifecycle          *relay.Lifecycle
	tool               string
	payload            json.RawMessage
	deadline           time.Time
	result             chan waitResult
	notified           bool
	detached           bool
	active             bool
	expired            bool
	dispatchedAt       time.Time
	replayDue          time.Time
	replayEpoch        uint64
	recovery           operations.Recovery
	restoreTokenDigest [sha256.Size]byte
	hasRestoreToken    bool
	authorizedRestore  *relay.RestoreTokenClaims
}

type waitResult struct {
	result Result
	err    error
}

// Handle waits for one request without giving the caller mutable registry
// state.
type Handle struct {
	registry *Registry
	entry    *entry
	result   <-chan waitResult
}

// OperationKnownError carries the saved status returned for an identical
// operation_id. The caller must return this status instead of creating a new
// transport delivery.
type OperationKnownError struct {
	Status operations.Status
}

func (e *OperationKnownError) Error() string { return ErrOperationKnown.Error() }
func (e *OperationKnownError) Unwrap() error { return ErrOperationKnown }

// NewRegistry creates an empty registry.
func NewRegistry(config Config) (*Registry, error) {
	if config.QueueCapacity < 0 {
		return nil, fmt.Errorf("queue capacity %d: %w", config.QueueCapacity, ErrQueueFull)
	}
	if config.QueueCapacity == 0 {
		config.QueueCapacity = defaultQueueCapacity
	}
	if config.ReconnectGrace < 0 {
		return nil, fmt.Errorf("negative reconnect grace: %w", ErrInvalidSession)
	}
	if config.AckReplayGrace < 0 {
		return nil, fmt.Errorf("negative acknowledgement replay grace: %w", ErrInvalidSession)
	}
	if config.AckReplayGrace == 0 {
		config.AckReplayGrace = defaultAckReplayGrace
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.NewDeliveryID == nil {
		config.NewDeliveryID = randomDeliveryID
	}
	return &Registry{
		queueCapacity:   config.QueueCapacity,
		reconnectGrace:  config.ReconnectGrace,
		ackReplayGrace:  config.AckReplayGrace,
		now:             config.Now,
		newDeliveryID:   config.NewDeliveryID,
		operationStore:  config.OperationStore,
		continuityStore: config.ContinuityStore,
		sessions:        make(map[relay.SessionID]*session),
		requests:        make(map[relay.RequestID]*entry),
		drainChanged:    make(chan struct{}),
	}, nil
}

// RegisterNew issues a durable session identity and its memory-only Add-in
// resume credential, then registers the first live connection.
func (r *Registry) RegisterNew(connectionID ConnectionID, name, activeSheet string) (Workbook, ResumeCredential, error) {
	if err := validateRegistration(connectionID, name); err != nil {
		return Workbook{}, "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.draining {
		return Workbook{}, "", ErrClosed
	}
	if r.continuityStore == nil {
		return Workbook{}, "", ErrResumeUnavailable
	}
	grant, err := r.continuityStore.Issue()
	if err != nil {
		return Workbook{}, "", fmt.Errorf("issue session continuity: %w", err)
	}
	workbook := Workbook{ID: grant.SessionID, ConnectionID: connectionID, Name: name, ActiveSheet: activeSheet}
	if _, exists := r.sessions[workbook.ID]; exists {
		return Workbook{}, "", fmt.Errorf("%w: %s", ErrSessionExists, workbook.ID)
	}
	r.sessions[workbook.ID] = newConnectedSession(workbook)
	return workbook, grant.Credential, nil
}

// Resume verifies an opaque credential against durable state. The workbook
// name is accepted only as fresh display metadata and is never used to locate
// or select the resumed session.
func (r *Registry) Resume(credential ResumeCredential, connectionID ConnectionID, name, activeSheet string) (Workbook, error) {
	if err := validateRegistration(connectionID, name); err != nil {
		return Workbook{}, err
	}
	if r.continuityStore == nil {
		return Workbook{}, ErrResumeUnavailable
	}
	sessionID, err := r.continuityStore.Verify(credential)
	if err != nil {
		return Workbook{}, err
	}
	workbook := Workbook{ID: sessionID, ConnectionID: connectionID, Name: name, ActiveSheet: activeSheet}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.draining {
		return Workbook{}, ErrClosed
	}
	if _, exists := r.sessions[sessionID]; !exists {
		r.sessions[sessionID] = newConnectedSession(workbook)
		return workbook, nil
	}
	if err := r.reconnectLocked(workbook); err != nil {
		return Workbook{}, err
	}
	return workbook, nil
}

// Register adds an ephemeral connected workbook session. A registry configured
// with durable continuity rejects this bypass; production transports must use
// RegisterNew or Resume.
func (r *Registry) Register(workbook Workbook) error {
	if err := validateWorkbook(workbook); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.draining {
		return ErrClosed
	}
	if r.continuityStore != nil {
		return ErrResumeRequired
	}
	if _, exists := r.sessions[workbook.ID]; exists {
		return fmt.Errorf("%w: %s", ErrSessionExists, workbook.ID)
	}
	r.sessions[workbook.ID] = newConnectedSession(workbook)
	return nil
}

// Reconnect rotates the connection for an existing session, including when the
// previous connection still appears live. Reads are scheduled for replay only
// after acknowledgement replay grace; rapid reconnects coalesce that schedule
// onto the newest connection. Mutations are never requeued.
func (r *Registry) Reconnect(workbook Workbook) error {
	if err := validateWorkbook(workbook); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.draining {
		return ErrClosed
	}
	if r.continuityStore != nil {
		return ErrResumeRequired
	}
	return r.reconnectLocked(workbook)
}

func (r *Registry) reconnectLocked(workbook Workbook) error {
	s, ok := r.sessions[workbook.ID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrSessionNotFound, workbook.ID)
	}
	if s.workbook.ConnectionID == workbook.ConnectionID {
		return fmt.Errorf("%w: connection id did not rotate", ErrSessionExists)
	}
	now := r.now()
	withinGrace := s.connected || (!s.graceExpired && now.Sub(s.disconnectedAt) <= r.reconnectGrace)
	if !withinGrace {
		if _, err := r.expireDisconnectedLocked(s); err != nil {
			return err
		}
	}
	type replay struct {
		request    *entry
		deliveryID relay.DeliveryID
	}
	type schedule struct {
		request *entry
		due     time.Time
	}
	var replays []replay
	var scheduled []schedule
	if withinGrace {
		for _, request := range r.requests {
			snapshot := request.lifecycle.Snapshot()
			if snapshot.Correlation.SessionID != workbook.ID || snapshot.Kind != relay.KindRead || request.detached {
				continue
			}
			if snapshot.Transport != relay.TransportPossiblyDispatched && snapshot.Transport != relay.TransportAcknowledged {
				continue
			}
			if request.expired || !request.deadline.After(now) {
				continue
			}
			due := request.dispatchedAt.Add(r.ackReplayGrace)
			if !request.replayDue.IsZero() && request.replayDue.Before(due) {
				due = request.replayDue
			}
			scheduled = append(scheduled, schedule{request: request, due: due})
			if !due.After(now) {
				deliveryID, err := r.newDeliveryID()
				if err != nil {
					return fmt.Errorf("create replay delivery id: %w", err)
				}
				if deliveryID == "" || deliveryID == snapshot.Correlation.DeliveryID {
					return fmt.Errorf("create replay delivery id: %w", relay.ErrInvalidCorrelation)
				}
				replays = append(replays, replay{request: request, deliveryID: deliveryID})
			}
		}
	}
	newEpoch := s.epoch + 1
	for _, item := range replays {
		if err := item.request.lifecycle.ReplayRead(item.deliveryID); err != nil {
			return err
		}
		item.request.replayDue = time.Time{}
		item.request.replayEpoch = 0
		s.queue = append(s.queue, item.request)
	}
	for _, scheduled := range scheduled {
		if scheduled.due.After(now) {
			scheduled.request.replayDue = scheduled.due
			scheduled.request.replayEpoch = newEpoch
		}
	}
	s.workbook = workbook
	s.connected = true
	s.disconnectedAt = time.Time{}
	s.graceExpired = false
	s.epoch = newEpoch
	r.broadcastLocked(s)
	return nil
}

// Disconnect marks only the current connection disconnected. A stale
// connection ID is an idempotent no-op.
func (r *Registry) Disconnect(sessionID relay.SessionID, connectionID ConnectionID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrClosed
	}
	s, ok := r.sessions[sessionID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
	}
	if !s.connected || s.workbook.ConnectionID != connectionID {
		return nil
	}
	s.connected = false
	s.disconnectedAt = r.now()
	s.graceExpired = false
	r.broadcastLocked(s)
	return nil
}

// Enqueue queues a request for its explicit correlation session.
func (r *Registry) Enqueue(request Request) (*Handle, error) {
	lifecycle, err := relay.NewLifecycle(request.Kind, request.Correlation)
	if err != nil {
		return nil, err
	}
	var restoreTokenDigest [sha256.Size]byte
	hasRestoreToken := false
	if request.Kind == relay.KindMutation && request.Tool == "restore_operation" {
		var arguments struct {
			RestoreToken string `json:"restore_token"`
		}
		if err := json.Unmarshal(request.Arguments, &arguments); err != nil || arguments.RestoreToken == "" {
			return nil, fmt.Errorf("%w: restore_operation token", relay.ErrInvalidCorrelation)
		}
		restoreTokenDigest = sha256.Sum256([]byte(arguments.RestoreToken))
		hasRestoreToken = true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.draining {
		return nil, ErrClosed
	}
	if _, exists := r.requests[request.Correlation.RequestID]; exists {
		return nil, fmt.Errorf("%w: %s", ErrRequestExists, request.Correlation.RequestID)
	}
	var operationIdentity operations.Identity
	if request.Kind == relay.KindMutation {
		if r.operationStore == nil {
			return nil, ErrJournalUnavailable
		}
		operationIdentity = operationIdentityFor(request)
		status, found, err := r.operationStore.Lookup(operationIdentity)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
		}
		if found {
			return nil, &OperationKnownError{Status: status}
		}
	}
	s, ok := r.sessions[request.Correlation.SessionID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, request.Correlation.SessionID)
	}
	if !s.connected {
		return nil, fmt.Errorf("%w: %s", ErrSessionDisconnected, request.Correlation.SessionID)
	}
	if request.Deadline.IsZero() || !request.Deadline.After(r.now()) {
		return nil, fmt.Errorf("%w: %s", ErrRequestExpired, request.Correlation.RequestID)
	}
	if s.active >= r.queueCapacity {
		return nil, fmt.Errorf("%w: session %s capacity %d", ErrQueueFull, s.workbook.ID, r.queueCapacity)
	}
	if request.Kind == relay.KindMutation {
		status, created, err := r.operationStore.Reserve(operationIdentity)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
		}
		if !created {
			return nil, &OperationKnownError{Status: status}
		}
	}
	requestEntry := &entry{
		lifecycle:          lifecycle,
		tool:               request.Tool,
		payload:            append(json.RawMessage(nil), request.Payload...),
		deadline:           request.Deadline,
		result:             make(chan waitResult, 1),
		active:             true,
		recovery:           request.Recovery,
		restoreTokenDigest: restoreTokenDigest,
		hasRestoreToken:    hasRestoreToken,
	}
	r.requests[request.Correlation.RequestID] = requestEntry
	s.queue = append(s.queue, requestEntry)
	s.active++
	r.broadcastLocked(s)
	return &Handle{registry: r, entry: requestEntry, result: requestEntry.result}, nil
}

// LookupOperation checks a mutation's durable identity without reserving or
// queueing it. Confirmation-gated callers use this before ephemeral token
// expiry checks so an already registered identical operation is never run or
// rejected as a fresh execution.
func (r *Registry) LookupOperation(request Request) (operations.Status, bool, error) {
	if request.Kind != relay.KindMutation {
		return operations.Status{}, false, relay.ErrInvalidCorrelation
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return operations.Status{}, false, ErrClosed
	}
	store := r.operationStore
	r.mu.Unlock()
	if store == nil {
		return operations.Status{}, false, ErrJournalUnavailable
	}
	status, found, err := store.Lookup(operationIdentityFor(request))
	if err != nil {
		return operations.Status{}, false, fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
	}
	return status, found, nil
}

func operationIdentityFor(request Request) operations.Identity {
	return operations.Identity{
		OperationID: request.Correlation.OperationID,
		SessionID:   request.Correlation.SessionID,
		Tool:        request.Tool,
		Arguments:   request.Arguments,
		Correlation: request.Correlation,
		Recovery:    request.Recovery,
	}
}

// Next waits for the next command for exactly sessionID and connectionID.
func (r *Registry) Next(ctx context.Context, sessionID relay.SessionID, connectionID ConnectionID) (Delivery, error) {
	for {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return Delivery{}, ErrClosed
		}
		s, ok := r.sessions[sessionID]
		if !ok {
			r.mu.Unlock()
			return Delivery{}, fmt.Errorf("%w: %s", ErrSessionNotFound, sessionID)
		}
		if !s.connected || s.workbook.ConnectionID != connectionID {
			r.mu.Unlock()
			return Delivery{}, fmt.Errorf("%w: %s", ErrSessionDisconnected, sessionID)
		}
		if err := ctx.Err(); err != nil {
			r.mu.Unlock()
			return Delivery{}, err
		}
		for len(s.queue) > 0 {
			request := s.queue[0]
			s.queue = s.queue[1:]
			if !request.active {
				continue
			}
			if !request.deadline.After(r.now()) {
				_ = request.lifecycle.CancelBeforeDispatch()
				r.deactivateLocked(request)
				r.notifyLocked(request, Result{Snapshot: request.lifecycle.Snapshot()}, ErrRequestExpired)
				delete(r.requests, request.lifecycle.Snapshot().Correlation.RequestID)
				continue
			}
			queuedSnapshot := request.lifecycle.Snapshot()
			if queuedSnapshot.Kind == relay.KindMutation {
				if err := r.operationStore.MarkPossiblyDispatched(queuedSnapshot.Correlation.OperationID, queuedSnapshot.Correlation); err != nil {
					_ = request.lifecycle.CancelBeforeDispatch()
					r.deactivateLocked(request)
					r.notifyLocked(request, Result{Snapshot: request.lifecycle.Snapshot()}, ErrJournalUnavailable)
					delete(r.requests, queuedSnapshot.Correlation.RequestID)
					r.mu.Unlock()
					return Delivery{}, fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
				}
			}
			if err := request.lifecycle.MarkPossiblyDispatched(); err != nil {
				r.mu.Unlock()
				return Delivery{}, err
			}
			snapshot := request.lifecycle.Snapshot()
			request.dispatchedAt = r.now()
			request.replayDue = time.Time{}
			request.replayEpoch = 0
			payload := append(json.RawMessage(nil), request.payload...)
			if snapshot.Kind == relay.KindMutation {
				request.payload = nil
			}
			r.mu.Unlock()
			return Delivery{Snapshot: snapshot, Payload: payload}, nil
		}
		wake := s.wake
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return Delivery{}, ctx.Err()
		case <-wake:
		}
	}
}

// Acknowledge records receipt of the current delivery correlation.
func (r *Registry) Acknowledge(correlation relay.Correlation) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrClosed
	}
	request, ok := r.requests[correlation.RequestID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrRequestNotFound, correlation.RequestID)
	}
	return request.lifecycle.Acknowledge(correlation)
}

// RegisterRecoverySnapshot verifies that the caller is the current Add-in
// connection executing the exact declared recovery operation, then durably
// records the host-issued token before the HTTP handler acknowledges it.
func (r *Registry) RegisterRecoverySnapshot(correlation relay.Correlation, connectionID ConnectionID, binding relay.RecoverySnapshotBinding) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrClosed
	}
	request, ok := r.requests[correlation.RequestID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrRequestNotFound, correlation.RequestID)
	}
	snapshot := request.lifecycle.Snapshot()
	if snapshot.Correlation != correlation || snapshot.Kind != relay.KindMutation || snapshot.Transport == relay.TransportQueued || snapshot.Transport == relay.TransportTerminal {
		return fmt.Errorf("%w: recovery snapshot correlation", relay.ErrCorrelationMismatch)
	}
	s := r.sessions[correlation.SessionID]
	if s == nil {
		return fmt.Errorf("%w: %s", ErrSessionNotFound, correlation.SessionID)
	}
	if !s.connected || s.workbook.ConnectionID != connectionID {
		return fmt.Errorf("%w: %s", ErrSessionDisconnected, correlation.SessionID)
	}
	if snapshot.Correlation.OperationID == "" || request.recovery != operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered) {
		pending := operations.Recovery{State: "pending", SnapshotID: binding.SnapshotID, RestoreToken: binding.RestoreToken, Reason: operations.RecoveryReasonBaselinePending}
		if request.recovery == pending {
			return nil
		}
		return fmt.Errorf("%w: recovery snapshot already registered", relay.ErrCorrelationMismatch)
	}
	if request.tool != binding.OperationKind || !supportedRecoveryOperation(request.tool) {
		return fmt.Errorf("%w: recovery snapshot is unsupported for this tool", relay.ErrCorrelationMismatch)
	}
	if r.operationStore == nil {
		return ErrJournalUnavailable
	}
	if err := r.operationStore.RegisterSnapshot(correlation.OperationID, correlation, binding); err != nil {
		return fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
	}
	request.recovery = operations.Recovery{
		State:        "pending",
		SnapshotID:   binding.SnapshotID,
		RestoreToken: binding.RestoreToken,
		Reason:       operations.RecoveryReasonBaselinePending,
	}
	return nil
}

// RegisterRecoveryBaseline verifies that the same live Add-in connection is
// still executing the recovery operation whose snapshot is pending. The
// durable transition happens before the in-memory request is published ready.
func (r *Registry) RegisterRecoveryBaseline(correlation relay.Correlation, connectionID ConnectionID, binding relay.RecoveryBaselineBinding) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrClosed
	}
	request, ok := r.requests[correlation.RequestID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrRequestNotFound, correlation.RequestID)
	}
	snapshot := request.lifecycle.Snapshot()
	if snapshot.Correlation != correlation || snapshot.Kind != relay.KindMutation || snapshot.Transport == relay.TransportQueued || snapshot.Transport == relay.TransportTerminal {
		return fmt.Errorf("%w: recovery baseline correlation", relay.ErrCorrelationMismatch)
	}
	s := r.sessions[correlation.SessionID]
	if s == nil {
		return fmt.Errorf("%w: %s", ErrSessionNotFound, correlation.SessionID)
	}
	if !s.connected || s.workbook.ConnectionID != connectionID {
		return fmt.Errorf("%w: %s", ErrSessionDisconnected, correlation.SessionID)
	}
	if request.tool != binding.OperationKind || !supportedRecoveryOperation(request.tool) || snapshot.Correlation.OperationID == "" {
		return fmt.Errorf("%w: recovery baseline is unsupported for this tool", relay.ErrCorrelationMismatch)
	}
	ready := operations.Recovery{State: "ready", SnapshotID: binding.SnapshotID, RestoreToken: request.recovery.RestoreToken}
	if request.recovery == ready {
		if r.operationStore == nil {
			return ErrJournalUnavailable
		}
		if err := r.operationStore.RegisterBaseline(correlation.OperationID, correlation, binding); err != nil {
			return fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
		}
		return nil
	}
	if request.recovery.State != "pending" || request.recovery.SnapshotID != binding.SnapshotID || request.recovery.RestoreToken == "" {
		return fmt.Errorf("%w: recovery snapshot is not pending", relay.ErrCorrelationMismatch)
	}
	if r.operationStore == nil {
		return ErrJournalUnavailable
	}
	if err := r.operationStore.RegisterBaseline(correlation.OperationID, correlation, binding); err != nil {
		return fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
	}
	request.recovery = ready
	return nil
}

// AuthorizeRecoveryRestore binds a host-verified token to the exact live
// restore_operation delivery and proves that its source is durably ready.
func (r *Registry) RecoveryBaselineAttestation(correlation relay.Correlation, connectionID ConnectionID, claims relay.RestoreTokenClaims, restoreToken string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.currentRestoreRequestLocked(correlation, connectionID, restoreToken); err != nil && !errors.Is(err, ErrRequestNotFound) {
		return "", err
	}
	if claims.SessionID != string(correlation.SessionID) || !supportedRecoveryOperation(claims.OperationKind) || claims.SourceOperationID == "" || claims.SnapshotID == "" || !validDigest(claims.SnapshotDigest) {
		return "", fmt.Errorf("%w: restore token claims", relay.ErrCorrelationMismatch)
	}
	if r.operationStore == nil {
		return "", ErrJournalUnavailable
	}
	attestation, err := r.operationStore.RecoveryBaselineAttestation(relay.OperationID(claims.SourceOperationID), correlation.SessionID, claims.SnapshotID, restoreToken)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
	}
	return attestation, nil
}

func (r *Registry) AuthorizeRecoveryRestore(correlation relay.Correlation, connectionID ConnectionID, claims relay.RestoreTokenClaims, attestation relay.BaselineAttestationClaims, restoreToken string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	request, err := r.currentRestoreRequestLocked(correlation, connectionID, restoreToken)
	if err != nil && !errors.Is(err, ErrRequestNotFound) {
		return err
	}
	if claims.SessionID != string(correlation.SessionID) || !supportedRecoveryOperation(claims.OperationKind) || claims.SourceOperationID == "" || claims.SnapshotID == "" || !validDigest(claims.SnapshotDigest) || !sameRecoveryClaims(claims, attestation) || !validDigest(attestation.FootprintDigest) || !validDigest(attestation.BaselineDigest) {
		return fmt.Errorf("%w: restore token claims", relay.ErrCorrelationMismatch)
	}
	if r.operationStore == nil {
		return ErrJournalUnavailable
	}
	if err := r.operationStore.AuthorizeRestore(
		correlation.OperationID,
		correlation,
		relay.OperationID(claims.SourceOperationID),
		attestation,
		claims.SnapshotID,
		restoreToken,
	); err != nil {
		return fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
	}
	if request != nil {
		copyClaims := claims
		request.authorizedRestore = &copyClaims
	}
	return nil
}

// MarkRecoveryRestored atomically consumes the source ready token and stages
// this current restore operation's terminal recovery metadata before ACK.
func (r *Registry) MarkRecoveryRestored(correlation relay.Correlation, connectionID ConnectionID, claims relay.RestoreTokenClaims, restoreToken string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	request, err := r.currentRestoreRequestLocked(correlation, connectionID, restoreToken)
	if err != nil && !errors.Is(err, ErrRequestNotFound) {
		return err
	}
	if request != nil && (request.authorizedRestore == nil || *request.authorizedRestore != claims) {
		return fmt.Errorf("%w: restore delivery was not authorized", relay.ErrCorrelationMismatch)
	}
	if r.operationStore == nil {
		return ErrJournalUnavailable
	}
	if err := r.operationStore.MarkRestored(
		relay.OperationID(claims.SourceOperationID),
		claims.SnapshotID,
		restoreToken,
		correlation.OperationID,
		correlation,
	); err != nil {
		return fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
	}
	if request != nil {
		request.recovery = operations.Recovery{State: "restored", SnapshotID: claims.SnapshotID}
	}
	return nil
}

func (r *Registry) currentRestoreRequestLocked(correlation relay.Correlation, connectionID ConnectionID, restoreToken string) (*entry, error) {
	if r.closed {
		return nil, ErrClosed
	}
	s := r.sessions[correlation.SessionID]
	if s == nil {
		return nil, fmt.Errorf("%w: %s", ErrSessionNotFound, correlation.SessionID)
	}
	if !s.connected || s.workbook.ConnectionID != connectionID {
		return nil, fmt.Errorf("%w: %s", ErrSessionDisconnected, correlation.SessionID)
	}
	request, ok := r.requests[correlation.RequestID]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrRequestNotFound, correlation.RequestID)
	}
	snapshot := request.lifecycle.Snapshot()
	if snapshot.Correlation != correlation || snapshot.Kind != relay.KindMutation || snapshot.Transport == relay.TransportQueued || snapshot.Transport == relay.TransportTerminal || request.tool != "restore_operation" || correlation.OperationID == "" {
		return nil, fmt.Errorf("%w: restore correlation", relay.ErrCorrelationMismatch)
	}
	digest := sha256.Sum256([]byte(restoreToken))
	if !request.hasRestoreToken || subtle.ConstantTimeCompare(request.restoreTokenDigest[:], digest[:]) != 1 {
		return nil, fmt.Errorf("%w: restore token does not match the delivered command", relay.ErrCorrelationMismatch)
	}
	return request, nil
}

func validDigest(value string) bool {
	if len(value) != sha256.Size*2 || strings.ToLower(value) != value {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size
}

func supportedRecoveryOperation(kind string) bool {
	switch kind {
	case "set_range", "delete_sheet", "delete_rows", "delete_columns":
		return true
	default:
		return false
	}
}

func sameRecoveryClaims(token relay.RestoreTokenClaims, attestation relay.BaselineAttestationClaims) bool {
	return token.SessionID == attestation.SessionID &&
		token.SourceOperationID == attestation.SourceOperationID &&
		token.OperationKind == attestation.OperationKind &&
		token.SnapshotID == attestation.SnapshotID &&
		token.SnapshotDigest == attestation.SnapshotDigest
}

// Complete records a terminal result. Identical duplicate completions remain
// idempotent; conflicting and stale completions are rejected by the lifecycle.
func (r *Registry) Complete(correlation relay.Correlation, completion relay.Completion, payload json.RawMessage) (relay.CompletionDisposition, error) {
	return r.CompleteWithRecovery(correlation, completion, payload, operations.Recovery{})
}

// CompleteWithRecovery durably stores a mutation result and its current
// recovery metadata before waking the MCP caller.
func (r *Registry) CompleteWithRecovery(correlation relay.Correlation, completion relay.Completion, payload json.RawMessage, recovery operations.Recovery) (relay.CompletionDisposition, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "", ErrClosed
	}
	request, ok := r.requests[correlation.RequestID]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrRequestNotFound, correlation.RequestID)
	}
	if digest := PayloadDigest(payload); completion.PayloadDigest != digest {
		return "", fmt.Errorf("%w: payload digest %q does not match %q", relay.ErrInvalidCompletion, completion.PayloadDigest, digest)
	}
	before := request.lifecycle.Snapshot()
	durableDisposition := relay.CompletionApplied
	var err error
	if before.Kind == relay.KindMutation {
		if recovery.State == "" {
			recovery = request.recovery
		}
		durableDisposition, err = r.operationStore.Complete(correlation.OperationID, correlation, completion, payload, recovery)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
		}
	}
	disposition, err := request.lifecycle.Complete(correlation, completion)
	if err != nil {
		return "", err
	}
	if before.Kind == relay.KindRead {
		durableDisposition = disposition
	}
	if disposition == relay.CompletionApplied || durableDisposition == relay.CompletionApplied {
		request.replayDue = time.Time{}
		request.replayEpoch = 0
		r.deactivateLocked(request)
		r.notifyLocked(request, Result{
			Snapshot: request.lifecycle.Snapshot(),
			Payload:  append(json.RawMessage(nil), payload...),
		}, nil)
		r.signalDrainLocked()
	}
	return durableDisposition, nil
}

// CleanupExpired resolves expired waits and reconnect grace without spawning
// background goroutines. Possibly dispatched mutations become in-memory
// unknown tombstones and remain correlated for late results and no-replay.
func (r *Registry) CleanupExpired(now time.Time) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.draining {
		return 0, ErrClosed
	}
	type dueReplay struct {
		request    *entry
		session    *session
		deliveryID relay.DeliveryID
	}
	cleaned := 0
	for _, s := range r.sessions {
		if !s.connected && !s.graceExpired && now.Sub(s.disconnectedAt) > r.reconnectGrace {
			count, err := r.expireDisconnectedLocked(s)
			cleaned += count
			if err != nil {
				return cleaned, err
			}
		}
	}
	for requestID, request := range r.requests {
		if request.expired {
			continue
		}
		if request.deadline.IsZero() || request.deadline.After(now) {
			continue
		}
		snapshot := request.lifecycle.Snapshot()
		switch snapshot.Transport {
		case relay.TransportQueued:
			if err := request.lifecycle.CancelBeforeDispatch(); err != nil {
				continue
			}
			r.removeQueuedLocked(request)
			r.deactivateLocked(request)
			request.expired = true
			r.notifyLocked(request, Result{Snapshot: request.lifecycle.Snapshot()}, ErrRequestExpired)
			delete(r.requests, requestID)
			cleaned++
		case relay.TransportPossiblyDispatched, relay.TransportAcknowledged:
			if snapshot.Kind == relay.KindMutation {
				if err := r.markUnknownLocked(request); err != nil {
					return cleaned, err
				}
				r.deactivateLocked(request)
				r.notifyLocked(request, Result{Snapshot: request.lifecycle.Snapshot()}, ErrOutcomeUnknown)
				request.expired = true
				cleaned++
				continue
			}
			r.deactivateLocked(request)
			request.expired = true
			r.notifyLocked(request, Result{Snapshot: snapshot}, ErrRequestExpired)
			delete(r.requests, requestID)
			cleaned++
		case relay.TransportTerminal:
			request.expired = true
			if snapshot.Kind == relay.KindRead {
				delete(r.requests, requestID)
			}
			cleaned++
		case relay.TransportCancelled:
			request.expired = true
			delete(r.requests, requestID)
			cleaned++
		}
	}
	var dueReplays []dueReplay
	for _, request := range r.requests {
		if request.replayDue.IsZero() || request.replayDue.After(now) || request.expired || request.detached || !request.deadline.After(now) {
			continue
		}
		snapshot := request.lifecycle.Snapshot()
		s := r.sessions[snapshot.Correlation.SessionID]
		if s == nil || !s.connected || request.replayEpoch != s.epoch {
			continue
		}
		deliveryID, err := r.newDeliveryID()
		if err != nil {
			return cleaned, fmt.Errorf("create replay delivery id: %w", err)
		}
		if deliveryID == "" || deliveryID == snapshot.Correlation.DeliveryID {
			return cleaned, fmt.Errorf("create replay delivery id: %w", relay.ErrInvalidCorrelation)
		}
		dueReplays = append(dueReplays, dueReplay{request: request, session: s, deliveryID: deliveryID})
	}
	for _, replay := range dueReplays {
		if replay.request.expired || replay.request.replayEpoch != replay.session.epoch {
			continue
		}
		if err := replay.request.lifecycle.ReplayRead(replay.deliveryID); err != nil {
			return cleaned, err
		}
		replay.request.replayDue = time.Time{}
		replay.request.replayEpoch = 0
		replay.session.queue = append(replay.session.queue, replay.request)
		r.broadcastLocked(replay.session)
	}
	return cleaned, nil
}

// Sessions returns stable, ID-sorted snapshots of registered workbooks.
func (r *Registry) Sessions() []SessionSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make([]SessionSnapshot, 0, len(r.sessions))
	for _, s := range r.sessions {
		result = append(result, SessionSnapshot{
			Workbook:       s.workbook,
			Connected:      s.connected,
			DisconnectedAt: s.disconnectedAt,
			Queued:         len(s.queue),
			Active:         s.active,
		})
	}
	sortSessionSnapshots(result)
	return result
}

// Snapshot returns one request lifecycle snapshot, including mutation
// tombstones retained after timeout.
func (r *Registry) Snapshot(requestID relay.RequestID) (relay.Snapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	request, ok := r.requests[requestID]
	if !ok {
		return relay.Snapshot{}, fmt.Errorf("%w: %s", ErrRequestNotFound, requestID)
	}
	return request.lifecycle.Snapshot(), nil
}

// OperationStatus reads durable operation state without contacting Excel.
func (r *Registry) OperationStatus(operationID relay.OperationID) (operations.Status, error) {
	if r.operationStore == nil {
		return operations.Status{}, ErrJournalUnavailable
	}
	return r.operationStore.Status(operationID)
}

// CompleteRecoveredOperation accepts a late terminal result after a relay
// restart, when no in-memory transport request remains.
func (r *Registry) CompleteRecoveredOperation(correlation relay.Correlation, completion relay.Completion, payload json.RawMessage, recovery operations.Recovery) (relay.CompletionDisposition, error) {
	if r.operationStore == nil {
		return "", ErrJournalUnavailable
	}
	return r.operationStore.Complete(correlation.OperationID, correlation, completion, payload, recovery)
}

// Drain closes admission and cancels queued work without dispatching it. Existing
// SSE connections and completion/recovery routes remain live until Close, so an
// already dispatched command can still finish durably. Reconnect/read replay is
// disabled. A timeout does not erase correlations: the caller must Close to
// persist remaining mutation UNKNOWN states and release transport waiters.
func (r *Registry) Drain(ctx context.Context) error {
	if ctx == nil {
		return errors.New("drain sessions: context is required")
	}
	r.mu.Lock()
	if !r.closed && !r.draining {
		r.draining = true
		for id, request := range r.requests {
			request.replayDue, request.replayEpoch = time.Time{}, 0
			if request.lifecycle.Snapshot().Transport != relay.TransportQueued {
				continue
			}
			_ = request.lifecycle.CancelBeforeDispatch()
			request.payload = nil
			r.deactivateLocked(request)
			r.notifyLocked(request, Result{Snapshot: request.lifecycle.Snapshot()}, ErrClosed)
			delete(r.requests, id)
		}
		for _, s := range r.sessions {
			clear(s.queue)
			s.queue = nil
			r.broadcastLocked(s)
		}
	}
	for {
		pending := false
		for _, request := range r.requests {
			state := request.lifecycle.Snapshot().Transport
			if state == relay.TransportPossiblyDispatched || state == relay.TransportAcknowledged {
				pending = true
				break
			}
		}
		if r.closed || !pending {
			r.mu.Unlock()
			return nil
		}
		changed := r.drainChanged
		r.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
		r.mu.Lock()
	}
}

func (r *Registry) signalDrainLocked() {
	close(r.drainChanged)
	r.drainChanged = make(chan struct{})
}

// Close wakes all blocked Next calls and resolves all current waiters. It is
// idempotent and starts no cleanup goroutine.
func (r *Registry) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	r.signalDrainLocked()
	var closeErr error
	for _, request := range r.requests {
		snapshot := request.lifecycle.Snapshot()
		err := ErrClosed
		if snapshot.Transport == relay.TransportQueued {
			_ = request.lifecycle.CancelBeforeDispatch()
			snapshot = request.lifecycle.Snapshot()
		} else if snapshot.Kind == relay.KindMutation &&
			(snapshot.Transport == relay.TransportPossiblyDispatched || snapshot.Transport == relay.TransportAcknowledged) {
			if err := r.markUnknownLocked(request); err != nil && closeErr == nil {
				closeErr = err
			}
			snapshot = request.lifecycle.Snapshot()
			err = ErrOutcomeUnknown
		}
		r.notifyLocked(request, Result{Snapshot: snapshot}, err)
		request.payload = nil
		request.replayDue = time.Time{}
		request.replayEpoch = 0
	}
	for _, s := range r.sessions {
		for index := range s.queue {
			s.queue[index] = nil
		}
		s.queue = nil
		s.active = 0
		r.broadcastLocked(s)
	}
	// Completion after Close is rejected, so no correlation entry must remain
	// reachable through a retained Handle's registry pointer.
	r.requests = make(map[relay.RequestID]*entry)
	return closeErr
}

// Wait returns a terminal result or stops only this caller's wait when ctx is
// cancelled. A queued request is atomically removed; a possibly dispatched
// request remains tracked and is not cancelled or replay-enabled by waiting.
func (h *Handle) Wait(ctx context.Context) (Result, error) {
	select {
	case outcome := <-h.result:
		return outcome.result, outcome.err
	case <-ctx.Done():
		if outcome, ok := h.registry.cancelWait(h.entry, h.result, ctx.Err()); ok {
			return outcome.result, outcome.err
		}
		return Result{}, ctx.Err()
	}
}

// Snapshot returns the current lifecycle for this handle.
func (h *Handle) Snapshot() (relay.Snapshot, error) {
	return h.entry.lifecycle.Snapshot(), nil
}

func (r *Registry) cancelWait(target *entry, result <-chan waitResult, cause error) (waitResult, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	select {
	case outcome := <-result:
		return outcome, true
	default:
	}
	snapshot := target.lifecycle.Snapshot()
	requestID := snapshot.Correlation.RequestID
	request, ok := r.requests[requestID]
	if !ok || request != target {
		return waitResult{}, false
	}
	if snapshot.Transport == relay.TransportQueued {
		if err := request.lifecycle.CancelBeforeDispatch(); err == nil {
			r.removeQueuedLocked(request)
			r.deactivateLocked(request)
			delete(r.requests, requestID)
			return waitResult{result: Result{Snapshot: request.lifecycle.Snapshot()}, err: cause}, true
		}
	}
	request.detached = true
	// The handle keeps its receive-only reference. Tombstones must not retain
	// even the empty delivery channel after the caller has stopped waiting.
	request.result = nil
	request.replayDue = time.Time{}
	request.replayEpoch = 0
	if snapshot.Kind == relay.KindMutation &&
		(snapshot.Transport == relay.TransportPossiblyDispatched || snapshot.Transport == relay.TransportAcknowledged) {
		_ = r.markUnknownLocked(request)
		request.payload = nil
		return waitResult{result: Result{Snapshot: request.lifecycle.Snapshot()}, err: ErrOutcomeUnknown}, true
	}
	return waitResult{}, false
}

func (r *Registry) expireDisconnectedLocked(s *session) (int, error) {
	if s.graceExpired {
		return 0, nil
	}
	s.graceExpired = true
	cleaned := 0
	for requestID, request := range r.requests {
		if request.expired {
			continue
		}
		snapshot := request.lifecycle.Snapshot()
		if snapshot.Correlation.SessionID != s.workbook.ID {
			continue
		}
		switch snapshot.Transport {
		case relay.TransportQueued:
			if err := request.lifecycle.CancelBeforeDispatch(); err != nil {
				continue
			}
			r.removeQueuedLocked(request)
			r.deactivateLocked(request)
			request.expired = true
			r.notifyLocked(request, Result{Snapshot: request.lifecycle.Snapshot()}, ErrSessionDisconnected)
			delete(r.requests, requestID)
			cleaned++
		case relay.TransportPossiblyDispatched, relay.TransportAcknowledged:
			if snapshot.Kind == relay.KindMutation {
				if err := r.markUnknownLocked(request); err != nil {
					return cleaned, err
				}
				r.deactivateLocked(request)
				r.notifyLocked(request, Result{Snapshot: request.lifecycle.Snapshot()}, ErrOutcomeUnknown)
				request.expired = true
				request.payload = nil
				cleaned++
				continue
			}
			r.deactivateLocked(request)
			request.expired = true
			r.notifyLocked(request, Result{Snapshot: snapshot}, ErrSessionDisconnected)
			delete(r.requests, requestID)
			cleaned++
		}
	}
	return cleaned, nil
}

func (r *Registry) markUnknownLocked(request *entry) error {
	snapshot := request.lifecycle.Snapshot()
	if snapshot.Kind != relay.KindMutation || snapshot.Execution == relay.ExecutionUnknown || snapshot.Transport == relay.TransportTerminal {
		return nil
	}
	if err := r.operationStore.MarkUnknown(snapshot.Correlation.OperationID); err != nil {
		return fmt.Errorf("%w: %w", ErrJournalUnavailable, err)
	}
	return request.lifecycle.MarkUnknown()
}

func (r *Registry) deactivateLocked(request *entry) {
	if !request.active {
		return
	}
	request.active = false
	snapshot := request.lifecycle.Snapshot()
	if s := r.sessions[snapshot.Correlation.SessionID]; s != nil && s.active > 0 {
		s.active--
	}
}

func (r *Registry) removeQueuedLocked(target *entry) {
	snapshot := target.lifecycle.Snapshot()
	s := r.sessions[snapshot.Correlation.SessionID]
	if s == nil {
		return
	}
	for i, request := range s.queue {
		if request == target {
			copy(s.queue[i:], s.queue[i+1:])
			s.queue[len(s.queue)-1] = nil
			s.queue = s.queue[:len(s.queue)-1]
			return
		}
	}
}

func (r *Registry) notifyLocked(request *entry, result Result, err error) {
	if request.notified || request.detached {
		return
	}
	request.notified = true
	wake := request.result
	request.result = nil
	wake <- waitResult{result: result, err: err}
}

func validateWorkbook(workbook Workbook) error {
	if workbook.ID == "" || workbook.ConnectionID == "" {
		return fmt.Errorf("%w: session and connection ids are required", ErrInvalidSession)
	}
	return nil
}

func validateRegistration(connectionID ConnectionID, name string) error {
	if connectionID == "" || strings.TrimSpace(name) == "" {
		return fmt.Errorf("%w: connection id and workbook name are required", ErrInvalidSession)
	}
	return nil
}

func newConnectedSession(workbook Workbook) *session {
	return &session{
		workbook:  workbook,
		connected: true,
		wake:      make(chan struct{}),
		epoch:     1,
	}
}

func (r *Registry) broadcastLocked(s *session) {
	close(s.wake)
	s.wake = make(chan struct{})
}

func randomDeliveryID() (relay.DeliveryID, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return relay.DeliveryID(hex.EncodeToString(value[:])), nil
}

// PayloadDigest returns the stable SHA-256 digest used by relay completions.
func PayloadDigest(payload []byte) string {
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}

func sortSessionSnapshots(sessions []SessionSnapshot) {
	for i := 1; i < len(sessions); i++ {
		for j := i; j > 0 && sessions[j].Workbook.ID < sessions[j-1].Workbook.ID; j-- {
			sessions[j], sessions[j-1] = sessions[j-1], sessions[j]
		}
	}
}
