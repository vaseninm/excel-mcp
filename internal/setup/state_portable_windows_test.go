//go:build windows

package setup

import (
	"os"
	"path"
	"testing"

	"golang.org/x/sys/windows"
)

func portableStateFixture(t *testing.T) (Platform, StateBackend) {
	t.Helper()
	base, ok := WindowsPath(t.TempDir())
	if !ok {
		t.Fatal("unexpected temporary folder")
	}
	user, err := currentWindowsUserID()
	if err != nil {
		t.Fatal(err)
	}
	return Platform{OS: "windows", Arch: "amd64", HomeDir: base, ConfigDir: base, UserID: user}, LocalStateBackend{}
}

func exposePrivateFile(t *testing.T, name string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")(A;;FR;;;BU)")
	if err != nil {
		t.Fatal(err)
	}
	list, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(name, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, list, nil); err != nil {
		t.Fatal(err)
	}
}

func TestCurrentWindowsUserHasAUsableProfile(t *testing.T) {
	if _, err := CurrentPlatform(); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsPrivateFolderInheritsAccessAndCannotBeSwapped(t *testing.T) {
	platform, backend := portableStateFixture(t)
	root := path.Join(platform.ConfigDir, "private")
	directory, err := backend.OpenPrivateDirectory(root, platform.UserID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	// The relay creates its own folders and files with ordinary calls.
	if err := os.MkdirAll(path.Join(root, "operations"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path.Join(root, "operations", "ledger.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := directory.CheckPrivateFiles([]string{"operations/ledger.json"}); err != nil {
		t.Fatal("inherited access is not private", err)
	}
	if err := os.Rename(root, root+"-moved"); err == nil {
		t.Fatal("an open private folder was renamed")
	}
	files, err := newWindowsPrivateFiles()
	if err != nil {
		t.Fatal(err)
	}
	if err := files.Create(path.Join(root, "one"), []byte("1")); err != nil {
		t.Fatal(err)
	}
	if err := files.Create(path.Join(root, "two"), []byte("2")); err != nil {
		t.Fatal(err)
	}
	if err := files.Move(path.Join(root, "one"), path.Join(root, "two"), false); !os.IsExist(err) {
		t.Fatal("a move overwrote a file", err)
	}
	if _, err := files.Inspect(path.Join(root, "three")); !os.IsNotExist(err) {
		t.Fatal("a missing file was not reported as missing", err)
	}
}
