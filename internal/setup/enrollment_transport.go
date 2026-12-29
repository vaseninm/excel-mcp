package setup

import "context"

// ValidateBearer supplies Add-in transport authority only. Owner/control
// validators must never use this registry. No invitation or unknown token type
// can be promoted to an enrolled credential by an authentication attempt.
func (registry *EnrollmentRegistry) ValidateBearer(ctx context.Context, token string) bool {
	credential, err := ParseAddinCredential(token)
	if err != nil {
		return false
	}
	status, err := registry.Status(ctx, credential)
	return err == nil && status == EnrollmentValid
}
