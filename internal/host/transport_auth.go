package host

import (
	"context"
	"strings"

	"excel-mcp/internal/relay"
	"excel-mcp/internal/setup"
)

// This adapter is used only by transport/recovery. Owner MCP/control/admin
// retain the persisted pairing validator, without a scoped-credential fallback.
type addinTransportValidator struct {
	owner      relay.BearerValidator
	enrollment *setup.EnrollmentRegistry
}

func (validator addinTransportValidator) ValidateBearer(ctx context.Context, token string) bool {
	if strings.HasPrefix(token, "pair-v1.") {
		return validator.owner != nil && validator.owner.ValidateBearer(ctx, token)
	}
	return validator.enrollment != nil && validator.enrollment.ValidateBearer(ctx, token)
}
