package pagination

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestStoreAtomicallyConsumesOpaqueCopiedState(t *testing.T) {
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	store, err := NewStore(Config{
		Random: bytes.NewReader(bytes.Repeat([]byte{7}, tokenBytes)),
		TTL:    time.Minute,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	state := json.RawMessage(`{"session":"session-a","remaining":["B1:C2"]}`)
	token, err := store.Save(KindRange, state)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if token != "cursor-v1.BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcH" {
		t.Fatalf("token = %q", token)
	}
	state[2] = 'X'
	loaded, err := store.Take(KindRange, token)
	if err != nil {
		t.Fatalf("Take: %v", err)
	}
	if string(loaded) != `{"session":"session-a","remaining":["B1:C2"]}` {
		t.Fatalf("loaded = %s", loaded)
	}
	loaded[2] = 'Y'
	if _, err := store.Take(KindRange, token); !errors.Is(err, ErrExpired) {
		t.Fatalf("second Take error = %v", err)
	}
}

func TestStoreDistinguishesInvalidExpiredAndWrongKind(t *testing.T) {
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	random := append(bytes.Repeat([]byte{8}, tokenBytes), bytes.Repeat([]byte{10}, tokenBytes)...)
	store, err := NewStore(Config{
		Random: bytes.NewReader(random),
		TTL:    time.Minute,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.Save(KindRange, json.RawMessage(`{"page":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Take(KindFind, first); !errors.Is(err, ErrKindMismatch) {
		t.Fatalf("wrong kind error = %v", err)
	}
	if _, err := store.Take(KindRange, "cursor-v1.not-base64"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("invalid token error = %v", err)
	}
	second, err := store.Save(KindRange, json.RawMessage(`{"page":2}`))
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if _, err := store.Take(KindRange, second); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired error = %v", err)
	}
	if _, err := store.Take(KindRange, first); !errors.Is(err, ErrExpired) {
		t.Fatalf("cleaned cursor error = %v", err)
	}
}

func TestStoreCleanupAndInputValidation(t *testing.T) {
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	store, err := NewStore(Config{
		Random: bytes.NewReader(bytes.Repeat([]byte{9}, tokenBytes)),
		TTL:    time.Second,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []json.RawMessage{nil, json.RawMessage(`[]`), json.RawMessage(`{"x":`)} {
		if _, err := store.Save(KindRange, state); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("Save(%s) error = %v", state, err)
		}
	}
	if _, err := store.Save(Kind("unknown"), json.RawMessage(`{}`)); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("unknown kind error = %v", err)
	}
	if _, err := store.Save(KindRange, json.RawMessage(`{"valid":true}`)); err != nil {
		t.Fatal(err)
	}
	if removed := store.Cleanup(now.Add(time.Second)); removed != 1 {
		t.Fatalf("cleanup removed = %d", removed)
	}
	if err := store.Delete("bad"); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("invalid delete error = %v", err)
	}
	if _, err := NewStore(Config{TTL: -time.Second}); err == nil {
		t.Fatal("negative TTL was accepted")
	}
	empty, err := NewStore(Config{Random: bytes.NewReader(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := empty.Save(KindRange, json.RawMessage(`{"valid":true}`)); err == nil {
		t.Fatal("Save succeeded without random bytes")
	}
}
