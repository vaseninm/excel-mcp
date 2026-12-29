package setup

import (
	"os"
	"path"
	"strings"
)

// commandEnvironment is all that our own command inherits: no ambient pairing
// credential, profile overrides or arbitrary PATH tools.
func commandEnvironment(platform Platform) []string {
	if platform.OS != "windows" {
		return []string{"HOME=" + platform.HomeDir, "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	}
	// Winsock and the crypto provider do not load without SystemRoot.
	system := os.Getenv("SystemRoot")
	if _, ok := WindowsPath(system); !ok {
		system = `C:\Windows`
	}
	return []string{"SystemRoot=" + system, "PATH=" + system + `\System32`,
		"USERPROFILE=" + nativePath(platform.HomeDir), "LOCALAPPDATA=" + nativePath(platform.ConfigDir),
		"TEMP=" + nativePath(path.Join(platform.ConfigDir, "Temp")), "TMP=" + nativePath(path.Join(platform.ConfigDir, "Temp"))}
}

// StopsServiceByRequest tells whether the installed relay is stopped with an
// owner's request. A Mac relay gets a signal from launchd instead.
func StopsServiceByRequest(executable string) bool {
	return windowsPath(executable) && strings.HasSuffix(executable, ".exe")
}
