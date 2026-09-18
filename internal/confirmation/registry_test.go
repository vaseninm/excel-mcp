package confirmation

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRegistryIssuesOpaqueShortLivedClaims(t *testing.T) {
	now := time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)
	registry, err := NewRegistry(Config{
		Random: bytes.NewReader(bytes.Repeat([]byte{7}, tokenBytes)),
		TTL:    time.Minute,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	claims := Claims{
		ClientConnectionID: "client-a",
		SessionID:          "session-a",
		CodeHash:           strings.Repeat("a", 64),
	}
	token, err := registry.Issue(claims)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if token != "confirm-v1.BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc" {
		t.Fatalf("token = %q", token)
	}
	resolved, err := registry.Resolve(token)
	if err != nil || resolved != claims {
		t.Fatalf("Resolve = (%+v, %v)", resolved, err)
	}
	now = now.Add(time.Minute)
	if _, err := registry.Resolve(token); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired Resolve error = %v", err)
	}
}

func TestRegistryValidatesInputsAndCleansExpiredItems(t *testing.T) {
	now := time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)
	registry, err := NewRegistry(Config{
		Random: bytes.NewReader(bytes.Repeat([]byte{9}, tokenBytes)),
		TTL:    time.Second,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	valid := Claims{"client-a", "session-a", strings.Repeat("b", 64)}
	for _, claims := range []Claims{
		{},
		{" client", "session-a", strings.Repeat("b", 64)},
		{"client-a", "session-a", strings.Repeat("B", 64)},
	} {
		if _, err := registry.Issue(claims); !errors.Is(err, ErrInvalidClaims) {
			t.Fatalf("Issue(%+v) error = %v", claims, err)
		}
	}
	if _, err := registry.Issue(valid); err != nil {
		t.Fatal(err)
	}
	if removed := registry.Cleanup(now.Add(time.Second)); removed != 1 {
		t.Fatalf("Cleanup removed = %d", removed)
	}
	if _, err := registry.Resolve("bad"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("invalid Resolve error = %v", err)
	}
	if _, err := NewRegistry(Config{TTL: -time.Second}); err == nil {
		t.Fatal("negative TTL was accepted")
	}
	empty, err := NewRegistry(Config{Random: bytes.NewReader(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := empty.Issue(valid); err == nil {
		t.Fatal("Issue succeeded without random bytes")
	}
}

func TestRegistryBindsOneOperationAtomically(t *testing.T) {
	now := time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)
	random := append(bytes.Repeat([]byte{3}, tokenBytes), bytes.Repeat([]byte{4}, tokenBytes)...)
	registry, err := NewRegistry(Config{Random: bytes.NewReader(random), TTL: time.Minute, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	claims := Claims{"client-a", "session-a", strings.Repeat("c", 64)}
	token, err := registry.Issue(claims)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Bind(token, claims, "operation-a"); err != nil {
		t.Fatalf("Bind: %v", err)
	}
	if err := registry.Bind(token, claims, "operation-a"); err != nil {
		t.Fatalf("idempotent Bind: %v", err)
	}
	if err := registry.Bind(token, claims, "operation-b"); !errors.Is(err, ErrOperationMismatch) {
		t.Fatalf("different operation error = %v", err)
	}
	if err := registry.Bind(token, Claims{"client-b", "session-a", strings.Repeat("c", 64)}, "operation-a"); !errors.Is(err, ErrBindingMismatch) {
		t.Fatalf("different client error = %v", err)
	}

	// A known repeat is authorized by the journal before Bind. The token registry
	// itself must never authorize fresh delivery after expiry, even when the
	// operation id was previously bound but never reserved.
	now = now.Add(time.Minute)
	if err := registry.Bind(token, claims, "operation-a"); !errors.Is(err, ErrExpired) {
		t.Fatalf("bound operation after expiry error = %v", err)
	}
	second, err := registry.Issue(claims)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := registry.Bind(second, claims, "operation-c"); !errors.Is(err, ErrExpired) {
		t.Fatalf("unbound expired token error = %v", err)
	}
}
