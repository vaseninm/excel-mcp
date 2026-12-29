//go:build !darwin && !linux

package setup

import "context"

func BeginSetupMaintenance(context.Context, DiscoveryEnvironment, SetupMaintenanceRequest, string) (*SetupMaintenanceSession, SetupMaintenanceResponse, error) {
	return nil, SetupMaintenanceResponse{}, ErrUnsupportedPlatform
}
