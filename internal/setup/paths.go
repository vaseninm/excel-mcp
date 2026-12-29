package setup

import (
	"path"
	"runtime"
	"strings"
	"unicode/utf8"
)

// Paths are kept with forward slashes on every system, so one set of rules
// covers them all. Windows accepts that form too; nativePath gives the usual
// spelling to other programs.

// absolutePath accepts only a path that is absolute on the running system.
func absolutePath(value string) bool {
	if runtime.GOOS == "windows" {
		return windowsPath(value)
	}
	return unixPath(value)
}

// installedPath accepts either form. It only checks the shape of a stored
// document; ValidatePlatform ties the document to the running system.
func installedPath(value string) bool { return unixPath(value) || windowsPath(value) }

func cleanPath(value string) bool {
	if len(value) > 4096 || !utf8.ValidString(value) || path.Clean(value) != value || strings.ContainsRune(value, '\\') {
		return false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return false
		}
	}
	return true
}

func unixPath(value string) bool {
	return len(value) > 1 && path.IsAbs(value) && cleanPath(value)
}

// windowsPath accepts a local drive path such as C:/Users/Name. Network and
// device paths, alternate data streams and names that Windows silently changes
// or reserves are refused.
func windowsPath(value string) bool {
	if len(value) <= 3 || value[0] < 'A' || value[0] > 'Z' || value[1:3] != ":/" || !cleanPath(value) {
		return false
	}
	for _, name := range strings.Split(value[3:], "/") {
		if strings.ContainsAny(name, `:<>"|?*`) || strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || reservedWindowsName(name) {
			return false
		}
	}
	return true
}

func reservedWindowsName(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	number := strings.TrimPrefix(strings.TrimPrefix(base, "COM"), "LPT")
	return number != base && (len(number) == 1 && number >= "0" && number <= "9" || number == "¹" || number == "²" || number == "³")
}

// WindowsPath converts a path reported by Windows to the stored form.
func WindowsPath(value string) (string, bool) {
	value = strings.ReplaceAll(value, `\`, "/")
	if len(value) > 1 && value[0] >= 'a' && value[0] <= 'z' && value[1] == ':' {
		value = string(value[0]-'a'+'A') + value[1:]
	}
	if len(value) > 3 {
		value = path.Clean(value)
	}
	return value, windowsPath(value)
}

// NativePath gives the spelling that other programs on that system expect.
func NativePath(value string) string { return nativePath(value) }

func nativePath(value string) string {
	if windowsPath(value) {
		return strings.ReplaceAll(value, "/", `\`)
	}
	return value
}

// WindowsApplicationDirectory is the one place the Windows installer uses. It
// needs no administrator rights.
func WindowsApplicationDirectory(platform Platform) string {
	return path.Join(platform.ConfigDir, "Programs/Excel MCP")
}
