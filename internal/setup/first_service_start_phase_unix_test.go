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
	"net/http"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

func firstServiceStartFixture(t *testing.T) (*ApprovedFirstSSLTrust, *EndpointLease, map[string][]byte) {
	return firstServiceStartDiscoveryFixture(t, nil)
}

func firstServiceStartDiscoveryFixture(t *testing.T, configure func(*DiscoveryEnvironment, *DiscoveryRequest, *discoveryCatalog)) (*ApprovedFirstSSLTrust, *EndpointLease, map[string][]byte) {
	t.Helper()
	// Native handoff and HTTPS use real monotonic deadlines/certificate time.
	// Derive this fixture's approval/TLS with a real UTC clock as well.
	environment, request, catalog := discoveryFixture(t)
	trace := newFirstFixtureTrace(t, environment.Platform)
	environment.StateBackend = firstDiagnosticBackend{StateBackend: LocalStateBackend{}, trace: trace}
	environment.Clock = func() time.Time { return time.Now().UTC() }
	for _, anchor := range []string{environment.Platform.HomeDir, environment.Platform.ConfigDir} {
		for anchor != "/" {
			catalog.files[anchor] = anchor
			anchor = path.Dir(anchor)
		}
	}
	if configure != nil {
		configure(&environment, &request, catalog)
	}
	preview, err := PreviewSetup(context.Background(), environment, request, &endpointBinderFixture{steps: []endpointBindStep{{listener: &endpointListenerFixture{address: PreferredManagedListen}}}})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := ReserveFirstInstallEndpoint(context.Background(), EndpointCandidate{Listen: PreferredManagedListen, Origin: "https://" + PreferredManagedListen})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	preview, err = RebindUnpublishedPreview(preview, lease, environment.Clock())
	if err != nil {
		t.Fatal(err)
	}
	parent, err := ApproveSetupPreview(preview, environment.Platform, environment.Clock())
	if err != nil {
		t.Fatal(err)
	}
	environment.Random = nil
	prepared, err := PrepareApprovedFirstInstallation(context.Background(), environment, parent, lease)
	if err != nil {
		t.Fatal(err)
	}
	choice := FirstSSLTrustChoice{Version: ModelVersion, Fingerprint: prepared.TrustTarget.Fingerprint, ApproveSSL: true, NoConcurrentTrustEdits: true}
	approval, err := ApprovePreparedFirstSSLTrust(context.Background(), environment, parent, prepared, choice)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyApprovedFirstSSLTrust(context.Background(), approval, lease, firstTrustFixtureBoundary(&macTrustFixture{})); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path.Join(environment.Platform.HomeDir, "Library"), 0o700); err != nil && !(configure != nil && os.IsExist(err)) {
		t.Fatal(err)
	}
	if _, err := PrepareApprovedFirstLaunchAgentFiles(context.Background(), approval, lease); err != nil {
		t.Fatal(err)
	}
	return approval, lease, firstPreparationProtectedFiles(t, prepared.Snapshot)
}

type firstStartLaunchdFixture struct {
	status     ServiceObservation
	bootstraps int
	inspectErr error
	start      func(context.Context) (int, error)
}

func (fake *firstStartLaunchdFixture) Inspect(context.Context, LaunchAgent) (ServiceObservation, error) {
	return fake.status, fake.inspectErr
}
func (fake *firstStartLaunchdFixture) Bootstrap(ctx context.Context, _ LaunchAgent) error {
	fake.bootstraps++
	pid, err := fake.start(ctx)
	if pid > 0 {
		fake.status = ServiceObservation{Loaded: true, ProcessID: pid}
	}
	return err
}

func firstStartFixtureBoundary(approval *ApprovedFirstSSLTrust, launchd *firstStartLaunchdFixture, native *macTrustFixture) firstServiceStartBoundary {
	if native == nil {
		native = &macTrustFixture{current: macTrustedObservation(approval.state.prepared.TrustTarget)}
	}
	trace := firstDiagnosticTrace(approval)
	return firstServiceStartBoundary{
		launchd:    func(Platform, Snapshot) (LaunchdAdapter, error) { return launchd, nil },
		trust:      firstTrustFixtureBoundary(native).adapter,
		checkpoint: trace.checkpoint,
		verifier: func(platform Platform, backend StateBackend) RelayIdentityVerifier {
			return firstDiagnosticVerifier{RelayIdentityVerifier: LocalRelayIdentityVerifier{Platform: platform, Backend: backend}, trace: trace}
		},
	}
}

func firstStartFixtureHandler(platform Platform, config RuntimeConfig, requests *atomic.Int32, traces ...*firstFixtureTrace) http.Handler {
	var trace *firstFixtureTrace
	if len(traces) != 0 {
		trace = traces[0]
	}
	return http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != relay.InstallationStatusPath || request.URL.RawQuery != "" {
			out.WriteHeader(http.StatusNotFound)
			return
		}
		owner, err := auth.OpenExistingPairing(auth.PairingConfig{Directory: path.Join(config.StateDir, "auth")})
		if err != nil || !owner.ValidateBearer(request.Context(), strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")) {
			out.WriteHeader(http.StatusUnauthorized)
			return
		}
		requests.Add(1)
		managed, err := LoadManagedRuntime(path.Join(config.StateDir, runtimeFile), platform, nil, RuntimeMCP)
		if err != nil {
			trace.fault("http-status-runtime", err)
			out.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(out).Encode(relay.InstallationStatus{Version: protocol.CurrentVersion, InstallationID: managed.Config.InstallationID,
			Generation: managed.Config.Generation, Origin: managed.Config.Origin, ProcessID: os.Getpid()})
	})
}

func firstStartLocalRelay(t *testing.T, approval *ApprovedFirstSSLTrust, requests *atomic.Int32) func(context.Context) (int, error) {
	return firstStartLocalRelayConfig(t, approval.state.environment.Platform, func() RuntimeConfig {
		return approval.state.serviceFiles.Snapshot.Runtime
	}, requests, firstDiagnosticTrace(approval))
}

func firstStartLocalRelayConfig(t *testing.T, platform Platform, configSource func() RuntimeConfig, requests *atomic.Int32, traces ...*firstFixtureTrace) func(context.Context) (int, error) {
	t.Helper()
	return func(ctx context.Context) (int, error) {
		config := configSource()
		listener, err := ReceiveInitialListener(ctx, platform, nil, config)
		if err != nil || listener == nil {
			return 0, ErrInitialListener
		}
		server := &http.Server{Handler: firstStartFixtureHandler(platform, config, requests, traces...), ReadHeaderTimeout: time.Second}
		done := make(chan error, 1)
		go func() { done <- server.ServeTLS(listener, config.TLS.Certificate, config.TLS.PrivateKey) }()
		t.Cleanup(func() {
			_ = server.Close()
			if err := <-done; !errors.Is(err, http.ErrServerClosed) {
				t.Error("isolated TLS fixture did not close", err)
			}
		})
		return os.Getpid(), nil
	}
}

func firstStartJournalFixture(t *testing.T, approval *ApprovedFirstSSLTrust) (FileEffectJournalSnapshot, InitialListenerRecord, error) {
	t.Helper()
	state, err := OpenPrivateState(approval.state.environment.Platform, nil, false)
	if err != nil {
		t.Fatal("workflow leaked its installation lock", err)
	}
	defer state.Close()
	journal, _ := NewPrivateFileEffectJournal(state)
	loaded, err := journal.Load()
	if err != nil {
		t.Fatal(err)
	}
	record, _, recordErr := readInitialListener(state)
	return loaded, record, recordErr
}

func TestFirstLaunchAgentStartUsesRetainedFDExactTrustAndOwnerTLSWithoutRekey(t *testing.T) {
	approval, lease, protected := firstServiceStartFixture(t)
	var requests atomic.Int32
	launchd := &firstStartLaunchdFixture{start: firstStartLocalRelay(t, approval, &requests)}
	boundary := firstStartFixtureBoundary(approval, launchd, nil)
	result, err := startApprovedFirstLaunchAgent(context.Background(), approval, lease, boundary)
	if err != nil || !result.HandoffPrepared || result.HandoffPending || !result.ListenerConsumed || result.ConsumerPID != os.Getpid() || !result.StartCommitted || result.ServicePending || !result.ServiceReady || launchd.bootstraps != 1 || requests.Load() == 0 {
		t.Fatal("first service did not verify independent native/TLS proofs", err, result)
	}
	if approval.state.serviceStart == nil || !reflect.DeepEqual(*approval.state.serviceStart, result) || result.Snapshot.Runtime != approval.state.serviceFiles.Snapshot.Runtime {
		t.Fatal("startup changed runtime or lost native continuation")
	}
	journal, record, err := firstStartJournalFixture(t, approval)
	if err != nil || record.ConsumerPID != result.ConsumerPID || record.Phase != EffectCommitted || len(journal.Journal.Services) != 3 || journal.Journal.Services[2].Action != ServiceStart || journal.Journal.Services[2].Phase != EffectCommitted {
		t.Fatal("start/consume proofs not durable", err)
	}
	if listener, err := net.Listen("tcp4", result.Snapshot.Runtime.Listen); err == nil {
		_ = listener.Close()
		t.Fatal("handoff cleanup released the consumer's listener")
	}
	copy := *approval
	if _, err := startApprovedFirstLaunchAgent(context.Background(), &copy, lease, boundary); err == nil || launchd.bootstraps != 1 {
		t.Fatal("copied native continuation replayed service startup")
	}
	checkPairProtected(t, protected)
}

func TestFirstLaunchAgentStartPreflightRejectsUnpreparedChangedAndForeignService(t *testing.T) {
	for _, mode := range []string{"zero", "not-prepared", "expired", "cancelled", "foreign-plist", "missing-owner", "missing-recovery", "changed-leaf", "trust-revoked", "changed-trust-identity", "loaded-pid-zero", "loaded-foreign-pid", "inspect-failure", "entropy-failure"} {
		t.Run(mode, func(t *testing.T) {
			approval, lease, protected := firstServiceStartFixture(t)
			original := approval
			var requests atomic.Int32
			launchd := &firstStartLaunchdFixture{start: firstStartLocalRelay(t, approval, &requests)}
			native := &macTrustFixture{current: macTrustedObservation(approval.state.prepared.TrustTarget)}
			boundary := firstStartFixtureBoundary(approval, launchd, native)
			ctx := context.Background()
			switch mode {
			case "zero":
				approval = &ApprovedFirstSSLTrust{}
			case "not-prepared":
				approval.state.serviceFiles = nil
			case "expired":
				approval.state.environment.Clock = func() time.Time { return approval.state.parent.preview.Plan.ExpiresAt }
			case "cancelled":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "foreign-plist":
				agent, _ := ManagedLaunchAgent(approval.state.serviceFiles.Snapshot.Runtime, approval.state.environment.Platform)
				writeFixture(t, agent.Path, []byte("foreign fixture"))
			case "missing-owner":
				name := path.Join(approval.state.prepared.Snapshot.Runtime.StateDir, "auth/pairing.json")
				if err := os.Rename(name, name+".retained"); err != nil {
					t.Fatal(err)
				}
				delete(protected, name)
			case "missing-recovery":
				name := path.Join(approval.state.prepared.Snapshot.Runtime.StateDir, "recovery/signing-keyring.json")
				if err := os.Rename(name, name+".retained"); err != nil {
					t.Fatal(err)
				}
				delete(protected, name)
			case "changed-leaf":
				name := approval.state.prepared.Snapshot.Runtime.TLS.Certificate
				writeFixture(t, name, []byte("corrupt isolated leaf"))
				delete(protected, name)
			case "trust-revoked":
				native.current.SystemSSLVerified = false
			case "changed-trust-identity":
				native.current.Proof.RecordIdentity = "different:native-record"
			case "loaded-pid-zero":
				launchd.status = ServiceObservation{Loaded: true}
			case "loaded-foreign-pid":
				launchd.status = ServiceObservation{Loaded: true, ProcessID: 777}
			case "inspect-failure":
				launchd.inspectErr = errors.New("DO-NOT-ECHO")
			case "entropy-failure":
				approval.state.environment.Random = bytes.NewReader(nil)
			}
			result, err := startApprovedFirstLaunchAgent(ctx, approval, lease, boundary)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || result.ServiceReady || launchd.bootstraps != 0 {
				t.Fatal("unsafe startup dispatched or leaked native error", err)
			}
			journal, _, recordErr := firstStartJournalFixture(t, original)
			if !errors.Is(recordErr, ErrStateMissing) || len(journal.Journal.Services) != 2 {
				t.Fatal("rejected preflight wrote a start/handoff intent", recordErr)
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstLaunchAgentStartBeforeBootstrapRechecksConsentTrustAndKeys(t *testing.T) {
	for _, mode := range []string{"expired", "cancelled", "trust-revoked", "owner-changed"} {
		t.Run(mode, func(t *testing.T) {
			approval, lease, protected := firstServiceStartFixture(t)
			originalClock := approval.state.environment.Clock
			var expired bool
			approval.state.environment.Clock = func() time.Time {
				if expired {
					return approval.state.parent.preview.Plan.ExpiresAt
				}
				return originalClock()
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var requests atomic.Int32
			launchd := &firstStartLaunchdFixture{start: firstStartLocalRelay(t, approval, &requests)}
			native := &macTrustFixture{current: macTrustedObservation(approval.state.prepared.TrustTarget)}
			boundary := firstStartFixtureBoundary(approval, launchd, native)
			boundary.checkpoint = func(stage string) error {
				if stage == "before-bootstrap" {
					switch mode {
					case "expired":
						expired = true
					case "cancelled":
						cancel()
					case "trust-revoked":
						native.current.SystemSSLVerified = false
					case "owner-changed":
						name := path.Join(approval.state.prepared.Snapshot.Runtime.StateDir, "auth/pairing.json")
						writeFixture(t, name, []byte("corrupt isolated owner"))
						delete(protected, name)
					}
				}
				return nil
			}
			if _, err := startApprovedFirstLaunchAgent(ctx, approval, lease, boundary); err == nil || launchd.bootstraps != 0 {
				t.Fatal("changed native dispatch boundary started service", err)
			}
			journal, record, err := firstStartJournalFixture(t, approval)
			if err != nil || record.Phase != EffectIntent || len(journal.Journal.Services) != 3 || journal.Journal.Services[2].Phase != EffectIntent || approval.state.serviceStart != nil {
				t.Fatal("interrupted intent was lost/automatically replayed", err)
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstLaunchAgentStartLostBootstrapReplyKeepsConsumedListenerAndPendingService(t *testing.T) {
	approval, lease, protected := firstServiceStartFixture(t)
	var requests atomic.Int32
	start := firstStartLocalRelay(t, approval, &requests)
	launchd := &firstStartLaunchdFixture{start: func(ctx context.Context) (int, error) {
		pid, err := start(ctx)
		if err != nil {
			return pid, err
		}
		return pid, errors.New("DO-NOT-ECHO lost bootstrap reply")
	}}
	boundary := firstStartFixtureBoundary(approval, launchd, nil)
	result, err := startApprovedFirstLaunchAgent(context.Background(), approval, lease, boundary)
	if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || !result.ListenerConsumed || result.ConsumerPID != os.Getpid() || result.HandoffPending || result.StartCommitted || !result.ServicePending || result.ServiceReady || approval.state.serviceStart != nil {
		t.Fatal("lost dispatch reply invented readiness or hid known consume", err)
	}
	// Explicit read-only owner/TLS observation still works; the workflow did
	// not kill the already-running consumer or revoke/regenerate its keys.
	identity, err := (LocalRelayIdentityVerifier{Platform: approval.state.environment.Platform}).Verify(context.Background(), result.Snapshot.Runtime)
	if err != nil || identity.ProcessID != os.Getpid() {
		t.Fatal("partial startup stopped the relay", err)
	}
	if _, err := startApprovedFirstLaunchAgent(context.Background(), approval, lease, boundary); err == nil || launchd.bootstraps != 1 {
		t.Fatal("lost bootstrap reply was replayed")
	}
	checkPairProtected(t, protected)
}

func TestFirstLaunchAgentStartRefusesPIDNotOwnedByDurableConsumer(t *testing.T) {
	approval, lease, protected := firstServiceStartFixture(t)
	var requests atomic.Int32
	start := firstStartLocalRelay(t, approval, &requests)
	wrongPID := os.Getpid() + 1
	launchd := &firstStartLaunchdFixture{start: func(ctx context.Context) (int, error) {
		_, err := start(ctx)
		return wrongPID, err
	}}
	boundary := firstStartFixtureBoundary(approval, launchd, nil)
	boundary.verifier = func(Platform, StateBackend) RelayIdentityVerifier {
		config := approval.state.serviceFiles.Snapshot.Runtime
		return &fakeServiceIdentity{value: RelayIdentity{InstallationID: config.InstallationID, Generation: config.Generation, Origin: config.Origin, ProcessID: wrongPID}}
	}
	result, err := startApprovedFirstLaunchAgent(context.Background(), approval, lease, boundary)
	if err == nil || !result.ListenerConsumed || result.ConsumerPID != os.Getpid() || result.ConsumerPID == wrongPID || approval.state.serviceStart != nil {
		t.Fatal("label/TLS PID bypassed durable consumer identity", err)
	}
	checkPairProtected(t, protected)
}

func TestFirstLaunchAgentStartInterruptedStagesNeverReplayOrStopService(t *testing.T) {
	for _, stage := range []string{"before-service-start", "before-handoff", "handoff-prepared", "before-bootstrap", "service-committed", "listener-verified"} {
		t.Run(stage, func(t *testing.T) {
			approval, lease, protected := firstServiceStartFixture(t)
			var requests atomic.Int32
			launchd := &firstStartLaunchdFixture{start: firstStartLocalRelay(t, approval, &requests)}
			boundary := firstStartFixtureBoundary(approval, launchd, nil)
			boundary.checkpoint = func(actual string) error {
				if actual == stage {
					return errors.New("DO-NOT-ECHO")
				}
				return nil
			}
			result, err := startApprovedFirstLaunchAgent(context.Background(), approval, lease, boundary)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || approval.state.serviceStart != nil {
				t.Fatal("interrupted setup reported a completed continuation", err)
			}
			wantStarted := stage == "service-committed" || stage == "listener-verified"
			if (launchd.bootstraps != 0) != wantStarted || result.StartCommitted != wantStarted || result.ServiceReady != wantStarted {
				t.Fatal("durable partial startup lost/invented", stage, result)
			}
			journal, record, recordErr := firstStartJournalFixture(t, approval)
			if wantStarted && (recordErr != nil || record.Phase != EffectCommitted || journal.Journal.Services[len(journal.Journal.Services)-1].Phase != EffectCommitted) {
				t.Fatal("verified service was stopped or receipt removed")
			}
			if _, err := startApprovedFirstLaunchAgent(context.Background(), approval, lease, boundary); err == nil || (launchd.bootstraps != 0) != wantStarted {
				t.Fatal("interrupted startup replayed")
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstLaunchAgentStartSubprocessRelayHelper(t *testing.T) {
	if os.Getenv("EXCEL_MCP_FIRST_START_FIXTURE") != "child" {
		return
	}
	var fixture struct {
		Platform Platform
		Runtime  RuntimeConfig
	}
	if json.NewDecoder(io.LimitReader(os.Stdin, MaxDocumentBytes)).Decode(&fixture) != nil {
		t.Fatal("invalid child fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	listener, err := ReceiveInitialListener(ctx, fixture.Platform, nil, fixture.Runtime)
	if err != nil || listener == nil {
		t.Fatal("child retained descriptor unavailable", err)
	}
	var requests atomic.Int32
	server := &http.Server{Handler: firstStartFixtureHandler(fixture.Platform, fixture.Runtime, &requests), ReadHeaderTimeout: time.Second}
	done := make(chan error, 1)
	go func() {
		done <- server.ServeTLS(listener, fixture.Runtime.TLS.Certificate, fixture.Runtime.TLS.PrivateKey)
	}()
	fmt.Println("READY")
	// Parent owns this pipe; fixture EOF closes only this child TLS server.
	_, _ = io.Copy(io.Discard, io.LimitReader(os.Stdin, 1))
	_ = server.Close()
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		t.Fatal("child TLS server failed", err)
	}
}

func TestFirstLaunchAgentStartVerifiesSeparateConsumerProcessWithDifferentTemporaryRoot(t *testing.T) {
	approval, lease, protected := firstServiceStartFixture(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestFirstLaunchAgentStartSubprocessRelayHelper$")
	child.Env = append(os.Environ(), "EXCEL_MCP_FIRST_START_FIXTURE=child", "TMPDIR="+t.TempDir())
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	child.Stderr = &stderr
	launchd := &firstStartLaunchdFixture{start: func(context.Context) (int, error) {
		if err := child.Start(); err != nil {
			return 0, err
		}
		if err := json.NewEncoder(input).Encode(struct {
			Platform Platform
			Runtime  RuntimeConfig
		}{approval.state.environment.Platform, approval.state.serviceFiles.Snapshot.Runtime}); err != nil {
			return 0, err
		}
		line, err := bufio.NewReader(output).ReadString('\n')
		if err != nil || line != "READY\n" {
			return 0, ErrServiceUnavailable
		}
		return child.Process.Pid, nil
	}}
	result, err := startApprovedFirstLaunchAgent(ctx, approval, lease, firstStartFixtureBoundary(approval, launchd, nil))
	_ = input.Close()
	if child.Process == nil {
		t.Fatal("fixture child was not launched", err)
	}
	if waitErr := child.Wait(); waitErr != nil {
		t.Fatal("isolated child failed", waitErr, stderr.String())
	}
	if err != nil || !result.ServiceReady || !result.ListenerConsumed || result.ConsumerPID != child.Process.Pid || result.ConsumerPID == os.Getpid() || launchd.bootstraps != 1 {
		t.Fatal("separate process was not exactly verified", err)
	}
	checkPairProtected(t, protected)
}
