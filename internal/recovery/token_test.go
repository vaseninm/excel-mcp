package recovery

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"excel-mcp/internal/auth"
)

func TestSetRangeTokenRoundTripAndBindings(t *testing.T) {
	keyring := testKeyring(t)
	issuer, err := NewIssuer(keyring)
	if err != nil {
		t.Fatal(err)
	}
	binding := SnapshotBinding{
		SessionID:         "session-a",
		SourceOperationID: "operation-a",
		SnapshotID:        "snapshot-a",
		SnapshotDigest:    strings.Repeat("ab", 32),
	}
	token, issued, err := issuer.IssueSetRange(binding)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := issuer.Verify(token)
	if err != nil {
		t.Fatal(err)
	}
	if verified != issued || verified.SessionID != binding.SessionID || verified.SourceOperationID != binding.SourceOperationID || verified.SnapshotID != binding.SnapshotID || verified.SnapshotDigest != binding.SnapshotDigest {
		t.Fatalf("verified claims = %+v, issued = %+v", verified, issued)
	}
	if strings.Contains(token.String(), string(token)) || strings.Contains(token.GoString(), string(token)) {
		t.Fatal("token formatting exposed the opaque token")
	}
}

func TestSetRangeTokenRejectsTamperingAndUnavailableKey(t *testing.T) {
	keyring := testKeyring(t)
	issuer, err := NewIssuer(keyring)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := issuer.IssueSetRange(SnapshotBinding{
		SessionID:         "session-a",
		SourceOperationID: "operation-a",
		SnapshotID:        "snapshot-a",
		SnapshotDigest:    strings.Repeat("cd", 32),
	})
	if err != nil {
		t.Fatal(err)
	}
	tampered := Token(string(token)[:len(token)-1] + "A")
	if _, err := issuer.Verify(tampered); !errors.Is(err, auth.ErrInvalidSignature) && !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("tampered token error = %v", err)
	}
	keyring.Close()
	if _, err := issuer.Verify(token); !errors.Is(err, auth.ErrSigningKeyUnavailable) {
		t.Fatalf("closed keyring error = %v", err)
	}
}

func TestSetRangeTokenRejectsInvalidBinding(t *testing.T) {
	issuer, err := NewIssuer(testKeyring(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := issuer.IssueSetRange(SnapshotBinding{
		SessionID: "bad session", SourceOperationID: "operation-a", SnapshotID: "snapshot-a", SnapshotDigest: strings.Repeat("ef", 32),
	}); !errors.Is(err, ErrInvalidTokenClaims) {
		t.Fatalf("invalid binding error = %v", err)
	}
}

func testKeyring(t *testing.T) *auth.Keyring {
	t.Helper()
	keyring, err := auth.InitializeKeyring(auth.KeyringConfig{
		Directory: filepath.Join(t.TempDir(), "recovery"),
		Random:    bytes.NewReader(bytes.Repeat([]byte{0x44}, 64)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(keyring.Close)
	return keyring
}
