package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEnrollmentCloseBootstrapIsDurableTerminalAndCancelsAllOwnedTransport(t *testing.T) {
	registry, store, lease, disconnected := enrollmentLeaseFixture(t)
	if err := lease.Register(func() (string, error) { return enrollmentSessionFixture(1), nil }); err != nil {
		t.Fatal(err)
	}
	invitation, err := registry.Issue(context.Background(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	credential, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 3))
	if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
		t.Fatal(err)
	}
	other, err := registry.OpenTransport(context.Background(), credential.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if err := other.Register(func() (string, error) { return enrollmentSessionFixture(2), nil }); err != nil {
		t.Fatal(err)
	}
	registry.random = bytes.NewReader(bytes.Repeat([]byte{8}, 32))
	pending, err := registry.Issue(context.Background(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	before := cloneEnrollment(store.current.Document)
	publications := store.publishes
	if err := registry.CloseBootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	after := cloneEnrollment(store.current.Document)
	if after.Validate() != nil || !validEnrollmentAdvance(before, after) || after.ClosedAt == nil || after.Sequence != before.Sequence+1 || store.publishes != publications+1 ||
		len(after.Invitations) != len(before.Invitations) || len(after.Credentials) != len(before.Credentials) || !reflect.DeepEqual(after.Sessions, before.Sessions) {
		t.Fatal("closure discarded history or was not one terminal publication")
	}
	if lease.Context().Err() == nil || other.Context().Err() == nil || len(*disconnected) != 2 {
		t.Fatal("closure kept transport/session authority")
	}
	for _, current := range []*EnrollmentTransportLease{lease, other} {
		called := false
		if current.WithSession(enrollmentSessionFixture(1), func() error { called = true; return nil }) == nil || called {
			t.Fatal("closure replayed protected workbook action")
		}
	}
	for _, record := range after.Credentials {
		if record.RevokedAt == nil {
			t.Fatal("closure left active identity")
		}
	}
	for _, record := range after.Invitations {
		if record.Phase == InvitationPending {
			t.Fatal("closure left pending invitation")
		}
	}
	copy := cloneEnrollment(after)
	*copy.ClosedAt = copy.ClosedAt.Add(time.Hour)
	if *after.ClosedAt != after.UpdatedAt {
		t.Fatal("closed timestamp leaked shared clone state")
	}
	for _, candidate := range []*EnrollmentRegistry{registry, mustClosedRegistry(t, store, after.UpdatedAt)} {
		if secret, err := candidate.Issue(context.Background(), time.Minute); !errors.Is(err, ErrEnrollmentDenied) || secret.Reveal() != "" {
			t.Fatal("closed registry issued after restart")
		}
		if err := candidate.Redeem(context.Background(), pending, credential); !errors.Is(err, ErrEnrollmentDenied) {
			t.Fatal("closed registry redeemed pending launch")
		}
		if candidate.ValidateBearer(context.Background(), credential.Reveal()) {
			t.Fatal("closed bearer retained authority")
		}
		if status, err := candidate.Status(context.Background(), credential); err != nil || status != EnrollmentRevoked {
			t.Fatal("closed registry hid durable revocation", err)
		}
		if err := candidate.CloseBootstrap(context.Background()); err != nil {
			t.Fatal("closed owner check failed", err)
		}
	}
	if store.publishes != publications+1 || !reflect.DeepEqual(after, store.current.Document) {
		t.Fatal("idempotent closure republished history")
	}
	raw, _ := json.Marshal(after)
	for _, secret := range []string{pending.Reveal(), invitation.Reveal(), credential.Reveal(), InvitationPrefix, AddinCredentialPrefix} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatal("closure persisted raw secret")
		}
	}
}

func mustClosedRegistry(t *testing.T, store EnrollmentStore, now time.Time) *EnrollmentRegistry {
	t.Helper()
	registry, err := NewEnrollmentRegistry(store, testRuntime(), func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func TestEnrollmentCloseRefusesReopenHistoryChangesAndIncompleteRevocation(t *testing.T) {
	registry, store, _ := registryFixture(t, consumedEnrollment(), nil)
	before := cloneEnrollment(store.current.Document)
	if err := registry.CloseBootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	closed := cloneEnrollment(store.current.Document)
	for _, mode := range []string{"reopen", "move-closure-time", "pending-invitation", "active-credential", "prune-history", "new-invitation", "new-session", "change-identity", "foreign-origin", "early-close", "change-revocation"} {
		t.Run(mode, func(t *testing.T) {
			next := cloneEnrollment(closed)
			switch mode {
			case "reopen":
				next.ClosedAt = nil
			case "move-closure-time":
				when := next.UpdatedAt.Add(time.Second)
				next.ClosedAt = &when
			case "pending-invitation":
				next.Invitations[0].Phase = InvitationPending
				next.Invitations[0].CredentialDigest = ""
				next.Invitations[0].UpdatedAt = next.Invitations[0].CreatedAt
			case "active-credential":
				next.Credentials[0].RevokedAt = nil
			case "prune-history":
				next.Invitations = []InvitationRecord{}
				next.Credentials = []EnrollmentRecord{}
			case "new-invitation":
				next.Invitations = append(next.Invitations, pendingEnrollment().Invitations[0])
			case "new-session":
				next.Sessions = append(next.Sessions, EnrollmentSessionBinding{enrollmentSessionFixture(1), next.Credentials[0].Digest, next.UpdatedAt})
			case "change-identity":
				next.InstallationID = "install-v1." + strings.Repeat("f", 32)
			case "foreign-origin":
				next.Origin = "https://127.0.0.1:4999"
			case "early-close":
				when := before.UpdatedAt.Add(-time.Hour)
				next.ClosedAt = &when
				next.UpdatedAt = when
			case "change-revocation":
				when := next.Credentials[0].CreatedAt
				next.Credentials[0].RevokedAt = &when
			}
			// A single ordinary revoke without closed_at stays a valid legacy
			// transition from an open ledger; it cannot reopen a closed ledger.
			if mode != "reopen" && validEnrollmentAdvance(before, next) {
				t.Fatal("closure accepted extra authority/history change")
			}
			next.Sequence++
			if validEnrollmentAdvance(closed, next) {
				t.Fatal("terminal ledger reopened/changed")
			}
		})
	}
	// An empty authority ledger still records an irreversible close once.
	registry, store, _ = registryFixture(t, emptyEnrollment(), nil)
	if registry.CloseBootstrap(context.Background()) != nil || store.current.Document.ClosedAt == nil {
		t.Fatal("empty closure omitted terminal state")
	}
}

func TestEnrollmentCloseFailureIsFailClosedWithoutReplay(t *testing.T) {
	for _, mode := range []string{"publish-failure", "lost-commit-reply", "disconnect-failure", "cancelled", "corrupt", "rewind"} {
		t.Run(mode, func(t *testing.T) {
			registry, store, lease, _ := enrollmentLeaseFixture(t)
			if lease.Register(func() (string, error) { return enrollmentSessionFixture(1), nil }) != nil {
				t.Fatal("fixture session")
			}
			before := cloneEnrollment(store.current.Document)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "publish-failure":
				store.publishErr = errors.New("DO-NOT-ECHO")
			case "lost-commit-reply":
				registry.store = lostClosureReplyStore{store}
			case "disconnect-failure":
				registry.disconnect = func(string) error { return errors.New("DO-NOT-ECHO") }
			case "cancelled":
				cancel()
			case "corrupt":
				store.current.Document.Version++
			case "rewind":
				registry.clock = func() time.Time { return before.UpdatedAt.Add(-time.Second) }
			}
			if err := registry.CloseBootstrap(ctx); err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("failed closure claimed success or exposed private failure")
			}
			if mode == "lost-commit-reply" || mode == "disconnect-failure" {
				if store.current.Document.ClosedAt == nil {
					t.Fatal("durable closure lost after acknowledgement failure")
				}
			} else if mode != "corrupt" && !reflect.DeepEqual(before, store.current.Document) {
				t.Fatal("failed closure changed authority")
			}
			if mode == "publish-failure" || mode == "lost-commit-reply" || mode == "disconnect-failure" {
				calls := store.publishes
				if lease.Context().Err() == nil || registry.CloseBootstrap(context.Background()) == nil || calls != store.publishes {
					t.Fatal("uncertain closure kept live authority or replayed")
				}
			}
		})
	}
}

type lostClosureReplyStore struct{ *memoryEnrollmentStore }

func (store lostClosureReplyStore) Publish(ctx context.Context, before *EnrollmentSnapshot, next EnrollmentDocument) (EnrollmentSnapshot, error) {
	_, err := store.memoryEnrollmentStore.Publish(ctx, before, next)
	if err != nil {
		return EnrollmentSnapshot{}, err
	}
	return EnrollmentSnapshot{}, ErrEnrollmentOutcome
}

func TestEnrollmentCloseConcurrentRedeemAndIssueNeverLeaveLiveAuthority(t *testing.T) {
	for range 50 {
		registry, store, _ := registryFixture(t, pendingEnrollment(), bytes.NewReader(bytes.Repeat([]byte{7}, 32)))
		invitation, credential := redemptionSecrets(t)
		var group sync.WaitGroup
		group.Add(3)
		go func() { defer group.Done(); _ = registry.Redeem(context.Background(), invitation, credential) }()
		go func() { defer group.Done(); _, _ = registry.Issue(context.Background(), time.Minute) }()
		go func() {
			defer group.Done()
			if err := registry.CloseBootstrap(context.Background()); err != nil {
				t.Error("concurrent closure", err)
			}
		}()
		group.Wait()
		if store.current.Document.Validate() != nil || store.current.Document.ClosedAt == nil || registry.ValidateBearer(context.Background(), credential.Reveal()) {
			t.Fatal("race left valid authority")
		}
	}
}
