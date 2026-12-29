//go:build windows

package setup

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

// currentUserProfile asks Windows for the folders instead of trusting
// environment variables. Local AppData is used because keys and a service of
// this computer must not roam to another one.
func currentUserProfile() (home, config string, user int, err error) {
	for _, folder := range []struct {
		id     *windows.KNOWNFOLDERID
		target *string
	}{{windows.FOLDERID_Profile, &home}, {windows.FOLDERID_LocalAppData, &config}} {
		native, err := windows.KnownFolderPath(folder.id, windows.KF_FLAG_DEFAULT)
		if err != nil {
			return "", "", 0, err
		}
		converted, ok := WindowsPath(native)
		if !ok {
			return "", "", 0, ErrInvalidModel
		}
		*folder.target = converted
	}
	user, err = currentWindowsUserID()
	return home, config, user, err
}

// The last part of the user's security identifier. It identifies the account
// within this computer or domain; access checks use the whole identifier.
func currentWindowsUserID() (int, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return 0, err
	}
	sid := user.User.Sid
	if sid.SubAuthorityCount() == 0 {
		return 0, ErrInvalidModel
	}
	return int(sid.SubAuthority(uint32(sid.SubAuthorityCount()) - 1)), nil
}

// Go does not map the Winsock error to syscall.EADDRINUSE. Windows also reserves
// port ranges (for example for Hyper-V) and answers WSAEACCES for those.
func addressInUse(err error) bool {
	return errors.Is(err, syscall.EADDRINUSE) || errors.Is(err, windows.WSAEADDRINUSE) || errors.Is(err, windows.WSAEACCES)
}
