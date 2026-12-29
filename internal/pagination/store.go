// Package pagination owns ephemeral typed continuation state for one relay
// process. State is deliberately memory-only: a relay restart invalidates all
// cursors rather than accidentally restarting a live workbook read.
package pagination

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

const (
	tokenBytes           = 24
	tokenPrefix          = "cursor-v1."
	DefaultTTL           = 5 * time.Minute
	MaxBoundCursors      = 256
	MaxCursorsPerBinding = 32
)

type Kind string

const (
	KindRange Kind = "range"
	KindFind  Kind = "find"
)

var (
	ErrInvalidState = errors.New("invalid cursor state")
	ErrInvalidToken = errors.New("invalid cursor token")
	ErrKindMismatch = errors.New("cursor kind mismatch")
	ErrExpired      = errors.New("cursor expired")
	ErrLimit        = errors.New("cursor capacity reached")
)

type Config struct {
	Random io.Reader
	TTL    time.Duration
	Now    func() time.Time
}

type item struct {
	kind      Kind
	binding   string
	state     json.RawMessage
	expiresAt time.Time
}

type Store struct {
	mu     sync.Mutex
	random io.Reader
	ttl    time.Duration
	now    func() time.Time
	items  map[string]item
}

func NewStore(config Config) (*Store, error) {
	if config.TTL < 0 {
		return nil, errors.New("cursor TTL cannot be negative")
	}
	if config.Random == nil {
		config.Random = rand.Reader
	}
	if config.TTL == 0 {
		config.TTL = DefaultTTL
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Store{
		random: config.Random,
		ttl:    config.TTL,
		now:    config.Now,
		items:  make(map[string]item),
	}, nil
}

func (store *Store) TTL() time.Duration {
	if store == nil {
		return 0
	}
	return store.ttl
}

func (store *Store) Save(kind Kind, state json.RawMessage) (string, error) {
	return store.save(kind, state, "")
}

// Bound cursors are isolated from legacy owner cursors and from other books.
// The host supplies the proven session identity, never a client state field.
func (store *Store) SaveBound(kind Kind, state json.RawMessage, binding string) (string, error) {
	if binding == "" || len(binding) > 128 {
		return "", ErrInvalidState
	}
	return store.save(kind, state, binding)
}

func (store *Store) save(kind Kind, state json.RawMessage, binding string) (string, error) {
	if store == nil || !validKind(kind) || !json.Valid(state) || !jsonObject(state) {
		return "", ErrInvalidState
	}
	var entropy [tokenBytes]byte
	if _, err := io.ReadFull(store.random, entropy[:]); err != nil {
		return "", fmt.Errorf("create cursor: %w", err)
	}
	token := tokenPrefix + base64.RawURLEncoding.EncodeToString(entropy[:])
	now := store.now()
	store.mu.Lock()
	defer store.mu.Unlock()
	store.cleanupLocked(now)
	if binding != "" {
		bound, own := 0, 0
		for _, entry := range store.items {
			if entry.binding != "" {
				bound++
			}
			if entry.binding == binding {
				own++
			}
		}
		if bound >= MaxBoundCursors || own >= MaxCursorsPerBinding {
			return "", ErrLimit
		}
	}
	if _, exists := store.items[token]; exists {
		return "", errors.New("cursor collision")
	}
	store.items[token] = item{
		kind:      kind,
		binding:   binding,
		state:     append(json.RawMessage(nil), state...),
		expiresAt: now.Add(store.ttl),
	}
	return token, nil
}

// Take atomically consumes one continuation. Concurrent or repeated consumers
// cannot observe the same state and therefore cannot return duplicate pages.
func (store *Store) Take(kind Kind, token string) (json.RawMessage, error) {
	return store.take(kind, token, "")
}

func (store *Store) TakeBound(kind Kind, token, binding string) (json.RawMessage, error) {
	if binding == "" || len(binding) > 128 {
		return nil, ErrInvalidToken
	}
	return store.take(kind, token, binding)
}

func (store *Store) take(kind Kind, token, binding string) (json.RawMessage, error) {
	if store == nil || !validToken(token) || !validKind(kind) {
		return nil, ErrInvalidToken
	}
	now := store.now()
	store.mu.Lock()
	defer store.mu.Unlock()
	entry, ok := store.items[token]
	if !ok {
		return nil, ErrExpired
	}
	if entry.binding != binding {
		return nil, ErrInvalidToken
	}
	if !now.Before(entry.expiresAt) {
		delete(store.items, token)
		return nil, ErrExpired
	}
	if entry.kind != kind {
		return nil, ErrKindMismatch
	}
	delete(store.items, token)
	return append(json.RawMessage(nil), entry.state...), nil
}

func (store *Store) Delete(token string) error {
	return store.delete(token, "")
}

func (store *Store) DeleteBound(token, binding string) error {
	if binding == "" || len(binding) > 128 {
		return ErrInvalidToken
	}
	return store.delete(token, binding)
}

func (store *Store) delete(token, binding string) error {
	if store == nil || !validToken(token) {
		return ErrInvalidToken
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if entry, exists := store.items[token]; exists && entry.binding != binding {
		return ErrInvalidToken
	}
	delete(store.items, token)
	return nil
}

func (store *Store) Cleanup(now time.Time) int {
	if store == nil {
		return 0
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.cleanupLocked(now)
}

func (store *Store) cleanupLocked(now time.Time) int {
	removed := 0
	for token, entry := range store.items {
		if !now.Before(entry.expiresAt) {
			delete(store.items, token)
			removed++
		}
	}
	return removed
}

func validKind(kind Kind) bool {
	return kind == KindRange || kind == KindFind
}

func validToken(token string) bool {
	if !strings.HasPrefix(token, tokenPrefix) {
		return false
	}
	encoded := strings.TrimPrefix(token, tokenPrefix)
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	return err == nil && len(decoded) == tokenBytes
}

func jsonObject(value []byte) bool {
	var object map[string]json.RawMessage
	return json.Unmarshal(value, &object) == nil && object != nil
}
