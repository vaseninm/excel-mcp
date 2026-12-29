package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
)

func TestPrepareApprovedFirstClientsRejectsMissingNativeAuthority(t *testing.T) {
	for name, trust := range map[string]*ApprovedFirstSSLTrust{
		"nil":  nil,
		"zero": {},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := PrepareApprovedFirstClients(context.Background(), trust); err != ErrSetupApproval {
				t.Fatalf("missing native authority was not rejected: %v", err)
			}
		})
	}
}

func TestApprovedFirstSSLTrustJSONRoundTripCannotCreateAuthority(t *testing.T) {
	var original ApprovedFirstSSLTrust
	raw, err := json.Marshal(original)
	if err != nil || !bytes.Equal(raw, []byte(`"first SSL trust approval [INTERNAL]"`)) {
		t.Fatalf("approval did not marshal as redacted opaque text: %s err=%v", raw, err)
	}

	var reconstructed ApprovedFirstSSLTrust
	decodeErr := json.Unmarshal(raw, &reconstructed)
	if decodeErr == nil && reconstructed.state != nil {
		t.Fatal("JSON populated native approval authority")
	}
	if _, err := PrepareApprovedFirstClients(context.Background(), &reconstructed); err != ErrSetupApproval {
		t.Fatalf("JSON round-trip object granted first-client authority: %v", err)
	}
}
