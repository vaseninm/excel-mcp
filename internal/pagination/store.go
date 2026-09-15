// Package pagination owns ephemeral range continuation state for one relay
// process. State is deliberately memory-only: a relay restart invalidates all
// cursors rather than accidentally restarting a range read.
package pagination

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

const tokenBytes = 24

var (
	ErrInvalidState = errors.New("invalid range cursor state")
	ErrNotFound     = errors.New("range cursor not found")
)

type Store struct {
	mu     sync.RWMutex
	random io.Reader
	items  map[string]json.RawMessage
}

func NewStore(random io.Reader) *Store {
	if random == nil {
		random = rand.Reader
	}
	return &Store{random: random, items: make(map[string]json.RawMessage)}
}

func (store *Store) Save(state json.RawMessage) (string, error) {
	if store == nil || !json.Valid(state) || !jsonObject(state) {
		return "", ErrInvalidState
	}
	var entropy [tokenBytes]byte
	if _, err := io.ReadFull(store.random, entropy[:]); err != nil {
		return "", fmt.Errorf("create range cursor: %w", err)
	}
	token := "cursor-v1." + base64.RawURLEncoding.EncodeToString(entropy[:])
	store.mu.Lock()
	defer store.mu.Unlock()
	if _, exists := store.items[token]; exists {
		return "", errors.New("range cursor collision")
	}
	store.items[token] = append(json.RawMessage(nil), state...)
	return token, nil
}

func (store *Store) Load(token string) (json.RawMessage, error) {
	if store == nil || token == "" {
		return nil, ErrNotFound
	}
	store.mu.RLock()
	state, ok := store.items[token]
	store.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	return append(json.RawMessage(nil), state...), nil
}

func (store *Store) Delete(token string) error {
	if store == nil || token == "" {
		return ErrNotFound
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if _, ok := store.items[token]; !ok {
		return ErrNotFound
	}
	delete(store.items, token)
	return nil
}

func jsonObject(value []byte) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(value, &object) == nil && object != nil
}
