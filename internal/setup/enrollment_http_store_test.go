//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"excel-mcp/internal/relay"
)

func privateEnrollmentHTTPHandler(t *testing.T, registry *EnrollmentRegistry) *EnrollmentHTTPHandler {
	t.Helper()
	handler, err := NewEnrollmentHTTPHandler(EnrollmentHTTPConfig{Registry: registry,
		OwnerValidator: relay.BearerValidatorFunc(func(_ context.Context, token string) bool { return token == enrollmentToken("pair-v1.", 9) }),
		Listen:         registry.runtime.Listen, Origin: registry.runtime.Origin, Clock: testNow})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func TestEnrollmentHTTPNativeFailureNeverAcknowledgesAuthority(t *testing.T) {
	for _, operation := range []string{"invite", "enroll"} {
		for _, stage := range []string{"intent-before", "intent-after", "prepared-before", "prepared-after", "authority-after", "commit-before", "commit-after", "close-after"} {
			t.Run(operation+"/"+stage, func(t *testing.T) {
				store, snapshot, invitation, credential := privateRedemptionFixture(t)
				fault := &enrollmentFaultBackend{stage: stage}
				broken := store
				broken.Backend = fault
				registry := privateEnrollmentRegistry(t, broken)
				handler := privateEnrollmentHTTPHandler(t, registry)
				path, body := relay.InvitationIssuePath, `{"version":1}`
				if operation == "enroll" {
					path = relay.EnrollmentPath
					raw, _ := json.Marshal(enrollmentHTTPRequest{1, invitation.Reveal(), credential.Reveal()})
					body = string(raw)
				} else {
					// Do not accidentally hit the deterministic-entropy collision
					// before the injected durable publication boundary.
					registry.random = &constantEnrollmentRandom{value: 13}
				}
				enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(path, body), http.StatusServiceUnavailable)
				if !fault.fired {
					t.Fatal("failure boundary not reached")
				}
				// The failed object cannot recover by silently trying the write again.
				enrollmentHTTPCall(t, handler, enrollmentHTTPRequestFixture(path, body), http.StatusServiceUnavailable)
				fresh := privateEnrollmentHTTPHandler(t, privateEnrollmentRegistry(t, store))
				request := enrollmentHTTPRequestFixture(relay.EnrollmentStatusPath, `{"version":1}`)
				request.Header.Set("Authorization", "Bearer "+credential.Reveal())
				expected := http.StatusServiceUnavailable
				if stage == "intent-before" {
					expected = http.StatusUnauthorized
				}
				if stage == "commit-after" || stage == "close-after" {
					if operation == "enroll" {
						expected = http.StatusOK
					} else {
						expected = http.StatusUnauthorized
					}
				}
				enrollmentHTTPCall(t, fresh, request, expected)
				assertRedemptionPrivateStateRetained(t, store, snapshot, invitation, credential)
			})
		}
	}
}

type constantEnrollmentRandom struct{ value byte }

func (random *constantEnrollmentRandom) Read(bytes []byte) (int, error) {
	for index := range bytes {
		bytes[index] = random.value
	}
	return len(bytes), nil
}
