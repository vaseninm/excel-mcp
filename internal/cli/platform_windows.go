//go:build windows

package cli

import (
	"context"
	"fmt"
	"io"

	"excel-mcp/internal/setup"
	"excel-mcp/internal/winsetup"
)

// On Windows another engine installs the product, and the task scheduler takes
// the place of launchd.
func platformDependencies(deps dependencies) dependencies {
	// The keys of this computer never go to the roaming profile, which is what
	// the usual settings folder means here.
	deps.userConfigDir = func() (string, error) {
		platform, err := setup.CurrentPlatform()
		return setup.NativePath(platform.ConfigDir), err
	}
	deps.restartService = nil // The installer stops the service before an update.
	deps.wakeService = func(ctx context.Context) (string, bool, error) {
		engine, err := winsetup.Local()
		if err != nil {
			return "", false, err
		}
		return engine.Wake(ctx)
	}
	deps.setupEnvironment = func() (setup.DiscoveryEnvironment, error) {
		return setup.DiscoveryEnvironment{}, setup.ErrUnsupportedPlatform
	}
	deps.windowsSetup = func(ctx context.Context, arguments []string, input io.Reader, output, diagnostics io.Writer) int {
		engine, err := winsetup.Local()
		if err != nil {
			fmt.Fprintf(diagnostics, "excel-live-mcp windows-setup: %v\n", err)
			return 1
		}
		return winsetup.Command(ctx, arguments, input, output, diagnostics, engine, winsetup.Exclusive)
	}
	return deps
}
