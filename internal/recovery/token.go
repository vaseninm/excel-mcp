// Package recovery defines host-only restore token issuance and verification.
// Snapshot payloads remain in Excel; tokens carry only identity and a digest.
package recovery

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"excel-mcp/internal/auth"
)

const (
	tokenPrefix        = "restore-v1"
	tokenVersion       = 1
	signatureVersion   = 1
	setRangeOperation  = "set_range"
	maxTokenPayloadLen = 4096
)

var (
	ErrInvalidToken       = errors.New("invalid restore token")
	ErrInvalidTokenClaims = errors.New("invalid restore token claims")
	base64URL             = base64.RawURLEncoding.Strict()
)

// Token is opaque outside the host. String and GoString deliberately redact it.
type Token string

func (Token) String() string   { return "restore token [REDACTED]" }
func (Token) GoString() string { return "restore token [REDACTED]" }

// Claims bind a snapshot to its original operation and workbook session.
// Readiness and the post-mutation baseline are intentionally checked through
// durable recovery state rather than inferred from this token.
type Claims struct {
	Version           int        `json:"version"`
	KeyID             auth.KeyID `json:"key_id"`
	SessionID         string     `json:"session"`
	SourceOperationID string     `json:"source_operation_id"`
	OperationKind     string     `json:"operation_kind"`
	SnapshotID        string     `json:"snapshot_id"`
	SnapshotDigest    string     `json:"snapshot_digest"`
}

type SnapshotBinding struct {
	SessionID         string
	SourceOperationID string
	SnapshotID        string
	SnapshotDigest    string
}

// Issuer owns no key material itself; auth.Keyring remains the only signer.
type Issuer struct {
	keyring *auth.Keyring
}

func NewIssuer(keyring *auth.Keyring) (*Issuer, error) {
	if keyring == nil || keyring.ActiveKeyID() == "" {
		return nil, auth.ErrSigningKeyUnavailable
	}
	return &Issuer{keyring: keyring}, nil
}

func (issuer *Issuer) IssueSetRange(binding SnapshotBinding) (Token, Claims, error) {
	if issuer == nil || issuer.keyring == nil {
		return "", Claims{}, auth.ErrSigningKeyUnavailable
	}
	claims := Claims{
		Version:           tokenVersion,
		KeyID:             issuer.keyring.ActiveKeyID(),
		SessionID:         binding.SessionID,
		SourceOperationID: binding.SourceOperationID,
		OperationKind:     setRangeOperation,
		SnapshotID:        binding.SnapshotID,
		SnapshotDigest:    binding.SnapshotDigest,
	}
	payload, err := canonicalClaims(claims)
	if err != nil {
		return "", Claims{}, err
	}
	signature, err := issuer.keyring.Sign(payload)
	if err != nil {
		return "", Claims{}, err
	}
	if signature.KeyID != claims.KeyID || signature.Version != signatureVersion {
		return "", Claims{}, auth.ErrSigningKeyUnavailable
	}
	token := Token(tokenPrefix + "." + base64URL.EncodeToString(payload) + "." + signature.MAC)
	return token, claims, nil
}

func (issuer *Issuer) Verify(token Token) (Claims, error) {
	if issuer == nil || issuer.keyring == nil {
		return Claims{}, auth.ErrSigningKeyUnavailable
	}
	parts := strings.Split(string(token), ".")
	if len(parts) != 3 || parts[0] != tokenPrefix || len(parts[1]) == 0 || len(parts[1]) > maxTokenPayloadLen || len(parts[2]) == 0 {
		return Claims{}, ErrInvalidToken
	}
	payload, err := base64URL.DecodeString(parts[1])
	if err != nil {
		return Claims{}, ErrInvalidToken
	}
	var claims Claims
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&claims); err != nil {
		return Claims{}, ErrInvalidToken
	}
	if decoder.More() {
		return Claims{}, ErrInvalidToken
	}
	canonical, err := canonicalClaims(claims)
	if err != nil || !bytes.Equal(payload, canonical) {
		return Claims{}, ErrInvalidToken
	}
	if err := issuer.keyring.Verify(payload, auth.Signature{
		Version: signatureVersion,
		KeyID:   claims.KeyID,
		MAC:     parts[2],
	}); err != nil {
		return Claims{}, err
	}
	return claims, nil
}

func canonicalClaims(claims Claims) ([]byte, error) {
	if err := validateClaims(claims); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(claims)
	if err != nil {
		return nil, fmt.Errorf("encode restore token claims: %w", err)
	}
	return encoded, nil
}

func validateClaims(claims Claims) error {
	if claims.Version != tokenVersion || claims.KeyID == "" || claims.OperationKind != setRangeOperation {
		return ErrInvalidTokenClaims
	}
	for _, value := range []string{claims.SessionID, claims.SourceOperationID, claims.SnapshotID} {
		if !identifier(value) {
			return ErrInvalidTokenClaims
		}
	}
	digest, err := hex.DecodeString(claims.SnapshotDigest)
	if err != nil || len(digest) != 32 || claims.SnapshotDigest != strings.ToLower(claims.SnapshotDigest) {
		return ErrInvalidTokenClaims
	}
	return nil
}

func identifier(value string) bool {
	if len(value) == 0 || len(value) > 256 {
		return false
	}
	for index, character := range []byte(value) {
		if (character >= 'A' && character <= 'Z') || (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9') || (index > 0 && (character == '.' || character == '_' || character == ':' || character == '-')) {
			continue
		}
		return false
	}
	return true
}
