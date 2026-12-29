//go:build windows

package cli

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"excel-mcp/internal/setup"
)

// The setup window checks the command with almost no environment, so nothing
// may depend on a variable that is missing there.
func TestCommandsNeedNoRoamingFolder(t *testing.T) {
	if os.Getenv("EXCEL_MCP_BARE_CHILD") == "1" {
		directory, err := platformDependencies(defaultDependencies()).userConfigDir()
		platform, platformErr := setup.CurrentPlatform()
		if err != nil || platformErr != nil || directory != setup.NativePath(platform.ConfigDir) {
			t.Fatal(directory, err, platformErr)
		}
		return
	}
	command := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	command.Env = []string{"EXCEL_MCP_BARE_CHILD=1", "SystemRoot=" + os.Getenv("SystemRoot")}
	if output, err := command.CombinedOutput(); err != nil || !strings.Contains(string(output), "PASS") {
		t.Fatal(string(output), err)
	}
}
