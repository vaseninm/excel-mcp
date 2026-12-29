package setup

import (
	"errors"
	"time"
)

// RecoverPrivateState finishes a certificate renewal that was cut off, for
// example by a power failure. It completes only what the installation's own
// receipts already describe; it creates no keys and replaces no identity.
func RecoverPrivateState(platform Platform, backend StateBackend, now time.Time) error {
	state, err := OpenPrivateState(platform, backend, false)
	if err != nil {
		// Only the configuration pair itself was cut off half way.
		if state, err = OpenPrivatePublicationRecovery(platform, backend); err != nil {
			return err
		}
	}
	defer state.Close()
	store, err := NewPrivateTLSLeafStore(state)
	if err != nil {
		return err
	}
	material, err := store.Recover(now)
	if errors.Is(err, ErrStateMissing) {
		return nil // The certificate was never renewed.
	}
	clearTLSMaterial(material)
	return err
}
