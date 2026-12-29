//go:build windows

package winsetup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"excel-mcp/internal/setup"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

type LocalAutostart struct{ Service string } // The service program's native path.

func schtasks(ctx context.Context, arguments ...string) ([]byte, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, filepath.Join(system, "schtasks.exe"), arguments...)
	command.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("task scheduler %s: %w", arguments[0], err)
	}
	return output, nil
}

func currentUserSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

func (LocalAutostart) Register(ctx context.Context, method, name string, program Program) error {
	if method == setup.WindowsAutostartRunKey {
		key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer key.Close()
		return key.SetStringValue(name, commandLine(append([]string{program.Executable}, program.Arguments...)))
	}
	sid, err := currentUserSID()
	if err != nil {
		return err
	}
	definition, _ := taskXML(sid, program)
	file, err := os.CreateTemp("", "excel-mcp-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(definition)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	_, err = schtasks(ctx, "/Create", "/TN", name, "/XML", file.Name(), "/F")
	return err
}

func (LocalAutostart) Registered(ctx context.Context, method, name string, program Program) (bool, error) {
	if method == setup.WindowsAutostartRunKey {
		key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		defer key.Close()
		value, _, err := key.GetStringValue(name)
		if errors.Is(err, registry.ErrNotExist) {
			return false, nil
		}
		return err == nil && value == commandLine(append([]string{program.Executable}, program.Arguments...)), err
	}
	sid, err := currentUserSID()
	if err != nil {
		return false, err
	}
	_, mark := taskXML(sid, program)
	printed, err := schtasks(ctx, "/Query", "/TN", name, "/XML")
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return false, nil // There is no such task.
	}
	return err == nil && sameTask(printed, mark), err
}

func (LocalAutostart) Start(ctx context.Context, method, name string, program Program) error {
	if method != setup.WindowsAutostartRunKey {
		_, err := schtasks(ctx, "/Run", "/TN", name)
		return err
	}
	// Outside a job of the assistant where that is allowed: the service serves
	// all of them. A second copy ends at once, because the first holds its lock.
	const flags = windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP
	var err error
	for _, extra := range []uint32{windows.CREATE_BREAKAWAY_FROM_JOB, 0} {
		command := exec.Command(program.Executable, program.Arguments...)
		command.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: flags | extra}
		if err = command.Start(); err == nil {
			return command.Process.Release()
		}
	}
	return err
}

// End stops a service that does not answer. Only this program's own service
// file is looked for, never another process on the same port.
func (autostart LocalAutostart) End(ctx context.Context, method, name string) error {
	if method != setup.WindowsAutostartRunKey {
		_, _ = schtasks(ctx, "/End", "/TN", name) // It may not be running.
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{}
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if strings.EqualFold(windows.UTF16ToString(entry.ExeFile[:]), setup.WindowsServiceProgram) {
			if err := autostart.end(entry.ProcessID); err != nil {
				return err
			}
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	return nil
}

func (autostart LocalAutostart) end(id uint32) error {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, id)
	if err != nil {
		return nil // Another user's service, or it has ended.
	}
	defer windows.CloseHandle(process)
	image := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(image))
	if err := windows.QueryFullProcessImageName(process, 0, &image[0], &size); err != nil || !strings.EqualFold(windows.UTF16ToString(image[:size]), autostart.Service) {
		return nil
	}
	if err := windows.TerminateProcess(process, 1); err != nil {
		return err
	}
	_, err = windows.WaitForSingleObject(process, 5000)
	return err
}

func (LocalAutostart) Unregister(ctx context.Context, method, name string) error {
	if method == setup.WindowsAutostartRunKey {
		key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
		if err == nil {
			defer key.Close()
			err = key.DeleteValue(name)
		}
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	_, failure := schtasks(ctx, "/Delete", "/TN", name, "/F")
	if failure == nil {
		return nil
	}
	// The exit code does not tell a missing task from a refusal; the list does.
	list, err := schtasks(ctx, "/Query", "/FO", "CSV", "/NH")
	if err != nil {
		return errors.Join(failure, err)
	}
	if strings.Contains(string(list), name) {
		return failure
	}
	return nil
}
