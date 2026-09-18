// Package confirmation owns short-lived, memory-only confirmation tokens for
// restricted Office.js previews. Relay restarts intentionally invalidate every
// token.
package confirmation

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

const (
	tokenBytes  = 32
	tokenPrefix = "confirm-v1."
	DefaultTTL  = 5 * time.Minute
)

var (
	ErrInvalidClaims     = errors.New("invalid confirmation claims")
	ErrInvalidToken      = errors.New("invalid confirmation token")
	ErrExpired           = errors.New("confirmation token expired")
	ErrBindingMismatch   = errors.New("confirmation token binding mismatch")
	ErrOperationMismatch = errors.New("confirmation token already bound to another operation")
)

type Config struct {
	Random io.Reader
	TTL    time.Duration
	Now    func() time.Time
}

// Claims bind a preview token to one MCP connection, exact source digest and
// workbook session. Bind adds the operation identity atomically.
type Claims struct {
	ClientConnectionID string
	SessionID          string
	CodeHash           string
}

type entry struct {
	claims      Claims
	expiresAt   time.Time
	operationID string
}

// Bind atomically authorizes exactly one operation identity. An identical
// operation may repeat this transition while its journal reservation races the
// first caller; a different operation can never reuse the token.
func (registry *Registry) Bind(token string, claims Claims, operationID string) error {
	if registry == nil || !validToken(token) {
		return ErrInvalidToken
	}
	if !validClaims(claims) || !validIdentifier(operationID) {
		return ErrInvalidClaims
	}
	now := registry.now()
	registry.mu.Lock()
	defer registry.mu.Unlock()
	item, ok := registry.items[token]
	if !ok {
		return ErrExpired
	}
	if item.claims != claims {
		return ErrBindingMismatch
	}
	if !now.Before(item.expiresAt) {
		delete(registry.items, token)
		return ErrExpired
	}
	if item.operationID != "" {
		if item.operationID == operationID {
			return nil
		}
		return ErrOperationMismatch
	}
	item.operationID = operationID
	registry.items[token] = item
	return nil
}

type Registry struct {
	mu     sync.Mutex
	random io.Reader
	ttl    time.Duration
	now    func() time.Time
	items  map[string]entry
}

func NewRegistry(config Config) (*Registry, error) {
	if config.TTL < 0 {
		return nil, errors.New("confirmation TTL cannot be negative")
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
	return &Registry{
		random: config.Random,
		ttl:    config.TTL,
		now:    config.Now,
		items:  make(map[string]entry),
	}, nil
}

func (registry *Registry) TTL() time.Duration {
	if registry == nil {
		return 0
	}
	return registry.ttl
}

func (registry *Registry) Issue(claims Claims) (string, error) {
	if registry == nil || !validClaims(claims) {
		return "", ErrInvalidClaims
	}
	var entropy [tokenBytes]byte
	if _, err := io.ReadFull(registry.random, entropy[:]); err != nil {
		return "", fmt.Errorf("create confirmation token: %w", err)
	}
	token := tokenPrefix + base64.RawURLEncoding.EncodeToString(entropy[:])
	now := registry.now()
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.cleanupLocked(now)
	if _, exists := registry.items[token]; exists {
		return "", errors.New("confirmation token collision")
	}
	registry.items[token] = entry{claims: claims, expiresAt: now.Add(registry.ttl)}
	return token, nil
}

// Resolve reads unexpired claims without consuming or binding the token. It is
// intentionally insufficient to authorize execution; callers must use Bind.
func (registry *Registry) Resolve(token string) (Claims, error) {
	if registry == nil || !validToken(token) {
		return Claims{}, ErrInvalidToken
	}
	now := registry.now()
	registry.mu.Lock()
	defer registry.mu.Unlock()
	item, ok := registry.items[token]
	if !ok {
		return Claims{}, ErrExpired
	}
	if !now.Before(item.expiresAt) {
		delete(registry.items, token)
		return Claims{}, ErrExpired
	}
	return item.claims, nil
}

func (registry *Registry) Cleanup(now time.Time) int {
	if registry == nil {
		return 0
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	return registry.cleanupLocked(now)
}

func (registry *Registry) cleanupLocked(now time.Time) int {
	removed := 0
	for token, item := range registry.items {
		if !now.Before(item.expiresAt) {
			delete(registry.items, token)
			removed++
		}
	}
	return removed
}

func validClaims(claims Claims) bool {
	return validIdentifier(claims.ClientConnectionID) &&
		validIdentifier(claims.SessionID) && validCodeHash(claims.CodeHash)
}

func validIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 256 {
		return false
	}
	for index, character := range []byte(value) {
		if (character >= 'A' && character <= 'Z') ||
			(character >= 'a' && character <= 'z') ||
			(character >= '0' && character <= '9') ||
			(index > 0 && (character == '.' || character == '_' || character == ':' || character == '-')) {
			continue
		}
		return false
	}
	return true
}

func validCodeHash(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, character := range []byte(value) {
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return false
		}
	}
	return true
}

func validToken(token string) bool {
	if !strings.HasPrefix(token, tokenPrefix) {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, tokenPrefix))
	return err == nil && len(decoded) == tokenBytes
}
