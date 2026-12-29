package setup

import "context"

// CloseBootstrap is a protected owner uninstall effect, not a browser/admin
// HTTP action. One durable terminal publication cancels pending invitations
// and revokes all installation-owned Add-in identities, retaining their full
// histories and session bindings. There is no reopen, pruning or key rotation.
// The setup workflow must obtain its own explicit effects consent beforehand.
func (registry *EnrollmentRegistry) CloseBootstrap(ctx context.Context) error {
	if registry == nil {
		return ErrEnrollment
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	before, now, err := registry.load(ctx)
	if err != nil {
		return err
	}
	if before.Document.ClosedAt != nil {
		return registry.disconnectClosedBootstrapLocked(before.Document)
	}
	next := cloneEnrollment(before.Document)
	next.Sequence++
	next.UpdatedAt, next.ClosedAt = now, &now
	for index, record := range next.Invitations {
		if record.Phase == InvitationPending {
			next.Invitations[index].Phase, next.Invitations[index].UpdatedAt = InvitationCancelled, now
		}
	}
	for index, record := range next.Credentials {
		if record.RevokedAt == nil {
			when := now
			next.Credentials[index].RevokedAt = &when
		}
	}
	if err := registry.publish(ctx, before, next); err != nil {
		return err
	}
	return registry.disconnectClosedBootstrapLocked(next)
}

func (registry *EnrollmentRegistry) disconnectClosedBootstrapLocked(document EnrollmentDocument) error {
	// This is transport cancellation only, never workbook mutation or replay.
	for lease := range registry.leases {
		lease.cancel()
	}
	for _, record := range document.Credentials {
		if registry.revokeTransportLocked(record.Digest, document) != nil {
			return ErrEnrollmentOutcome
		}
	}
	return nil
}
