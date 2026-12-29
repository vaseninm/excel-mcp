package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

const (
	keyringStateVersion = 1
	signatureVersion    = 1
	signingKeyBytes     = 32
	keyIDRandomBytes    = 16
	keyIDPrefix         = "key-v1."
	keyringStateName    = "signing-keyring.json"
	maxKeyringStateSize = 1 << 20
	maxKeyringKeys      = 4096
	signatureDomain     = "excel-live-mcp:restore-signature:v1\x00"
)

var (
	ErrInvalidKeyringConfig         = errors.New("invalid signing keyring configuration")
	ErrKeyringStateMissing          = errors.New("signing keyring state missing")
	ErrKeyringStateCorrupt          = errors.New("signing keyring state corrupt")
	ErrKeyringStateExists           = errors.New("signing keyring already exists; fresh setup cannot adopt it")
	ErrKeyringInsecurePermissions   = errors.New("signing keyring permissions are not owner-only")
	ErrSigningKeyUnavailable        = errors.New("restore signing key unavailable")
	ErrInvalidSignature             = errors.New("invalid restore signature")
	ErrRevocationConfirmationNeeded = errors.New("signing key revocation confirmation required")
	ErrActiveSigningKeyCannotRevoke = errors.New("active signing key cannot be revoked before rotation")
	rawURLBase64                    = base64.RawURLEncoding.Strict()
)

// RevocationConfirmation is deliberately verbose so callers cannot revoke a
// verification key with a default bool or an omitted option.
type RevocationConfirmation string

const ConfirmSigningKeyRevocation RevocationConfirmation = "revoke-signing-key-and-disable-existing-restore-tokens"

type KeyID string

type KeyState string

const (
	KeyStateActive           KeyState = "active"
	KeyStateVerificationOnly KeyState = "verification_only"
	KeyStateRevoked          KeyState = "revoked"
)

type KeyInfo struct {
	ID    KeyID    `json:"key_id"`
	State KeyState `json:"state"`
}

// Signature identifies the key required to verify an HMAC without exposing
// key material. Callers are responsible for signing canonical token bytes.
type Signature struct {
	Version int    `json:"version"`
	KeyID   KeyID  `json:"key_id"`
	MAC     string `json:"mac"`
}

func (signature Signature) String() string {
	return fmt.Sprintf("restore signature %s [REDACTED]", signature.KeyID)
}

func (signature Signature) GoString() string {
	return signature.String()
}

type KeyringConfig struct {
	Directory string
	Random    io.Reader
}

// Keyring owns one active signer and any verification-only predecessors. It
// never exports raw key material and must not be copied after first use.
type Keyring struct {
	mu      sync.RWMutex
	path    string
	random  io.Reader
	active  KeyID
	keys    map[KeyID]signingKey
	replace keyringReplaceFile
	closed  bool
}

type signingKey struct {
	State  KeyState
	Secret [signingKeyBytes]byte
}

type keyringStateFile struct {
	Version     int               `json:"version"`
	ActiveKeyID KeyID             `json:"active_key_id"`
	Keys        []keyringStateKey `json:"keys"`
}

type keyringStateKey struct {
	ID     KeyID    `json:"key_id"`
	State  KeyState `json:"state"`
	Secret string   `json:"secret,omitempty"`
}

type keyringCreateFile func(string, []byte, os.FileMode) (bool, error)
type keyringReplaceFile func(string, []byte, os.FileMode) error

func OpenKeyring(config KeyringConfig) (*Keyring, error) {
	return openKeyring(config, false, atomicCreateKeyringFile, atomicReplaceKeyringFile)
}

// InitializeKeyring explicitly permits first-time state creation. Ordinary
// startup must use OpenKeyring so lost state cannot be replaced silently.
func InitializeKeyring(config KeyringConfig) (*Keyring, error) {
	return openKeyring(config, true, atomicCreateKeyringFile, atomicReplaceKeyringFile)
}

// Fresh-install-only creation refuses both a pre-existing signer and a
// concurrent create winner. It never resets/adopts unknown signing authority.
func InitializeFreshKeyring(config KeyringConfig) (*Keyring, error) {
	return openKeyringMode(config, true, atomicCreateKeyringFile, atomicReplaceKeyringFile, true)
}

func openKeyring(config KeyringConfig, initialize bool, create keyringCreateFile, replace keyringReplaceFile) (*Keyring, error) {
	return openKeyringMode(config, initialize, create, replace, false)
}

func openKeyringMode(config KeyringConfig, initialize bool, create keyringCreateFile, replace keyringReplaceFile, fresh bool) (*Keyring, error) {
	directory := strings.TrimSpace(config.Directory)
	if directory == "" || create == nil || replace == nil {
		return nil, fmt.Errorf("%w: directory and persistence functions are required", ErrInvalidKeyringConfig)
	}
	if config.Random == nil {
		config.Random = rand.Reader
	}
	if err := ensurePrivateKeyringDirectory(directory); err != nil {
		return nil, err
	}
	path := filepath.Join(directory, keyringStateName)
	state, found, err := loadKeyringState(path)
	if err != nil {
		return nil, err
	}
	if found {
		if fresh {
			return nil, ErrKeyringStateExists
		}
		return keyringFromState(path, config.Random, replace, state)
	}
	if !initialize {
		return nil, ErrKeyringStateMissing
	}

	id, secret, err := generateSigningKey(config.Random)
	if err != nil {
		return nil, err
	}
	state = keyringStateFile{
		Version:     keyringStateVersion,
		ActiveKeyID: id,
		Keys: []keyringStateKey{{
			ID: id, State: KeyStateActive, Secret: rawURLBase64.EncodeToString(secret[:]),
		}},
	}
	encoded, err := encodeKeyringState(state)
	if err != nil {
		return nil, err
	}
	published, err := create(path, encoded, 0o600)
	if err != nil {
		return nil, fmt.Errorf("persist initial signing keyring: %w", err)
	}
	if !published {
		if fresh {
			return nil, ErrKeyringStateExists
		}
		winner, found, err := loadKeyringState(path)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("%w: concurrently created state disappeared", ErrKeyringStateCorrupt)
		}
		state = winner
	}
	return keyringFromState(path, config.Random, replace, state)
}

func keyringFromState(path string, random io.Reader, replace keyringReplaceFile, state keyringStateFile) (*Keyring, error) {
	keys, err := decodeKeyringKeys(state)
	if err != nil {
		return nil, err
	}
	return &Keyring{path: path, random: random, replace: replace, active: state.ActiveKeyID, keys: keys}, nil
}

func (keyring *Keyring) ActiveKeyID() KeyID {
	if keyring == nil {
		return ""
	}
	keyring.mu.RLock()
	defer keyring.mu.RUnlock()
	if keyring.closed {
		return ""
	}
	return keyring.active
}

func (keyring *Keyring) Keys() []KeyInfo {
	if keyring == nil {
		return nil
	}
	keyring.mu.RLock()
	defer keyring.mu.RUnlock()
	if keyring.closed {
		return nil
	}
	result := make([]KeyInfo, 0, len(keyring.keys))
	for id, key := range keyring.keys {
		result = append(result, KeyInfo{ID: id, State: key.State})
	}
	sort.Slice(result, func(left, right int) bool { return result[left].ID < result[right].ID })
	return result
}

func (keyring *Keyring) Sign(payload []byte) (Signature, error) {
	if keyring == nil {
		return Signature{}, ErrSigningKeyUnavailable
	}
	keyring.mu.RLock()
	defer keyring.mu.RUnlock()
	key, ok := keyring.keys[keyring.active]
	if keyring.closed || !ok || key.State != KeyStateActive {
		return Signature{}, ErrSigningKeyUnavailable
	}
	mac := hmac.New(sha256.New, key.Secret[:])
	_, _ = mac.Write([]byte(signatureDomain))
	_, _ = mac.Write(payload)
	return Signature{
		Version: signatureVersion,
		KeyID:   keyring.active,
		MAC:     rawURLBase64.EncodeToString(mac.Sum(nil)),
	}, nil
}

func (keyring *Keyring) Verify(payload []byte, signature Signature) error {
	if keyring == nil {
		return ErrSigningKeyUnavailable
	}
	if signature.Version != signatureVersion || !validKeyID(signature.KeyID) {
		return ErrInvalidSignature
	}
	actual, err := rawURLBase64.DecodeString(signature.MAC)
	if err != nil || len(actual) != sha256.Size {
		return ErrInvalidSignature
	}
	keyring.mu.RLock()
	key, ok := keyring.keys[signature.KeyID]
	closed := keyring.closed
	keyring.mu.RUnlock()
	if closed || !ok || key.State == KeyStateRevoked {
		return ErrSigningKeyUnavailable
	}
	mac := hmac.New(sha256.New, key.Secret[:])
	_, _ = mac.Write([]byte(signatureDomain))
	_, _ = mac.Write(payload)
	if !hmac.Equal(actual, mac.Sum(nil)) {
		return ErrInvalidSignature
	}
	return nil
}

// Rotate makes a fresh key active only after the full updated keyring has been
// durably persisted. The previous active key remains verification-only.
func (keyring *Keyring) Rotate() (KeyID, error) {
	if keyring == nil {
		return "", ErrSigningKeyUnavailable
	}
	keyring.mu.Lock()
	defer keyring.mu.Unlock()
	if keyring.closed {
		return "", ErrSigningKeyUnavailable
	}
	current, ok := keyring.keys[keyring.active]
	if !ok || current.State != KeyStateActive {
		return "", ErrKeyringStateCorrupt
	}
	var id KeyID
	var secret [signingKeyBytes]byte
	var err error
	for attempts := 0; attempts < 16; attempts++ {
		id, secret, err = generateSigningKey(keyring.random)
		if err != nil {
			return "", err
		}
		if _, duplicate := keyring.keys[id]; !duplicate {
			break
		}
		id = ""
	}
	if id == "" {
		return "", fmt.Errorf("%w: repeated generated key ids", ErrInvalidKeyringConfig)
	}

	next := cloneSigningKeys(keyring.keys)
	current.State = KeyStateVerificationOnly
	next[keyring.active] = current
	next[id] = signingKey{State: KeyStateActive, Secret: secret}
	if err := keyring.persistLocked(id, next); err != nil {
		return "", err
	}
	keyring.active = id
	keyring.keys = next
	return id, nil
}

func RevocationWarning(id KeyID) string {
	return fmt.Sprintf("revoking signing key %s permanently disables automatic verification of restore tokens signed by it", id)
}

// Revoke permanently removes verification material for a non-active key. The
// explicit confirmation value forces user-facing callers to surface a warning.
func (keyring *Keyring) Revoke(id KeyID, confirmation RevocationConfirmation) error {
	if confirmation != ConfirmSigningKeyRevocation {
		return ErrRevocationConfirmationNeeded
	}
	if keyring == nil {
		return ErrSigningKeyUnavailable
	}
	keyring.mu.Lock()
	defer keyring.mu.Unlock()
	if keyring.closed {
		return ErrSigningKeyUnavailable
	}
	key, ok := keyring.keys[id]
	if !ok || key.State == KeyStateRevoked {
		return ErrSigningKeyUnavailable
	}
	if id == keyring.active || key.State == KeyStateActive {
		return ErrActiveSigningKeyCannotRevoke
	}
	next := cloneSigningKeys(keyring.keys)
	key.Secret = [signingKeyBytes]byte{}
	key.State = KeyStateRevoked
	next[id] = key
	if err := keyring.persistLocked(keyring.active, next); err != nil {
		return err
	}
	keyring.keys = next
	return nil
}

func (keyring *Keyring) persistLocked(active KeyID, keys map[KeyID]signingKey) error {
	state := stateFromSigningKeys(active, keys)
	encoded, err := encodeKeyringState(state)
	if err != nil {
		return err
	}
	if err := keyring.replace(keyring.path, encoded, 0o600); err != nil {
		keyring.disableLocked()
		return fmt.Errorf("persist signing keyring: %w", err)
	}
	return nil
}

func (keyring *Keyring) Close() {
	if keyring == nil {
		return
	}
	keyring.mu.Lock()
	defer keyring.mu.Unlock()
	keyring.disableLocked()
}

func (keyring *Keyring) disableLocked() {
	for id, key := range keyring.keys {
		key.Secret = [signingKeyBytes]byte{}
		keyring.keys[id] = key
	}
	keyring.keys = nil
	keyring.active = ""
	keyring.closed = true
}

func (keyring *Keyring) String() string {
	return "restore signing keyring [REDACTED]"
}

func (keyring *Keyring) GoString() string {
	return keyring.String()
}

func generateSigningKey(random io.Reader) (KeyID, [signingKeyBytes]byte, error) {
	var idBytes [keyIDRandomBytes]byte
	var secret [signingKeyBytes]byte
	if _, err := io.ReadFull(random, idBytes[:]); err != nil {
		return "", secret, fmt.Errorf("generate signing key id: %w", err)
	}
	if _, err := io.ReadFull(random, secret[:]); err != nil {
		return "", [signingKeyBytes]byte{}, fmt.Errorf("generate signing key: %w", err)
	}
	id := KeyID(keyIDPrefix + rawURLBase64.EncodeToString(idBytes[:]))
	return id, secret, nil
}

func validKeyID(id KeyID) bool {
	value := string(id)
	if !strings.HasPrefix(value, keyIDPrefix) {
		return false
	}
	decoded, err := rawURLBase64.DecodeString(strings.TrimPrefix(value, keyIDPrefix))
	return err == nil && len(decoded) == keyIDRandomBytes
}

func stateFromSigningKeys(active KeyID, keys map[KeyID]signingKey) keyringStateFile {
	ids := make([]KeyID, 0, len(keys))
	for id := range keys {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(left, right int) bool { return ids[left] < ids[right] })
	state := keyringStateFile{Version: keyringStateVersion, ActiveKeyID: active, Keys: make([]keyringStateKey, 0, len(ids))}
	for _, id := range ids {
		key := keys[id]
		persisted := keyringStateKey{ID: id, State: key.State}
		if key.State != KeyStateRevoked {
			persisted.Secret = rawURLBase64.EncodeToString(key.Secret[:])
		}
		state.Keys = append(state.Keys, persisted)
	}
	return state
}

func cloneSigningKeys(source map[KeyID]signingKey) map[KeyID]signingKey {
	clone := make(map[KeyID]signingKey, len(source))
	for id, key := range source {
		clone[id] = key
	}
	return clone
}

func encodeKeyringState(state keyringStateFile) ([]byte, error) {
	if _, err := decodeKeyringKeys(state); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("encode signing keyring: %w", err)
	}
	return encoded, nil
}

func decodeKeyringKeys(state keyringStateFile) (map[KeyID]signingKey, error) {
	if state.Version != keyringStateVersion || !validKeyID(state.ActiveKeyID) || len(state.Keys) == 0 || len(state.Keys) > maxKeyringKeys {
		return nil, fmt.Errorf("%w: unsupported version or invalid key collection", ErrKeyringStateCorrupt)
	}
	keys := make(map[KeyID]signingKey, len(state.Keys))
	activeCount := 0
	for _, persisted := range state.Keys {
		if !validKeyID(persisted.ID) {
			return nil, fmt.Errorf("%w: invalid key id", ErrKeyringStateCorrupt)
		}
		if _, duplicate := keys[persisted.ID]; duplicate {
			return nil, fmt.Errorf("%w: duplicate key id", ErrKeyringStateCorrupt)
		}
		key := signingKey{State: persisted.State}
		switch persisted.State {
		case KeyStateActive, KeyStateVerificationOnly:
			decoded, err := rawURLBase64.DecodeString(persisted.Secret)
			if err != nil || len(decoded) != signingKeyBytes {
				return nil, fmt.Errorf("%w: invalid key material", ErrKeyringStateCorrupt)
			}
			copy(key.Secret[:], decoded)
		case KeyStateRevoked:
			if persisted.Secret != "" {
				return nil, fmt.Errorf("%w: revoked key retained material", ErrKeyringStateCorrupt)
			}
		default:
			return nil, fmt.Errorf("%w: invalid key state", ErrKeyringStateCorrupt)
		}
		if persisted.State == KeyStateActive {
			activeCount++
			if persisted.ID != state.ActiveKeyID {
				return nil, fmt.Errorf("%w: active key id mismatch", ErrKeyringStateCorrupt)
			}
		}
		keys[persisted.ID] = key
	}
	if activeCount != 1 {
		return nil, fmt.Errorf("%w: expected exactly one active key", ErrKeyringStateCorrupt)
	}
	if active, ok := keys[state.ActiveKeyID]; !ok || active.State != KeyStateActive {
		return nil, fmt.Errorf("%w: active key unavailable", ErrKeyringStateCorrupt)
	}
	return keys, nil
}

func loadKeyringState(path string) (keyringStateFile, bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return keyringStateFile{}, false, nil
	}
	if err != nil {
		return keyringStateFile{}, false, fmt.Errorf("stat signing keyring: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return keyringStateFile{}, false, fmt.Errorf("%w: state is not a regular file", ErrKeyringStateCorrupt)
	}
	if info.Size() > maxKeyringStateSize {
		return keyringStateFile{}, false, fmt.Errorf("%w: state exceeds size limit", ErrKeyringStateCorrupt)
	}
	if err := protectPrivateAuthPath(path, false); err != nil {
		return keyringStateFile{}, false, fmt.Errorf("protect signing keyring: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return keyringStateFile{}, false, fmt.Errorf("%w: state has mode %o", ErrKeyringInsecurePermissions, info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return keyringStateFile{}, false, fmt.Errorf("read signing keyring: %w", err)
	}
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return keyringStateFile{}, false, fmt.Errorf("%w: %v", ErrKeyringStateCorrupt, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var state keyringStateFile
	if err := decoder.Decode(&state); err != nil {
		return keyringStateFile{}, false, fmt.Errorf("%w: invalid JSON", ErrKeyringStateCorrupt)
	}
	if err := ensureKeyringEOF(decoder); err != nil {
		return keyringStateFile{}, false, fmt.Errorf("%w: trailing JSON", ErrKeyringStateCorrupt)
	}
	if _, err := decodeKeyringKeys(state); err != nil {
		return keyringStateFile{}, false, err
	}
	return state, true, nil
}

func ensurePrivateKeyringDirectory(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("create signing keyring directory: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("stat signing keyring directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: state path is not a regular directory", ErrInvalidKeyringConfig)
	}
	if err := protectPrivateAuthPath(path, true); err != nil {
		return fmt.Errorf("protect signing keyring directory: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: directory has mode %o", ErrKeyringInsecurePermissions, info.Mode().Perm())
	}
	return nil
}

func atomicCreateKeyringFile(path string, data []byte, mode os.FileMode) (bool, error) {
	return writeKeyringTemporary(path, data, mode, true)
}

func atomicReplaceKeyringFile(path string, data []byte, mode os.FileMode) error {
	_, err := writeKeyringTemporary(path, data, mode, false)
	return err
}

func writeKeyringTemporary(path string, data []byte, mode os.FileMode, createOnly bool) (published bool, returnErr error) {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".signing-keyring-*")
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
	if createOnly {
		if err := os.Link(temporaryPath, path); err != nil {
			if errors.Is(err, os.ErrExist) {
				return false, nil
			}
			return false, err
		}
	} else if err := replacePrivateAuthFile(temporaryPath, path); err != nil {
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

func rejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := scanUniqueJSONValue(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func scanUniqueJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return errors.New("object key is not a string")
			}
			if _, duplicate := seen[key]; duplicate {
				return fmt.Errorf("duplicate object key %q", key)
			}
			seen[key] = struct{}{}
			if err := scanUniqueJSONValue(decoder); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim('}') {
			return errors.New("invalid object termination")
		}
	case '[':
		for decoder.More() {
			if err := scanUniqueJSONValue(decoder); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim(']') {
			return errors.New("invalid array termination")
		}
	default:
		return errors.New("unexpected JSON delimiter")
	}
	return nil
}

func ensureKeyringEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}
