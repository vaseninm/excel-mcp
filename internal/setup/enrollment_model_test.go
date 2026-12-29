package setup

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func enrollmentToken(prefix string, seed byte) string {
	return prefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{seed}, 32))
}

func emptyEnrollment() EnrollmentDocument {
	runtime := testRuntime()
	return EnrollmentDocument{Version: ModelVersion, InstallationID: runtime.InstallationID, Origin: runtime.Origin,
		Sequence: 1, UpdatedAt: testNow(), Invitations: []InvitationRecord{}, Credentials: []EnrollmentRecord{}}
}

func pendingEnrollment() EnrollmentDocument {
	document := emptyEnrollment()
	secret, _ := ParseInvitation(enrollmentToken(InvitationPrefix, 1))
	document.Sequence++
	document.Invitations = append(document.Invitations, InvitationRecord{
		Digest: enrollmentDigest(document.InstallationID, document.Origin, secret), Phase: InvitationPending,
		CreatedAt: testNow(), UpdatedAt: testNow(), ExpiresAt: testNow().Add(MaxInvitationLifetime)})
	return document
}

func consumedEnrollment() EnrollmentDocument {
	document := pendingEnrollment()
	document.Sequence++
	document.UpdatedAt = testNow().Add(time.Minute)
	secret, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 2))
	digest := enrollmentDigest(document.InstallationID, document.Origin, secret)
	document.Invitations[0].Phase = InvitationConsumed
	document.Invitations[0].UpdatedAt = document.UpdatedAt
	document.Invitations[0].CredentialDigest = digest
	document.Credentials = append(document.Credentials, EnrollmentRecord{
		Digest: digest, InvitationDigest: document.Invitations[0].Digest, CreatedAt: document.UpdatedAt})
	return document
}

func TestEnrollmentSecretsAreTypedCanonical256BitsAndRedacted(t *testing.T) {
	for _, prefix := range []string{InvitationPrefix, AddinCredentialPrefix} {
		raw := enrollmentToken(prefix, 9)
		parse := ParseInvitation
		if prefix == AddinCredentialPrefix {
			parse = ParseAddinCredential
		}
		secret, err := parse(raw)
		if err != nil || secret.Reveal() != raw {
			t.Fatal("typed secret rejected")
		}
		for _, format := range []string{"%s", "%v", "%+v", "%#v", "%q", "%x", "%X", "%T"} {
			if strings.Contains(fmt.Sprintf(format, secret), raw) {
				t.Fatal("secret leaked through formatting")
			}
		}
		encoded, err := json.Marshal(secret)
		if err != nil || strings.Contains(string(encoded), raw) {
			t.Fatal("secret leaked through JSON")
		}
		for _, invalid := range []string{"", raw + "=", " " + raw, raw + "\n", raw[:len(raw)-1],
			strings.ToUpper(prefix) + raw[len(prefix):], raw[:len(raw)-1] + "B", "pair-v1." + raw[len(prefix):],
			enrollmentToken(InvitationPrefix, 1) + strings.Repeat("A", MaxDocumentBytes)} {
			if _, err := parse(invalid); err == nil || strings.Contains(err.Error(), invalid) && invalid != "" {
				t.Fatal("malformed token accepted or exposed")
			}
		}
	}
	invite := enrollmentToken(InvitationPrefix, 1)
	credential := enrollmentToken(AddinCredentialPrefix, 1)
	if _, err := ParseInvitation(credential); err == nil {
		t.Fatal("credential accepted as invitation")
	}
	if _, err := ParseAddinCredential(invite); err == nil {
		t.Fatal("invitation accepted as credential")
	}
	secret, _ := ParseInvitation(invite)
	base := enrollmentDigest(testRuntime().InstallationID, testRuntime().Origin, secret)
	if base == enrollmentDigest("install-v1."+strings.Repeat("b", 32), testRuntime().Origin, secret) ||
		base == enrollmentDigest(testRuntime().InstallationID, "https://127.0.0.1:4011", secret) {
		t.Fatal("digest lacks installation/origin binding")
	}
}

func TestEnrollmentDocumentStrictValidationAndRelations(t *testing.T) {
	for _, document := range []EnrollmentDocument{emptyEnrollment(), pendingEnrollment(), consumedEnrollment()} {
		if document.Validate() != nil {
			t.Fatal("valid document rejected")
		}
		if _, err := ReadEnrollmentDocument(strings.NewReader(encoded(t, document))); err != nil {
			t.Fatal(err)
		}
	}
	for name, mutate := range map[string]func(*EnrollmentDocument){
		"unknown-version":      func(d *EnrollmentDocument) { d.Version++ },
		"foreign-origin":       func(d *EnrollmentDocument) { d.Origin = "https://localhost:3000" },
		"zero-sequence":        func(d *EnrollmentDocument) { d.Sequence = 0 },
		"nil-invites":          func(d *EnrollmentDocument) { d.Invitations = nil },
		"nil-credentials":      func(d *EnrollmentDocument) { d.Credentials = nil },
		"duplicate-invite":     func(d *EnrollmentDocument) { d.Invitations = append(d.Invitations, d.Invitations[0]) },
		"duplicate-credential": func(d *EnrollmentDocument) { d.Credentials = append(d.Credentials, d.Credentials[0]) },
		"excess-ttl": func(d *EnrollmentDocument) {
			d.Invitations[0].ExpiresAt = d.Invitations[0].CreatedAt.Add(MaxInvitationLifetime + time.Nanosecond)
		},
		"zero-ttl":                  func(d *EnrollmentDocument) { d.Invitations[0].ExpiresAt = d.Invitations[0].CreatedAt },
		"expired-consume":           func(d *EnrollmentDocument) { d.Invitations[0].UpdatedAt = d.Invitations[0].ExpiresAt },
		"missing-credential":        func(d *EnrollmentDocument) { d.Credentials = []EnrollmentRecord{} },
		"wrong-relation":            func(d *EnrollmentDocument) { d.Credentials[0].InvitationDigest = strings.Repeat("b", 64) },
		"pending-with-credential":   func(d *EnrollmentDocument) { d.Invitations[0].Phase = InvitationPending },
		"cancelled-with-credential": func(d *EnrollmentDocument) { d.Invitations[0].Phase = InvitationCancelled },
		"unknown-phase":             func(d *EnrollmentDocument) { d.Invitations[0].Phase = "other" },
		"revoked-before-creation":   func(d *EnrollmentDocument) { when := testNow(); d.Credentials[0].RevokedAt = &when },
		"future-revoke":             func(d *EnrollmentDocument) { when := d.UpdatedAt.Add(time.Second); d.Credentials[0].RevokedAt = &when },
		"non-utc":                   func(d *EnrollmentDocument) { d.UpdatedAt = d.UpdatedAt.In(time.FixedZone("other", 3600)) },
	} {
		t.Run(name, func(t *testing.T) {
			document := consumedEnrollment()
			mutate(&document)
			if document.Validate() == nil {
				t.Fatal("invalid enrollment accepted")
			}
		})
	}
	valid := encoded(t, consumedEnrollment())
	for _, invalid := range []string{valid + " {}", strings.Replace(valid, `"version":1`, `"version":1,"version":1`, 1),
		strings.Replace(valid, `"version":1`, `"Version":1`, 1), strings.Replace(valid, `"version":1`, `"unknown":1,"version":1`, 1),
		strings.Repeat(" ", MaxDocumentBytes) + valid, string([]byte{0xff}) + valid} {
		if _, err := ReadEnrollmentDocument(strings.NewReader(invalid)); err == nil {
			t.Fatal("non-strict document accepted")
		}
	}
}

func TestEnrollmentAdvancesCannotRewriteHistoryOrUnrevoke(t *testing.T) {
	before := pendingEnrollment()
	consumed := consumedEnrollment()
	if !validEnrollmentAdvance(before, consumed) {
		t.Fatal("legal consume denied")
	}
	revoked := cloneEnrollment(consumed)
	revoked.Sequence++
	revoked.UpdatedAt = revoked.UpdatedAt.Add(time.Second)
	when := revoked.UpdatedAt
	revoked.Credentials[0].RevokedAt = &when
	if !validEnrollmentAdvance(consumed, revoked) {
		t.Fatal("legal revoke denied")
	}
	for name, mutate := range map[string]func(*EnrollmentDocument){
		"origin":       func(d *EnrollmentDocument) { d.Origin = "https://127.0.0.1:4001" },
		"installation": func(d *EnrollmentDocument) { d.InstallationID = "install-v1." + strings.Repeat("b", 32) },
		"ttl-edit":     func(d *EnrollmentDocument) { d.Invitations[0].ExpiresAt = d.Invitations[0].ExpiresAt.Add(-time.Second) },
		"drop-history": func(d *EnrollmentDocument) {
			d.Invitations = []InvitationRecord{}
			d.Credentials = []EnrollmentRecord{}
		},
		"unrevoke":    func(d *EnrollmentDocument) { d.Credentials[0].RevokedAt = nil },
		"move-revoke": func(d *EnrollmentDocument) { now := d.UpdatedAt; d.Credentials[0].RevokedAt = &now },
		"no-op":       func(*EnrollmentDocument) {},
	} {
		t.Run(name, func(t *testing.T) {
			next := cloneEnrollment(revoked)
			next.Sequence++
			next.UpdatedAt = next.UpdatedAt.Add(time.Second)
			mutate(&next)
			if validEnrollmentAdvance(revoked, next) {
				t.Fatal("history rewrite accepted")
			}
		})
	}
}

func FuzzReadEnrollmentDocument(f *testing.F) {
	valid, _ := json.Marshal(consumedEnrollment())
	f.Add(string(valid))
	bound, _ := json.Marshal(boundEnrollmentFixture())
	f.Add(string(bound))
	f.Add(`{"version":1,"version":1}`)
	f.Fuzz(func(t *testing.T, input string) {
		document, err := ReadEnrollmentDocument(strings.NewReader(input))
		if err == nil && document.Validate() != nil {
			t.Fatal("reader returned invalid authority")
		}
	})
}
