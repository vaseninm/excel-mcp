package cli

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"excel-mcp/internal/setup"
)

func runSetupRead(ctx context.Context, arguments []string, stdout, stderr io.Writer, deps dependencies) int {
	if len(arguments) == 1 && arguments[0] == "apply" {
		return runSetupApply(ctx, stdout, stderr, deps)
	}
	if len(arguments) == 1 && arguments[0] == "pair" {
		return runSetupApprovedCommand(ctx, stdout, stderr, deps, "pair")
	}
	if len(arguments) == 1 && (arguments[0] == "repair" || arguments[0] == "uninstall") {
		return runSetupMaintenance(ctx, stdout, stderr, deps, arguments[0])
	}
	if len(arguments) == 1 && arguments[0] == "connect" {
		return runSetupConnect(ctx, stdout, stderr, deps)
	}
	if len(arguments) != 1 || arguments[0] != "plan" && arguments[0] != "status" {
		// No arbitrary command/argv, secret or input fragment is echoed.
		fmt.Fprintln(stderr, "Usage: excel-live-mcp setup <plan|status|apply|pair|connect|repair|uninstall> (bounded JSON on stdin; effects require native preview and approval)")
		return 2
	}
	var request setup.SetupReadRequest
	environment, code := readSetupInput(ctx, stderr, deps, func(reader io.Reader) (discovery *setup.DiscoveryRequest, err error) {
		request, err = setup.ReadSetupReadRequest(reader)
		return &request.Discovery, err
	})
	if code != 0 {
		return code
	}
	response, runErr := setup.RunSetupRead(ctx, arguments[0], environment, request, nil)
	if err := setup.WriteSetupReadResponse(stdout, response); err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: report could not be written")
		return 1
	}
	if runErr != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: discovery or plan requires review; no resources were changed")
		return 1
	}
	return 0
}

// The request itself is the owner's choice: the code was compared on screen.
func runSetupConnect(ctx context.Context, stdout, stderr io.Writer, deps dependencies) int {
	var request setup.SetupConnectRequest
	environment, code := readSetupInput(ctx, stderr, deps, func(reader io.Reader) (discovery *setup.DiscoveryRequest, err error) {
		request, err = setup.ReadSetupConnectRequest(reader)
		return &request.Discovery, err
	})
	if code != 0 {
		return code
	}
	response, runErr := setup.RunSetupConnect(ctx, environment, request)
	if err := setup.WriteSetupConnectResponse(stdout, response); err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: report could not be written")
		return 1
	}
	if runErr != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: the Excel panel was not connected; check it again")
		return 1
	}
	return 0
}

// readSetupInput owns one bounded request and fills in this application's own
// location. A non-zero code has already been explained on stderr.
func readSetupInput(ctx context.Context, stderr io.Writer, deps dependencies, read func(io.Reader) (*setup.DiscoveryRequest, error)) (setup.DiscoveryEnvironment, int) {
	none := setup.DiscoveryEnvironment{}
	if ctx == nil || deps.setupInput == nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: request input is unavailable")
		return none, 1
	}
	// A command owns its stdin and requires EOF. Bound a partial/hanging input
	// too, without a decoder goroutine left behind after closing the OS pipe.
	inputContext, cancelInput := context.WithTimeout(ctx, 5*time.Second)
	stopClose := context.AfterFunc(inputContext, func() { _ = deps.setupInput.Close() })
	discovery, err := read(deps.setupInput)
	stopClose()
	inputErr := inputContext.Err()
	cancelInput()
	_ = deps.setupInput.Close()
	if inputErr != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: request input cancelled or timed out")
		return none, 1
	}
	if err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: invalid or unsupported bounded JSON request")
		return none, 2
	}
	if deps.setupEnvironment == nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: discovery is unavailable")
		return none, 1
	}
	environment, err := deps.setupEnvironment()
	if err != nil {
		fmt.Fprintln(stderr, "excel-live-mcp setup: a supported Mac user environment is required")
		return none, 1
	}
	if discovery.AppBundle == "" && deps.executable != nil {
		binary, err := deps.executable()
		if err != nil {
			fmt.Fprintln(stderr, "excel-live-mcp setup: application location is unavailable")
			return none, 1
		}
		if strings.HasSuffix(binary, "/Contents/MacOS/excel-live-mcp") {
			discovery.AppBundle = strings.TrimSuffix(binary, "/Contents/MacOS/excel-live-mcp")
		} else {
			// Do not silently discover another stable bundle when this binary is
			// running from Downloads, a development directory or translocation.
			discovery.AppBundle = binary
		}
	}
	return environment, 0
}
