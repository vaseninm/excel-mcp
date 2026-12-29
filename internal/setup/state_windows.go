//go:build windows

package setup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func (LocalStateBackend) OpenPrivateDirectory(directory string, userID int, create bool) (StateDirectory, error) {
	current, err := currentWindowsUserID()
	if err != nil || userID != current || userID <= 0 {
		return nil, ErrUnsafePath
	}
	files, err := newWindowsPrivateFiles()
	if err != nil {
		return nil, ErrStateIO
	}
	opened, err := openPortableDirectory(files, directory, create)
	if err != nil {
		return nil, err
	}
	return opened, nil
}

type windowsPrivateFiles struct {
	trusted   []*windows.SID // may appear in the access list of a private entry
	owners    []*windows.SID
	file      *windows.SecurityAttributes
	directory *windows.SecurityAttributes
}

func newWindowsPrivateFiles() (*windowsPrivateFiles, error) {
	token, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	user, err := token.User.Sid.Copy()
	if err != nil {
		return nil, err
	}
	result := &windowsPrivateFiles{trusted: []*windows.SID{user}, owners: []*windows.SID{user}}
	for _, kind := range []windows.WELL_KNOWN_SID_TYPE{windows.WinLocalSystemSid, windows.WinBuiltinAdministratorsSid} {
		sid, err := windows.CreateWellKnownSid(kind)
		if err != nil {
			return nil, err
		}
		result.trusted, result.owners = append(result.trusted, sid), append(result.owners, sid)
	}
	// Placeholders for whoever owns the entry, and the owner is checked itself.
	for _, kind := range []windows.WELL_KNOWN_SID_TYPE{windows.WinCreatorOwnerSid, windows.WinCreatorOwnerRightsSid} {
		sid, err := windows.CreateWellKnownSid(kind)
		if err != nil {
			return nil, err
		}
		result.trusted = append(result.trusted, sid)
	}
	attributes := func(inheritance string) (*windows.SecurityAttributes, error) {
		// Protected list: full access for this user only, nothing inherited.
		descriptor, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%[1]sD:P(A;%[2]s;FA;;;%[1]s)", user, inheritance))
		if err != nil {
			return nil, err
		}
		value := &windows.SecurityAttributes{SecurityDescriptor: descriptor}
		value.Length = uint32(unsafe.Sizeof(*value))
		return value, nil
	}
	if result.file, err = attributes(""); err != nil {
		return nil, err
	}
	// Files that the relay itself creates inside inherit the same access.
	result.directory, err = attributes("OICI")
	return result, err
}

const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

func openWindowsEntry(name string, access, share uint32) (windows.Handle, error) {
	pointer, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return windows.InvalidHandle, err
	}
	var handle windows.Handle
	err = retryWindowsSharing(func() error {
		handle, err = windows.CreateFile(pointer, access, share, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		return err
	}, windows.ERROR_SHARING_VIOLATION)
	return handle, err
}

type windowsHandle windows.Handle

func (handle windowsHandle) Close() error { return windows.CloseHandle(windows.Handle(handle)) }

// Pin opens the folder for listing without sharing deletion: attribute-only
// access would not take part in the sharing check at all.
func (files *windowsPrivateFiles) Pin(name string) (io.Closer, error) {
	handle, err := openWindowsEntry(name, windows.FILE_LIST_DIRECTORY, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
	if err != nil {
		return nil, err
	}
	return windowsHandle(handle), nil
}

func (files *windowsPrivateFiles) Inspect(name string) (privateEntry, error) {
	handle, err := openWindowsEntry(name, windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, shareAll)
	if err != nil {
		return privateEntry{}, err
	}
	defer windows.CloseHandle(handle)
	return files.entry(handle)
}

func (files *windowsPrivateFiles) entry(handle windows.Handle) (privateEntry, error) {
	var information windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &information); err != nil {
		return privateEntry{}, err
	}
	private, err := files.private(handle)
	if err != nil {
		return privateEntry{}, err
	}
	directory := information.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0
	link := information.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
	return privateEntry{
		Identity:  fmt.Sprintf("%08x:%08x%08x", information.VolumeSerialNumber, information.FileIndexHigh, information.FileIndexLow),
		Directory: directory && !link, Regular: !directory && !link, Private: private,
		Links: information.NumberOfLinks, Size: int64(information.FileSizeHigh)<<32 | int64(information.FileSizeLow),
	}, nil
}

func (files *windowsPrivateFiles) private(handle windows.Handle) (bool, error) {
	descriptor, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false, err
	}
	owner, _, err := descriptor.Owner()
	if err != nil {
		return false, err
	}
	if owner == nil || !containsSID(files.owners, owner) {
		return false, nil
	}
	list, _, err := descriptor.DACL()
	if err != nil || list == nil {
		return false, nil // No access list at all means access for everyone.
	}
	for index := uint32(0); index < uint32(list.AceCount); index++ {
		var entry *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, index, &entry); err != nil {
			return false, err
		}
		switch entry.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			if !containsSID(files.trusted, (*windows.SID)(unsafe.Pointer(&entry.SidStart))) {
				return false, nil
			}
		default:
			return false, nil
		}
	}
	return true, nil
}

func containsSID(list []*windows.SID, sid *windows.SID) bool {
	for _, known := range list {
		if known.Equals(sid) {
			return true
		}
	}
	return false
}

func (files *windowsPrivateFiles) Read(name string, limit int) ([]byte, privateEntry, error) {
	handle, err := openWindowsEntry(name, windows.GENERIC_READ|windows.READ_CONTROL, shareAll)
	if err != nil {
		return nil, privateEntry{}, err
	}
	file := os.NewFile(uintptr(handle), "setup-private-file")
	defer file.Close()
	entry, err := files.entry(handle)
	if err != nil || !entry.Regular {
		return nil, entry, err
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)))
	return data, entry, err
}

func (files *windowsPrivateFiles) List(name string, limit int) ([]string, error) {
	directory, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	names, err := directory.Readdirnames(limit)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return names, err
}

func (files *windowsPrivateFiles) create(name string, access, share uint32) (windows.Handle, error) {
	pointer, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return windows.InvalidHandle, err
	}
	return windows.CreateFile(pointer, access, share, files.file, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
}

func (files *windowsPrivateFiles) Create(name string, data []byte) error {
	handle, err := files.create(name, windows.GENERIC_WRITE, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(handle), "setup-private-publication")
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(name) // Only this call could have created it.
	}
	return err
}

func (files *windowsPrivateFiles) CreateDirectory(name string) error {
	pointer, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	return windows.CreateDirectory(pointer, files.directory)
}

// retryWindowsSharing waits out a virus scanner, an indexer or another reader
// that has the file open for a moment. Nothing has been changed when it fails.
func retryWindowsSharing(act func() error, passing ...error) error {
	deadline := time.Now().Add(time.Second)
	for {
		err := act()
		if !slices.ContainsFunc(passing, func(known error) bool { return errors.Is(err, known) }) || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (files *windowsPrivateFiles) Move(from, to string, replace bool) error {
	source, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	flags := uint32(windows.MOVEFILE_WRITE_THROUGH)
	if replace {
		flags |= windows.MOVEFILE_REPLACE_EXISTING
	}
	return retryWindowsSharing(func() error { return windows.MoveFileEx(source, target, flags) }, windows.ERROR_SHARING_VIOLATION, windows.ERROR_ACCESS_DENIED)
}

func (files *windowsPrivateFiles) Remove(name string) error {
	return retryWindowsSharing(func() error { return os.Remove(name) }, windows.ERROR_SHARING_VIOLATION, windows.ERROR_ACCESS_DENIED)
}

type windowsLock struct{ handle windows.Handle }

func (lock windowsLock) Close() error {
	return errors.Join(windows.UnlockFileEx(lock.handle, 0, 1, 0, new(windows.Overlapped)), windows.CloseHandle(lock.handle))
}

func (files *windowsPrivateFiles) Lock(name string, create bool) (io.Closer, error) {
	const access, share = windows.GENERIC_READ | windows.GENERIC_WRITE, windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	var handle windows.Handle
	var err error
	if create {
		handle, err = files.create(name, access, share)
	} else {
		handle, err = openWindowsEntry(name, access, share)
	}
	if err != nil {
		return nil, err
	}
	err = windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	if err == nil {
		return windowsLock{handle}, nil
	}
	_ = windows.CloseHandle(handle)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return nil, ErrStateLocked
	}
	return nil, err
}

var _ privateFiles = (*windowsPrivateFiles)(nil)
