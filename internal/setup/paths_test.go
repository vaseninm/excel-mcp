package setup

import "testing"

func TestWindowsPathsKeepToOrdinaryLocalNames(t *testing.T) {
	for native, want := range map[string]string{
		`C:\Users\Иван Петров\AppData\Local`: "C:/Users/Иван Петров/AppData/Local",
		`d:\Apps\Excel MCP\`:                 "D:/Apps/Excel MCP",
		`C:\Users\console\comics.json`:       "C:/Users/console/comics.json",
	} {
		got, ok := WindowsPath(native)
		if !ok || got != want {
			t.Fatal(native, got, ok)
		}
	}
	if NativePath("C:/Users/A/b.exe") != `C:\Users\A\b.exe` || NativePath("/Users/A/b") != "/Users/A/b" {
		t.Fatal("native spelling")
	}
	for _, refused := range []string{
		"", "C:", `C:\`, `\\server\share\file`, `\\?\C:\Users\A`, `\\.\pipe\x`, `C:relative`, `Users\A`,
		`C:\Users\A\file.json:stream`, `C:\Users\A\NUL`, `C:\Users\A\com1.txt`, `C:\Users\A\name.`, `C:\Users\A\name \x`,
		`C:\Users\A\what?`, `C:\Users\A\"x"`, "C:\\Users\\A\x00", "/Users/A",
	} {
		if value, ok := WindowsPath(refused); ok {
			t.Fatal("accepted", refused, value)
		}
	}
}

func TestLayoutBelongsToItsOwnSystem(t *testing.T) {
	windows := Platform{OS: "windows", Arch: "amd64", HomeDir: "C:/Users/A", ConfigDir: "C:/Users/A/AppData/Local", UserID: 1001}
	runtime := windowsRuntime(windows)
	if err := runtime.ValidatePlatform(windows); err != nil {
		t.Fatal(err)
	}
	mac := Platform{OS: "darwin", Arch: "arm64", HomeDir: "/Users/A", ConfigDir: "/Users/A/Library/Application Support", UserID: 501}
	if runtime.ValidatePlatform(mac) == nil {
		t.Fatal("a Windows installation was accepted on a Mac")
	}
	mixed := runtime
	mixed.StateDir = "/Users/A/excel-live-mcp"
	other := runtime
	other.AppBundle, other.Executable = "C:/Downloads/Excel MCP", "C:/Downloads/Excel MCP/excel-live-mcp.exe"
	if mixed.Validate() == nil || other.ValidatePlatform(windows) == nil {
		t.Fatal("an unexpected layout was accepted")
	}
	command, err := ManagedStdioCommand(runtime, ClientCodex)
	if err != nil || command.Command != `C:\Users\A\AppData\Local\Programs\Excel MCP\excel-live-mcp.exe` || command.Args[2] != `C:\Users\A\AppData\Local\excel-live-mcp\runtime.json` {
		t.Fatal(command, err)
	}
	for _, platform := range []Platform{{OS: "windows", Arch: "amd64", HomeDir: "/Users/A", ConfigDir: "/Users/A", UserID: 1}, {OS: "darwin", Arch: "arm64", HomeDir: "C:/Users/A", ConfigDir: "C:/Users/A", UserID: 1}, {OS: "linux", Arch: "amd64", HomeDir: "/home/a", ConfigDir: "/home/a", UserID: 1}} {
		if platform.Validate() == nil {
			t.Fatal("accepted", platform)
		}
	}
}
