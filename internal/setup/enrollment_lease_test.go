package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"
)

func enrollmentSessionFixture(index int) string { return fmt.Sprintf("session-%032x", index) }

func enrollmentLeaseFixture(t *testing.T) (*EnrollmentRegistry, *memoryEnrollmentStore, *EnrollmentTransportLease, *[]string) {
	t.Helper()
	r, store, _ := registryFixture(t, consumedEnrollment(), bytes.NewReader(bytes.Repeat([]byte{7}, 64)))
	disconnected := &[]string{}
	if err := r.AttachTransportDisconnect(func(id string) error { *disconnected = append(*disconnected, id); return nil }); err != nil {
		t.Fatal(err)
	}
	lease, err := r.OpenTransport(context.Background(), enrollmentToken(AddinCredentialPrefix, 2))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lease.Close)
	return r, store, lease, disconnected
}

func TestEnrollmentLeaseBindingSurvivesRestartAndOrdinaryClose(t *testing.T) {
	r, store, lease, disconnected := enrollmentLeaseFixture(t)
	id := enrollmentSessionFixture(1)
	if err := lease.Register(func() (string, error) { return id, nil }); err != nil {
		t.Fatal(err)
	}
	if err := lease.WithSession(id, nil); err != nil {
		t.Fatal(err)
	}
	if len(store.current.Document.Sessions) != 1 || store.current.Document.Validate() != nil {
		t.Fatal("binding not published")
	}
	before := cloneEnrollment(store.current.Document)
	lease.Close()
	if len(*disconnected) != 0 || lease.WithSession(id, nil) == nil {
		t.Fatal("close disconnected book or retained authority")
	}
	fresh, err := NewEnrollmentRegistry(store, testRuntime(), func() time.Time { return before.UpdatedAt }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := fresh.AttachTransportDisconnect(func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	after, err := fresh.OpenTransport(context.Background(), enrollmentToken(AddinCredentialPrefix, 2))
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	if after.WithSession(id, nil) != nil || !reflect.DeepEqual(before, store.current.Document) {
		t.Fatal("restart lost ownership")
	}
	if r.AttachTransportDisconnect(nil) == nil {
		t.Fatal("nil hook accepted")
	}
}

func TestEnrollmentLeaseRejectsUnboundForeignOrRevokedSession(t *testing.T) {
	r, store, lease, disconnected := enrollmentLeaseFixture(t)
	id := enrollmentSessionFixture(1)
	if err := lease.Register(func() (string, error) { return id, nil }); err != nil {
		t.Fatal(err)
	}
	invitation, err := r.Issue(context.Background(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 3))
	if err := r.Redeem(context.Background(), invitation, otherKey); err != nil {
		t.Fatal(err)
	}
	other, err := r.OpenTransport(context.Background(), otherKey.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	otherID := enrollmentSessionFixture(2)
	if err := other.Register(func() (string, error) { return otherID, nil }); err != nil {
		t.Fatal(err)
	}
	for _, attempt := range []struct {
		lease *EnrollmentTransportLease
		id    string
	}{{lease, otherID}, {other, id}, {lease, enrollmentSessionFixture(3)}, {lease, "session-fixture"}} {
		called := false
		if !errors.Is(attempt.lease.WithSession(attempt.id, func() error { called = true; return nil }), ErrEnrollmentDenied) || called {
			t.Fatal("scope bypass")
		}
	}
	if err := r.Revoke(context.Background(), store.current.Document.Credentials[0].Digest); err != nil {
		t.Fatal(err)
	}
	if lease.Context().Err() == nil || other.Context().Err() != nil || other.WithSession(otherID, nil) != nil {
		t.Fatal("revoke affected wrong lease")
	}
	if len(*disconnected) != 1 || (*disconnected)[0] != id {
		t.Fatal("wrong books disconnected", *disconnected)
	}
	if _, err := r.OpenTransport(context.Background(), enrollmentToken(AddinCredentialPrefix, 2)); !errors.Is(err, ErrEnrollmentDenied) {
		t.Fatal("revoked reconnect accepted")
	}
	calls := store.publishes
	if err := r.Revoke(context.Background(), store.current.Document.Credentials[0].Digest); err != nil || store.publishes != calls {
		t.Fatal("revoke not idempotent")
	}
}

func TestEnrollmentLeaseFailClosedOnCorruptionButNotCallerCancellation(t *testing.T) {
	for _, failure := range []string{"load", "document", "clock", "initialize", "disconnect"} {
		t.Run(failure, func(t *testing.T) {
			r, store, lease, disconnected := enrollmentLeaseFixture(t)
			id := enrollmentSessionFixture(1)
			if err := lease.Register(func() (string, error) { return id, nil }); err != nil {
				t.Fatal(err)
			}
			switch failure {
			case "load":
				store.loadErr = ErrEnrollment
			case "document":
				store.current.Document.Version++
			case "clock":
				r.clock = testNow
			case "initialize":
				if r.Initialize(context.Background()) == nil {
					t.Fatal("existing init accepted")
				}
			case "disconnect":
				r.disconnect = func(string) error { return errors.New("injected session journal failure") }
				if r.Revoke(context.Background(), store.current.Document.Credentials[0].Digest) == nil {
					t.Fatal("failed cutoff acknowledged")
				}
			}
			r.CheckTransport(context.Background())
			if lease.Context().Err() == nil || lease.WithSession(id, nil) == nil {
				t.Fatal("uncertain authority continued")
			}
			if failure != "disconnect" && len(*disconnected) == 0 {
				t.Fatal("uncertain workbook left connected")
			}
		})
	}
	r, _, lease, disconnected := enrollmentLeaseFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.CheckTransport(ctx)
	if _, err := r.OpenTransport(ctx, enrollmentToken(AddinCredentialPrefix, 2)); err == nil {
		t.Fatal("cancelled caller admitted")
	}
	if lease.Context().Err() != nil || len(*disconnected) != 0 {
		t.Fatal("one cancellation revoked healthy transport")
	}
}

func TestEnrollmentLeasePublicationFailureWithholdsRegistration(t *testing.T) {
	r, store, lease, disconnected := enrollmentLeaseFixture(t)
	store.publishErr = ErrEnrollmentOutcome
	id := enrollmentSessionFixture(1)
	if !errors.Is(lease.Register(func() (string, error) { return id, nil }), ErrEnrollmentOutcome) {
		t.Fatal("uncertain binding acknowledged")
	}
	if len(store.current.Document.Sessions) != 0 || lease.Context().Err() == nil || len(*disconnected) == 0 || (*disconnected)[0] != id {
		t.Fatal("publication failure left authority alive")
	}
	store.publishErr = nil
	if _, err := r.OpenTransport(context.Background(), enrollmentToken(AddinCredentialPrefix, 2)); err == nil {
		t.Fatal("uncertain registry reused")
	}
}

func TestEnrollmentLeaseBoundsDoNotPruneHistoryOrInvokeRegistration(t *testing.T) {
	r, store, lease, _ := enrollmentLeaseFixture(t)
	for index := range MaxEnrollmentSessions {
		if err := lease.Register(func() (string, error) { return enrollmentSessionFixture(index + 1), nil }); err != nil {
			t.Fatal(err)
		}
	}
	before := cloneEnrollment(store.current.Document)
	called := false
	if !errors.Is(lease.Register(func() (string, error) { called = true; return enrollmentSessionFixture(99), nil }), ErrEnrollmentLimit) || called || !reflect.DeepEqual(before, store.current.Document) {
		t.Fatal("limit pruned/admitted session")
	}
	leases := []*EnrollmentTransportLease{lease}
	for range MaxEnrollmentTransportLeases - 1 {
		next, err := r.OpenTransport(context.Background(), enrollmentToken(AddinCredentialPrefix, 2))
		if err != nil {
			t.Fatal(err)
		}
		leases = append(leases, next)
	}
	if _, err := r.OpenTransport(context.Background(), enrollmentToken(AddinCredentialPrefix, 2)); !errors.Is(err, ErrEnrollmentLimit) {
		t.Fatal("lease cap ignored")
	}
	if r.AttachTransportDisconnect(func(string) error { return nil }) == nil {
		t.Fatal("hook replaced while live")
	}
	for _, current := range leases {
		current.Close()
	}
	if len(r.leases) != 0 {
		t.Fatal("lease leak")
	}
	next, err := r.OpenTransport(context.Background(), enrollmentToken(AddinCredentialPrefix, 2))
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
}

func TestEnrollmentLeaseRegisterAndRevokeSerialize(t *testing.T) {
	r, store, lease, disconnected := enrollmentLeaseFixture(t)
	identity := store.current.Document.Credentials[0].Digest
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- lease.Register(func() (string, error) { close(entered); <-release; return enrollmentSessionFixture(1), nil })
	}()
	<-entered
	revoked := make(chan error, 1)
	go func() { revoked <- r.Revoke(context.Background(), identity) }()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-revoked; err != nil {
		t.Fatal(err)
	}
	if len(store.current.Document.Sessions) != 1 || lease.Context().Err() == nil || len(*disconnected) != 1 {
		t.Fatal("revoke missed racing session")
	}
}

func TestEnrollmentLeaseConcurrentAdmissionAndRevokeCannotLeaveActiveLease(t *testing.T) {
	r, store, first, _ := enrollmentLeaseFixture(t)
	identity := store.current.Document.Credentials[0].Digest
	var group sync.WaitGroup
	for range 32 {
		group.Go(func() {
			lease, err := r.OpenTransport(context.Background(), enrollmentToken(AddinCredentialPrefix, 2))
			if err == nil {
				defer lease.Close()
				<-lease.Context().Done()
			} else if !errors.Is(err, ErrEnrollmentDenied) {
				t.Error(err)
			}
		})
	}
	if err := r.Revoke(context.Background(), identity); err != nil {
		t.Fatal(err)
	}
	group.Wait()
	if first.Context().Err() == nil {
		t.Fatal("preexisting lease survived revoke")
	}
}

func TestEnrollmentLeaseObservesExternalDurableRevoke(t *testing.T) {
	r, store, lease, disconnected := enrollmentLeaseFixture(t)
	if err := lease.Register(func() (string, error) { return enrollmentSessionFixture(1), nil }); err != nil {
		t.Fatal(err)
	}
	other, err := NewEnrollmentRegistry(store, testRuntime(), r.clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Revoke(context.Background(), store.current.Document.Credentials[0].Digest); err != nil {
		t.Fatal(err)
	}
	r.CheckTransport(context.Background())
	if lease.Context().Err() == nil || len(*disconnected) != 1 {
		t.Fatal("external protected revoke not observed")
	}
}
