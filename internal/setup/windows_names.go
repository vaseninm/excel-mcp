package setup

const (
	WindowsProgram = "excel-live-mcp.exe"
	// The same program without a console window, for the background service.
	WindowsServiceProgram = "excel-live-mcp-service.exe"

	WindowsRecordFile        = "windows-setup.json"
	windowsManifestDirectory = "addin"
)

// windowsStateName lists what only the Windows setup keeps in the private folder.
func windowsStateName(platform Platform, name string) bool {
	return platform.OS == "windows" && (name == WindowsRecordFile || name == windowsManifestDirectory)
}
