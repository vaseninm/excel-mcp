package setup

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	InvitationPrefix      = "invite-v1."
	AddinCredentialPrefix = "addin-v1."
	MaxInvitationLifetime = 15 * time.Minute
	MaxInvitationRecords  = 32
	MaxEnrollmentRecords  = 16
	MaxEnrollmentSessions = 64
)

var (
	ErrEnrollment         = errors.New("Add-in enrollment state is unavailable")
	ErrEnrollmentConflict = errors.New("Add-in enrollment state changed or requires review")
	ErrEnrollmentOutcome  = errors.New("Add-in enrollment publication outcome is unknown; explicit recovery required")
	ErrEnrollmentLimit    = errors.New("Add-in enrollment history limit reached; review required")
	ErrEnrollmentDenied   = errors.New("Add-in enrollment request denied")
)

// Raw secrets have no exported fields, useful formatting or JSON serialization.
// Reveal is explicit and is only for the approved invitation-to-manifest path;
// permanent Add-in credentials originate in the taskpane, not this registry.
type EnrollmentSecret struct{ value string }

func (EnrollmentSecret) String() string   { return "[REDACTED enrollment secret]" }
func (EnrollmentSecret) GoString() string { return "[REDACTED enrollment secret]" }
func (EnrollmentSecret) MarshalJSON() ([]byte, error) {
	return json.Marshal("[REDACTED enrollment secret]")
}
func (secret EnrollmentSecret) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, secret.String())
}
func (secret EnrollmentSecret) Reveal() string { return secret.value }

func ParseInvitation(raw string) (EnrollmentSecret, error) {
	return parseEnrollmentSecret(raw, InvitationPrefix)
}
func ParseAddinCredential(raw string) (EnrollmentSecret, error) {
	return parseEnrollmentSecret(raw, AddinCredentialPrefix)
}
func parseEnrollmentSecret(raw, prefix string) (EnrollmentSecret, error) {
	if len(raw) != len(prefix)+43 || !strings.HasPrefix(raw, prefix) {
		return EnrollmentSecret{}, ErrEnrollmentDenied
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw[len(prefix):])
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != raw[len(prefix):] {
		return EnrollmentSecret{}, ErrEnrollmentDenied
	}
	return EnrollmentSecret{value: raw}, nil
}

func enrollmentDigest(installationID, origin string, secret EnrollmentSecret) string {
	value := sha256.Sum256([]byte("excel-live-mcp/enrollment-v1\n" + installationID + "\n" + origin + "\n" + secret.value))
	return hex.EncodeToString(value[:])
}

type InvitationPhase string

const (
	InvitationPending   InvitationPhase = "pending"
	InvitationConsumed  InvitationPhase = "consumed"
	InvitationCancelled InvitationPhase = "cancelled"
)

type InvitationRecord struct {
	Digest           string          `json:"digest"`
	Phase            InvitationPhase `json:"phase"`
	CreatedAt        time.Time       `json:"created_at"`
	ExpiresAt        time.Time       `json:"expires_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
	CredentialDigest string          `json:"credential_digest,omitempty"`
}

type EnrollmentRecord struct {
	Digest           string     `json:"digest"`
	InvitationDigest string     `json:"invitation_digest"`
	CreatedAt        time.Time  `json:"created_at"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
}

// Immutable credential/session ownership lives in bootstrap authority, not in
// the legacy resume or operation journals. A missing field in older documents
// means no scoped sessions, never permission to adopt a legacy session.
type EnrollmentSessionBinding struct {
	SessionID        string    `json:"session_id"`
	CredentialDigest string    `json:"credential_digest"`
	CreatedAt        time.Time `json:"created_at"`
}

// Digest-only authority document, separate from owner pairing and recovery keys.
// Histories are finite and never silently pruned/reused to make room.
type EnrollmentDocument struct {
	Version        int                        `json:"version"`
	InstallationID string                     `json:"installation_id"`
	Origin         string                     `json:"origin"`
	Sequence       uint64                     `json:"sequence"`
	UpdatedAt      time.Time                  `json:"updated_at"`
	Invitations    []InvitationRecord         `json:"invitations"`
	Credentials    []EnrollmentRecord         `json:"credentials"`
	Sessions       []EnrollmentSessionBinding `json:"session_bindings,omitempty"`
	ClosedAt       *time.Time                 `json:"closed_at,omitempty"`
}

func (document EnrollmentDocument) Validate() error {
	endpoint := EndpointCandidate{Origin: document.Origin, Listen: strings.TrimPrefix(document.Origin, "https://")}
	if version(document.Version) != nil || !identity(document.InstallationID) || endpoint.Validate() != nil || document.Sequence == 0 ||
		!timestamp(document.UpdatedAt) || document.Invitations == nil || document.Credentials == nil ||
		len(document.Invitations) > MaxInvitationRecords || len(document.Credentials) > MaxEnrollmentRecords || len(document.Sessions) > MaxEnrollmentSessions {
		return ErrEnrollment
	}
	if document.ClosedAt != nil && (!timestamp(*document.ClosedAt) || *document.ClosedAt != document.UpdatedAt) {
		return ErrEnrollment
	}
	invites, credentials := map[string]InvitationRecord{}, map[string]EnrollmentRecord{}
	pending := 0
	for _, record := range document.Invitations {
		if !digest(record.Digest) || !timestamp(record.CreatedAt) || !timestamp(record.ExpiresAt) || !timestamp(record.UpdatedAt) ||
			!record.ExpiresAt.After(record.CreatedAt) || record.ExpiresAt.Sub(record.CreatedAt) > MaxInvitationLifetime ||
			record.UpdatedAt.Before(record.CreatedAt) || record.UpdatedAt.After(document.UpdatedAt) {
			return ErrEnrollment
		}
		if _, found := invites[record.Digest]; found {
			return ErrEnrollment
		}
		switch record.Phase {
		case InvitationPending:
			pending++
			if document.ClosedAt != nil || record.CredentialDigest != "" || record.UpdatedAt != record.CreatedAt {
				return ErrEnrollment
			}
		case InvitationCancelled:
			if record.CredentialDigest != "" {
				return ErrEnrollment
			}
		case InvitationConsumed:
			if !digest(record.CredentialDigest) || !record.UpdatedAt.Before(record.ExpiresAt) {
				return ErrEnrollment
			}
		default:
			return ErrEnrollment
		}
		invites[record.Digest] = record
	}
	if pending > 1 {
		return ErrEnrollment
	}
	for _, record := range document.Credentials {
		invite, found := invites[record.InvitationDigest]
		if !digest(record.Digest) || !digest(record.InvitationDigest) || !timestamp(record.CreatedAt) || record.CreatedAt.After(document.UpdatedAt) ||
			!found || invite.Phase != InvitationConsumed || invite.CredentialDigest != record.Digest || record.CreatedAt != invite.UpdatedAt {
			return ErrEnrollment
		}
		if record.RevokedAt != nil && (!timestamp(*record.RevokedAt) || record.RevokedAt.Before(record.CreatedAt) || record.RevokedAt.After(document.UpdatedAt)) {
			return ErrEnrollment
		}
		if document.ClosedAt != nil && record.RevokedAt == nil {
			return ErrEnrollment
		}
		if _, found := credentials[record.Digest]; found {
			return ErrEnrollment
		}
		credentials[record.Digest] = record
	}
	sessions := make(map[string]bool, len(document.Sessions))
	for _, binding := range document.Sessions {
		credential, found := credentials[binding.CredentialDigest]
		if !enrollmentSessionID(binding.SessionID) || !found || !timestamp(binding.CreatedAt) || binding.CreatedAt.Before(credential.CreatedAt) ||
			binding.CreatedAt.After(document.UpdatedAt) || sessions[binding.SessionID] {
			return ErrEnrollment
		}
		sessions[binding.SessionID] = true
	}
	for _, invite := range invites {
		if invite.Phase == InvitationConsumed {
			credential, found := credentials[invite.CredentialDigest]
			if !found || credential.InvitationDigest != invite.Digest {
				return ErrEnrollment
			}
		}
	}
	return nil
}

func ReadEnrollmentDocument(reader io.Reader) (EnrollmentDocument, error) {
	var document EnrollmentDocument
	if decode(reader, &document) != nil || document.Validate() != nil {
		return EnrollmentDocument{}, ErrEnrollment
	}
	return document, nil
}

func cloneEnrollment(document EnrollmentDocument) EnrollmentDocument {
	if document.ClosedAt != nil {
		when := *document.ClosedAt
		document.ClosedAt = &when
	}
	document.Invitations = append([]InvitationRecord{}, document.Invitations...)
	document.Credentials = append([]EnrollmentRecord{}, document.Credentials...)
	if document.Sessions != nil {
		document.Sessions = append([]EnrollmentSessionBinding{}, document.Sessions...)
	}
	for index, record := range document.Credentials {
		if record.RevokedAt != nil {
			when := *record.RevokedAt
			document.Credentials[index].RevokedAt = &when
		}
	}
	return document
}

// Permit only bounded issuance/replacement, cancellation, one-identity consume
// or a single irreversible revoke. Uninstall closure is a separate exact
// terminal transition; it never permits ordinary batch changes or reopening.
// ID/origin/expiry/digests/history remain immutable.
func validEnrollmentAdvance(before, next EnrollmentDocument) bool {
	if before.Validate() != nil || next.Validate() != nil || before.InstallationID != next.InstallationID || before.Origin != next.Origin ||
		before.Sequence == ^uint64(0) || next.Sequence != before.Sequence+1 || next.UpdatedAt.Before(before.UpdatedAt) ||
		len(next.Invitations) < len(before.Invitations) || len(next.Invitations) > len(before.Invitations)+1 ||
		len(next.Credentials) < len(before.Credentials) || len(next.Credentials) > len(before.Credentials)+1 ||
		len(next.Sessions) < len(before.Sessions) || len(next.Sessions) > len(before.Sessions)+1 {
		return false
	}
	if before.ClosedAt != nil {
		return false // Irreversible closed authority, including after restart.
	}
	if next.ClosedAt != nil {
		return validEnrollmentClosure(before, next)
	}
	cancelled, consumed, revoked := 0, 0, 0
	for index, old := range before.Invitations {
		current := next.Invitations[index]
		if current == old {
			continue
		}
		if old.Phase != InvitationPending || current.Digest != old.Digest || current.CreatedAt != old.CreatedAt || current.ExpiresAt != old.ExpiresAt || current.UpdatedAt != next.UpdatedAt {
			return false
		}
		switch current.Phase {
		case InvitationCancelled:
			cancelled++
		case InvitationConsumed:
			consumed++
		default:
			return false
		}
	}
	for index, old := range before.Credentials {
		current := next.Credentials[index]
		if old.RevokedAt == nil && current.RevokedAt != nil {
			if current.Digest != old.Digest || current.InvitationDigest != old.InvitationDigest || current.CreatedAt != old.CreatedAt || *current.RevokedAt != next.UpdatedAt {
				return false
			}
			revoked++
		} else if current.Digest != old.Digest || current.InvitationDigest != old.InvitationDigest || current.CreatedAt != old.CreatedAt ||
			(old.RevokedAt == nil) != (current.RevokedAt == nil) || old.RevokedAt != nil && *old.RevokedAt != *current.RevokedAt {
			return false
		}
	}
	addedInvite := len(next.Invitations) - len(before.Invitations)
	addedCredential := len(next.Credentials) - len(before.Credentials)
	addedSession := len(next.Sessions) - len(before.Sessions)
	for index, binding := range before.Sessions {
		if next.Sessions[index] != binding {
			return false
		}
	}
	if addedSession == 1 {
		binding := next.Sessions[len(next.Sessions)-1]
		if binding.CreatedAt != next.UpdatedAt {
			return false
		}
		for _, credential := range next.Credentials {
			if credential.Digest == binding.CredentialDigest && credential.RevokedAt != nil {
				return false
			}
		}
		return addedInvite == 0 && addedCredential == 0 && cancelled == 0 && consumed == 0 && revoked == 0
	}
	if addedInvite == 1 {
		added := next.Invitations[len(next.Invitations)-1]
		if added.Phase != InvitationPending || added.CreatedAt != next.UpdatedAt {
			return false
		}
	}
	if addedCredential == 1 && (next.Credentials[len(next.Credentials)-1].CreatedAt != next.UpdatedAt || next.Credentials[len(next.Credentials)-1].RevokedAt != nil) {
		return false
	}
	return addedInvite == 1 && addedCredential == 0 && consumed == 0 && revoked == 0 && cancelled <= 1 ||
		addedInvite == 0 && addedCredential == 0 && consumed == 0 && cancelled+revoked == 1 ||
		addedInvite == 0 && addedCredential == 1 && consumed == 1 && cancelled == 0 && revoked == 0
}

func validEnrollmentClosure(before, next EnrollmentDocument) bool {
	if next.ClosedAt == nil || *next.ClosedAt != next.UpdatedAt || len(next.Invitations) != len(before.Invitations) ||
		len(next.Credentials) != len(before.Credentials) || len(next.Sessions) != len(before.Sessions) {
		return false
	}
	for index, old := range before.Invitations {
		expected := old
		if old.Phase == InvitationPending {
			expected.Phase, expected.UpdatedAt = InvitationCancelled, next.UpdatedAt
		}
		if next.Invitations[index] != expected {
			return false
		}
	}
	for index, old := range before.Credentials {
		current := next.Credentials[index]
		if current.Digest != old.Digest || current.InvitationDigest != old.InvitationDigest || current.CreatedAt != old.CreatedAt || current.RevokedAt == nil {
			return false
		}
		if old.RevokedAt == nil {
			if *current.RevokedAt != next.UpdatedAt {
				return false
			}
		} else if *current.RevokedAt != *old.RevokedAt {
			return false
		}
	}
	for index, old := range before.Sessions {
		if next.Sessions[index] != old {
			return false
		}
	}
	return true
}

func enrollmentSessionID(value string) bool {
	return strings.HasPrefix(value, "session-") && lowerHex(strings.TrimPrefix(value, "session-"), 32)
}
