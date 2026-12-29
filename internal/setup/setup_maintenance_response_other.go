//go:build !darwin && !linux

package setup

func validMaintenanceResourcePreview(SetupResourceRepairPreview) bool { return false }
