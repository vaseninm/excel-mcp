//go:build windows

package winsetup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/setup"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// These read the real system but add nothing to it that outlives the test. The
// certificate list is only read: a change would open a window.
func TestWindowsAdapters(t *testing.T) {
	if found, err := (UserTrust{}).Installed(strings.Repeat("0", 64)); err != nil || found {
		t.Fatal("certificates cannot be read", err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name, program := "Excel MCP test "+strings.ReplaceAll(t.Name(), "/", "-"), Program{Executable: executable, Arguments: []string{"-test.run", "none at all"}}
	autostart := LocalAutostart{Service: executable + ".none"}
	for _, method := range []string{setup.WindowsAutostartRunKey, setup.WindowsAutostartTask} {
		if found, err := autostart.Registered(t.Context(), method, name, program); err != nil || found {
			t.Fatal(method, found, err)
		}
		if err := autostart.Register(t.Context(), method, name, program); err != nil {
			t.Fatal(method, err)
		}
		found, err := autostart.Registered(t.Context(), method, name, program)
		if removeErr := autostart.Unregister(t.Context(), method, name); removeErr != nil {
			t.Error(method, removeErr)
		}
		if err != nil || !found {
			t.Fatal(method, found, err)
		}
		if err := autostart.Unregister(t.Context(), method, name); err != nil {
			t.Fatal("a second removal failed", method, err)
		}
	}
	if err := autostart.End(t.Context(), setup.WindowsAutostartRunKey, name); err != nil {
		t.Fatal(err)
	}
	const id = "00000000-0000-8000-8000-000000000000"
	_, before := registry.OpenKey(registry.CURRENT_USER, developerAddins, registry.QUERY_VALUE)
	if err := (LocalManifests{}).Register(id, `C:\x.xml`); err != nil {
		t.Fatal(err)
	}
	value, found, err := (LocalManifests{}).Lookup(id)
	if removeErr := (LocalManifests{}).Unregister(id); removeErr != nil || err != nil || !found || value != `C:\x.xml` {
		t.Fatal(value, found, err, removeErr)
	}
	if before != nil {
		_ = registry.DeleteKey(registry.CURRENT_USER, developerAddins)
	}
	release, err := Exclusive()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Exclusive(); err == nil {
		t.Fatal("two setup commands may run at once")
	}
	release()
	if _, err := Local(); err != nil {
		t.Fatal(err)
	}
	t.Log((LocalMachine{}).Excel(), (LocalMachine{}).WebView())
}

// The one who holds the file is saving it: its text must win.
func TestReplaceWaitsForASaveAndKeepsIt(t *testing.T) {
	name := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(name, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	pointer, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(pointer, windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	saver := os.NewFile(uintptr(handle), name)
	saved := make(chan error, 1)
	go func() {
		time.Sleep(300 * time.Millisecond)
		_, err := saver.Write([]byte("theirs"))
		saved <- errors.Join(err, saver.Close())
	}()
	if err := (LocalFiles{}).Replace(name, []byte("before"), []byte("ours")); !errors.Is(err, ErrChanged) {
		t.Fatal("a saved change was overwritten", err)
	}
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
	if names, err := (LocalFiles{}).Names(filepath.Dir(name)); err != nil || len(names) != 1 {
		t.Fatal("extra files are left", names, err)
	}
}
