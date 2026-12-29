package setup

import (
	"context"
	"testing"
)

func TestApplyApprovedFirstSetupRejectsMissingPublicAuthorityInputs(t *testing.T) {
	approval := &ApprovedSetupPreview{}
	lease := &EndpointLease{}
	callback := FirstSSLTrustApprover(func(context.Context, FirstSSLTrustPreview) (FirstSSLTrustChoice, error) {
		t.Fatal("trust callback called without valid first-setup authority")
		return FirstSSLTrustChoice{}, nil
	})
	for _, test := range []struct {
		name     string
		ctx      context.Context
		approval *ApprovedSetupPreview
		lease    *EndpointLease
		callback FirstSSLTrustApprover
	}{
		{name: "nil context", ctx: nil, approval: approval, lease: lease, callback: callback},
		{name: "nil approval", ctx: context.Background(), approval: nil, lease: lease, callback: callback},
		{name: "zero approval", ctx: context.Background(), approval: approval, lease: lease, callback: callback},
		{name: "nil lease", ctx: context.Background(), approval: approval, lease: nil, callback: callback},
		{name: "nil trust callback", ctx: context.Background(), approval: approval, lease: lease, callback: nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			result, err := ApplyApprovedFirstSetup(test.ctx, DiscoveryEnvironment{}, test.approval, test.lease, test.callback)
			if err != ErrSetupApproval || result.ConfigurationComplete {
				t.Fatalf("invalid public inputs were not refused: result=%+v err=%v", result, err)
			}
		})
	}
}
