package host

import (
	"context"
	"testing"

	"excel-mcp/internal/relay"
)

func TestAddinTransportValidatorLegacyTypesDoNotBroadenOwnerAuthority(t *testing.T) {
	owner := hostTestPairingSecret(0x33)
	calls := 0
	validator := addinTransportValidator{owner: relay.BearerValidatorFunc(func(_ context.Context, token string) bool {
		calls++
		return token == owner
	})}
	if !validator.ValidateBearer(context.Background(), owner) || calls != 1 {
		t.Fatal("legacy owner transport broken")
	}
	for _, token := range []string{"", "addin-v1.test", "invite-v1.test", "resume-v1.test"} {
		if validator.ValidateBearer(context.Background(), token) {
			t.Fatal("wrong token type authenticated")
		}
	}
	if calls != 1 {
		t.Fatal("non-owner token reached legacy validator")
	}
	if (addinTransportValidator{}).ValidateBearer(context.Background(), owner) {
		t.Fatal("missing owner validator authenticated")
	}
}
