package setup

import (
	"context"
	"crypto/subtle"
)

const MaxEnrollmentTransportLeases = 128

// Host-only coordination with TLS renewal. The callback must be bounded and
// must not call enrollment; the lock order remains enrollment -> installation.
// Waiting transport checks are not interpreted as revocation/corruption while
// the host briefly owns the installation lock for a leaf-only publication.
func (registry *EnrollmentRegistry) WithTLSMaintenance(ctx context.Context, refresh func(context.Context) error) error {
	if registry == nil || ctx == nil || refresh == nil {
		return ErrEnrollment
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return refresh(ctx)
}

// A lease carries only an installation-bound digest, never the bearer value.
// Admission and protected actions serialize with durable revocation. Close is
// request cleanup, not credential revocation or workbook disconnection.
type EnrollmentTransportLease struct {
	registry *EnrollmentRegistry
	identity string
	ctx      context.Context
	cancel   context.CancelFunc
	closed   bool // protected by registry.mu
}

func (lease *EnrollmentTransportLease) Context() context.Context { return lease.ctx }

func (registry *EnrollmentRegistry) AttachTransportDisconnect(disconnect func(string) error) error {
	if registry == nil || disconnect == nil {
		return ErrEnrollment
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if len(registry.leases) != 0 {
		return ErrEnrollmentConflict
	}
	registry.disconnect = disconnect
	return nil
}

func (registry *EnrollmentRegistry) OpenTransport(ctx context.Context, token string) (*EnrollmentTransportLease, error) {
	credential, err := ParseAddinCredential(token)
	if registry == nil || err != nil || ctx == nil || ctx.Err() != nil {
		return nil, ErrEnrollmentDenied
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	snapshot, _, err := registry.load(ctx)
	if err != nil {
		return nil, err
	}
	identity := enrollmentDigest(registry.runtime.InstallationID, registry.runtime.Origin, credential)
	if !activeEnrollmentIdentity(snapshot.Document, identity) {
		return nil, ErrEnrollmentDenied
	}
	if registry.disconnect == nil || len(registry.leases) >= MaxEnrollmentTransportLeases {
		return nil, ErrEnrollmentLimit
	}
	leaseCtx, cancel := context.WithCancel(ctx)
	lease := &EnrollmentTransportLease{registry: registry, identity: identity, ctx: leaseCtx, cancel: cancel}
	if registry.leases == nil {
		registry.leases = make(map[*EnrollmentTransportLease]struct{})
	}
	registry.leases[lease] = struct{}{}
	return lease, nil
}

func (lease *EnrollmentTransportLease) Close() {
	if lease == nil || lease.registry == nil {
		return
	}
	lease.registry.mu.Lock()
	defer lease.registry.mu.Unlock()
	lease.closed = true
	delete(lease.registry.leases, lease)
	lease.cancel()
}

func activeEnrollmentIdentity(document EnrollmentDocument, identity string) bool {
	if document.ClosedAt != nil {
		return false
	}
	for _, credential := range document.Credentials {
		if subtle.ConstantTimeCompare([]byte(identity), []byte(credential.Digest)) == 1 {
			return credential.RevokedAt == nil
		}
	}
	return false
}

func (lease *EnrollmentTransportLease) loadLocked() (EnrollmentSnapshot, error) {
	if lease.closed || lease.ctx.Err() != nil {
		return EnrollmentSnapshot{}, ErrEnrollmentDenied
	}
	snapshot, _, err := lease.registry.load(lease.ctx)
	if err != nil {
		return EnrollmentSnapshot{}, err
	}
	if !activeEnrollmentIdentity(snapshot.Document, lease.identity) {
		_ = lease.registry.revokeTransportLocked(lease.identity, snapshot.Document)
		return EnrollmentSnapshot{}, ErrEnrollmentDenied
	}
	return snapshot, nil
}

// WithSession executes only against an immutable persisted ownership binding.
// The callback must be bounded and must not call back into enrollment. It may
// acquire the session registry lock: the consistent order is auth -> sessions.
func (lease *EnrollmentTransportLease) WithSession(sessionID string, action func() error) error {
	if lease == nil || lease.registry == nil || !enrollmentSessionID(sessionID) {
		return ErrEnrollmentDenied
	}
	registry := lease.registry
	registry.mu.Lock()
	defer registry.mu.Unlock()
	snapshot, err := lease.loadLocked()
	if err != nil {
		return err
	}
	for _, binding := range snapshot.Document.Sessions {
		if binding.SessionID == sessionID && binding.CredentialDigest == lease.identity {
			if action != nil {
				return action()
			}
			return nil
		}
	}
	return ErrEnrollmentDenied
}

// Register binds a freshly server-issued session before acknowledging it.
// Failed publication disconnects the unacknowledged session, preserves its
// continuity/operation history, and invalidates all uncertain live authority.
func (lease *EnrollmentTransportLease) Register(action func() (string, error)) error {
	if lease == nil || lease.registry == nil || action == nil {
		return ErrEnrollmentDenied
	}
	registry := lease.registry
	registry.mu.Lock()
	defer registry.mu.Unlock()
	before, err := lease.loadLocked()
	if err != nil {
		return err
	}
	if len(before.Document.Sessions) >= MaxEnrollmentSessions {
		return ErrEnrollmentLimit
	}
	sessionID, err := action()
	if err != nil {
		return err
	}
	// Track immediately for failure cancellation, including pre-intent failure.
	registry.transportSessions[sessionID] = struct{}{}
	if !enrollmentSessionID(sessionID) {
		registry.invalidateTransportLocked()
		return ErrEnrollment
	}
	for _, binding := range before.Document.Sessions {
		if binding.SessionID == sessionID {
			registry.invalidateTransportLocked()
			return ErrEnrollmentConflict
		}
	}
	next := cloneEnrollment(before.Document)
	next.Sequence++
	next.UpdatedAt = registry.clock()
	next.Sessions = append(next.Sessions, EnrollmentSessionBinding{sessionID, lease.identity, next.UpdatedAt})
	if err := registry.publish(lease.ctx, before, next); err != nil {
		if disconnectErr := registry.disconnect(sessionID); disconnectErr != nil {
			registry.failed = true
			registry.invalidateTransportLocked()
			return ErrEnrollmentOutcome
		}
		return err
	}
	return nil
}

func (registry *EnrollmentRegistry) invalidateTransportLocked() {
	for lease := range registry.leases {
		lease.cancel()
	}
	if registry.disconnect != nil {
		for sessionID := range registry.transportSessions {
			_ = registry.disconnect(sessionID)
		}
	}
}

func (registry *EnrollmentRegistry) revokeTransportLocked(identity string, document EnrollmentDocument) error {
	for lease := range registry.leases {
		if lease.identity == identity {
			lease.cancel()
		}
	}
	if registry.disconnect != nil {
		for _, binding := range document.Sessions {
			if binding.CredentialDigest == identity {
				if err := registry.disconnect(binding.SessionID); err != nil {
					registry.failed = true
					registry.invalidateTransportLocked()
					return ErrEnrollmentOutcome
				}
			}
		}
	}
	return nil
}

// The host maintenance loop also observes protected changes made by another
// local registry instance and corruption while SSE is idle. Normal HTTP revoke
// cancels/disconnects synchronously before its durable success is returned.
func (registry *EnrollmentRegistry) CheckTransport(ctx context.Context) {
	if registry == nil {
		return
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if len(registry.leases) == 0 && len(registry.transportSessions) == 0 {
		return
	}
	snapshot, _, err := registry.load(ctx)
	if err != nil {
		return
	}
	for _, credential := range snapshot.Document.Credentials {
		if credential.RevokedAt != nil {
			_ = registry.revokeTransportLocked(credential.Digest, snapshot.Document)
		}
	}
}
