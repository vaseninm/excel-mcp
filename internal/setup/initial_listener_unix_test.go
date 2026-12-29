//go:build darwin || linux

package setup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func initialListenerSetupFixture(t *testing.T) (Platform, *PrivateState, Snapshot, *EndpointLease) {
	t.Helper()
	probe, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	candidate := EndpointCandidate{Listen: probe.Addr().String(), Origin: "https://" + probe.Addr().String()}
	_ = probe.Close()
	lease, err := ReserveFirstInstallEndpoint(context.Background(), candidate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	platform := statePlatform(t)
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	runtime := stateRuntime(platform)
	runtime.Listen, runtime.Origin = lease.Endpoint().Listen, lease.Endpoint().Origin
	snapshot, err := state.InitializeJournalled(runtime, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	return platform, state, snapshot, lease
}

func initialHandoffFixture(t *testing.T) (Platform, *PrivateState, Snapshot, *InitialListenerHandoff) {
	t.Helper()
	platform, state, snapshot, lease := initialListenerSetupFixture(t)
	handoff, err := PrepareInitialListenerHandoff(context.Background(), state, snapshot, lease, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = handoff.Close() })
	return platform, state, snapshot, handoff
}

func TestInitialListenerDurableOneShotTransferRetainsEndpointAndOrdinaryRestart(t *testing.T) {
	platform, state, snapshot, handoff := initialHandoffFixture(t)
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- handoff.Serve(ctx) }()
	listener, err := ReceiveInitialListener(ctx, platform, nil, snapshot.Runtime)
	if err != nil || listener == nil || listener.Addr().String() != snapshot.Runtime.Listen {
		t.Fatal("handoff failed", err)
	}
	defer listener.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := handoff.Close(); err != nil {
		t.Fatal("owned temporary cleanup", err)
	}
	if conflicting, err := net.Listen("tcp4", snapshot.Runtime.Listen); err == nil {
		_ = conflicting.Close()
		t.Fatal("transfer released TCP port")
	}
	connection, err := net.DialTimeout("tcp4", snapshot.Runtime.Listen, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = connection.Close()
	accepted, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	_ = accepted.Close()
	if second, err := ReceiveInitialListener(ctx, platform, nil, snapshot.Runtime); err != nil || second != nil {
		t.Fatal("descriptor was replayed", err)
	}
	if handoff.Serve(ctx) == nil {
		t.Fatal("second server dispatch allowed")
	}
	reopened, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	record, _, err := readInitialListener(reopened)
	if err != nil || record.Phase != EffectCommitted || record.ConsumerPID != os.Getpid() {
		t.Fatal("consume was not durable", err)
	}
	current, err := reopened.Load()
	if err != nil || current.Runtime != snapshot.Runtime || current.RuntimeFile != snapshot.RuntimeFile {
		t.Fatal("immutable runtime changed", err)
	}
}

func TestInitialListenerInterruptedAndExpiredIntentsNeverFallBackOrReplay(t *testing.T) {
	for _, failure := range []string{"parent-closed", "expired", "unknown-field", "wrong-origin", "changed-runtime-hash"} {
		t.Run(failure, func(t *testing.T) {
			platform, state, snapshot, handoff := initialHandoffFixture(t)
			record, stamp, err := readInitialListener(state)
			if err != nil {
				t.Fatal(err)
			}
			switch failure {
			case "parent-closed":
				if err := handoff.Close(); err != nil {
					t.Fatal(err)
				}
			case "expired":
				record.CreatedAt = time.Now().UTC().Add(-time.Minute)
				record.ExpiresAt = record.CreatedAt.Add(MaxInitialListenerLifetime)
			case "wrong-origin":
				record.Endpoint = EndpointCandidate{Listen: "127.0.0.1:41027", Origin: "https://127.0.0.1:41027"}
			case "changed-runtime-hash":
				record.RuntimeSHA256 = contentDigest([]byte("unknown"))
			}
			raw, _ := json.Marshal(record)
			if failure == "unknown-field" {
				raw = append(raw[:len(raw)-1], []byte(`,"credential":"do-not-echo"}`)...)
			}
			if state.directory.Publish(initialListenerFile, raw, &stamp) != nil {
				t.Fatal("fixture publication")
			}
			_ = state.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if listener, err := ReceiveInitialListener(ctx, platform, nil, snapshot.Runtime); err == nil || listener != nil {
				t.Fatal("unsafe fallback/transfer")
			}
		})
	}
}

func TestInitialListenerRefusesDuplicateReceiptAndPreservesPrivateState(t *testing.T) {
	_, state, snapshot, handoff := initialHandoffFixture(t)
	if _, err := PrepareInitialListenerHandoff(context.Background(), state, snapshot, handoff.native.(*initialSocket).lease, time.Now().UTC()); !errors.Is(err, ErrInitialListener) {
		t.Fatal("second receipt published", err)
	}
	_ = handoff.Close()
	before, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	if before.Runtime != snapshot.Runtime || before.RuntimeFile != snapshot.RuntimeFile || before.InstallationFile != snapshot.InstallationFile {
		t.Fatal("handoff rewrote private runtime")
	}
}

func TestInitialListenerFirstStartAuthorityRejectsActivityAndHistoricalEffects(t *testing.T) {
	for _, activity := range []string{"sessions", "operations", "file-effect", "service-start", "unfinished-directory", "manifest-resource", "invitation"} {
		t.Run(activity, func(t *testing.T) {
			platform, state, snapshot, lease := initialListenerSetupFixture(t)
			now := time.Now().UTC()
			switch activity {
			case "sessions", "operations":
				if err := os.Mkdir(filepath.Join(snapshot.Runtime.StateDir, activity), 0o700); err != nil {
					t.Fatal(err)
				}
			case "file-effect", "service-start", "unfinished-directory":
				journal := FileEffectJournal{Version: ModelVersion, InstallationID: snapshot.Runtime.InstallationID, Generation: 1, Sequence: 1, UpdatedAt: now, Effects: []FileEffect{}}
				if activity == "file-effect" {
					effect := testFileEffect()
					effect.Path, effect.CreatedAt, effect.UpdatedAt = filepath.Join(platform.HomeDir, ".codex/config.toml"), now, now
					journal.Effects = []FileEffect{effect}
				} else {
					action := ServiceStart
					if activity == "unfinished-directory" {
						action = ServiceDirectory
					}
					effect := testServiceEffect(action)
					effect.Agent, _ = ManagedLaunchAgent(snapshot.Runtime, platform)
					raw, _ := json.Marshal(snapshot.Runtime)
					effect.RuntimeSHA256, effect.Origin = contentDigest(raw), snapshot.Runtime.Origin
					effect.CreatedAt, effect.UpdatedAt = now, now
					if action == ServiceStart {
						plist, _ := LaunchAgentPlist(effect.Agent)
						effect.BeforeFile.SHA256 = contentDigest(plist)
					}
					journal.Services = []ServiceEffect{effect}
				}
				store, err := NewPrivateFileEffectJournal(state)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := store.Publish(nil, journal); err != nil {
					t.Fatal("history fixture", err)
				}
			case "manifest-resource":
				runtime, installation := snapshot.Runtime, snapshot.Installation
				runtime.Generation++
				installation.Generation, installation.UpdatedAt = runtime.Generation, now
				raw, _ := json.Marshal(runtime)
				installation.RuntimeSHA256 = contentDigest(raw)
				target, _ := ManagedManifest(runtime, platform)
				installation.Resources = []OwnedResource{{Kind: ResourceManifest, Stamp: ResourceStamp{Path: target.Path, Identity: "fixture:manifest", SHA256: contentDigest(nil)}}}
				var err error
				snapshot, err = state.PublishJournalled(snapshot, runtime, installation, now)
				if err != nil {
					t.Fatal(err)
				}
			case "invitation":
				_ = state.Close()
				for _, name := range []string{"auth", "recovery"} {
					if err := os.Mkdir(filepath.Join(snapshot.Runtime.StateDir, name), 0o700); err != nil {
						t.Fatal(err)
					}
					writeFixture(t, filepath.Join(snapshot.Runtime.StateDir, name, "fixture-key"), []byte("retained fixture"))
				}
				store := PrivateEnrollmentStore{Platform: platform, Expected: snapshot.Runtime}
				registry, err := NewEnrollmentRegistry(store, snapshot.Runtime, func() time.Time { return now }, bytes.NewReader(bytes.Repeat([]byte{7}, 64)))
				if err != nil || registry.Initialize(context.Background()) != nil {
					t.Fatal("enrollment fixture", err)
				}
				if _, err := registry.Issue(context.Background(), time.Minute); err != nil {
					t.Fatal(err)
				}
				state, err = OpenPrivateState(platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Close()
			}
			if handoff, err := PrepareInitialListenerHandoff(context.Background(), state, snapshot, lease, now); !errors.Is(err, ErrInitialListener) || handoff != nil {
				t.Fatal("ordinary activity acquired first-start authority", err)
			}
			if _, _, err := readInitialListener(state); !errors.Is(err, ErrStateMissing) {
				t.Fatal("rejected request published receipt", err)
			}
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, snapshot) {
				t.Fatal("rejection changed private state", err)
			}
		})
	}
}

func TestInitialListenerSubprocessHelper(t *testing.T) {
	if os.Getenv("EXCEL_MCP_INITIAL_LISTENER_FIXTURE") != "child" {
		return
	}
	var fixture struct {
		Platform Platform
		Runtime  RuntimeConfig
	}
	if json.NewDecoder(io.LimitReader(os.Stdin, MaxDocumentBytes)).Decode(&fixture) != nil {
		t.Fatal("invalid child fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	listener, err := ReceiveInitialListener(ctx, fixture.Platform, nil, fixture.Runtime)
	if err != nil || listener == nil {
		t.Fatal("child descriptor receipt", err)
	}
	defer listener.Close()
	_ = listener.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Println("READY")
	connection, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(time.Second))
	var probe [2]byte
	if _, err := io.ReadFull(connection, probe[:]); err != nil || string(probe[:]) != "OK" {
		t.Fatal("child probe")
	}
	_, _ = connection.Write(probe[:])
}

func TestInitialListenerTransfersAcrossProcessAndParentClosePreservesBind(t *testing.T) {
	for _, differentTemp := range []bool{false, true} {
		t.Run(map[bool]string{false: "inherited-temporary-root", true: "different-launchd-temporary-root"}[differentTemp], func(t *testing.T) {
			initialListenerCrossProcessFixture(t, differentTemp)
		})
	}
}

func initialListenerCrossProcessFixture(t *testing.T, differentTemp bool) {
	t.Helper()
	platform, state, snapshot, handoff := initialHandoffFixture(t)
	_ = state.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestInitialListenerSubprocessHelper$")
	child.Env = append(os.Environ(), "EXCEL_MCP_INITIAL_LISTENER_FIXTURE=child")
	if differentTemp {
		childTemporary := t.TempDir()
		child.Env = append(child.Env, "TMPDIR="+childTemporary)
		if childTemporary == filepath.Dir(handoff.native.Record().Directory) {
			t.Fatal("fixture did not vary temporary roots")
		}
	}
	raw, _ := json.Marshal(struct {
		Platform Platform
		Runtime  RuntimeConfig
	}{platform, snapshot.Runtime})
	child.Stdin = bytes.NewReader(raw)
	var stderr bytes.Buffer
	child.Stderr = &stderr
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- handoff.Serve(ctx) }()
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	pid := child.Process.Pid
	t.Cleanup(func() { _ = child.Process.Kill() })
	ready, err := bufio.NewReader(output).ReadString('\n')
	if err != nil || ready != "READY\n" {
		_ = child.Wait()
		t.Fatal("child not ready", err, stderr.String())
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := handoff.Close(); err != nil {
		t.Fatal(err)
	}
	connection, err := net.DialTimeout("tcp4", snapshot.Runtime.Listen, time.Second)
	if err != nil {
		t.Fatal("parent socket close lost child bind", err)
	}
	_ = connection.SetDeadline(time.Now().Add(2 * time.Second))
	_, _ = connection.Write([]byte("OK"))
	var response [2]byte
	_, err = io.ReadFull(connection, response[:])
	_ = connection.Close()
	if err != nil || string(response[:]) != "OK" {
		t.Fatal("retained child socket unusable", err)
	}
	if err := child.Wait(); err != nil {
		t.Fatal("child failed", err, stderr.String())
	}
	reopened, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	record, _, err := readInitialListener(reopened)
	if err != nil || record.ConsumerPID != pid || record.Phase != EffectCommitted {
		t.Fatal("receipt did not belong to child", err)
	}
}

func TestInitialListenerNativeCancellationAndSubstitutedSocketFailClosed(t *testing.T) {
	_, state, _, handoff := initialHandoffFixture(t)
	_ = state.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- handoff.Serve(ctx) }()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled native handoff succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("native cancellation was not bounded")
	}
	record := handoff.native.Record()
	name := filepath.Join(record.Directory, "fd")
	if err := os.Rename(name, name+"-owned"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte("unrelated fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := receiveInitialListenerNative(context.Background(), record); err == nil {
		t.Fatal("substituted socket used")
	}
	if err := handoff.Close(); err == nil {
		t.Fatal("unknown socket cleanup accepted")
	}
	if data, err := os.ReadFile(name); err != nil || string(data) != "unrelated fixture" {
		t.Fatal("unrelated target removed")
	}
	// Restore only fixture paths so test-owned temporary material is recoverable.
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(name+"-owned", name); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(record.Directory); err != nil {
		t.Fatal(err)
	}
}

func TestInitialListenerRightsRejectExtraTruncatedAndWrongAddressDescriptors(t *testing.T) {
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	file, err := listener.File()
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	endpoint := EndpointCandidate{Listen: listener.Addr().String(), Origin: "https://" + listener.Addr().String()}
	for _, failure := range []string{"extra", "truncated", "marker", "wrong-address"} {
		t.Run(failure, func(t *testing.T) {
			fd, err := unix.Dup(int(file.Fd()))
			if err != nil {
				t.Fatal(err)
			}
			fds := []int{fd}
			if failure == "extra" {
				other, err := unix.Dup(int(file.Fd()))
				if err != nil {
					t.Fatal(err)
				}
				fds = append(fds, other)
			}
			flags, payload, target := 0, []byte("L"), endpoint
			if failure == "truncated" {
				flags = unix.MSG_CTRUNC
			}
			if failure == "marker" {
				payload = []byte("not-L")
			}
			if failure == "wrong-address" {
				target = EndpointCandidate{Listen: "127.0.0.1:41027", Origin: "https://127.0.0.1:41027"}
			}
			if result, err := decodeInitialListenerRights(payload, unix.UnixRights(fds...), flags, target); err == nil || result != nil {
				t.Fatal("invalid descriptor accepted")
			}
			for _, descriptor := range fds {
				if _, err := unix.FcntlInt(uintptr(descriptor), unix.F_GETFD, 0); !errors.Is(err, unix.EBADF) {
					t.Fatal("rejected descriptor leaked")
				}
			}
		})
	}
}
