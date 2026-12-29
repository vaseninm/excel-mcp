package setup

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"sync"
	"time"
)

type EnrollmentSnapshot struct {
	Document EnrollmentDocument
	Stamp    FileStamp
}

// Store is a trusted protected-state capability, not an HTTP/JSON assertion.
// Implementations acknowledge only a durable publication and must reject an
// unresolved intent on all reads, including reads from another registry object.
type EnrollmentStore interface {
	Load(context.Context) (EnrollmentSnapshot, error)
	Publish(context.Context, *EnrollmentSnapshot, EnrollmentDocument) (EnrollmentSnapshot, error)
}

type EnrollmentRegistry struct {
	mu                sync.Mutex
	store             EnrollmentStore
	runtime           RuntimeConfig
	clock             func() time.Time
	random            io.Reader
	failed            bool
	leases            map[*EnrollmentTransportLease]struct{}
	disconnect        func(string) error
	transportSessions map[string]struct{}
}

func NewEnrollmentRegistry(store EnrollmentStore, runtime RuntimeConfig, clock func() time.Time, random io.Reader) (*EnrollmentRegistry, error) {
	if store == nil || runtime.Validate() != nil {
		return nil, ErrInvalidModel
	}
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}
	if random == nil {
		random = rand.Reader
	}
	return &EnrollmentRegistry{store: store, runtime: runtime, clock: clock, random: random}, nil
}

// Initialize is an explicit protected setup action, never automatic on relay
// restart or missing/corrupt auth state. No owner/recovery keys are touched.
func (registry *EnrollmentRegistry) Initialize(ctx context.Context) error {
	if registry == nil {
		return ErrEnrollment
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if !registry.available(ctx) {
		return ErrEnrollment
	}
	now := registry.clock()
	document := EnrollmentDocument{Version: ModelVersion, InstallationID: registry.runtime.InstallationID, Origin: registry.runtime.Origin,
		Sequence: 1, UpdatedAt: now, Invitations: []InvitationRecord{}, Credentials: []EnrollmentRecord{}}
	if document.Validate() != nil {
		return ErrEnrollment
	}
	_, err := registry.store.Publish(ctx, nil, document)
	if err != nil {
		registry.failed = true
		registry.invalidateTransportLocked()
		return ErrEnrollmentOutcome
	}
	return nil
}

func (registry *EnrollmentRegistry) available(ctx context.Context) bool {
	return registry != nil && !registry.failed && ctx != nil && ctx.Err() == nil
}

func (registry *EnrollmentRegistry) load(ctx context.Context) (EnrollmentSnapshot, time.Time, error) {
	if !registry.available(ctx) {
		if registry.failed {
			registry.invalidateTransportLocked()
		}
		return EnrollmentSnapshot{}, time.Time{}, ErrEnrollment
	}
	current, err := registry.store.Load(ctx)
	now := registry.clock()
	if err != nil || current.Document.Validate() != nil || current.Document.InstallationID != registry.runtime.InstallationID || current.Document.Origin != registry.runtime.Origin ||
		!timestamp(now) || now.Before(current.Document.UpdatedAt) || current.Document.Sequence == ^uint64(0) {
		if ctx.Err() == nil {
			registry.invalidateTransportLocked()
		}
		return EnrollmentSnapshot{}, time.Time{}, ErrEnrollment
	}
	registry.transportSessions = make(map[string]struct{}, len(current.Document.Sessions))
	for _, binding := range current.Document.Sessions {
		registry.transportSessions[binding.SessionID] = struct{}{}
	}
	return current, now, nil
}

func (registry *EnrollmentRegistry) publish(ctx context.Context, before EnrollmentSnapshot, next EnrollmentDocument) error {
	if !registry.available(ctx) || !validEnrollmentAdvance(before.Document, next) {
		return ErrEnrollment
	}
	if _, err := registry.store.Publish(ctx, &before, next); err != nil {
		registry.failed = true
		registry.invalidateTransportLocked()
		return ErrEnrollmentOutcome
	}
	return nil
}

// Issue replaces only the pending invitation. Active Add-in credentials are
// never revoked by refresh or client-added-later. Raw output is withheld until
// durable publication succeeds; storage contains only a bound digest.
func (registry *EnrollmentRegistry) Issue(ctx context.Context, lifetime time.Duration) (EnrollmentSecret, error) {
	if registry == nil {
		return EnrollmentSecret{}, ErrEnrollment
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	return registry.issueLocked(ctx, lifetime)
}

func (registry *EnrollmentRegistry) issueLocked(ctx context.Context, lifetime time.Duration) (EnrollmentSecret, error) {
	if lifetime <= 0 || lifetime > MaxInvitationLifetime {
		return EnrollmentSecret{}, ErrEnrollmentDenied
	}
	before, now, err := registry.load(ctx)
	if err != nil {
		return EnrollmentSecret{}, err
	}
	if before.Document.ClosedAt != nil {
		return EnrollmentSecret{}, ErrEnrollmentDenied
	}
	if len(before.Document.Invitations) >= MaxInvitationRecords || len(before.Document.Credentials) >= MaxEnrollmentRecords {
		return EnrollmentSecret{}, ErrEnrollmentLimit
	}
	var bytes [32]byte
	if _, err := io.ReadFull(registry.random, bytes[:]); err != nil || ctx.Err() != nil {
		return EnrollmentSecret{}, ErrEnrollment
	}
	secret := EnrollmentSecret{value: InvitationPrefix + base64.RawURLEncoding.EncodeToString(bytes[:])}
	hash := enrollmentDigest(registry.runtime.InstallationID, registry.runtime.Origin, secret)
	next := cloneEnrollment(before.Document)
	for index, record := range next.Invitations {
		if subtle.ConstantTimeCompare([]byte(record.Digest), []byte(hash)) == 1 {
			return EnrollmentSecret{}, ErrEnrollmentConflict
		}
		if record.Phase == InvitationPending {
			next.Invitations[index].Phase, next.Invitations[index].UpdatedAt = InvitationCancelled, now
		}
	}
	next.Sequence++
	next.UpdatedAt = now
	next.Invitations = append(next.Invitations, InvitationRecord{Digest: hash, Phase: InvitationPending, CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(lifetime)})
	if err := registry.publish(ctx, before, next); err != nil {
		return EnrollmentSecret{}, err
	}
	return secret, nil
}

func (registry *EnrollmentRegistry) CancelPending(ctx context.Context) error {
	if registry == nil {
		return ErrEnrollment
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	before, now, err := registry.load(ctx)
	if err != nil {
		return err
	}
	for index, record := range before.Document.Invitations {
		if record.Phase != InvitationPending {
			continue
		}
		next := cloneEnrollment(before.Document)
		next.Sequence++
		next.UpdatedAt = now
		next.Invitations[index].Phase, next.Invitations[index].UpdatedAt = InvitationCancelled, now
		return registry.publish(ctx, before, next)
	}
	return nil
}

// Revoke uses a digest identity from protected owner administration, not a raw
// key. Revocation is durable and irreversible. Attached transport leases and
// dependent sessions are cut off before a successful return.
func (registry *EnrollmentRegistry) Revoke(ctx context.Context, credentialDigest string) error {
	if registry == nil {
		return ErrEnrollment
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if !digest(credentialDigest) {
		return ErrEnrollmentDenied
	}
	before, now, err := registry.load(ctx)
	if err != nil {
		return err
	}
	for index, record := range before.Document.Credentials {
		if subtle.ConstantTimeCompare([]byte(record.Digest), []byte(credentialDigest)) != 1 {
			continue
		}
		if record.RevokedAt != nil {
			return registry.revokeTransportLocked(record.Digest, before.Document)
		}
		next := cloneEnrollment(before.Document)
		next.Sequence++
		next.UpdatedAt = now
		next.Credentials[index].RevokedAt = &now
		if err := registry.publish(ctx, before, next); err != nil {
			return err
		}
		return registry.revokeTransportLocked(record.Digest, next)
	}
	return ErrEnrollmentDenied
}
