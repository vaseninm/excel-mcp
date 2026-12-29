package relay

import "strings"

const (
	BootstrapPrefix           = "/v1/bootstrap"
	EnrollmentPath            = BootstrapPrefix + "/enroll"
	EnrollmentStatusPath      = BootstrapPrefix + "/status"
	InvitationIssuePath       = BootstrapPrefix + "/admin/invite"
	InvitationCancelPath      = BootstrapPrefix + "/admin/cancel"
	EnrollmentRevokePath      = BootstrapPrefix + "/admin/revoke"
	EnrollmentAdminStatusPath = BootstrapPrefix + "/admin/status"
	PanelRequestPath          = BootstrapPrefix + "/request"
	PanelApprovePath          = BootstrapPrefix + "/admin/approve"
)

// This namespace has its own exact-origin policy and must never inherit the
// general transport's development allowlist or automatic CORS preflight.
func bootstrapRequest(path string) bool {
	return path == BootstrapPrefix || strings.HasPrefix(path, BootstrapPrefix+"/")
}
