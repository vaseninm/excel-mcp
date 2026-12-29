//go:build windows

package winsetup

import (
	"context"
	"errors"
	"net"
	"path"
	"time"

	"excel-mcp/internal/setup"

	"golang.org/x/sys/windows"
)

// Local is the engine for the current user of this computer.
func Local() (Engine, error) {
	platform, err := setup.CurrentPlatform()
	if err != nil {
		return Engine{}, err
	}
	folder := path.Join(platform.ConfigDir, "excel-live-mcp")
	service := setup.NativePath(path.Join(setup.WindowsApplicationDirectory(platform), setup.WindowsServiceProgram))
	return Engine{
		Platform: platform, Backend: setup.LocalStateBackend{}, Files: LocalFiles{}, Trust: UserTrust{},
		Autostart: LocalAutostart{Service: service}, Manifests: LocalManifests{}, Machine: LocalMachine{},
		Service: setup.LocalDiagnosticRelay{Platform: platform, Backend: setup.LocalStateBackend{}},
		Endpoint: func(ctx context.Context) (setup.EndpointCandidate, error) {
			return setup.SelectEndpoint(ctx, nil, nil)
		},
		PortBusy: portBusy,
		Probe: func(ctx context.Context, runtime setup.RuntimeConfig) error {
			_, err := setup.ProbeManagedStdio(ctx, path.Join(runtime.StateDir, "runtime.json"), platform, setup.ClientCodex)
			return err
		},
		SetAside: func() error { return setFolderAside(folder, time.Now()) },
		Erase:    func() error { return eraseFolder(folder, time.Now()) },
		Now:      func() time.Time { return time.Now().UTC() }, Wait: 30 * time.Second,
	}, nil
}

func portBusy(listen string) bool {
	listener, err := net.Listen("tcp4", listen)
	if err == nil {
		_ = listener.Close()
	}
	return err != nil
}

// Exclusive keeps two setup commands of one user from working at once.
func Exclusive() (release func(), err error) {
	name, err := windows.UTF16PtrFromString(`Local\ExcelMCPSetup`)
	if err != nil {
		return nil, err
	}
	mutex, err := windows.CreateMutex(nil, false, name)
	if mutex == 0 {
		return nil, err
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(mutex)
		return nil, errors.New("another setup command is running")
	}
	return func() { _ = windows.CloseHandle(mutex) }, nil
}
