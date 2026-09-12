package sessions

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestResumeStoreIssueCommitFailureDoesNotPublishCredential(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "sessions")
	store, err := OpenResumeStore(ResumeStoreConfig{
		Directory: directory,
		Now:       func() time.Time { return testResumeTime },
		Random:    bytes.NewReader(bytes.Repeat([]byte{0x42}, sessionIDRandomBytes+resumeSecretBytes)),
	})
	if err != nil {
		t.Fatal(err)
	}
	diskErr := errors.New("disk unavailable")
	store.writeFile = func(string, []byte, os.FileMode) error { return diskErr }
	if grant, err := store.Issue(); !errors.Is(err, diskErr) || grant != (SessionGrant{}) {
		t.Fatalf("issue = (%+v, %v), want no grant and disk error", grant, err)
	}
	if len(store.state.Sessions) != 0 {
		t.Fatalf("failed issue published %d records", len(store.state.Sessions))
	}
	if _, err := os.Stat(filepath.Join(directory, "sessions.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed issue state file = %v, want not exist", err)
	}
}

func TestResumeStoreRejectsCorruptRecord(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "sessions")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	data := []byte(`{"version":1,"sessions":{"session-not-random":{"session_id":"session-not-random","credential_digest":"00","created_at":"2026-09-11T12:00:00Z"}}}`)
	if err := os.WriteFile(filepath.Join(directory, "sessions.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenResumeStore(ResumeStoreConfig{Directory: directory}); !errors.Is(err, ErrResumeStoreCorrupt) {
		t.Fatalf("open corrupt store = %v, want corrupt error", err)
	}
}

var testResumeTime = time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)
