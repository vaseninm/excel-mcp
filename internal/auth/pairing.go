package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const (
	pairingStateVersion = 1
	pairingSecretBytes  = 32
	pairingSecretPrefix = "pair-v1."
	pairingStateName    = "pairing.json"
)

var (
	ErrInvalidPairingConfig = errors.New("invalid pairing configuration")
	ErrInvalidPairingSecret = errors.New("invalid pairing secret")
	ErrPairingStateMissing  = errors.New("pairing state missing")
	ErrPairingStateCorrupt  = errors.New("pairing state corrupt")
	ErrPairingStateExists   = errors.New("pairing state already exists; fresh setup cannot adopt it")
	ErrInsecurePermissions  = errors.New("pairing state permissions are not owner-only")
)

// PairingSource identifies where the active credential came from without
// exposing the credential itself.
type PairingSource string

const (
	PairingSourceConfigured PairingSource = "configured"
	PairingSourcePersisted  PairingSource = "persisted"
	PairingSourceGenerated  PairingSource = "generated"
)

// PairingConfig selects a configured credential or the directory where an
// automatically generated credential is persisted. A configured credential
// takes precedence and is not copied into the state directory.
type PairingConfig struct {
	Directory        string
	ConfiguredSecret string
	Random           io.Reader
}

// Pairing validates bearer credentials without retaining their plaintext.
// The persisted plaintext is needed only so later serve processes can reuse
// the same credential; an explicit pairing workflow will own revealing it.
type Pairing struct {
	digest [sha256.Size]byte
	source PairingSource
}

// PairingCredential is the outbound half of the pairing boundary used by an
// MCP subprocess. Plaintext is only available through the explicit Reveal
// method for the user-invoked pairing show workflow.
type PairingCredential struct {
	mu     sync.RWMutex
	secret []byte
	source PairingSource
}

type pairingStateFile struct {
	Version int    `json:"version"`
	Secret  string `json:"secret"`
}

type pairingWriteFile func(string, []byte, os.FileMode) (bool, error)

// OpenPairing opens the configured pairing boundary. If ConfiguredSecret is
// empty, it reuses pairing.json or creates it with a new 256-bit credential.
func OpenPairing(config PairingConfig) (*Pairing, error) {
	return openPairing(config, atomicWritePairingFile)
}

// Explicit fresh-install creation only. Existing/competing credentials are a
// conflict, not a persisted winner to adopt. Legacy OpenPairing convergence and
// existing-only managed startup semantics are unchanged.
func InitializeFreshPairing(config PairingConfig) (*Pairing, error) {
	return openPairingMode(config, atomicWritePairingFile, true)
}

// OpenExistingPairing supplies the inbound validator for managed startup.
// Unlike legacy OpenPairing it cannot create a lost owner credential.
func OpenExistingPairing(config PairingConfig) (*Pairing, error) {
	credential, err := LoadPairingCredential(config)
	if err != nil {
		return nil, err
	}
	defer credential.Close()
	credential.mu.RLock()
	defer credential.mu.RUnlock()
	return newPairing(string(credential.secret), credential.source), nil
}

// LoadPairingCredential loads configured or already-persisted pairing state.
// Unlike OpenPairing it never creates a credential, so starting an MCP
// subprocess before serve fails closed.
func LoadPairingCredential(config PairingConfig) (*PairingCredential, error) {
	configured := strings.TrimSpace(config.ConfiguredSecret)
	if configured != "" {
		if !validPairingSecret(configured) {
			return nil, ErrInvalidPairingSecret
		}
		return &PairingCredential{secret: []byte(configured), source: PairingSourceConfigured}, nil
	}
	directory := strings.TrimSpace(config.Directory)
	if directory == "" {
		return nil, fmt.Errorf("%w: directory is required when no secret is configured", ErrInvalidPairingConfig)
	}
	info, err := os.Lstat(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrPairingStateMissing
	}
	if err != nil {
		return nil, fmt.Errorf("stat pairing directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return nil, fmt.Errorf("%w: pairing path is not a regular directory", ErrInvalidPairingConfig)
	}
	if err := protectPrivateAuthPath(directory, true); err != nil {
		return nil, fmt.Errorf("protect pairing directory: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%w: %s has mode %o", ErrInsecurePermissions, directory, info.Mode().Perm())
	}
	secret, found, err := loadPairingSecret(filepath.Join(directory, pairingStateName))
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrPairingStateMissing
	}
	return &PairingCredential{secret: []byte(secret), source: PairingSourcePersisted}, nil
}

// Authorize applies the credential to one loopback relay request.
func (credential *PairingCredential) Authorize(request *http.Request) {
	if credential == nil || request == nil {
		return
	}
	credential.mu.RLock()
	defer credential.mu.RUnlock()
	if len(credential.secret) != 0 {
		request.Header.Set("Authorization", "Bearer "+string(credential.secret))
	}
}

// Close zeroes retained credential bytes after the MCP connection stops.
func (credential *PairingCredential) Close() {
	if credential == nil {
		return
	}
	credential.mu.Lock()
	defer credential.mu.Unlock()
	for index := range credential.secret {
		credential.secret[index] = 0
	}
	credential.secret = nil
}

func (credential *PairingCredential) Source() PairingSource {
	if credential == nil {
		return ""
	}
	return credential.source
}

// Reveal returns the pairing secret only for an explicit user-facing display.
// Callers must not use it in logs or diagnostics. Close the credential after use.
func (credential *PairingCredential) Reveal() string {
	if credential == nil {
		return ""
	}
	credential.mu.RLock()
	defer credential.mu.RUnlock()
	return string(credential.secret)
}

func (*PairingCredential) String() string   { return "pairing credential [REDACTED]" }
func (*PairingCredential) GoString() string { return "pairing credential [REDACTED]" }

func openPairing(config PairingConfig, writeFile pairingWriteFile) (*Pairing, error) {
	return openPairingMode(config, writeFile, false)
}

func openPairingMode(config PairingConfig, writeFile pairingWriteFile, fresh bool) (*Pairing, error) {
	configured := strings.TrimSpace(config.ConfiguredSecret)
	if configured != "" {
		if fresh {
			return nil, ErrInvalidPairingConfig
		}
		if !validPairingSecret(configured) {
			return nil, ErrInvalidPairingSecret
		}
		return newPairing(configured, PairingSourceConfigured), nil
	}

	directory := strings.TrimSpace(config.Directory)
	if directory == "" {
		return nil, fmt.Errorf("%w: directory is required when no secret is configured", ErrInvalidPairingConfig)
	}
	if config.Random == nil {
		config.Random = rand.Reader
	}
	if err := ensurePrivatePairingDirectory(directory); err != nil {
		return nil, err
	}

	path := filepath.Join(directory, pairingStateName)
	secret, found, err := loadPairingSecret(path)
	if err != nil {
		return nil, err
	}
	if found {
		if fresh {
			return nil, ErrPairingStateExists
		}
		return newPairing(secret, PairingSourcePersisted), nil
	}

	secret, err = generatePairingSecret(config.Random)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(pairingStateFile{Version: pairingStateVersion, Secret: secret})
	if err != nil {
		return nil, fmt.Errorf("encode pairing state: %w", err)
	}
	published, err := writeFile(path, encoded, 0o600)
	if err != nil {
		return nil, fmt.Errorf("persist pairing state: %w", err)
	}
	if !published {
		if fresh {
			return nil, ErrPairingStateExists
		}
		winner, found, err := loadPairingSecret(path)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("%w: concurrently created state disappeared", ErrPairingStateCorrupt)
		}
		return newPairing(winner, PairingSourcePersisted), nil
	}
	return newPairing(secret, PairingSourceGenerated), nil
}

func newPairing(secret string, source PairingSource) *Pairing {
	return &Pairing{digest: sha256.Sum256([]byte(secret)), source: source}
}

// ValidateBearer implements relay.BearerValidator. Hashing first keeps the
// comparison fixed-width even for malformed or differently sized inputs.
func (pairing *Pairing) ValidateBearer(_ context.Context, token string) bool {
	if pairing == nil {
		return false
	}
	actual := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(actual[:], pairing.digest[:]) == 1
}

// Source reports credential provenance without exposing secret material.
func (pairing *Pairing) Source() PairingSource {
	if pairing == nil {
		return ""
	}
	return pairing.source
}

// String prevents accidental plaintext or digest disclosure through logs.
func (pairing *Pairing) String() string {
	return "pairing credential [REDACTED]"
}

// GoString prevents %#v from bypassing String's redaction.
func (pairing *Pairing) GoString() string {
	return "pairing credential [REDACTED]"
}

func generatePairingSecret(random io.Reader) (string, error) {
	var secret [pairingSecretBytes]byte
	if _, err := io.ReadFull(random, secret[:]); err != nil {
		return "", fmt.Errorf("generate pairing secret: %w", err)
	}
	return pairingSecretPrefix + base64.RawURLEncoding.EncodeToString(secret[:]), nil
}

func validPairingSecret(secret string) bool {
	if !strings.HasPrefix(secret, pairingSecretPrefix) {
		return false
	}
	encoded := strings.TrimPrefix(secret, pairingSecretPrefix)
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	return err == nil && len(decoded) == pairingSecretBytes
}

func loadPairingSecret(path string) (string, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("stat pairing state: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", false, fmt.Errorf("%w: %s is not a regular file", ErrPairingStateCorrupt, path)
	}
	if err := protectPrivateAuthPath(path, false); err != nil {
		return "", false, fmt.Errorf("protect pairing state: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return "", false, fmt.Errorf("%w: %s has mode %o", ErrInsecurePermissions, path, info.Mode().Perm())
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return "", false, fmt.Errorf("read pairing state: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var state pairingStateFile
	if err := decoder.Decode(&state); err != nil {
		return "", false, fmt.Errorf("%w: %v", ErrPairingStateCorrupt, err)
	}
	if err := ensurePairingEOF(decoder); err != nil {
		return "", false, fmt.Errorf("%w: %v", ErrPairingStateCorrupt, err)
	}
	if state.Version != pairingStateVersion || !validPairingSecret(state.Secret) {
		return "", false, fmt.Errorf("%w: unsupported version or invalid secret", ErrPairingStateCorrupt)
	}
	return state.Secret, true, nil
}

func ensurePrivatePairingDirectory(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("create pairing state directory: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("stat pairing state directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: %s is not a regular directory", ErrInvalidPairingConfig, path)
	}
	if err := protectPrivateAuthPath(path, true); err != nil {
		return fmt.Errorf("protect pairing state directory: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: %s has mode %o", ErrInsecurePermissions, path, info.Mode().Perm())
	}
	return nil
}

func atomicWritePairingFile(path string, data []byte, mode os.FileMode) (published bool, returnErr error) {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".pairing-*")
	if err != nil {
		return false, err
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		_ = os.Remove(temporaryPath)
	}()
	if err := temporary.Chmod(mode); err != nil {
		return false, err
	}
	if err := protectPrivateAuthPath(temporaryPath, false); err != nil {
		return false, err
	}
	if _, err := temporary.Write(data); err != nil {
		return false, err
	}
	if err := temporary.Sync(); err != nil {
		return false, err
	}
	if err := temporary.Close(); err != nil {
		return false, err
	}
	if err := os.Link(temporaryPath, path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, err
	}
	if runtime.GOOS == "windows" {
		return true, nil
	}
	directoryHandle, err := os.Open(directory)
	if err != nil {
		return false, err
	}
	defer directoryHandle.Close()
	if err := directoryHandle.Sync(); err != nil {
		return false, err
	}
	return true, nil
}

func ensurePairingEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}
