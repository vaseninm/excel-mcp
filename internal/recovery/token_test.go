package recovery

import (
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
	// Both suffixes are canonical base64url for a SHA-256 MAC. Never leave
	// the signature unchanged when its original suffix is already A.
	replacement := "A"
	if token[len(token)-1] == 'A' {
		replacement = "E"
	}
	tampered := Token(string(token)[:len(token)-1] + replacement)
	if tampered == token {
		t.Fatal("tampering fixture did not change the token")
	}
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

func TestSnapshotTokenSupportsEveryRecoveryOperationKind(t *testing.T) {
	issuer, err := NewIssuer(testKeyring(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{OperationSetRange, OperationDeleteSheet, OperationDeleteRows, OperationDeleteColumns} {
		t.Run(kind, func(t *testing.T) {
			token, issued, err := issuer.IssueSnapshot(SnapshotBinding{
				SessionID:         "session-a",
				SourceOperationID: "operation-a",
				OperationKind:     kind,
				SnapshotID:        "snapshot-a",
				SnapshotDigest:    strings.Repeat("12", 32),
			})
			if err != nil {
				t.Fatal(err)
			}
			verified, err := issuer.Verify(token)
			if err != nil {
				t.Fatal(err)
			}
			if verified != issued || verified.OperationKind != kind {
				t.Fatalf("verified claims = %+v, issued = %+v", verified, issued)
			}
		})
	}
	if _, _, err := issuer.IssueSnapshot(SnapshotBinding{
		SessionID: "session-a", SourceOperationID: "operation-a", OperationKind: "recalculate", SnapshotID: "snapshot-a", SnapshotDigest: strings.Repeat("12", 32),
	}); !errors.Is(err, ErrInvalidTokenClaims) {
		t.Fatalf("unsupported operation kind error = %v", err)
	}
}

func TestBaselineAttestationRoundTripAndTamperDetection(t *testing.T) {
	issuer, err := NewIssuer(testKeyring(t))
	if err != nil {
		t.Fatal(err)
	}
	binding := BaselineAttestationBinding{
		SessionID:         "session-a",
		SourceOperationID: "operation-a",
		OperationKind:     OperationSetRange,
		SnapshotID:        "snapshot-a",
		SnapshotDigest:    strings.Repeat("12", 32),
		FootprintDigest:   strings.Repeat("34", 32),
		BaselineDigest:    strings.Repeat("56", 32),
	}
	attestation, issued, err := issuer.IssueBaselineAttestation(binding)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := issuer.VerifyBaselineAttestation(attestation)
	if err != nil {
		t.Fatal(err)
	}
	if verified != issued || verified.FootprintDigest != binding.FootprintDigest || verified.BaselineDigest != binding.BaselineDigest {
		t.Fatalf("verified claims = %+v, issued = %+v", verified, issued)
	}
	if strings.Contains(attestation.String(), string(attestation)) || strings.Contains(attestation.GoString(), string(attestation)) {
		t.Fatal("attestation formatting exposed the opaque value")
	}
	// Both suffixes are canonical base64url for a SHA-256 MAC. The fixture
	// must change the signature even when its original suffix is already A.
	replacement := "A"
	if attestation[len(attestation)-1] == 'A' {
		replacement = "E"
	}
	tampered := BaselineAttestation(string(attestation)[:len(attestation)-1] + replacement)
	if tampered == attestation {
		t.Fatal("tampering fixture did not change the attestation")
	}
	if _, err := issuer.VerifyBaselineAttestation(tampered); !errors.Is(err, auth.ErrInvalidSignature) && !errors.Is(err, ErrInvalidAttestation) {
		t.Fatalf("tampered attestation error = %v", err)
	}
}

func TestBaselineAttestationRejectsIncompleteBinding(t *testing.T) {
	issuer, err := NewIssuer(testKeyring(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := issuer.IssueBaselineAttestation(BaselineAttestationBinding{
		SessionID: "session-a", SourceOperationID: "operation-a", OperationKind: OperationSetRange, SnapshotID: "snapshot-a",
		SnapshotDigest: strings.Repeat("12", 32), FootprintDigest: "bad", BaselineDigest: strings.Repeat("56", 32),
	}); !errors.Is(err, ErrInvalidAttestationClaims) {
		t.Fatalf("invalid attestation binding error = %v", err)
	}
}

func TestTokenAndAttestationRetainTheirKeyIDAcrossRotation(t *testing.T) {
	keyring := testKeyring(t)
	issuer, err := NewIssuer(keyring)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := SnapshotBinding{
		SessionID: "session-a", SourceOperationID: "operation-a", OperationKind: OperationSetRange,
		SnapshotID: "snapshot-a", SnapshotDigest: strings.Repeat("12", 32),
	}
	token, tokenClaims, err := issuer.IssueSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	attestation, attestationClaims, err := issuer.IssueBaselineAttestation(BaselineAttestationBinding{
		SessionID: snapshot.SessionID, SourceOperationID: snapshot.SourceOperationID, OperationKind: snapshot.OperationKind,
		SnapshotID: snapshot.SnapshotID, SnapshotDigest: snapshot.SnapshotDigest,
		FootprintDigest: strings.Repeat("34", 32), BaselineDigest: strings.Repeat("56", 32),
	})
	if err != nil {
		t.Fatal(err)
	}
	if tokenClaims.KeyID == "" || tokenClaims.KeyID != attestationClaims.KeyID {
		t.Fatalf("issued key ids = token %q attestation %q", tokenClaims.KeyID, attestationClaims.KeyID)
	}
	newID, err := keyring.Rotate()
	if err != nil {
		t.Fatal(err)
	}
	if newID == tokenClaims.KeyID {
		t.Fatal("rotation did not change the active key id")
	}
	verifiedToken, err := issuer.Verify(token)
	if err != nil || verifiedToken.KeyID != tokenClaims.KeyID {
		t.Fatalf("verify old token after rotation = (%+v, %v)", verifiedToken, err)
	}
	verifiedAttestation, err := issuer.VerifyBaselineAttestation(attestation)
	if err != nil || verifiedAttestation.KeyID != attestationClaims.KeyID {
		t.Fatalf("verify old attestation after rotation = (%+v, %v)", verifiedAttestation, err)
	}
}

func testKeyring(t *testing.T) *auth.Keyring {
	t.Helper()
	keyring, err := auth.InitializeKeyring(auth.KeyringConfig{
		Directory: filepath.Join(t.TempDir(), "recovery"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(keyring.Close)
	return keyring
}
