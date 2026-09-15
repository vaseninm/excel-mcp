package pagination

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"
)

func TestStoreRoundTripsOpaqueCopiedState(t *testing.T) {
	store := NewStore(bytes.NewReader(bytes.Repeat([]byte{7}, tokenBytes)))
	state := json.RawMessage(`{"session":"session-a","remaining":["B1:C2"]}`)
	token, err := store.Save(state)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if token != "cursor-v1.BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcH" {
		t.Fatalf("token = %q", token)
	}
	state[2] = 'X'
	loaded, err := store.Load(token)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if string(loaded) != `{"session":"session-a","remaining":["B1:C2"]}` {
		t.Fatalf("loaded = %s", loaded)
	}
	loaded[2] = 'Y'
	again, _ := store.Load(token)
	if string(again) != `{"session":"session-a","remaining":["B1:C2"]}` {
		t.Fatalf("stored state was mutable: %s", again)
	}
	if err := store.Delete(token); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Load(token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Load deleted error = %v", err)
	}
}

func TestStoreRejectsNonObjectsAndRandomFailure(t *testing.T) {
	store := NewStore(bytes.NewReader(nil))
	for _, state := range []json.RawMessage{nil, json.RawMessage(`[]`), json.RawMessage(`{"x":`)} {
		if _, err := store.Save(state); !errors.Is(err, ErrInvalidState) {
			t.Fatalf("Save(%s) error = %v", state, err)
		}
	}
	if _, err := store.Save(json.RawMessage(`{"valid":true}`)); err == nil {
		t.Fatal("Save succeeded without random bytes")
	}
}
