//go:build windows

package winsetup

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// developerAddins is where Office looks for manifests on this computer.
const developerAddins = `Software\Microsoft\Office\16.0\WEF\Developer`

type LocalManifests struct{}

func (LocalManifests) Lookup(addinID string) (string, bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, developerAddins, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer key.Close()
	value, _, err := key.GetStringValue(addinID)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	return value, err == nil, err
}

func (LocalManifests) Register(addinID, filename string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, developerAddins, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(addinID, filename)
}

func (LocalManifests) Unregister(addinID string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, developerAddins, registry.SET_VALUE)
	if err == nil {
		defer key.Close()
		err = key.DeleteValue(addinID)
	}
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	return err
}

type LocalMachine struct{}

func (LocalMachine) Environment(name string) string { return os.Getenv(name) }

func (LocalMachine) Program(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func registryText(root registry.Key, key, name string) string {
	for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
		opened, err := registry.OpenKey(root, key, registry.QUERY_VALUE|view)
		if err != nil {
			continue
		}
		value, _, err := opened.GetStringValue(name)
		_ = opened.Close()
		if err == nil && value != "" {
			return value
		}
	}
	return ""
}

// Excel finds the desktop program through its registered path; the version is
// that of the file, so it does not depend on how Office was installed.
func (LocalMachine) Excel() Excel {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		filename := registryText(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\excel.exe`, "")
		if filename == "" {
			continue
		}
		if len(filename) > 2 && filename[0] == '"' && filename[len(filename)-1] == '"' {
			filename = filename[1 : len(filename)-1]
		}
		if info, err := os.Stat(filename); err == nil && info.Mode().IsRegular() {
			return Excel{Found: true, Version: fileVersion(filename)}
		}
	}
	return Excel{}
}

func fileVersion(filename string) string {
	size, err := windows.GetFileVersionInfoSize(filename, nil)
	if err != nil || size == 0 {
		return ""
	}
	block := make([]byte, size)
	if err := windows.GetFileVersionInfo(filename, 0, size, unsafe.Pointer(&block[0])); err != nil {
		return ""
	}
	var fixed *windows.VS_FIXEDFILEINFO
	length := uint32(0)
	if err := windows.VerQueryValue(unsafe.Pointer(&block[0]), `\`, unsafe.Pointer(&fixed), &length); err != nil || fixed == nil || length < uint32(unsafe.Sizeof(*fixed)) {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d.%d", fixed.FileVersionMS>>16, fixed.FileVersionMS&0xffff, fixed.FileVersionLS>>16, fixed.FileVersionLS&0xffff)
}

// WebView is the Edge component that draws panels in current Excel versions.
func (LocalMachine) WebView() bool {
	const client = `SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		if version := registryText(root, client, "pv"); version != "" && version != "0.0.0.0" {
			return true
		}
	}
	return false
}
