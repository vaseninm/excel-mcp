package setup

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func boundEnrollmentFixture() EnrollmentDocument {
	document := consumedEnrollment()
	document.Sequence++
	document.Sessions = []EnrollmentSessionBinding{{enrollmentSessionFixture(1), document.Credentials[0].Digest, document.UpdatedAt}}
	return document
}

func TestEnrollmentBindingStrictValidationAndLegacyOmission(t *testing.T) {
	legacy := consumedEnrollment()
	raw, _ := json.Marshal(legacy)
	if strings.Contains(string(raw), "session_bindings") || !reflect.DeepEqual(legacy, cloneEnrollment(legacy)) {
		t.Fatal("legacy serialization changed")
	}
	if document, err := ReadEnrollmentDocument(strings.NewReader(string(raw))); err != nil || len(document.Sessions) != 0 {
		t.Fatal("legacy document adopted sessions")
	}
	bound := boundEnrollmentFixture()
	if bound.Validate() != nil || !validEnrollmentAdvance(legacy, bound) {
		t.Fatal("valid binding rejected")
	}
	copy := cloneEnrollment(bound)
	copy.Sessions[0].SessionID = enrollmentSessionFixture(2)
	if bound.Sessions[0].SessionID != enrollmentSessionFixture(1) {
		t.Fatal("binding aliases clone")
	}
	for name, mutate := range map[string]func(*EnrollmentDocument){
		"invalid-id":         func(d *EnrollmentDocument) { d.Sessions[0].SessionID = "session-custom" },
		"uppercase-id":       func(d *EnrollmentDocument) { d.Sessions[0].SessionID = "session-" + strings.Repeat("A", 32) },
		"foreign-credential": func(d *EnrollmentDocument) { d.Sessions[0].CredentialDigest = strings.Repeat("a", 64) },
		"duplicate":          func(d *EnrollmentDocument) { d.Sessions = append(d.Sessions, d.Sessions[0]) },
		"before-key":         func(d *EnrollmentDocument) { d.Sessions[0].CreatedAt = testNow() },
		"future":             func(d *EnrollmentDocument) { d.Sessions[0].CreatedAt = d.UpdatedAt.Add(time.Second) },
		"limit": func(d *EnrollmentDocument) {
			for range MaxEnrollmentSessions {
				d.Sessions = append(d.Sessions, d.Sessions[0])
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := cloneEnrollment(bound)
			mutate(&d)
			if d.Validate() == nil {
				t.Fatal("invalid binding accepted")
			}
		})
	}
}

func TestEnrollmentBindingCannotRewriteDropOrAdoptAfterRevoke(t *testing.T) {
	before := boundEnrollmentFixture()
	for name, mutate := range map[string]func(*EnrollmentDocument){
		"rewrite-id":   func(d *EnrollmentDocument) { d.Sessions[0].SessionID = enrollmentSessionFixture(2) },
		"rewrite-time": func(d *EnrollmentDocument) { d.Sessions[0].CreatedAt = d.UpdatedAt },
		"drop":         func(d *EnrollmentDocument) { d.Sessions = nil },
		"bind-and-revoke": func(d *EnrollmentDocument) {
			d.Sessions = append(d.Sessions, EnrollmentSessionBinding{enrollmentSessionFixture(2), d.Credentials[0].Digest, d.UpdatedAt})
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := cloneEnrollment(before)
			d.Sequence++
			d.UpdatedAt = d.UpdatedAt.Add(time.Second)
			when := d.UpdatedAt
			d.Credentials[0].RevokedAt = &when
			mutate(&d)
			if validEnrollmentAdvance(before, d) {
				t.Fatal("rewritten binding accepted")
			}
		})
	}
	revoked := cloneEnrollment(before)
	revoked.Sequence++
	when := revoked.UpdatedAt
	revoked.Credentials[0].RevokedAt = &when
	if !validEnrollmentAdvance(before, revoked) {
		t.Fatal("revoke cannot preserve binding")
	}
	next := cloneEnrollment(revoked)
	next.Sequence++
	next.Sessions = append(next.Sessions, EnrollmentSessionBinding{enrollmentSessionFixture(2), next.Credentials[0].Digest, next.UpdatedAt})
	if validEnrollmentAdvance(revoked, next) {
		t.Fatal("revoked identity adopted new session")
	}
}

func TestEnrollmentBindingCannotBeSeededByInitialPublication(t *testing.T) {
	document := boundEnrollmentFixture()
	document.Sequence = 1
	publication := EnrollmentPublication{Version: ModelVersion, Document: document, Phase: EffectIntent, CreatedAt: document.UpdatedAt}
	if publication.Validate() == nil {
		t.Fatal("initial publication adopted scoped sessions")
	}
}
