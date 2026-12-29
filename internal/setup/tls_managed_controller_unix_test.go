//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"excel-mcp/internal/auth"
)

func managedTLSFixture(t *testing.T) (Platform, RuntimeConfig, TLSMaterialInfo, *tlsProviderTestClock) {
	t.Helper()
	platform, state, snapshot, initial, _ := tlsLeafPublicationFixture(t)
	info, err := initial.Load(testNow())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.OpenPairing(auth.PairingConfig{Directory: filepath.Join(snapshot.Runtime.StateDir, "auth"), Random: bytes.NewReader(bytes.Repeat([]byte{0x31}, 32))}); err != nil {
		t.Fatal(err)
	}
	keyring, err := auth.InitializeKeyring(auth.KeyringConfig{Directory: filepath.Join(snapshot.Runtime.StateDir, "recovery")})
	if err != nil {
		t.Fatal(err)
	}
	keyring.Close()
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	clock := &tlsProviderTestClock{}
	clock.set(testNow())
	return platform, snapshot.Runtime, info, clock
}

func tlsRetainedFiles(t *testing.T, runtime RuntimeConfig) map[string][]byte {
	t.Helper()
	result := map[string][]byte{}
	for _, name := range []string{"tls/ca.pem", "tls/ca-key.pem", "tls/server-chain.pem", "tls/server-key.pem", "tls-initial.json", "auth/pairing.json", "recovery/signing-keyring.json"} {
		raw, err := os.ReadFile(filepath.Join(runtime.StateDir, name))
		if err != nil {
			t.Fatal(err)
		}
		result[name] = raw
	}
	return result
}

func assertTLSRetainedFiles(t *testing.T, runtime RuntimeConfig, before map[string][]byte) {
	t.Helper()
	if !reflect.DeepEqual(before, tlsRetainedFiles(t, runtime)) {
		t.Fatal("renewal changed original anchor/bundle/owner/recovery state")
	}
}

func TestManagedTLSControllerStartupRenewalAndHealthyReuse(t *testing.T) {
	for _, offline := range []bool{false, true} {
		t.Run(map[bool]string{false: "healthy", true: "offline-expired-leaf"}[offline], func(t *testing.T) {
			platform, runtime, info, clock := managedTLSFixture(t)
			before := tlsRetainedFiles(t, runtime)
			if offline {
				clock.set(info.LeafNotAfter.Add(time.Hour))
			}
			controller, err := NewManagedTLSController(context.Background(), platform, nil, runtime, clock.now)
			if err != nil {
				t.Fatal(err)
			}
			got := controller.Info()
			if got.CAFingerprint != info.CAFingerprint || (got.LeafFingerprint != info.LeafFingerprint) != offline {
				t.Fatal("startup selected unexpected CA/leaf")
			}
			for _, use := range []RuntimeUse{RuntimeServe, RuntimeMCP, RuntimeDoctor, RuntimeIdentity} {
				managed, err := LoadManagedRuntime(filepath.Join(runtime.StateDir, runtimeFile), platform, nil, use)
				if err != nil || !sameManagedRuntimeScope(runtime, managed.Config) {
					t.Fatal("managed consumer lost installation after renewal", use, err)
				}
			}
			var workers sync.WaitGroup
			for i := 0; i < 6; i++ {
				workers.Go(func() {
					if err := controller.Refresh(context.Background()); err != nil {
						t.Error(err)
					}
				})
			}
			workers.Wait()
			if controller.Info() != got {
				t.Fatal("healthy refresh changed leaf")
			}
			assertTLSRetainedFiles(t, runtime, before)
			state, err := OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal("controller retained installation lock", err)
			}
			defer state.Close()
			snapshot, err := state.Load()
			if err != nil || snapshot.Runtime.Generation != map[bool]uint64{false: 1, true: 2}[offline] {
				t.Fatal("startup/refresh published duplicate generations", err)
			}
		})
	}
}

func TestManagedTLSControllerFailedPublicationKeepsValidPairAndNeverReplays(t *testing.T) {
	platform, runtime, info, clock := managedTLSFixture(t)
	before := tlsRetainedFiles(t, runtime)
	controller, err := NewManagedTLSController(context.Background(), platform, nil, runtime, clock.now)
	if err != nil {
		t.Fatal(err)
	}
	clock.set(info.LeafNotAfter.Add(-TLSLeafRenewBefore))
	controller.state.checkpoint = func(point string) error {
		if point == "prepared" {
			return errors.New("PRIVATE-INJECTED-FAILURE")
		}
		return nil
	}
	if err := controller.Refresh(context.Background()); err != ErrTLSCertificateReload || controller.Info() != info {
		t.Fatal("failed publication changed provider/leaked error", err)
	}
	controller.state.checkpoint = nil
	receipt := filepath.Join(runtime.StateDir, tlsLeafPublicationFile)
	raw, err := os.ReadFile(receipt)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := controller.Refresh(context.Background()); err != ErrTLSCertificateReload {
			t.Fatal("pending publication blindly replayed", err)
		}
	}
	again, err := os.ReadFile(receipt)
	if err != nil || !bytes.Equal(raw, again) {
		t.Fatal("pending receipt changed without explicit recovery")
	}
	config := controller.TLSConfig()
	certificate, err := config.GetCertificate(&tls.ClientHelloInfo{})
	if err != nil || contentDigest(certificate.Certificate[0]) != info.LeafFingerprint {
		t.Fatal("failed renewal made still-valid pair unavailable", err)
	}
	clock.set(info.LeafNotAfter)
	if certificate, err := config.GetCertificate(&tls.ClientHelloInfo{}); certificate != nil || err != ErrTLSMaterial {
		t.Fatal("failed renewal served expired pair")
	}
	assertTLSRetainedFiles(t, runtime, before)
}

func TestManagedTLSControllerRefusesExpiredAnchorCancelledAndForeignScopeWithoutEffects(t *testing.T) {
	for _, variant := range []string{"expired-anchor", "cancelled", "foreign-endpoint", "missing-key"} {
		t.Run(variant, func(t *testing.T) {
			platform, runtime, info, clock := managedTLSFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			expected := runtime
			switch variant {
			case "expired-anchor":
				clock.set(info.CANotAfter)
			case "cancelled":
				cancel()
			case "foreign-endpoint":
				expected.Listen = "127.0.0.1:3011"
				expected.Origin = "https://" + expected.Listen
			case "missing-key":
				if err := os.Rename(filepath.Join(runtime.StateDir, "tls/ca-key.pem"), filepath.Join(runtime.StateDir, "retained-ca-key")); err != nil {
					t.Fatal(err)
				}
			}
			beforeRuntime, _ := os.ReadFile(filepath.Join(runtime.StateDir, runtimeFile))
			if controller, err := NewManagedTLSController(ctx, platform, nil, expected, clock.now); controller != nil || err != ErrTLSMaterial {
				t.Fatal("unsafe source repaired or accepted", err)
			}
			afterRuntime, _ := os.ReadFile(filepath.Join(runtime.StateDir, runtimeFile))
			if !bytes.Equal(beforeRuntime, afterRuntime) {
				t.Fatal("refusal changed runtime")
			}
			if _, err := os.Lstat(filepath.Join(runtime.StateDir, tlsLeafPublicationFile)); !os.IsNotExist(err) {
				t.Fatal("refusal created renewal receipt")
			}
		})
	}
}

func TestManagedTLSRenewalPreservesEnrollmentLeaseAndReloadingIdentity(t *testing.T) {
	platform, runtime, info, clock := managedTLSFixture(t)
	controller, err := NewManagedTLSController(context.Background(), platform, nil, runtime, clock.now)
	if err != nil {
		t.Fatal(err)
	}
	store := PrivateEnrollmentStore{Platform: platform, Expected: runtime}
	registry, err := NewEnrollmentRegistry(store, runtime, clock.now, nil)
	if err != nil || registry.Initialize(context.Background()) != nil {
		t.Fatal("enrollment fixture not initialized", err)
	}
	invitation, err := registry.Issue(context.Background(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	credential, _ := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 17))
	if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
		t.Fatal(err)
	}
	var disconnected int
	if err := registry.AttachTransportDisconnect(func(string) error { disconnected++; return nil }); err != nil {
		t.Fatal(err)
	}
	lease, err := registry.OpenTransport(context.Background(), credential.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	session := enrollmentSessionFixture(17)
	if err := lease.Register(func() (string, error) { return session, nil }); err != nil {
		t.Fatal(err)
	}
	before, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	clock.set(info.LeafNotAfter.Add(-TLSLeafRenewBefore))
	if err := registry.WithTLSMaintenance(context.Background(), controller.Refresh); err != nil {
		t.Fatal(err)
	}
	registry.CheckTransport(context.Background())
	if lease.Context().Err() != nil || disconnected != 0 || lease.WithSession(session, nil) != nil || !registry.ValidateBearer(context.Background(), credential.Reveal()) {
		t.Fatal("successful renewal revoked/disconnected an active scoped lease")
	}
	after, err := store.Load(context.Background())
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("renewal changed enrollment authority or bindings", err)
	}
	source := ManagedIdentitySource{Started: runtime, Load: func() (RuntimeConfig, error) {
		managed, err := LoadManagedRuntime(filepath.Join(runtime.StateDir, runtimeFile), platform, nil, RuntimeIdentity)
		return managed.Config, err
	}}
	status, err := source.InstallationStatus(context.Background())
	if err != nil || status.Generation != 2 || status.InstallationID != runtime.InstallationID || status.Origin != runtime.Origin {
		t.Fatal("live service identity did not advance coherently", err)
	}
	encoded, _ := json.Marshal(controller)
	if strings.Contains(string(encoded), "BEGIN PRIVATE KEY") || !strings.Contains(string(encoded), "REDACTED") {
		t.Fatal("controller not redacted")
	}
}
