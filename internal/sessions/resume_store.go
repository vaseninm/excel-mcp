package sessions

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"excel-mcp/internal/relay"
)

const resumeStoreFormatVersion = 1
const resumeCredentialPrefix = "resume-v1"

const (
	sessionIDRandomBytes = 16
	resumeSecretBytes    = 32
)

var (
	ErrResumeCredentialInvalid = errors.New("invalid session resume credential")
	ErrResumeStoreCorrupt      = errors.New("session resume registry corrupt")
)

// ResumeCredential is an opaque, memory-only Add-in credential. Its secret is
// never persisted by the relay; the durable registry stores only its digest.
type ResumeCredential string

// SessionGrant is returned exactly when a new durable session identity is
// issued. The Add-in must retain Credential only in its current runtime.
type SessionGrant struct {
	SessionID  relay.SessionID
	Credential ResumeCredential
}

// ContinuityStore is the narrow durable identity boundary used by Registry.
type ContinuityStore interface {
	Issue() (SessionGrant, error)
	Verify(ResumeCredential) (relay.SessionID, error)
}

type ResumeStoreConfig struct {
	Directory string
	Now       func() time.Time
	Random    io.Reader
}

// ResumeStore persists session identity proofs independently of live
// connections and workbook display metadata.
type ResumeStore struct {
	mu        sync.Mutex
	directory string
	path      string
	now       func() time.Time
	random    io.Reader
	state     resumeStoreFile
	writeFile func(string, []byte, os.FileMode) error
}

type resumeStoreFile struct {
	Version  int                     `json:"version"`
	Sessions map[string]resumeRecord `json:"sessions"`
}

type resumeRecord struct {
	SessionID        relay.SessionID `json:"session_id"`
	CredentialDigest string          `json:"credential_digest"`
	CreatedAt        time.Time       `json:"created_at"`
}

func OpenResumeStore(config ResumeStoreConfig) (*ResumeStore, error) {
	if strings.TrimSpace(config.Directory) == "" {
		return nil, fmt.Errorf("%w: directory is required", ErrInvalidSession)
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.Random == nil {
		config.Random = rand.Reader
	}
	if err := ensurePrivateResumeDirectory(config.Directory); err != nil {
		return nil, err
	}
	store := &ResumeStore{
		directory: config.Directory,
		path:      filepath.Join(config.Directory, "sessions.json"),
		now:       config.Now,
		random:    config.Random,
		state: resumeStoreFile{
			Version:  resumeStoreFormatVersion,
			Sessions: make(map[string]resumeRecord),
		},
		writeFile: atomicWriteResumeFile,
	}
	if err := store.load(); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *ResumeStore) Issue() (SessionGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var sessionID relay.SessionID
	for attempts := 0; attempts < 8; attempts++ {
		var randomID [sessionIDRandomBytes]byte
		if _, err := io.ReadFull(s.random, randomID[:]); err != nil {
			return SessionGrant{}, fmt.Errorf("generate session id: %w", err)
		}
		candidate := relay.SessionID("session-" + hex.EncodeToString(randomID[:]))
		if _, exists := s.state.Sessions[string(candidate)]; !exists {
			sessionID = candidate
			break
		}
	}
	if sessionID == "" {
		return SessionGrant{}, fmt.Errorf("generate unique session id: %w", ErrInvalidSession)
	}
	var secret [resumeSecretBytes]byte
	if _, err := io.ReadFull(s.random, secret[:]); err != nil {
		return SessionGrant{}, fmt.Errorf("generate resume credential: %w", err)
	}
	digest := sha256.Sum256(secret[:])
	record := resumeRecord{
		SessionID:        sessionID,
		CredentialDigest: hex.EncodeToString(digest[:]),
		CreatedAt:        s.now().UTC(),
	}
	updated := cloneResumeStore(s.state)
	updated.Sessions[string(sessionID)] = record
	if err := s.commit(updated); err != nil {
		return SessionGrant{}, err
	}
	s.state = updated
	credential := ResumeCredential(resumeCredentialPrefix + "." + string(sessionID) + "." + hex.EncodeToString(secret[:]))
	return SessionGrant{SessionID: sessionID, Credential: credential}, nil
}

func (s *ResumeStore) Verify(credential ResumeCredential) (relay.SessionID, error) {
	sessionID, secret, parseOK := parseResumeCredential(credential)
	s.mu.Lock()
	defer s.mu.Unlock()

	var expected [sha256.Size]byte
	record, found := s.state.Sessions[string(sessionID)]
	if found {
		decoded, err := hex.DecodeString(record.CredentialDigest)
		if err == nil && len(decoded) == len(expected) {
			copy(expected[:], decoded)
		} else {
			found = false
		}
	}
	actual := sha256.Sum256(secret)
	verified := subtle.ConstantTimeCompare(actual[:], expected[:]) == 1
	if !parseOK || !found || !verified {
		return "", ErrResumeCredentialInvalid
	}
	return sessionID, nil
}

func (s *ResumeStore) load() error {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read session resume registry: %w", err)
	}
	info, err := os.Stat(s.path)
	if err != nil {
		return fmt.Errorf("stat session resume registry: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: %s has mode %o", ErrInsecurePermissions, s.path, info.Mode().Perm())
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var state resumeStoreFile
	if err := decoder.Decode(&state); err != nil {
		return fmt.Errorf("%w: %v", ErrResumeStoreCorrupt, err)
	}
	if err := ensureResumeEOF(decoder); err != nil {
		return fmt.Errorf("%w: %v", ErrResumeStoreCorrupt, err)
	}
	if state.Version != resumeStoreFormatVersion || state.Sessions == nil {
		return fmt.Errorf("%w: unsupported version or missing sessions", ErrResumeStoreCorrupt)
	}
	for key, record := range state.Sessions {
		if key != string(record.SessionID) || validateResumeRecord(record) != nil {
			return fmt.Errorf("%w: invalid record %q", ErrResumeStoreCorrupt, key)
		}
	}
	s.state = state
	return nil
}

func (s *ResumeStore) commit(state resumeStoreFile) error {
	encoded, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode session resume registry: %w", err)
	}
	if err := s.writeFile(s.path, encoded, 0o600); err != nil {
		return fmt.Errorf("persist session resume registry: %w", err)
	}
	return nil
}

func parseResumeCredential(credential ResumeCredential) (relay.SessionID, []byte, bool) {
	parts := strings.Split(string(credential), ".")
	if len(parts) != 3 || parts[0] != resumeCredentialPrefix {
		return "", nil, false
	}
	sessionID := relay.SessionID(parts[1])
	if !validIssuedSessionID(sessionID) || len(parts[2]) != resumeSecretBytes*2 {
		return "", nil, false
	}
	secret, err := hex.DecodeString(parts[2])
	if err != nil || len(secret) != resumeSecretBytes {
		return "", nil, false
	}
	return sessionID, secret, true
}

func validateResumeRecord(record resumeRecord) error {
	if !validIssuedSessionID(record.SessionID) || record.CreatedAt.IsZero() || len(record.CredentialDigest) != sha256.Size*2 {
		return ErrResumeStoreCorrupt
	}
	digest, err := hex.DecodeString(record.CredentialDigest)
	if err != nil || len(digest) != sha256.Size {
		return ErrResumeStoreCorrupt
	}
	return nil
}

func validIssuedSessionID(sessionID relay.SessionID) bool {
	value := string(sessionID)
	if !strings.HasPrefix(value, "session-") || len(value) != len("session-")+sessionIDRandomBytes*2 {
		return false
	}
	decoded, err := hex.DecodeString(strings.TrimPrefix(value, "session-"))
	return err == nil && len(decoded) == sessionIDRandomBytes
}

func cloneResumeStore(source resumeStoreFile) resumeStoreFile {
	clone := resumeStoreFile{Version: source.Version, Sessions: make(map[string]resumeRecord, len(source.Sessions))}
	for key, record := range source.Sessions {
		clone.Sessions[key] = record
	}
	return clone
}

func ensurePrivateResumeDirectory(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("create session state directory: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat session state directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("session state path is not a directory: %s", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: %s has mode %o", ErrInsecurePermissions, path, info.Mode().Perm())
	}
	return nil
}

func atomicWriteResumeFile(path string, data []byte, mode os.FileMode) (returnErr error) {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".sessions-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		if returnErr != nil {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(mode); err != nil {
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	directoryHandle, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer directoryHandle.Close()
	return directoryHandle.Sync()
}

func ensureResumeEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}
