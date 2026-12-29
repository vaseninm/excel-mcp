//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func anchorServiceFixture(t *testing.T) (Platform, Snapshot, *anchorSSLHelperFixture, anchorServiceBoundary) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac scope, isolated fake helper only")
	}
	// Expire only the old fixture CA. Replacement HTTPS is verified at the
	// actual clock with the production verifier, never a historical TLS bypass.
	state, _, selection, preview, sha, helper, _, _ := anchorSelectionFixtureAt(t, time.Now().UTC().Add(-365*24*time.Hour-2*time.Minute), true)
	result, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, selection, anchorSelectionChoice(preview, sha))
	if err != nil {
		t.Fatal("selected-root fixture", err)
	}
	platform := state.platform
	run := selection.native.observer.run
	if state.Close() != nil {
		t.Fatal("selection lock leaked")
	}
	boundary := anchorServiceBoundary{run: run, launchd: &firstStartLaunchdFixture{}}
	return platform, result.Snapshot, helper, boundary
}

func beginAnchorServiceFixture(t *testing.T, platform Platform, boundary anchorServiceBoundary, clock func() time.Time) (*AnchorServiceSession, AnchorServicePreview, string) {
	t.Helper()
	before := maintenanceFixtureTree(t, platform.HomeDir)
	session, preview, sha, err := beginSelectedAnchorService(context.Background(), platform, clock, nil, boundary)
	if err != nil {
		t.Fatal("start preview", err)
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, before)
	t.Cleanup(func() { _ = session.Close() })
	return session, preview, sha
}

func anchorStartChoice(preview AnchorServicePreview, sha string) AnchorServiceChoice {
	return AnchorServiceChoice{Version: ModelVersion, Action: "start-service", PlanID: preview.PlanID, PreviewSHA256: sha, Fingerprint: preview.Fingerprint, ApproveStart: true}
}

func TestSelectedAnchorServiceTransfersRetainedFDAndVerifiesActualOwnerTLS(t *testing.T) {
	platform, selected, helper, boundary := anchorServiceFixture(t)
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	bundle, _, err := readTLSAnchorPublication(state)
	if err != nil {
		t.Fatal(err)
	}
	oldListener := InitialListenerRecord{Version: ModelVersion, InstallationID: selected.Runtime.InstallationID, RuntimeSHA256: bundle.Source.Installation.RuntimeSHA256,
		Endpoint: EndpointCandidate{Listen: selected.Runtime.Listen, Origin: selected.Runtime.Origin}, Directory: "/private/tmp/xmp-historical-fixture",
		DirectoryID: "native:old-directory", SocketID: "native:old-socket", Phase: EffectCommitted, ConsumerPID: 1,
		CreatedAt: bundle.Source.CreatedAt, ExpiresAt: bundle.Source.CreatedAt.Add(MaxInitialListenerLifetime)}
	raw, _ := json.Marshal(oldListener)
	if state.directory.Publish(initialListenerFile, raw, nil) != nil {
		t.Fatal("historical listener fixture")
	}
	for _, name := range []string{"sessions", "operations"} {
		if err := os.Mkdir(path.Join(selected.Runtime.StateDir, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_ = state.Close()
	var requests atomic.Int32
	launchd := boundary.launchd.(*firstStartLaunchdFixture)
	// The isolated relay uses the same managed dispatcher as CLI serve.
	launchd.start = anchorStartLocalRelay(t, platform, selected.Runtime, &requests)
	var points []string
	boundary.checkpoint = func(point string) error {
		points = append(points, point)
		if point != "anchor-start:before-reservation" {
			listener, err := net.Listen("tcp4", selected.Runtime.Listen)
			if err == nil {
				_ = listener.Close()
				t.Fatal("reservation released at", point)
			}
		}
		return nil
	}
	clock := func() time.Time { return time.Now().UTC() }
	session, preview, sha := beginAnchorServiceFixture(t, platform, boundary, clock)
	before := maintenanceFixtureTree(t, platform.HomeDir)
	choice := anchorStartChoice(preview, sha)
	preview.Origin, preview.Fingerprint = "https://foreign", strings.Repeat("f", 64)
	copy := *session
	result, err := StartApprovedSelectedAnchorService(context.Background(), session, choice)
	if err != nil || !result.StartCommitted || !result.ServiceReady || result.ServicePending || result.HandoffPending || !result.ListenerConsumed || launchd.bootstraps != 1 || requests.Load() < 1 {
		t.Fatal("controlled start", result, points, err)
	}
	if helper.writes != 0 || !reflect.DeepEqual(result.Snapshot, selected) {
		t.Fatal("changed trust/runtime instead of cold-starting")
	}
	if _, err := StartApprovedSelectedAnchorService(context.Background(), &copy, choice); err == nil || launchd.bootstraps != 1 {
		t.Fatal("copied capability replayed bootstrap")
	}
	if _, _, _, err := beginSelectedAnchorService(context.Background(), platform, clock, nil, boundary); err == nil {
		t.Fatal("new master reacquired completed first cold-start authority")
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	record, _, err := readAnchorListener(state)
	if err != nil || record.Listener.ConsumerPID != os.Getpid() || record.Listener.Phase != EffectCommitted || record.Preview.Scope != "selected-anchor-owned-service-cold-start-only" {
		t.Fatal("missing native consume proof", err)
	}
	old, _, err := readInitialListener(state)
	if err != nil || old != oldListener {
		t.Fatal("repair replaced first-install history", err)
	}
	store, _ := NewPrivateFileEffectJournal(state)
	journal, err := store.Load()
	if err != nil || len(journal.Journal.Services) != 1 || journal.Journal.Services[0].Phase != EffectCommitted || journal.Journal.Services[0].Generation != selected.Runtime.Generation {
		t.Fatal("start commit not bound to selected root", err)
	}
	_ = state.Close()
	if listener, err := ReceiveManagedListener(context.Background(), platform, nil, selected.Runtime); err != nil || listener != nil {
		t.Fatal("ordinary restart replayed FD", err)
	}
	after := maintenanceFixtureTree(t, platform.HomeDir)
	for name, file := range before {
		if name == path.Join(selected.Runtime.StateDir, "setup", journalFile) {
			continue
		}
		actual := after[name]
		if actual.info == nil || !os.SameFile(file.info, actual.info) || !bytes.Equal(file.data, actual.data) {
			t.Fatal("changed retained resource", name)
		}
	}
	// Same-root metadata updates and interrupted future leaf renewal must not
	// turn a consumed repair handoff into a pending initial bind or block exact
	// private-pair recovery merely because the new receipt exists.
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	nextRuntime, installation := selected.Runtime, selected.Installation
	nextRuntime.Generation++
	installation.Generation, installation.UpdatedAt = nextRuntime.Generation, clock()
	raw, _ = json.Marshal(nextRuntime)
	installation.RuntimeSHA256 = contentDigest(raw)
	next, err := state.PublishJournalled(selected, nextRuntime, installation, clock())
	if err != nil {
		t.Fatal("same-root generation", err)
	}
	_ = state.Close()
	if listener, err := ReceiveManagedListener(context.Background(), platform, nil, next.Runtime); err != nil || listener != nil {
		t.Fatal("later generation replayed listener", err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := NewPrivateTLSLeafStore(state)
	at := bundle.Info.LeafNotAfter.Add(-TLSLeafRenewBefore)
	leaf.checkpoint = func(point string) error {
		if point == "pair:runtime.json:after" {
			return ErrStateDurability
		}
		return nil
	}
	if _, err := leaf.Renew(at, nil); err != ErrStateDurability {
		t.Fatal("leaf interrupt", err)
	}
	_ = state.Close()
	state, err = OpenPrivatePublicationRecovery(platform, nil)
	if err != nil {
		t.Fatal("repair receipt blocked pending leaf recovery", err)
	}
	defer state.Close()
	leaf, _ = NewPrivateTLSLeafStore(state)
	if _, err := leaf.Recover(at); err != nil {
		t.Fatal("leaf recovery after cold-start", err)
	}
}

func anchorStartLocalRelay(t *testing.T, platform Platform, config RuntimeConfig, requests *atomic.Int32) func(context.Context) (int, error) {
	t.Helper()
	return func(ctx context.Context) (int, error) {
		listener, err := ReceiveManagedListener(ctx, platform, nil, config)
		if err != nil || listener == nil {
			return 0, ErrInitialListener
		}
		return serveAnchorFixtureTLS(t, listener, platform, config, requests)
	}
}

func serveAnchorFixtureTLS(t *testing.T, listener net.Listener, platform Platform, config RuntimeConfig, requests *atomic.Int32) (int, error) {
	t.Helper()
	server := &http.Server{Handler: firstStartFixtureHandler(platform, config, requests), ReadHeaderTimeout: time.Second}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(listener, config.TLS.Certificate, config.TLS.PrivateKey) }()
	t.Cleanup(func() {
		_ = server.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error("fixture did not close", err)
		}
	})
	return os.Getpid(), nil
}

func TestSelectedAnchorServiceRejectsChangedChoiceKeysSSLAndForeignJobWithoutWrites(t *testing.T) {
	for _, mode := range []string{"cancel", "unapproved", "version", "digest", "plan", "fingerprint", "expired", "clock-back", "context", "ssl-changed", "ssl-not-effective", "loaded-pid", "loaded-no-pid", "inspect-error", "occupied", "helper-inode", "owner-inode", "keyring-corrupt", "plist-inode"} {
		t.Run(mode, func(t *testing.T) {
			platform, selected, helper, boundary := anchorServiceFixture(t)
			now := time.Now().UTC()
			session, preview, sha := beginAnchorServiceFixture(t, platform, boundary, func() time.Time { return now })
			choice := anchorStartChoice(preview, sha)
			ctx := context.Background()
			launchd := boundary.launchd.(*firstStartLaunchdFixture)
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveStart = "cancel", false
			case "unapproved":
				choice.ApproveStart = false
			case "version":
				choice.Version++
			case "digest":
				choice.PreviewSHA256 = strings.Repeat("e", 64)
			case "plan":
				choice.PlanID = strings.Repeat("e", 32)
			case "fingerprint":
				choice.Fingerprint = strings.Repeat("e", 64)
			case "expired":
				now = preview.ExpiresAt
			case "clock-back":
				now = now.Add(-time.Second)
			case "context":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "ssl-changed":
				helper.current.Proof.RecordIdentity = "native:changed"
			case "ssl-not-effective":
				helper.current.SystemSSLVerified = false
			case "loaded-pid":
				launchd.status = ServiceObservation{Loaded: true, ProcessID: os.Getpid()}
			case "loaded-no-pid":
				launchd.status = ServiceObservation{Loaded: true}
			case "inspect-error":
				launchd.inspectErr = errors.New("private error")
			case "occupied":
				listener, err := net.Listen("tcp4", selected.Runtime.Listen)
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
			case "helper-inode":
				repairReplaceFixture(t, session.native.proofs.Helper.Path)
			case "owner-inode":
				repairReplaceFixture(t, path.Join(selected.Runtime.StateDir, "auth/pairing.json"))
			case "keyring-corrupt":
				writeFixture(t, path.Join(selected.Runtime.StateDir, "recovery/signing-keyring.json"), []byte(`{}`))
			case "plist-inode":
				repairReplaceFixture(t, session.native.agent.Path)
			}
			before := maintenanceFixtureTree(t, platform.HomeDir)
			result, err := StartApprovedSelectedAnchorService(ctx, session, choice)
			if mode == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal(err, result)
				}
			} else if err == nil {
				t.Fatal("accepted", mode)
			}
			if launchd.bootstraps != 0 || helper.writes != 0 || result.HandoffPending || result.ServicePending {
				t.Fatal("rejected approval dispatched an effect", result)
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, before)
		})
	}
}

func TestSelectedAnchorServiceLostBootstrapResponseNeverRepeatsOrFallsBack(t *testing.T) {
	platform, selected, _, boundary := anchorServiceFixture(t)
	var requests atomic.Int32
	launchd := boundary.launchd.(*firstStartLaunchdFixture)
	start := anchorStartLocalRelay(t, platform, selected.Runtime, &requests)
	launchd.start = func(ctx context.Context) (int, error) {
		pid, err := start(ctx)
		if err != nil {
			return pid, err
		}
		return pid, errors.New("lost bootstrap reply")
	}
	clock := func() time.Time { return time.Now().UTC() }
	session, preview, sha := beginAnchorServiceFixture(t, platform, boundary, clock)
	result, err := StartApprovedSelectedAnchorService(context.Background(), session, anchorStartChoice(preview, sha))
	if err == nil || !result.ListenerConsumed || result.HandoffPending || !result.ServicePending || result.StartCommitted || launchd.bootstraps != 1 {
		t.Fatal("unknown start not retained", err, result)
	}
	if _, _, _, err := beginSelectedAnchorService(context.Background(), platform, clock, nil, boundary); err == nil || launchd.bootstraps != 1 {
		t.Fatal("unknown attempt became a repeat token")
	}
	raw, _ := json.Marshal(session)
	if string(raw) != `"selected anchor service session [INTERNAL]"` {
		t.Fatal("capability serialized")
	}
}

func TestSelectedAnchorServicePreRenameAndDispatchChangesRetainUncertainAttempt(t *testing.T) {
	for _, mode := range []string{"prepared-expiry", "prepared-owner", "prepared-ssl", "prepared-loaded", "published-error", "before-bootstrap-expiry", "before-bootstrap-loaded", "commit-error"} {
		t.Run(mode, func(t *testing.T) {
			platform, selected, helper, boundary := anchorServiceFixture(t)
			var requests atomic.Int32
			launchd := boundary.launchd.(*firstStartLaunchdFixture)
			launchd.start = anchorStartLocalRelay(t, platform, selected.Runtime, &requests)
			now := time.Now().UTC()
			clock := func() time.Time { return now }
			var session *AnchorServiceSession
			boundary.checkpoint = func(point string) error {
				if point == "anchor-start:handoff-prepared" {
					switch mode {
					case "prepared-expiry":
						now = session.native.preview.ExpiresAt
					case "prepared-owner":
						repairReplaceFixture(t, path.Join(selected.Runtime.StateDir, "auth/pairing.json"))
					case "prepared-ssl":
						helper.current.Proof.RecordIdentity = "native:changed"
					case "prepared-loaded":
						launchd.status = ServiceObservation{Loaded: true}
					}
				}
				if mode == "published-error" && point == "anchor-start:handoff-published" || mode == "commit-error" && point == "anchor-start:committed" {
					return errors.New("injected fixture failure")
				}
				if point == "anchor-start:before-bootstrap" {
					switch mode {
					case "before-bootstrap-expiry":
						now = session.native.preview.ExpiresAt
					case "before-bootstrap-loaded":
						launchd.status = ServiceObservation{Loaded: true}
					}
				}
				return nil
			}
			var preview AnchorServicePreview
			var sha string
			session, preview, sha = beginAnchorServiceFixture(t, platform, boundary, clock)
			result, err := StartApprovedSelectedAnchorService(context.Background(), session, anchorStartChoice(preview, sha))
			if err == nil || !result.HandoffPending && !result.ListenerConsumed || helper.writes != 0 {
				t.Fatal("late change was accepted", mode, err, result)
			}
			wantStarts := 0
			if mode == "commit-error" {
				wantStarts = 1
			}
			if launchd.bootstraps != wantStarts {
				t.Fatal("unexpected bootstrap", mode, launchd.bootstraps)
			}
			now = preview.CreatedAt.Add(time.Second)
			if strings.HasPrefix(mode, "prepared-") {
				// A returned pre-rename refusal removed only its own temporary
				// file and closed its socket; no durable attempt was dispatched.
				// A fresh preview may be offered, never the consumed old session.
				state, err := OpenPrivateState(platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				_, _, err = readAnchorListener(state)
				_ = state.Close()
				if !errors.Is(err, ErrStateMissing) {
					t.Fatal("pre-rename refusal published receipt", err)
				}
			} else if _, _, _, err := beginSelectedAnchorService(context.Background(), platform, clock, nil, boundary); err == nil {
				t.Fatal("partial handoff replayed")
			}
			if mode != "commit-error" && !strings.HasPrefix(mode, "prepared-") {
				if listener, err := ReceiveManagedListener(context.Background(), platform, nil, selected.Runtime); err == nil || listener != nil {
					t.Fatal("interrupted handoff fell back to bind")
				}
			}
			if _, err := StartApprovedSelectedAnchorService(context.Background(), session, anchorStartChoice(preview, sha)); err == nil || launchd.bootstraps != wantStarts {
				t.Fatal("old approval replayed")
			}
		})
	}
}

func TestSelectedAnchorServiceCapacityAndDuplicateIDsFailBeforeReceipt(t *testing.T) {
	for _, mode := range []string{"capacity", "id-collision", "entropy-expiry"} {
		t.Run(mode, func(t *testing.T) {
			platform, _, _, boundary := anchorServiceFixture(t)
			now := time.Now().UTC()
			session, preview, _ := beginAnchorServiceFixture(t, platform, boundary, func() time.Time { return now })
			before := maintenanceFixtureTree(t, platform.HomeDir)
			switch mode {
			case "capacity":
				// The full native journal is guarded separately. This isolated unit
				// check exercises preflight before any handoff/native allocation.
				for session.native.journal.Journal.effectCount() < MaxFileEffects {
					session.native.journal.Journal.Trusts = append(session.native.journal.Journal.Trusts, session.native.journal.Journal.Trusts[0])
				}
				if session.native.preflight() == nil {
					t.Fatal("capacity accepted")
				}
			case "id-collision":
				session.native.id = session.native.journal.Journal.Trusts[0].ID
				if session.native.preflight() == nil {
					t.Fatal("duplicate ID accepted")
				}
			case "entropy-expiry":
				random := &anchorExpiryEntropy{after: func() { now = preview.ExpiresAt }}
				if _, _, _, err := beginSelectedAnchorService(context.Background(), platform, func() time.Time { return now }, random, boundary); err == nil {
					t.Fatal("entropy renewed approval lifetime")
				}
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, before)
		})
	}
}

type anchorExpiryEntropy struct{ after func() }

func (random *anchorExpiryEntropy) Read(data []byte) (int, error) {
	for index := range data {
		data[index] = byte(index + 17)
	}
	if random.after != nil {
		random.after()
		random.after = nil
	}
	return len(data), nil
}

var _ io.Reader = (*anchorExpiryEntropy)(nil)
