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

func redemptionSecrets(t *testing.T) (EnrollmentSecret, EnrollmentSecret) {
	t.Helper()
	invitation, err := ParseInvitation(enrollmentToken(InvitationPrefix, 1))
	if err != nil {
		t.Fatal(err)
	}
	credential, err := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 40))
	if err != nil {
		t.Fatal(err)
	}
	return invitation, credential
}

func TestEnrollmentRedeemOneIdentityAndAuthenticatedReadOnlyStatus(t *testing.T) {
	registry, store, now := registryFixture(t, pendingEnrollment(), nil)
	invitation, credential := redemptionSecrets(t)
	before := cloneEnrollment(store.current.Document)
	if status, err := registry.Status(context.Background(), credential); !errors.Is(err, ErrEnrollmentDenied) || status != "" || store.publishes != 0 {
		t.Fatal("unknown identity received enrollment status")
	}
	if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
		t.Fatal(err)
	}
	after := cloneEnrollment(store.current.Document)
	if after.Validate() != nil || !validEnrollmentAdvance(before, after) || store.publishes != 1 || after.Sequence != before.Sequence+1 ||
		after.UpdatedAt != *now || len(after.Credentials) != 1 || after.Invitations[0].Phase != InvitationConsumed ||
		after.Invitations[0].CredentialDigest != after.Credentials[0].Digest {
		t.Fatal("redemption was not a single valid consume transition")
	}
	// Discarding the success response does not require replaying the invitation.
	restarted, err := NewEnrollmentRegistry(store, testRuntime(), func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Hour)
	for range 3 {
		status, err := restarted.Status(context.Background(), credential)
		if err != nil || status != EnrollmentValid || !reflect.DeepEqual(after, store.current.Document) || store.publishes != 1 {
			t.Fatal("lost response/read-only status changed or forgot authority", err)
		}
		encoded, err := json.Marshal(status)
		if err != nil || string(encoded) != `"valid"` {
			t.Fatal("status returned more than its fixed state")
		}
	}
	for _, candidate := range []EnrollmentSecret{credential, {value: enrollmentToken(AddinCredentialPrefix, 41)}} {
		if err := restarted.Redeem(context.Background(), invitation, candidate); !errors.Is(err, ErrEnrollmentDenied) {
			t.Fatal("consumed invitation replayed", err)
		}
	}
	if store.publishes != 1 || !reflect.DeepEqual(after, store.current.Document) {
		t.Fatal("replay modified committed authority")
	}
	raw, err := json.Marshal(store.current.Document)
	if err != nil || bytes.Contains(raw, []byte(invitation.Reveal())) || bytes.Contains(raw, []byte(credential.Reveal())) ||
		bytes.Contains(raw, []byte(InvitationPrefix)) || bytes.Contains(raw, []byte(AddinCredentialPrefix)) {
		t.Fatal("redemption persisted a raw secret")
	}
}

func TestEnrollmentRedeemStrictExpiryBoundary(t *testing.T) {
	for _, offset := range []time.Duration{-time.Nanosecond, 0, time.Nanosecond} {
		t.Run(offset.String(), func(t *testing.T) {
			registry, store, now := registryFixture(t, pendingEnrollment(), nil)
			invitation, credential := redemptionSecrets(t)
			*now = store.current.Document.Invitations[0].ExpiresAt.Add(offset)
			before := cloneEnrollment(store.current.Document)
			err := registry.Redeem(context.Background(), invitation, credential)
			if offset < 0 {
				if err != nil || store.publishes != 1 {
					t.Fatal("valid final nanosecond denied", err)
				}
			} else if !errors.Is(err, ErrEnrollmentDenied) || store.publishes != 0 || !reflect.DeepEqual(before, store.current.Document) {
				t.Fatal("expired invitation accepted/changed authority", err)
			}
		})
	}
}

func TestEnrollmentRedeemDeniedInputsNeverPublishOrEchoSecrets(t *testing.T) {
	invitation, credential := redemptionSecrets(t)
	for name, pair := range map[string][2]EnrollmentSecret{
		"unknown invite":      {{value: enrollmentToken(InvitationPrefix, 99)}, credential},
		"missing invite":      {{}, credential},
		"missing credential":  {invitation, {}},
		"swapped types":       {credential, invitation},
		"owner credential":    {invitation, {value: enrollmentToken("pair-v1.", 40)}},
		"noncanonical invite": {{value: invitation.Reveal() + "="}, credential},
		"spaced credential":   {invitation, {value: " " + credential.Reveal()}},
	} {
		t.Run(name, func(t *testing.T) {
			registry, store, _ := registryFixture(t, pendingEnrollment(), nil)
			before := cloneEnrollment(store.current.Document)
			err := registry.Redeem(context.Background(), pair[0], pair[1])
			if !errors.Is(err, ErrEnrollmentDenied) || store.publishes != 0 || !reflect.DeepEqual(before, store.current.Document) {
				t.Fatal("invalid input changed authority", err)
			}
			for _, secret := range pair {
				if secret.Reveal() != "" && strings.Contains(err.Error(), secret.Reveal()) {
					t.Fatal("redemption error exposed a secret")
				}
			}
		})
	}
	for _, candidate := range []EnrollmentSecret{{}, invitation, {value: enrollmentToken("pair-v1.", 40)},
		{value: credential.Reveal() + "="}, {value: enrollmentToken(AddinCredentialPrefix, 99)}} {
		registry, store, _ := registryFixture(t, consumedEnrollment(), nil)
		if status, err := registry.Status(context.Background(), candidate); !errors.Is(err, ErrEnrollmentDenied) || status != "" || store.publishes != 0 {
			t.Fatal("unknown or wrong-type key received status", err)
		}
	}
}

func TestEnrollmentCancelledReplacedAndRevokedInvitationsCannotEnroll(t *testing.T) {
	for _, action := range []string{"cancel", "replace", "consume", "revoke"} {
		t.Run(action, func(t *testing.T) {
			registry, store, _ := registryFixture(t, pendingEnrollment(), bytes.NewReader(bytes.Repeat([]byte{77}, 32)))
			invitation, credential := redemptionSecrets(t)
			switch action {
			case "cancel":
				if err := registry.CancelPending(context.Background()); err != nil {
					t.Fatal(err)
				}
			case "replace":
				if _, err := registry.Issue(context.Background(), time.Minute); err != nil {
					t.Fatal(err)
				}
			case "consume", "revoke":
				if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
					t.Fatal(err)
				}
				if action == "revoke" {
					if err := registry.Revoke(context.Background(), store.current.Document.Credentials[0].Digest); err != nil {
						t.Fatal(err)
					}
					if status, err := registry.Status(context.Background(), credential); err != nil || status != EnrollmentRevoked {
						t.Fatal("revocation not authenticated/preserved", err)
					}
				}
			}
			before, writes := cloneEnrollment(store.current.Document), store.publishes
			for _, candidate := range []EnrollmentSecret{credential, {value: enrollmentToken(AddinCredentialPrefix, 41)}} {
				if err := registry.Redeem(context.Background(), invitation, candidate); !errors.Is(err, ErrEnrollmentDenied) {
					t.Fatal("unusable invitation enrolled a claimant", err)
				}
			}
			if store.publishes != writes || !reflect.DeepEqual(before, store.current.Document) {
				t.Fatal("denied replay changed history")
			}
		})
	}
}

func TestEnrollmentCannotReuseActiveOrRevokedIdentityOnFreshInvitation(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		registry, store, _ := registryFixture(t, pendingEnrollment(), bytes.NewReader(bytes.Repeat([]byte{77}, 32)))
		invitation, credential := redemptionSecrets(t)
		if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
			t.Fatal(err)
		}
		if revoke {
			if err := registry.Revoke(context.Background(), store.current.Document.Credentials[0].Digest); err != nil {
				t.Fatal(err)
			}
		}
		fresh, err := registry.Issue(context.Background(), time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		before, writes := cloneEnrollment(store.current.Document), store.publishes
		if err := registry.Redeem(context.Background(), fresh, credential); !errors.Is(err, ErrEnrollmentDenied) ||
			store.publishes != writes || !reflect.DeepEqual(before, store.current.Document) {
			t.Fatal("fresh invitation rebound an existing identity", err)
		}
		other, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 41))
		if err := registry.Redeem(context.Background(), fresh, other); err != nil {
			t.Fatal("denial consumed the fresh invitation", err)
		}
		status, err := registry.Status(context.Background(), credential)
		if err != nil || !revoke && status != EnrollmentValid || revoke && status != EnrollmentRevoked || len(store.current.Document.Credentials) != 2 {
			t.Fatal("new enrollment changed the old identity", err)
		}
	}
}

func TestEnrollmentRedemptionAndStatusFailClosedOnUnavailableState(t *testing.T) {
	for name, prepare := range map[string]func(*EnrollmentRegistry, *memoryEnrollmentStore, *time.Time){
		"missing": func(_ *EnrollmentRegistry, s *memoryEnrollmentStore, _ *time.Time) { s.current = EnrollmentSnapshot{} },
		"corrupt": func(_ *EnrollmentRegistry, s *memoryEnrollmentStore, _ *time.Time) { s.current.Document.Version++ },
		"foreign installation": func(_ *EnrollmentRegistry, s *memoryEnrollmentStore, _ *time.Time) {
			s.current.Document.InstallationID = "install-v1." + strings.Repeat("b", 32)
		},
		"foreign origin": func(_ *EnrollmentRegistry, s *memoryEnrollmentStore, _ *time.Time) {
			s.current.Document.Origin = "https://127.0.0.1:4012"
		},
		"read failure":    func(_ *EnrollmentRegistry, s *memoryEnrollmentStore, _ *time.Time) { s.loadErr = ErrEnrollment },
		"backward clock":  func(_ *EnrollmentRegistry, _ *memoryEnrollmentStore, n *time.Time) { *n = testNow().Add(-time.Second) },
		"failed registry": func(r *EnrollmentRegistry, _ *memoryEnrollmentStore, _ *time.Time) { r.failed = true },
		"sequence exhausted": func(_ *EnrollmentRegistry, s *memoryEnrollmentStore, _ *time.Time) {
			s.current.Document.Sequence = ^uint64(0)
		},
	} {
		t.Run(name, func(t *testing.T) {
			registry, store, now := registryFixture(t, pendingEnrollment(), nil)
			prepare(registry, store, now)
			invitation, credential := redemptionSecrets(t)
			before := cloneEnrollment(store.current.Document)
			if err := registry.Redeem(context.Background(), invitation, credential); err == nil || store.publishes != 0 {
				t.Fatal("unavailable state enrolled a key")
			}
			if status, err := registry.Status(context.Background(), credential); err == nil || status != "" || store.publishes != 0 ||
				!reflect.DeepEqual(before, cloneEnrollment(store.current.Document)) {
				t.Fatal("unavailable state authenticated or changed authority")
			}
		})
	}
	invitation, credential := redemptionSecrets(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, ctx := range []context.Context{nil, ctx} {
		registry, store, _ := registryFixture(t, pendingEnrollment(), nil)
		if err := registry.Redeem(ctx, invitation, credential); err == nil || store.publishes != 0 {
			t.Fatal("cancelled/missing context enrolled")
		}
		if status, err := registry.Status(ctx, credential); err == nil || status != "" {
			t.Fatal("cancelled/missing context authenticated")
		}
	}
	var missing *EnrollmentRegistry
	if missing.Redeem(context.Background(), invitation, credential) == nil {
		t.Fatal("nil registry enrolled")
	}
	if status, err := missing.Status(context.Background(), credential); err == nil || status != "" {
		t.Fatal("nil registry authenticated")
	}
}

func TestEnrollmentRedemptionPublicationFailureIsNotAcknowledgedOrRetried(t *testing.T) {
	registry, store, _ := registryFixture(t, pendingEnrollment(), nil)
	invitation, credential := redemptionSecrets(t)
	before := cloneEnrollment(store.current.Document)
	store.publishErr = ErrEnrollmentOutcome
	if err := registry.Redeem(context.Background(), invitation, credential); !errors.Is(err, ErrEnrollmentOutcome) ||
		store.publishes != 1 || !reflect.DeepEqual(before, store.current.Document) {
		t.Fatal("publication failure acknowledged or changed memory authority", err)
	}
	store.publishErr = nil
	if err := registry.Redeem(context.Background(), invitation, credential); err == nil || store.publishes != 1 {
		t.Fatal("ambiguous publication blindly retried")
	}
	if status, err := registry.Status(context.Background(), credential); err == nil || status != "" {
		t.Fatal("failed instance authenticated")
	}
	// A provably unchanged committed store can be loaded by a fresh registry.
	restarted, err := NewEnrollmentRegistry(store, testRuntime(), registry.clock, nil)
	if err != nil || restarted.Redeem(context.Background(), invitation, credential) != nil || store.publishes != 2 {
		t.Fatal("known prior committed state could not enroll on restart", err)
	}
}

func TestEnrollmentConcurrentClaimantsEstablishExactlyOneIdentity(t *testing.T) {
	for _, sameIdentity := range []bool{false, true} {
		registry, store, _ := registryFixture(t, pendingEnrollment(), nil)
		invitation, _ := redemptionSecrets(t)
		results := make(chan struct {
			credential EnrollmentSecret
			err        error
		}, 24)
		start := make(chan struct{})
		var group sync.WaitGroup
		for index := range 24 {
			seed := byte(index + 40)
			if sameIdentity {
				seed = 40
			}
			credential, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, seed))
			group.Go(func() {
				<-start
				results <- struct {
					credential EnrollmentSecret
					err        error
				}{credential, registry.Redeem(context.Background(), invitation, credential)}
			})
		}
		close(start)
		group.Wait()
		close(results)
		successes := 0
		var winner EnrollmentSecret
		for result := range results {
			if result.err == nil {
				successes++
				winner = result.credential
			} else if !errors.Is(result.err, ErrEnrollmentDenied) {
				t.Fatal("unexpected concurrent failure", result.err)
			}
		}
		if successes != 1 || store.publishes != 1 || len(store.current.Document.Credentials) != 1 || store.current.Document.Validate() != nil {
			t.Fatal("concurrent claims created duplicate authority")
		}
		if status, err := registry.Status(context.Background(), winner); err != nil || status != EnrollmentValid {
			t.Fatal("winner could not prove possession", err)
		}
	}
}

type redemptionBarrierStore struct {
	*memoryEnrollmentStore
	loaded  chan struct{}
	release chan struct{}
}

func (store *redemptionBarrierStore) Load(ctx context.Context) (EnrollmentSnapshot, error) {
	result, err := store.memoryEnrollmentStore.Load(ctx)
	if err != nil {
		return result, err
	}
	store.loaded <- struct{}{}
	select {
	case <-store.release:
		return result, nil
	case <-ctx.Done():
		return EnrollmentSnapshot{}, ErrEnrollment
	}
}

func TestEnrollmentSeparateRegistryClaimantsUseStoreCAS(t *testing.T) {
	_, memory, now := registryFixture(t, pendingEnrollment(), nil)
	store := &redemptionBarrierStore{memoryEnrollmentStore: memory, loaded: make(chan struct{}, 2), release: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	invitation, credential := redemptionSecrets(t)
	other, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 41))
	results := make(chan error, 2)
	for _, candidate := range []EnrollmentSecret{credential, other} {
		registry, err := NewEnrollmentRegistry(store, testRuntime(), func() time.Time { return *now }, nil)
		if err != nil {
			t.Fatal(err)
		}
		go func() { results <- registry.Redeem(ctx, invitation, candidate) }()
	}
	for range 2 {
		select {
		case <-store.loaded:
		case <-ctx.Done():
			t.Fatal("claimants did not reach the shared snapshot")
		}
	}
	close(store.release)
	first, second := <-results, <-results
	if (first == nil) == (second == nil) || len(memory.current.Document.Credentials) != 1 || memory.current.Document.Validate() != nil || memory.publishes != 2 {
		t.Fatal("separate registries overwrote the winning identity")
	}
	loser := first
	if loser == nil {
		loser = second
	}
	if !errors.Is(loser, ErrEnrollmentOutcome) {
		t.Fatal("CAS loser did not fail closed", loser)
	}
}

func TestEnrollmentRedemptionHistoryLimitNeverPrunesOrReactivates(t *testing.T) {
	document := pendingEnrollment()
	for index := range MaxEnrollmentRecords {
		invite, _ := ParseInvitation(enrollmentToken(InvitationPrefix, byte(index+10)))
		credential, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, byte(index+10)))
		inviteDigest := enrollmentDigest(document.InstallationID, document.Origin, invite)
		credentialDigest := enrollmentDigest(document.InstallationID, document.Origin, credential)
		when := testNow()
		document.Invitations = append(document.Invitations, InvitationRecord{Digest: inviteDigest, CredentialDigest: credentialDigest,
			Phase: InvitationConsumed, CreatedAt: when, UpdatedAt: when, ExpiresAt: when.Add(MaxInvitationLifetime)})
		document.Credentials = append(document.Credentials, EnrollmentRecord{Digest: credentialDigest, InvitationDigest: inviteDigest,
			CreatedAt: when, RevokedAt: &when})
	}
	registry, store, _ := registryFixture(t, document, nil)
	invitation, credential := redemptionSecrets(t)
	before := cloneEnrollment(store.current.Document)
	if err := registry.Redeem(context.Background(), invitation, credential); !errors.Is(err, ErrEnrollmentLimit) ||
		store.publishes != 0 || !reflect.DeepEqual(before, store.current.Document) {
		t.Fatal("redemption pruned retained revocation history", err)
	}
	retained, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 10))
	if status, err := registry.Status(context.Background(), retained); err != nil || status != EnrollmentRevoked || store.publishes != 0 {
		t.Fatal("history limit erased authenticated revocation", err)
	}
}

type redemptionBlockingPublishStore struct {
	*memoryEnrollmentStore
	entered chan struct{}
	release chan struct{}
}

func (store *redemptionBlockingPublishStore) Publish(ctx context.Context, before *EnrollmentSnapshot, next EnrollmentDocument) (EnrollmentSnapshot, error) {
	close(store.entered)
	select {
	case <-store.release:
		return store.memoryEnrollmentStore.Publish(ctx, before, next)
	case <-ctx.Done():
		return EnrollmentSnapshot{}, ErrEnrollmentOutcome
	}
}

func TestEnrollmentRedemptionWaitsForDurablePublicationBeforeSuccess(t *testing.T) {
	_, memory, now := registryFixture(t, pendingEnrollment(), nil)
	store := &redemptionBlockingPublishStore{memoryEnrollmentStore: memory, entered: make(chan struct{}), release: make(chan struct{})}
	registry, err := NewEnrollmentRegistry(store, testRuntime(), func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	invitation, credential := redemptionSecrets(t)
	result := make(chan error, 1)
	go func() { result <- registry.Redeem(ctx, invitation, credential) }()
	select {
	case <-store.entered:
	case <-ctx.Done():
		t.Fatal("publication boundary not reached")
	}
	select {
	case <-result:
		t.Fatal("redeem returned before durable publication")
	default:
	}
	observer, err := NewEnrollmentRegistry(memory, testRuntime(), func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if status, err := observer.Status(ctx, credential); !errors.Is(err, ErrEnrollmentDenied) || status != "" {
		t.Fatal("unpublished key authenticated")
	}
	close(store.release)
	if err := <-result; err != nil {
		t.Fatal("durable publication was not acknowledged", err)
	}
	if status, err := observer.Status(ctx, credential); err != nil || status != EnrollmentValid {
		t.Fatal("durable identity was not visible to a separate observer", err)
	}
}

type redemptionCancelledLoadStore struct {
	*memoryEnrollmentStore
	cancel context.CancelFunc
}

func (store redemptionCancelledLoadStore) Load(ctx context.Context) (EnrollmentSnapshot, error) {
	snapshot, err := store.memoryEnrollmentStore.Load(ctx)
	store.cancel()
	return snapshot, err
}

func TestEnrollmentStatusAndRedemptionDoNotSucceedAfterReadCancellation(t *testing.T) {
	for _, readStatus := range []bool{false, true} {
		_, memory, now := registryFixture(t, consumedEnrollment(), nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		store := redemptionCancelledLoadStore{memoryEnrollmentStore: memory, cancel: cancel}
		registry, err := NewEnrollmentRegistry(store, testRuntime(), func() time.Time { return *now }, nil)
		if err != nil {
			t.Fatal(err)
		}
		credential, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 2))
		if readStatus {
			if status, err := registry.Status(ctx, credential); err == nil || status != "" {
				t.Fatal("cancelled status returned authenticated success")
			}
		} else {
			memory.current.Document = pendingEnrollment()
			invitation, fresh := redemptionSecrets(t)
			if err := registry.Redeem(ctx, invitation, fresh); err == nil || memory.publishes != 0 {
				t.Fatal("cancelled load published enrollment")
			}
		}
	}
}

func FuzzEnrollmentRedemption(f *testing.F) {
	f.Add(enrollmentToken(InvitationPrefix, 1), enrollmentToken(AddinCredentialPrefix, 40), int64(time.Minute))
	f.Add(enrollmentToken(InvitationPrefix, 1), enrollmentToken(AddinCredentialPrefix, 40), int64(MaxInvitationLifetime))
	f.Add("", "pair-v1.not-an-addin-token", int64(0))
	f.Fuzz(func(t *testing.T, invitationRaw, credentialRaw string, offset int64) {
		registry, store, now := registryFixture(t, pendingEnrollment(), nil)
		*now = testNow().Add(time.Duration(offset))
		before := cloneEnrollment(store.current.Document)
		invitation, credential := EnrollmentSecret{value: invitationRaw}, EnrollmentSecret{value: credentialRaw}
		err := registry.Redeem(context.Background(), invitation, credential)
		if err != nil {
			if store.publishes != 0 || !reflect.DeepEqual(before, store.current.Document) ||
				strings.Contains(err.Error(), InvitationPrefix) || strings.Contains(err.Error(), AddinCredentialPrefix) {
				t.Fatal("denied redemption wrote authority or exposed a token")
			}
			return
		}
		if _, err := ParseInvitation(invitationRaw); err != nil {
			t.Fatal("malformed invitation enrolled")
		}
		if _, err := ParseAddinCredential(credentialRaw); err != nil {
			t.Fatal("malformed credential enrolled")
		}
		if !validEnrollmentAdvance(before, store.current.Document) || store.publishes != 1 || len(store.current.Document.Credentials) != 1 ||
			enrollmentDigest(before.InstallationID, before.Origin, invitation) != before.Invitations[0].Digest ||
			store.current.Document.Credentials[0].Digest != enrollmentDigest(before.InstallationID, before.Origin, credential) {
			t.Fatal("successful redemption violated the one-identity transition")
		}
		if status, err := registry.Status(context.Background(), credential); err != nil || status != EnrollmentValid || store.publishes != 1 {
			t.Fatal("enrolled claimant could not authenticate without a second write", err)
		}
	})
}
