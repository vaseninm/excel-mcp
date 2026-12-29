// Package setup owns the versioned, non-secret installation boundary for the
// Mac setup workflow. Models do not authorize effects: apply must independently
// derive and revalidate all targets, ownership, generation and user consent.
// Legacy manual relay/auth/recovery state is not adopted by these models.
package setup
