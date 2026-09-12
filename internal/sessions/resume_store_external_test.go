package sessions_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"excel-mcp/internal/sessions"
)

func TestResumeCredentialPersistsAsOwnerOnlyDigest(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "sessions")
	store, err := sessions.OpenResumeStore(sessions.ResumeStoreConfig{Directory: directory})
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.Issue()
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Issue()
	if err != nil {
		t.Fatal(err)
	}
	if first.SessionID == second.SessionID || first.Credential == second.Credential {
		t.Fatalf("issued grants are not unique: first=%+v second=%+v", first, second)
	}
	if verified, err := store.Verify(first.Credential); err != nil || verified != first.SessionID {
		t.Fatalf("verify first = (%s, %v)", verified, err)
	}

	statePath := filepath.Join(directory, "sessions.json")
	state, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(state), string(first.Credential)) || strings.Contains(string(state), credentialSecret(first.Credential)) {
		t.Fatalf("durable registry contains raw credential: %s", state)
	}
	if runtime.GOOS != "windows" {
		directoryInfo, err := os.Stat(directory)
		if err != nil {
			t.Fatal(err)
		}
		fileInfo, err := os.Stat(statePath)
		if err != nil {
			t.Fatal(err)
		}
		if directoryInfo.Mode().Perm() != 0o700 || fileInfo.Mode().Perm() != 0o600 {
			t.Fatalf("resume state modes = directory %o file %o", directoryInfo.Mode().Perm(), fileInfo.Mode().Perm())
		}
	}

	restarted, err := sessions.OpenResumeStore(sessions.ResumeStoreConfig{Directory: directory})
	if err != nil {
		t.Fatal(err)
	}
	if verified, err := restarted.Verify(first.Credential); err != nil || verified != first.SessionID {
		t.Fatalf("verify after restart = (%s, %v)", verified, err)
	}
	tampered := sessions.ResumeCredential(string(first.Credential)[:len(first.Credential)-1] + "0")
	if tampered == first.Credential {
		tampered = sessions.ResumeCredential(string(first.Credential)[:len(first.Credential)-1] + "1")
	}
	if _, err := restarted.Verify(tampered); !errors.Is(err, sessions.ErrResumeCredentialInvalid) {
		t.Fatalf("tampered verify = %v, want invalid credential", err)
	}
	if _, err := restarted.Verify(""); !errors.Is(err, sessions.ErrResumeCredentialInvalid) {
		t.Fatalf("empty verify = %v, want invalid credential", err)
	}
}

func credentialSecret(credential sessions.ResumeCredential) string {
	parts := strings.Split(string(credential), ".")
	if len(parts) != 3 {
		return ""
	}
	return parts[2]
}
