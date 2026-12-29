//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"testing"
)

func TestPrivateEnrollmentBindingDurabilityFailuresWithholdAuthority(t *testing.T) {
	for _, stage := range []string{"intent-before", "intent-after", "prepared-before", "prepared-after", "authority-after", "commit-before", "commit-after", "close-after"} {
		t.Run(stage, func(t *testing.T) {
			store, installation, invitation, credential := privateRedemptionFixture(t)
			if err := privateEnrollmentRegistry(t, store).Redeem(context.Background(), invitation, credential); err != nil {
				t.Fatal(err)
			}
			fault := &enrollmentFaultBackend{stage: stage}
			broken := store
			broken.Backend = fault
			r := privateEnrollmentRegistry(t, broken)
			disconnected := 0
			if err := r.AttachTransportDisconnect(func(string) error { disconnected++; return nil }); err != nil {
				t.Fatal(err)
			}
			lease, err := r.OpenTransport(context.Background(), credential.Reveal())
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			id := enrollmentSessionFixture(1)
			if err := lease.Register(func() (string, error) { return id, nil }); !errors.Is(err, ErrEnrollmentOutcome) || !fault.fired {
				t.Fatal("failure acknowledged binding", err)
			}
			if disconnected == 0 || lease.Context().Err() == nil {
				t.Fatal("unacknowledged session remained usable")
			}
			fresh := privateEnrollmentRegistry(t, store)
			if err := fresh.AttachTransportDisconnect(func(string) error { return nil }); err != nil {
				t.Fatal(err)
			}
			reopened, openErr := fresh.OpenTransport(context.Background(), credential.Reveal())
			switch stage {
			case "intent-before":
				if openErr != nil {
					t.Fatal("unchanged previous authority lost", openErr)
				}
				defer reopened.Close()
				if reopened.WithSession(id, nil) == nil {
					t.Fatal("unpublished session adopted")
				}
			case "commit-after", "close-after":
				if openErr != nil {
					t.Fatal("committed binding lost", openErr)
				}
				defer reopened.Close()
				if reopened.WithSession(id, nil) != nil {
					t.Fatal("durable lost acknowledgement not recoverable")
				}
			default:
				if openErr == nil {
					reopened.Close()
					t.Fatal("unresolved publication authenticated on restart")
				}
			}
			assertRedemptionPrivateStateRetained(t, store, installation, invitation, credential)
		})
	}
}
