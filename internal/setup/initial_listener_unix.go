//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

type initialSocket struct {
	mu       sync.Mutex
	once     sync.Once
	started  bool
	socket   *net.UnixListener
	lease    *EndpointLease
	file     *os.File
	record   InitialListenerRecord
	closeErr error
}

func (socket *initialSocket) Record() InitialListenerRecord { return socket.record }

// A GUI child and its launchd-owned relay need not share TMPDIR. This fixed
// native ephemeral root is not taken from argv/JSON/environment; final socket
// and directory still require exact owner-only inode proofs below.
func initialListenerTemporaryRoot() (string, error) {
	root := "/tmp"
	if runtime.GOOS == "darwin" {
		root = "/private/tmp"
	}
	return filepath.EvalSymlinks(root)
}

func newInitialListenerNative(lease *EndpointLease, runtime RuntimeConfig, now time.Time) (initialListenerNative, error) {
	lease.mu.Lock()
	defer lease.mu.Unlock()
	listener, ok := lease.listener.(*net.TCPListener)
	if !ok || listener.Addr().String() != runtime.Listen {
		return nil, fmt.Errorf("%w: retained TCP capability", ErrInitialListener)
	}
	file, err := listener.File()
	if err != nil {
		return nil, fmt.Errorf("%w: descriptor duplicate", ErrInitialListener)
	}
	root, err := initialListenerTemporaryRoot()
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("%w: temporary root", ErrInitialListener)
	}
	directory, err := os.MkdirTemp(root, "xmp-")
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("%w: private directory", ErrInitialListener)
	}
	name := filepath.Join(directory, "fd")
	socket, err := net.ListenUnix("unix", &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		_ = file.Close()
		_ = os.Remove(directory) // Only the just-created empty directory.
		return nil, fmt.Errorf("%w: Unix listener", ErrInitialListener)
	}
	socket.SetUnlinkOnClose(false)
	raw, _ := json.Marshal(runtime)
	record := InitialListenerRecord{Version: ModelVersion, InstallationID: runtime.InstallationID, RuntimeSHA256: contentDigest(raw),
		Endpoint: EndpointCandidate{Listen: runtime.Listen, Origin: runtime.Origin}, Directory: directory, Phase: EffectIntent,
		CreatedAt: now, ExpiresAt: now.Add(MaxInitialListenerLifetime)}
	if os.Chmod(name, 0o600) != nil {
		_ = socket.Close()
		_ = file.Close()
		return nil, ErrInitialListener // Preserve unknown native paths.
	}
	var dir, sock unix.Stat_t
	if unix.Lstat(directory, &dir) != nil || unix.Lstat(name, &sock) != nil {
		_ = socket.Close()
		_ = file.Close()
		return nil, ErrInitialListener
	}
	record.DirectoryID, record.SocketID = statSocketID(dir), statSocketID(sock)
	result := &initialSocket{socket: socket, lease: lease, file: file, record: record}
	if validateInitialSocket(record) != nil {
		_ = result.Close()
		return nil, fmt.Errorf("%w: native socket proof", ErrInitialListener)
	}
	return result, nil
}

func statSocketID(stat unix.Stat_t) string { return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino) }

func validateInitialSocket(record InitialListenerRecord) error {
	root, err := initialListenerTemporaryRoot()
	if err != nil || record.Validate() != nil || filepath.Dir(record.Directory) != root || !strings.HasPrefix(filepath.Base(record.Directory), "xmp-") {
		return ErrInitialListener
	}
	// Descriptor-relative parent walk rejects redirects and unsafe owners.
	// A root-owned sticky temporary ancestor is allowed; the newly created
	// final directory is still exact owner-only 0700, never an adopted path.
	fd, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return ErrInitialListener
	}
	defer func() { _ = unix.Close(fd) }()
	for _, part := range strings.Split(strings.TrimPrefix(record.Directory, "/"), "/") {
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return ErrInitialListener
		}
		var stat unix.Stat_t
		if unix.Fstat(next, &stat) != nil || (stat.Uid != 0 && stat.Uid != uint32(os.Getuid())) ||
			(stat.Mode&0o022 != 0 && !(stat.Uid == 0 && stat.Mode&unix.S_ISVTX != 0)) {
			_ = unix.Close(next)
			return ErrInitialListener
		}
		_ = unix.Close(fd)
		fd = next
	}
	var dir, sock unix.Stat_t
	if unix.Fstat(fd, &dir) != nil || dir.Uid != uint32(os.Getuid()) || dir.Mode&0o7777 != 0o700 || statSocketID(dir) != record.DirectoryID ||
		unix.Fstatat(fd, "fd", &sock, unix.AT_SYMLINK_NOFOLLOW) != nil || sock.Mode&unix.S_IFMT != unix.S_IFSOCK ||
		sock.Uid != uint32(os.Getuid()) || sock.Mode&0o7777 != 0o600 || sock.Nlink != 1 || statSocketID(sock) != record.SocketID {
		return ErrInitialListener
	}
	return nil
}

func (socket *initialSocket) Serve(ctx context.Context) error {
	socket.mu.Lock()
	if socket.started || socket.socket == nil || ctx == nil || ctx.Err() != nil {
		socket.mu.Unlock()
		return ErrInitialListener
	}
	socket.started = true
	listener := socket.socket
	socket.mu.Unlock()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	deadline := socket.record.ExpiresAt
	if value, ok := ctx.Deadline(); ok && value.Before(deadline) {
		deadline = value
	}
	if listener.SetDeadline(deadline) != nil || validateInitialSocket(socket.record) != nil {
		return ErrInitialListener
	}
	connection, err := listener.AcceptUnix()
	if err != nil {
		return ErrInitialListener
	}
	defer connection.Close()
	stopConnection := context.AfterFunc(ctx, func() { _ = connection.Close() })
	defer stopConnection()
	if connection.SetDeadline(deadline) != nil {
		return ErrInitialListener
	}
	var request [64]byte
	if _, err := io.ReadFull(connection, request[:]); err != nil || string(request[:]) != socket.record.RuntimeSHA256 || validateInitialSocket(socket.record) != nil {
		return ErrInitialListener
	}
	socket.mu.Lock()
	if socket.file == nil {
		socket.mu.Unlock()
		return ErrInitialListener
	}
	n, oob, err := connection.WriteMsgUnix([]byte{'L'}, unix.UnixRights(int(socket.file.Fd())), nil)
	socket.mu.Unlock()
	if err != nil || n != 1 || oob != len(unix.UnixRights(0)) {
		return ErrInitialListener
	}
	var reply [1]byte
	if _, err := io.ReadFull(connection, reply[:]); err != nil || reply[0] != 'A' {
		return ErrInitialListener // Lost ACK is unknown, never descriptor replay.
	}
	return nil
}

func (socket *initialSocket) Close() error {
	socket.once.Do(func() {
		socket.mu.Lock()
		listener, file := socket.socket, socket.file
		socket.socket, socket.file = nil, nil
		socket.mu.Unlock()
		if listener != nil {
			_ = listener.Close()
		}
		if file != nil {
			_ = file.Close()
		}
		if socket.lease.Close() != nil {
			socket.closeErr = ErrInitialListener
		}
		if validateInitialSocket(socket.record) != nil || os.Remove(filepath.Join(socket.record.Directory, "fd")) != nil || os.Remove(socket.record.Directory) != nil {
			socket.closeErr = ErrInitialListener // Unknown/substituted resources stay.
		}
	})
	return socket.closeErr
}

func receiveInitialListenerNative(ctx context.Context, record InitialListenerRecord) (net.Listener, func(bool) error, error) {
	if validateInitialSocket(record) != nil {
		return nil, nil, ErrInitialListener
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var dialer net.Dialer
	connection, err := dialer.DialContext(ctx, "unix", filepath.Join(record.Directory, "fd"))
	if err != nil {
		return nil, nil, ErrInitialListener
	}
	unixConnection, ok := connection.(*net.UnixConn)
	if !ok {
		_ = connection.Close()
		return nil, nil, ErrInitialListener
	}
	failed := true
	stopConnection := context.AfterFunc(ctx, func() { _ = unixConnection.Close() })
	defer stopConnection()
	defer func() {
		if failed {
			_ = unixConnection.Close()
		}
	}()
	deadline, _ := ctx.Deadline()
	if unixConnection.SetDeadline(deadline) != nil || validateInitialSocket(record) != nil {
		return nil, nil, ErrInitialListener
	}
	if n, err := io.WriteString(unixConnection, record.RuntimeSHA256); err != nil || n != 64 {
		return nil, nil, ErrInitialListener
	}
	var payload [2]byte
	control := make([]byte, unix.CmsgSpace(16*4))
	n, size, flags, _, err := unixConnection.ReadMsgUnix(payload[:], control)
	listener, parseErr := decodeInitialListenerRights(payload[:n], control[:size], flags, record.Endpoint)
	if err != nil || parseErr != nil {
		if listener != nil {
			_ = listener.Close()
		}
		return nil, nil, ErrInitialListener
	}
	var once sync.Once
	acknowledge := func(accepted bool) error {
		var err error
		once.Do(func() {
			if accepted {
				_, err = unixConnection.Write([]byte{'A'})
			}
			_ = unixConnection.Close()
		})
		if err != nil {
			return ErrInitialListener
		}
		return nil
	}
	failed = false
	return listener, acknowledge, nil
}

func decodeInitialListenerRights(payload, control []byte, flags int, endpoint EndpointCandidate) (net.Listener, error) {
	messages, err := unix.ParseSocketControlMessage(control)
	var descriptors []int
	valid := err == nil
	for _, message := range messages {
		fds, err := unix.ParseUnixRights(&message)
		if err != nil {
			valid = false
		} else {
			descriptors = append(descriptors, fds...)
		}
	}
	defer func() {
		for _, fd := range descriptors {
			_ = unix.Close(fd)
		}
	}()
	if !valid || flags&(unix.MSG_CTRUNC|unix.MSG_TRUNC) != 0 || len(messages) != 1 || len(descriptors) != 1 || string(payload) != "L" || endpoint.Validate() != nil {
		return nil, ErrInitialListener
	}
	unix.CloseOnExec(descriptors[0])
	file := os.NewFile(uintptr(descriptors[0]), "setup-retained-listener")
	descriptors = nil // os.File now owns it; never close underneath its finalizer.
	defer file.Close()
	// FileListener duplicates the descriptor; the os.File owns the original.
	listener, err := net.FileListener(file)
	if err != nil {
		return nil, ErrInitialListener
	}
	if listener.Addr() == nil || listener.Addr().Network() != "tcp" || listener.Addr().String() != endpoint.Listen {
		_ = listener.Close()
		return nil, ErrInitialListener
	}
	return listener, nil
}
