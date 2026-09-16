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
	tokenPrefix            = "restore-v1"
	attestationPrefix      = "baseline-v1"
	tokenVersion           = 1
	attestationVersion     = 1
	signatureVersion       = 1
	maxSignedPayloadLength = 4096
)

const (
	OperationSetRange      = "set_range"
	OperationDeleteSheet   = "delete_sheet"
	OperationDeleteRows    = "delete_rows"
	OperationDeleteColumns = "delete_columns"
)

var (
	ErrInvalidToken             = errors.New("invalid restore token")
	ErrInvalidTokenClaims       = errors.New("invalid restore token claims")
	ErrInvalidAttestation       = errors.New("invalid recovery baseline attestation")
	ErrInvalidAttestationClaims = errors.New("invalid recovery baseline attestation claims")
	base64URL                   = base64.RawURLEncoding.Strict()
)

// Token is opaque outside the host. String and GoString deliberately redact it.
type Token string

func (Token) String() string   { return "restore token [REDACTED]" }
func (Token) GoString() string { return "restore token [REDACTED]" }

// BaselineAttestation is opaque outside the host. It independently signs the
// exact write footprint and observed post-mutation baseline without changing
// the immutable restore token issued before mutation.
type BaselineAttestation string

func (BaselineAttestation) String() string   { return "recovery baseline attestation [REDACTED]" }
func (BaselineAttestation) GoString() string { return "recovery baseline attestation [REDACTED]" }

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
	OperationKind     string
	SnapshotID        string
	SnapshotDigest    string
}

type BaselineAttestationClaims struct {
	Version           int        `json:"version"`
	KeyID             auth.KeyID `json:"key_id"`
	SessionID         string     `json:"session"`
	SourceOperationID string     `json:"source_operation_id"`
	OperationKind     string     `json:"operation_kind"`
	SnapshotID        string     `json:"snapshot_id"`
	SnapshotDigest    string     `json:"snapshot_digest"`
	FootprintDigest   string     `json:"footprint_digest"`
	BaselineDigest    string     `json:"baseline_digest"`
}

type BaselineAttestationBinding struct {
	SessionID         string
	SourceOperationID string
	OperationKind     string
	SnapshotID        string
	SnapshotDigest    string
	FootprintDigest   string
	BaselineDigest    string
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
	binding.OperationKind = OperationSetRange
	return issuer.IssueSnapshot(binding)
}

// IssueSnapshot signs the immutable pre-mutation snapshot binding for any
// recovery operation kind supported by the protocol. IssueSetRange remains as
// a compatibility wrapper for the already shipped early slice.
func (issuer *Issuer) IssueSnapshot(binding SnapshotBinding) (Token, Claims, error) {
	if issuer == nil || issuer.keyring == nil {
		return "", Claims{}, auth.ErrSigningKeyUnavailable
	}
	claims := Claims{
		Version:           tokenVersion,
		KeyID:             issuer.keyring.ActiveKeyID(),
		SessionID:         binding.SessionID,
		SourceOperationID: binding.SourceOperationID,
		OperationKind:     binding.OperationKind,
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

func (issuer *Issuer) IssueBaselineAttestation(binding BaselineAttestationBinding) (BaselineAttestation, BaselineAttestationClaims, error) {
	if issuer == nil || issuer.keyring == nil {
		return "", BaselineAttestationClaims{}, auth.ErrSigningKeyUnavailable
	}
	claims := BaselineAttestationClaims{
		Version:           attestationVersion,
		KeyID:             issuer.keyring.ActiveKeyID(),
		SessionID:         binding.SessionID,
		SourceOperationID: binding.SourceOperationID,
		OperationKind:     binding.OperationKind,
		SnapshotID:        binding.SnapshotID,
		SnapshotDigest:    binding.SnapshotDigest,
		FootprintDigest:   binding.FootprintDigest,
		BaselineDigest:    binding.BaselineDigest,
	}
	payload, err := canonicalAttestationClaims(claims)
	if err != nil {
		return "", BaselineAttestationClaims{}, err
	}
	signature, err := issuer.keyring.Sign(payload)
	if err != nil {
		return "", BaselineAttestationClaims{}, err
	}
	if signature.KeyID != claims.KeyID || signature.Version != signatureVersion {
		return "", BaselineAttestationClaims{}, auth.ErrSigningKeyUnavailable
	}
	attestation := BaselineAttestation(attestationPrefix + "." + base64URL.EncodeToString(payload) + "." + signature.MAC)
	return attestation, claims, nil
}

func (issuer *Issuer) Verify(token Token) (Claims, error) {
	if issuer == nil || issuer.keyring == nil {
		return Claims{}, auth.ErrSigningKeyUnavailable
	}
	parts := strings.Split(string(token), ".")
	if len(parts) != 3 || parts[0] != tokenPrefix || len(parts[1]) == 0 || len(parts[1]) > maxSignedPayloadLength || len(parts[2]) == 0 {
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

func (issuer *Issuer) VerifyBaselineAttestation(attestation BaselineAttestation) (BaselineAttestationClaims, error) {
	if issuer == nil || issuer.keyring == nil {
		return BaselineAttestationClaims{}, auth.ErrSigningKeyUnavailable
	}
	parts := strings.Split(string(attestation), ".")
	if len(parts) != 3 || parts[0] != attestationPrefix || len(parts[1]) == 0 || len(parts[1]) > maxSignedPayloadLength || len(parts[2]) == 0 {
		return BaselineAttestationClaims{}, ErrInvalidAttestation
	}
	payload, err := base64URL.DecodeString(parts[1])
	if err != nil {
		return BaselineAttestationClaims{}, ErrInvalidAttestation
	}
	var claims BaselineAttestationClaims
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&claims); err != nil {
		return BaselineAttestationClaims{}, ErrInvalidAttestation
	}
	if decoder.More() {
		return BaselineAttestationClaims{}, ErrInvalidAttestation
	}
	canonical, err := canonicalAttestationClaims(claims)
	if err != nil || !bytes.Equal(payload, canonical) {
		return BaselineAttestationClaims{}, ErrInvalidAttestation
	}
	if err := issuer.keyring.Verify(payload, auth.Signature{Version: signatureVersion, KeyID: claims.KeyID, MAC: parts[2]}); err != nil {
		return BaselineAttestationClaims{}, err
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
	if claims.Version != tokenVersion || claims.KeyID == "" || !SupportedOperationKind(claims.OperationKind) {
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

func canonicalAttestationClaims(claims BaselineAttestationClaims) ([]byte, error) {
	if err := validateAttestationClaims(claims); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(claims)
	if err != nil {
		return nil, fmt.Errorf("encode recovery baseline attestation claims: %w", err)
	}
	return encoded, nil
}

func validateAttestationClaims(claims BaselineAttestationClaims) error {
	if claims.Version != attestationVersion || claims.KeyID == "" || !SupportedOperationKind(claims.OperationKind) {
		return ErrInvalidAttestationClaims
	}
	for _, value := range []string{claims.SessionID, claims.SourceOperationID, claims.SnapshotID} {
		if !identifier(value) {
			return ErrInvalidAttestationClaims
		}
	}
	for _, digest := range []string{claims.SnapshotDigest, claims.FootprintDigest, claims.BaselineDigest} {
		decoded, err := hex.DecodeString(digest)
		if err != nil || len(decoded) != 32 || digest != strings.ToLower(digest) {
			return ErrInvalidAttestationClaims
		}
	}
	return nil
}

func SupportedOperationKind(kind string) bool {
	switch kind {
	case OperationSetRange, OperationDeleteSheet, OperationDeleteRows, OperationDeleteColumns:
		return true
	default:
		return false
	}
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
