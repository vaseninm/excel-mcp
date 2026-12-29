package setup

import (
	"context"
	"time"
)

// Read-only exact-job observation, not service start/stop authority.
type UninstallServiceObserver interface {
	Inspect(context.Context, LaunchAgent) (ServiceObservation, error)
}
type UninstallOwnedFileItem struct {
	Kind  ResourceKind `json:"kind"`
	Path  string       `json:"path"`
	State string       `json:"state"`
}
type UninstallOwnedFilesPreview struct {
	Version        int                      `json:"version"`
	Scope          string                   `json:"scope"`
	PlanID         string                   `json:"plan_id"`
	InstallationID string                   `json:"installation_id"`
	Generation     uint64                   `json:"generation"`
	CreatedAt      time.Time                `json:"created_at"`
	ExpiresAt      time.Time                `json:"expires_at"`
	Items          []UninstallOwnedFileItem `json:"items"`
}
type UninstallOwnedFilesResult struct {
	Quarantined      []UninstallOwnedFileItem `json:"quarantined_items"`
	Retained         []UninstallOwnedFileItem `json:"retained_items"`
	Pending          bool                     `json:"effect_pending"`
	OwnershipPending bool                     `json:"ownership_pending"`
	Cancelled        bool                     `json:"cancelled"`
}
