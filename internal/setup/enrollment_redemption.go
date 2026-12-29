package setup

import (
	"context"
	"crypto/subtle"
)

// EnrollmentStatus is disclosed only after proving possession of the exact
// enrolled credential. It contains no token, digest, invitation or owner data.
type EnrollmentStatus string

const (
	EnrollmentValid   EnrollmentStatus = "valid"
	EnrollmentRevoked EnrollmentStatus = "revoked"
)

// Redeem durably consumes one invitation for one taskpane-generated credential.
// The registry never generates/returns a permanent key. Consumed invitations
// cannot be replayed, even by the original claimant: lost acknowledgements are
// recovered with Status and the credential retained before the first request.
func (registry *EnrollmentRegistry) Redeem(ctx context.Context, invitation, credential EnrollmentSecret) error {
	if registry == nil {
		return ErrEnrollment
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, err := ParseInvitation(invitation.value); err != nil {
		return ErrEnrollmentDenied
	}
	if _, err := ParseAddinCredential(credential.value); err != nil {
		return ErrEnrollmentDenied
	}
	return registry.redeemLocked(ctx, enrollmentDigest(registry.runtime.InstallationID, registry.runtime.Origin, invitation),
		enrollmentDigest(registry.runtime.InstallationID, registry.runtime.Origin, credential))
}

func (registry *EnrollmentRegistry) redeemLocked(ctx context.Context, invitationDigest, credentialDigest string) error {
	before, now, err := registry.load(ctx)
	if err != nil {
		return err
	}
	if before.Document.ClosedAt != nil {
		return ErrEnrollmentDenied
	}
	index := -1
	for current, record := range before.Document.Invitations {
		if subtle.ConstantTimeCompare([]byte(record.Digest), []byte(invitationDigest)) == 1 {
			index = current
		}
	}
	if index < 0 || before.Document.Invitations[index].Phase != InvitationPending || !now.Before(before.Document.Invitations[index].ExpiresAt) {
		return ErrEnrollmentDenied
	}
	for _, record := range before.Document.Credentials {
		if subtle.ConstantTimeCompare([]byte(record.Digest), []byte(credentialDigest)) == 1 {
			// Neither an active nor a revoked identity can be rebound to another
			// invitation, and revocation history is never erased to make room.
			return ErrEnrollmentDenied
		}
	}
	if len(before.Document.Credentials) >= MaxEnrollmentRecords {
		return ErrEnrollmentLimit
	}
	next := cloneEnrollment(before.Document)
	next.Sequence++
	next.UpdatedAt = now
	next.Invitations[index].Phase = InvitationConsumed
	next.Invitations[index].UpdatedAt = now
	next.Invitations[index].CredentialDigest = credentialDigest
	next.Credentials = append(next.Credentials, EnrollmentRecord{
		Digest: credentialDigest, InvitationDigest: invitationDigest, CreatedAt: now,
	})
	return registry.publish(ctx, before, next)
}

// Status authenticates the enrolled identity, including its durable revocation
// state. Unknown/malformed credentials are denied without any identity data.
// Reads do not consume/extend invitations or mutate authority. The protected
// store must refuse unresolved publication intents across registry instances.
// This is not yet an HTTP endpoint or transport/SSE validator (tasks 4.3–4.5).
func (registry *EnrollmentRegistry) Status(ctx context.Context, credential EnrollmentSecret) (EnrollmentStatus, error) {
	if registry == nil {
		return "", ErrEnrollment
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, err := ParseAddinCredential(credential.value); err != nil {
		return "", ErrEnrollmentDenied
	}
	before, _, err := registry.load(ctx)
	if err != nil {
		return "", err
	}
	if !registry.available(ctx) {
		return "", ErrEnrollment
	}
	credentialDigest := enrollmentDigest(registry.runtime.InstallationID, registry.runtime.Origin, credential)
	for _, record := range before.Document.Credentials {
		if subtle.ConstantTimeCompare([]byte(record.Digest), []byte(credentialDigest)) == 1 {
			if record.RevokedAt != nil {
				return EnrollmentRevoked, nil
			}
			return EnrollmentValid, nil
		}
	}
	return "", ErrEnrollmentDenied
}
