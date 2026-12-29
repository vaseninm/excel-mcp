//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path"
	"reflect"
	"testing"
	"time"

	"excel-mcp/internal/auth"
)

func firstPreparationFixture(t *testing.T) (DiscoveryEnvironment, *ApprovedSetupPreview, *EndpointLease) {
	return firstPreparationAt(t, testNow())
}

func firstPreparationAt(t *testing.T, now time.Time, ephemeral ...bool) (DiscoveryEnvironment, *ApprovedSetupPreview, *EndpointLease) {
	t.Helper()
	environment, request, catalog := discoveryFixture(t)
	environment.Clock = func() time.Time { return now }
	for _, anchor := range []string{environment.Platform.HomeDir, environment.Platform.ConfigDir} {
		for anchor != "/" {
			catalog.files[anchor] = anchor
			anchor = path.Dir(anchor)
		}
	}
	preview, err := PreviewSetup(context.Background(), environment, request, &endpointBinderFixture{steps: []endpointBindStep{{listener: &endpointListenerFixture{address: PreferredManagedListen}}}})
	if err != nil {
		t.Fatal(err)
	}
	var lease *EndpointLease
	if len(ephemeral) == 1 && ephemeral[0] {
		// Isolated fixture endpoint before any publication, not a production
		// fallback/retry. Keep the actual OS-selected socket through first prep.
		listener, listenErr := net.Listen("tcp4", "127.0.0.1:0")
		err = listenErr
		if err == nil {
			lease = &EndpointLease{listener: listener, endpoint: EndpointCandidate{Listen: listener.Addr().String(), Origin: "https://" + listener.Addr().String()}}
		}
	} else {
		lease, err = ReserveFirstInstallEndpoint(context.Background(), EndpointCandidate{Listen: PreferredManagedListen, Origin: "https://" + PreferredManagedListen})
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	preview, err = RebindUnpublishedPreview(preview, lease, now)
	if err != nil {
		t.Fatal(err)
	}
	approval, err := ApproveSetupPreview(preview, environment.Platform, now)
	if err != nil {
		t.Fatal(err)
	}
	environment.Random = nil // Native crypto source; test inventory never supplies production keys.
	return environment, approval, lease
}

func firstPreparationProtectedFiles(t *testing.T, snapshot Snapshot) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	for _, directory := range []string{"auth", "recovery", "tls"} {
		root := path.Join(snapshot.Runtime.StateDir, directory)
		entries, err := os.ReadDir(root)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.IsDir() {
				t.Fatal("unexpected first-stage nested fixture data")
			}
			name := path.Join(root, entry.Name())
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			files[name] = data
		}
	}
	return files
}

func TestFirstInstallPreparationProducesPrivateKeysTLSAndSeparateTrustTargetOnly(t *testing.T) {
	environment, approval, lease := firstPreparationFixture(t)
	prepared, err := PrepareApprovedFirstInstallation(context.Background(), environment, approval, lease)
	if err != nil || !prepared.OwnerCredentialPrepared || !prepared.RecoveryPrepared || prepared.TrustTarget.Validate() != nil || prepared.TrustTarget.Fingerprint != prepared.TLS.CAFingerprint {
		t.Fatal("first preparation", err)
	}
	if prepared.Snapshot.Runtime != approval.preview.Plan.Runtime || prepared.Snapshot.Runtime.Generation != 1 || len(prepared.Snapshot.Installation.Resources) != 0 || prepared.TrustTarget.Purpose != "ssl" || prepared.TrustTarget.Domain != "user" || prepared.TrustTarget.Hostname != "127.0.0.1" || prepared.TLS.LeafNotAfter.Sub(prepared.TLS.LeafNotBefore) > TLSLeafValidity {
		t.Fatal("incorrect first-stage scope")
	}
	// Genuine persisted credentials load through existing-only startup APIs.
	credential, err := auth.LoadPairingCredential(auth.PairingConfig{Directory: path.Join(prepared.Snapshot.Runtime.StateDir, "auth")})
	if err != nil {
		t.Fatal(err)
	}
	credential.Close()
	keyring, err := auth.OpenKeyring(auth.KeyringConfig{Directory: path.Join(prepared.Snapshot.Runtime.StateDir, "recovery")})
	if err != nil {
		t.Fatal(err)
	}
	keyring.Close()
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal("first-stage failed to release OS lock", err)
	}
	loaded, _ := state.Load()
	store, _ := NewPrivateTLSMaterial(state)
	info, err := store.Load(testNow())
	if err != nil || info != prepared.TLS || !reflect.DeepEqual(loaded, prepared.Snapshot) {
		t.Fatal("prepared private state did not round trip", err)
	}
	if _, err := state.directory.Read(initialListenerFile); err != ErrStateMissing {
		t.Fatal("premature service handoff receipt")
	}
	_ = state.Close()
	for _, client := range approval.preview.Discovery.Clients {
		if _, err := os.Lstat(client.ConfigPath); !os.IsNotExist(err) {
			t.Fatal("private stage configured client")
		}
		if client.NeedsDirectory {
			if _, err := os.Lstat(path.Dir(client.ConfigPath)); !os.IsNotExist(err) {
				t.Fatal("private stage created shared profile")
			}
		}
	}
	for _, name := range []string{path.Join(environment.Platform.HomeDir, "Library/LaunchAgents"), path.Join(prepared.Snapshot.Runtime.StateDir, "auth/bootstrap"), path.Join(prepared.Snapshot.Runtime.StateDir, "setup")} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatal("private stage dispatched service/trust/enrollment")
		}
	}
	// Held socket remains reserved; no probe/start race or origin publication
	// switch is hidden in this stage, and no HTTP/Excel readiness is inferred.
	connection, err := net.DialTimeout("tcp4", lease.Endpoint().Listen, time.Second)
	if err != nil {
		t.Fatal("first phase closed retained bind", err)
	}
	_ = connection.Close()
	beforeFiles := firstPreparationProtectedFiles(t, prepared.Snapshot)
	if _, err := PrepareApprovedFirstInstallation(context.Background(), environment, approval, lease); err == nil {
		t.Fatal("old first-install approval replayed")
	}
	afterFiles := firstPreparationProtectedFiles(t, prepared.Snapshot)
	if !reflect.DeepEqual(beforeFiles, afterFiles) {
		t.Fatal("replay rotated healthy TLS/auth/recovery")
	}
}

func TestFirstInstallPreparationRefusesUntrustedOrChangedScopeBeforePrivatePublication(t *testing.T) {
	for _, failure := range []string{"nil", "json-roundtrip", "expired", "cancelled", "closed-lease", "wrong-endpoint", "changed-profile", "new-policy"} {
		t.Run(failure, func(t *testing.T) {
			environment, approval, lease := firstPreparationFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch failure {
			case "nil":
				approval = nil
			case "json-roundtrip":
				raw, _ := json.Marshal(approval)
				approval = &ApprovedSetupPreview{}
				_ = json.Unmarshal(raw, approval)
			case "expired":
				environment.Clock = func() time.Time { return testNow().Add(time.Hour) }
			case "cancelled":
				cancel()
			case "closed-lease":
				_ = lease.Close()
			case "wrong-endpoint":
				approval.preview.Plan.Runtime.Listen, approval.preview.Plan.Runtime.Origin = "127.0.0.1:65530", "https://127.0.0.1:65530"
			case "changed-profile":
				if err := os.Mkdir(path.Join(environment.Platform.HomeDir, ".codex"), 0o700); err != nil {
					t.Fatal(err)
				}
			case "new-policy":
				environment.Files.(*discoveryCatalog).file("/Library/Application Support/ClaudeCode/managed-mcp.json", []byte(`{"exclusive":true}`), 0o600)
			}
			prepared, err := PrepareApprovedFirstInstallation(ctx, environment, approval, lease)
			if err == nil || prepared.OwnerCredentialPrepared || prepared.RecoveryPrepared || prepared.Snapshot.Runtime.Generation != 0 {
				t.Fatal("unapproved first stage created state", err)
			}
			if _, err := os.Lstat(path.Join(environment.Platform.ConfigDir, "excel-live-mcp")); !os.IsNotExist(err) {
				t.Fatal("preflight refusal created private root")
			}
		})
	}
}

func TestFirstInstallPreparationKeepsPartialCheckpointsAndNeverRegeneratesOnRetry(t *testing.T) {
	for _, point := range []string{"before-private", "private-committed", "tls-committed", "owner-committed", "recovery-committed", "ready-for-separate-trust"} {
		t.Run(point, func(t *testing.T) {
			environment, approval, lease := firstPreparationFixture(t)
			prepared, err := prepareApprovedFirstInstallation(context.Background(), environment, approval, lease, firstInstallPhaseBoundary{checkpoint: func(current string) error {
				if current == point {
					return errors.New("injected private-phase interruption")
				}
				return nil
			}})
			if err != ErrStateDurability {
				t.Fatal("checkpoint not interrupted", err)
			}
			if point == "before-private" {
				if _, err := os.Lstat(path.Join(environment.Platform.ConfigDir, "excel-live-mcp")); !os.IsNotExist(err) {
					t.Fatal("before-private interruption wrote state")
				}
				return
			}
			if prepared.Snapshot.Runtime.Generation != 1 {
				t.Fatal("partial committed snapshot hidden")
			}
			beforeFiles := firstPreparationProtectedFiles(t, prepared.Snapshot)
			state, err := OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal("partial phase retained OS lock", err)
			}
			before, _ := state.Load()
			_ = state.Close()
			if _, err := PrepareApprovedFirstInstallation(context.Background(), environment, approval, lease); err == nil {
				t.Fatal("partial old approval replayed")
			}
			afterFiles := firstPreparationProtectedFiles(t, prepared.Snapshot)
			if !reflect.DeepEqual(beforeFiles, afterFiles) {
				t.Fatal("partial retry regenerated or removed protected files")
			}
			state, err = OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			after, _ := state.Load()
			_ = state.Close()
			if !reflect.DeepEqual(before, after) {
				t.Fatal("partial retry advanced private pair")
			}
			if _, err := os.Lstat(path.Join(prepared.Snapshot.Runtime.StateDir, "setup")); !os.IsNotExist(err) {
				t.Fatal("dependent native effect ran after private failure")
			}
		})
	}
}

func TestFirstInstallPreparationEntropyFailureRetainsPrivatePairWithoutKeysOrNativeEffects(t *testing.T) {
	environment, approval, lease := firstPreparationFixture(t)
	environment.Random = bytes.NewReader(nil)
	prepared, err := PrepareApprovedFirstInstallation(context.Background(), environment, approval, lease)
	if err == nil || prepared.Snapshot.Runtime.Generation != 1 || prepared.OwnerCredentialPrepared || prepared.RecoveryPrepared {
		t.Fatal("serial entropy failure hidden", err)
	}
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	if _, err := state.directory.Read(tlsInitialFile); err != ErrStateMissing {
		t.Fatal("entropy failure published TLS intent")
	}
	for _, directory := range []string{"auth", "recovery", "tls", "setup"} {
		if _, err := os.Lstat(path.Join(prepared.Snapshot.Runtime.StateDir, directory)); !os.IsNotExist(err) {
			t.Fatal("entropy failure reached dependent resources")
		}
	}
}
