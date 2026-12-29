package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type memoryEnrollmentStore struct {
	mu         sync.Mutex
	current    EnrollmentSnapshot
	loadErr    error
	publishErr error
	publishes  int
}

func (store *memoryEnrollmentStore) Load(ctx context.Context) (EnrollmentSnapshot, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if ctx.Err() != nil || store.loadErr != nil || store.current.Document.Sequence == 0 {
		return EnrollmentSnapshot{}, ErrEnrollment
	}
	return EnrollmentSnapshot{Document: cloneEnrollment(store.current.Document), Stamp: store.current.Stamp}, nil
}

func (store *memoryEnrollmentStore) Publish(ctx context.Context, before *EnrollmentSnapshot, next EnrollmentDocument) (EnrollmentSnapshot, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.publishes++
	if ctx.Err() != nil || store.publishErr != nil {
		return EnrollmentSnapshot{}, ErrEnrollmentOutcome
	}
	if before == nil && store.current.Document.Sequence != 0 || before != nil &&
		(before.Stamp != store.current.Stamp || !reflect.DeepEqual(before.Document, store.current.Document)) {
		return EnrollmentSnapshot{}, ErrEnrollmentConflict
	}
	raw, _ := json.Marshal(next)
	store.current = EnrollmentSnapshot{Document: cloneEnrollment(next), Stamp: FileStamp{Identity: "memory", SHA256: contentDigest(raw)}}
	return EnrollmentSnapshot{Document: cloneEnrollment(next), Stamp: store.current.Stamp}, nil
}

func registryFixture(t *testing.T, document EnrollmentDocument, random io.Reader) (*EnrollmentRegistry, *memoryEnrollmentStore, *time.Time) {
	t.Helper()
	store := &memoryEnrollmentStore{}
	if document.Sequence != 0 {
		raw, _ := json.Marshal(document)
		store.current = EnrollmentSnapshot{Document: cloneEnrollment(document), Stamp: FileStamp{Identity: "memory", SHA256: contentDigest(raw)}}
	}
	now := testNow().Add(2 * time.Minute)
	registry, err := NewEnrollmentRegistry(store, testRuntime(), func() time.Time { return now }, random)
	if err != nil {
		t.Fatal(err)
	}
	return registry, store, &now
}

func TestEnrollmentRegistryExplicitInitializationNoAutomaticRegeneration(t *testing.T) {
	registry, store, _ := registryFixture(t, EnrollmentDocument{}, bytes.NewReader(bytes.Repeat([]byte{7}, 64)))
	if _, err := registry.Issue(context.Background(), time.Minute); err == nil || store.publishes != 0 {
		t.Fatal("missing registry silently initialized")
	}
	if err := registry.Initialize(context.Background()); err != nil || store.current.Document.Sequence != 1 {
		t.Fatal("explicit init failed", err)
	}
	before := cloneEnrollment(store.current.Document)
	if err := registry.Initialize(context.Background()); !errors.Is(err, ErrEnrollmentOutcome) || !reflect.DeepEqual(before, store.current.Document) {
		t.Fatal("existing registry regenerated")
	}
	if _, err := registry.Issue(context.Background(), time.Minute); err == nil {
		t.Fatal("failed registry continued")
	}
}

func TestEnrollmentRegistryReplaceCancelPreserveCredentialsAndRevoke(t *testing.T) {
	random := append(bytes.Repeat([]byte{7}, 32), bytes.Repeat([]byte{8}, 32)...)
	registry, store, now := registryFixture(t, consumedEnrollment(), bytes.NewReader(random))
	credentials := append([]EnrollmentRecord{}, store.current.Document.Credentials...)
	first, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	second, err := registry.Issue(context.Background(), time.Minute)
	if err != nil || first.Reveal() == second.Reveal() || store.current.Document.Invitations[1].Phase != InvitationCancelled ||
		store.current.Document.Invitations[2].Phase != InvitationPending || !reflect.DeepEqual(credentials, store.current.Document.Credentials) {
		t.Fatal("replacement changed active credentials or reused pending invite", err)
	}
	raw, _ := json.Marshal(store.current.Document)
	if strings.Contains(string(raw), first.Reveal()) || strings.Contains(string(raw), second.Reveal()) || strings.Contains(string(raw), InvitationPrefix) || strings.Contains(string(raw), AddinCredentialPrefix) {
		t.Fatal("raw secret persisted")
	}
	if err := registry.CancelPending(context.Background()); err != nil {
		t.Fatal(err)
	}
	calls := store.publishes
	if err := registry.CancelPending(context.Background()); err != nil || calls != store.publishes {
		t.Fatal("cancel not idempotent")
	}
	digest := credentials[0].Digest
	if err := registry.Revoke(context.Background(), digest); err != nil || store.current.Document.Credentials[0].RevokedAt == nil {
		t.Fatal("revoke not durable", err)
	}
	calls = store.publishes
	if err := registry.Revoke(context.Background(), digest); err != nil || calls != store.publishes {
		t.Fatal("revoke not idempotent")
	}
	if err := registry.Revoke(context.Background(), strings.Repeat("f", 64)); !errors.Is(err, ErrEnrollmentDenied) || calls != store.publishes {
		t.Fatal("unknown digest changed registry")
	}
}

func TestEnrollmentRegistryRefusesInvalidStateRandomClockAndTTLWithoutEffects(t *testing.T) {
	for name, prepare := range map[string]func(*EnrollmentRegistry, *memoryEnrollmentStore, *time.Time){
		"corruption": func(_ *EnrollmentRegistry, s *memoryEnrollmentStore, _ *time.Time) { s.current.Document.Version++ },
		"foreign-install": func(_ *EnrollmentRegistry, s *memoryEnrollmentStore, _ *time.Time) {
			s.current.Document.InstallationID = "install-v1." + strings.Repeat("b", 32)
		},
		"foreign-origin": func(_ *EnrollmentRegistry, s *memoryEnrollmentStore, _ *time.Time) {
			s.current.Document.Origin = "https://127.0.0.1:4012"
		},
		"read-failure":    func(_ *EnrollmentRegistry, s *memoryEnrollmentStore, _ *time.Time) { s.loadErr = ErrEnrollment },
		"clock-backwards": func(_ *EnrollmentRegistry, _ *memoryEnrollmentStore, n *time.Time) { *n = testNow().Add(-time.Second) },
		"entropy-failure": func(r *EnrollmentRegistry, _ *memoryEnrollmentStore, _ *time.Time) {
			r.random = bytes.NewReader([]byte{1})
		},
		"duplicate-entropy": func(r *EnrollmentRegistry, _ *memoryEnrollmentStore, _ *time.Time) {
			r.random = bytes.NewReader(bytes.Repeat([]byte{1}, 32))
		},
	} {
		t.Run(name, func(t *testing.T) {
			registry, store, now := registryFixture(t, pendingEnrollment(), bytes.NewReader(bytes.Repeat([]byte{7}, 32)))
			prepare(registry, store, now)
			before := cloneEnrollment(store.current.Document)
			secret, err := registry.Issue(context.Background(), time.Minute)
			if err == nil || secret.Reveal() != "" || store.publishes != 0 || !reflect.DeepEqual(before, store.current.Document) {
				t.Fatal("invalid registry produced authority/effects")
			}
		})
	}
	for _, ttl := range []time.Duration{0, -time.Second, MaxInvitationLifetime + time.Nanosecond} {
		registry, store, _ := registryFixture(t, emptyEnrollment(), bytes.NewReader(bytes.Repeat([]byte{3}, 32)))
		if secret, err := registry.Issue(context.Background(), ttl); err == nil || secret.Reveal() != "" || store.publishes != 0 {
			t.Fatal("invalid TTL accepted")
		}
	}
	var missing *EnrollmentRegistry
	if _, err := missing.Issue(context.Background(), time.Minute); err == nil || missing.CancelPending(context.Background()) == nil || missing.Revoke(context.Background(), strings.Repeat("a", 64)) == nil {
		t.Fatal("nil registry accepted")
	}
}

func TestEnrollmentRegistryWithholdsSecretAndLatchesPublicationFailure(t *testing.T) {
	registry, store, _ := registryFixture(t, emptyEnrollment(), bytes.NewReader(bytes.Repeat([]byte{7}, 64)))
	store.publishErr = ErrEnrollmentOutcome
	secret, err := registry.Issue(context.Background(), time.Minute)
	if !errors.Is(err, ErrEnrollmentOutcome) || secret.Reveal() != "" || store.publishes != 1 {
		t.Fatal("failed publication exposed secret")
	}
	store.publishErr = nil
	if _, err := registry.Issue(context.Background(), time.Minute); err == nil || store.publishes != 1 {
		t.Fatal("failed publication blindly retried")
	}
	if err := registry.CancelPending(context.Background()); err == nil || store.publishes != 1 {
		t.Fatal("failed registry still wrote")
	}
	registry, store, _ = registryFixture(t, emptyEnrollment(), bytes.NewReader(bytes.Repeat([]byte{7}, 32)))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := registry.Issue(ctx, time.Minute); err == nil || store.publishes != 0 {
		t.Fatal("cancelled request wrote")
	}
	if _, err := registry.Issue(nil, time.Minute); err == nil || store.publishes != 0 {
		t.Fatal("nil context accepted")
	}
}

func TestEnrollmentRegistryHistoryLimitPreservesExistingState(t *testing.T) {
	document := emptyEnrollment()
	for index := range MaxInvitationRecords {
		secret, _ := ParseInvitation(enrollmentToken(InvitationPrefix, byte(index)))
		document.Invitations = append(document.Invitations, InvitationRecord{Digest: enrollmentDigest(document.InstallationID, document.Origin, secret),
			Phase: InvitationCancelled, CreatedAt: testNow(), UpdatedAt: testNow(), ExpiresAt: testNow().Add(time.Minute)})
	}
	if document.Validate() != nil {
		t.Fatal("max history fixture invalid")
	}
	registry, store, _ := registryFixture(t, document, bytes.NewReader(bytes.Repeat([]byte{99}, 32)))
	if _, err := registry.Issue(context.Background(), time.Minute); !errors.Is(err, ErrEnrollmentLimit) || store.publishes != 0 || len(store.current.Document.Invitations) != MaxInvitationRecords {
		t.Fatal("history silently pruned")
	}
	document = emptyEnrollment()
	for index := range MaxEnrollmentRecords {
		invite, _ := ParseInvitation(enrollmentToken(InvitationPrefix, byte(index)))
		credential, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, byte(index)))
		inviteDigest := enrollmentDigest(document.InstallationID, document.Origin, invite)
		credentialDigest := enrollmentDigest(document.InstallationID, document.Origin, credential)
		document.Invitations = append(document.Invitations, InvitationRecord{Digest: inviteDigest, CredentialDigest: credentialDigest,
			Phase: InvitationConsumed, CreatedAt: testNow(), UpdatedAt: testNow(), ExpiresAt: testNow().Add(time.Minute)})
		document.Credentials = append(document.Credentials, EnrollmentRecord{Digest: credentialDigest, InvitationDigest: inviteDigest, CreatedAt: testNow()})
	}
	if document.Validate() != nil {
		t.Fatal("max credentials fixture invalid")
	}
	registry, store, _ = registryFixture(t, document, bytes.NewReader(bytes.Repeat([]byte{99}, 32)))
	if _, err := registry.Issue(context.Background(), time.Minute); !errors.Is(err, ErrEnrollmentLimit) || store.publishes != 0 || len(store.current.Document.Credentials) != MaxEnrollmentRecords {
		t.Fatal("credential limit silently pruned existing authority")
	}
}

func TestEnrollmentRegistryConcurrentIssuanceHasOnePendingInvitation(t *testing.T) {
	var random bytes.Buffer
	for index := range 12 {
		random.Write(bytes.Repeat([]byte{byte(index + 20)}, 32))
	}
	registry, store, _ := registryFixture(t, emptyEnrollment(), &random)
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			if _, err := registry.Issue(context.Background(), time.Minute); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	pending := 0
	for _, invite := range store.current.Document.Invitations {
		if invite.Phase == InvitationPending {
			pending++
		}
	}
	if pending != 1 || len(store.current.Document.Invitations) != 12 || store.current.Document.Validate() != nil {
		t.Fatal("concurrent issuance violated one-pending invariant")
	}
}
