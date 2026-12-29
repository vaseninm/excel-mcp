package setup

import (
	"context"
	"testing"
)

func TestEnrollmentTransportValidatorAcceptsOnlyDurableActiveScopedAuthority(t *testing.T) {
	registry, store, _ := registryFixture(t, consumedEnrollment(), nil)
	for _, token := range []string{"", "addin-v1.bad", enrollmentToken("pair-v1.", 9), enrollmentToken(InvitationPrefix, 1), enrollmentToken(AddinCredentialPrefix, 3)} {
		if registry.ValidateBearer(context.Background(), token) {
			t.Fatal("non-enrolled transport authority accepted")
		}
	}
	active := enrollmentToken(AddinCredentialPrefix, 2)
	if !registry.ValidateBearer(context.Background(), active) || store.publishes != 0 {
		t.Fatal("active key denied or auth mutated registry")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if registry.ValidateBearer(ctx, active) || registry.ValidateBearer(nil, active) {
		t.Fatal("cancelled authentication accepted")
	}
	if err := registry.Revoke(context.Background(), store.current.Document.Credentials[0].Digest); err != nil {
		t.Fatal(err)
	}
	if registry.ValidateBearer(context.Background(), active) {
		t.Fatal("revoked key authenticated")
	}
	fresh, err := NewEnrollmentRegistry(store, testRuntime(), registry.clock, nil)
	if err != nil || fresh.ValidateBearer(context.Background(), active) {
		t.Fatal("fresh registry revived revoked authority", err)
	}
	store.current.Document.Version++
	if fresh.ValidateBearer(context.Background(), active) {
		t.Fatal("corrupt registry authenticated")
	}
	var missing *EnrollmentRegistry
	if missing.ValidateBearer(context.Background(), active) {
		t.Fatal("missing registry authenticated")
	}
}
