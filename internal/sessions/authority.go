package sessions

import "excel-mcp/internal/relay"

// VerifyResume resolves a proven durable identity without reconnecting it.
// Scoped transport checks its separate ownership record before Resume mutates
// a connection; legacy continuity storage and credentials keep their format.
func (registry *Registry) VerifyResume(credential ResumeCredential) (relay.SessionID, error) {
	if registry == nil || registry.continuityStore == nil {
		return "", ErrResumeUnavailable
	}
	return registry.continuityStore.Verify(credential)
}

func (registry *Registry) AuthorizeConnection(sessionID relay.SessionID, connectionID ConnectionID) error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	session, exists := registry.sessions[sessionID]
	if registry.closed || !exists || !session.connected || session.workbook.ConnectionID != connectionID {
		return ErrSessionDisconnected
	}
	return nil
}

// RevokeSession is an authority cutoff, not a temporary network disconnect.
// It expires queued work immediately and preserves dispatched mutation outcomes
// as durable unknown status without enabling reconnect/replay on the old key.
func (registry *Registry) RevokeSession(sessionID relay.SessionID) error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	session, exists := registry.sessions[sessionID]
	if !exists || registry.closed {
		return nil
	}
	if session.connected {
		session.connected = false
		session.disconnectedAt = registry.now()
	}
	registry.broadcastLocked(session)
	_, err := registry.expireDisconnectedLocked(session)
	return err
}
