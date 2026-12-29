//go:build windows

package winsetup

import (
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var replaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

const (
	replaceIgnoreMergeErrors      = 0x2
	errorUnableToRemoveReplaced   = windows.Errno(1175)
	errorUnableToMoveReplacement  = windows.Errno(1176)
	errorUnableToMoveReplacement2 = windows.Errno(1177)
)

// busyFile: an assistant, an indexer or a virus scanner has it open.
func busyFile(err error) bool {
	for _, known := range []error{windows.ERROR_SHARING_VIOLATION, windows.ERROR_ACCESS_DENIED, errorUnableToRemoveReplaced, errorUnableToMoveReplacement} {
		if errors.Is(err, known) {
			return true
		}
	}
	return false
}

// replaceFile keeps the access rights of the old file. With a name for the old
// copy Windows leaves both files in place on every failure but 1177, where the
// old one has that name already and gets its own back.
func replaceFile(temporary, name string) error {
	old := temporary + ".old"
	names := [3]*uint16{}
	for index, text := range []string{name, temporary, old} {
		pointer, err := windows.UTF16PtrFromString(text)
		if err != nil {
			return err
		}
		names[index] = pointer
	}
	done, _, code := replaceFileW.Call(uintptr(unsafe.Pointer(names[0])), uintptr(unsafe.Pointer(names[1])), uintptr(unsafe.Pointer(names[2])), replaceIgnoreMergeErrors, 0, 0)
	if done != 0 {
		// It holds the user's settings; a private copy is kept elsewhere.
		_ = patiently(sharingPatience, func() error { return os.Remove(old) }, busyFile)
		return nil
	}
	if errors.Is(code, errorUnableToMoveReplacement2) {
		if err := patiently(sharingPatience, func() error { return createFile(old, name) }, busyFile); err != nil {
			return fmt.Errorf("the settings are now in %s: %v", old, err)
		}
	}
	return code
}

func createFile(temporary, name string) error {
	from, err := windows.UTF16PtrFromString(temporary)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}
