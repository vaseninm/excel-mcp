//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type pendingEnrollmentFixture struct {
	platform     Platform
	runtime      RuntimeConfig
	controller   *ManagedTLSController
	clock        *tlsProviderTestClock
	store        PrivateEnrollmentStore
	registry     *EnrollmentRegistry
	lease        *EnrollmentTransportLease
	disconnected int
	retained     map[string][]byte
	before       EnrollmentSnapshot
}

func newPendingEnrollmentFixture(t *testing.T, point string, renewed ...bool) *pendingEnrollmentFixture {
	t.Helper()
	ctx := context.Background()
	platform, runtime, info, clock := managedTLSFixture(t)
	controller, err := NewManagedTLSController(ctx, platform, nil, runtime, clock.now)
	if err != nil {
		t.Fatal(err)
	}
	if len(renewed) > 0 && renewed[0] {
		clock.set(info.LeafNotAfter.Add(-TLSLeafRenewBefore))
		if err := controller.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		info = controller.Info()
	}
	store := PrivateEnrollmentStore{Platform: platform, Expected: runtime}
	registry, err := NewEnrollmentRegistry(store, runtime, clock.now, nil)
	if err != nil || registry.Initialize(ctx) != nil {
		t.Fatal("enrollment fixture", err)
	}
	invitation, err := registry.Issue(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 23))
	if err != nil || registry.Redeem(ctx, invitation, credential) != nil {
		t.Fatal("credential fixture", err)
	}
	fixture := &pendingEnrollmentFixture{platform: platform, runtime: runtime, controller: controller, clock: clock,
		store: store, registry: registry}
	if err := registry.AttachTransportDisconnect(func(string) error { fixture.disconnected++; return nil }); err != nil {
		t.Fatal(err)
	}
	lease, err := registry.OpenTransport(ctx, credential.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	fixture.lease = lease
	t.Cleanup(lease.Close)
	if err := lease.Register(func() (string, error) { return enrollmentSessionFixture(23), nil }); err != nil {
		t.Fatal(err)
	}
	fixture.retained = tlsRetainedFiles(t, runtime)
	for _, name := range []string{"auth/bootstrap/enrollments.json", "auth/bootstrap/enrollment-publication.json"} {
		raw, err := os.ReadFile(filepath.Join(runtime.StateDir, name))
		if err != nil {
			t.Fatal(err)
		}
		fixture.retained[name] = raw
	}
	fixture.before, err = store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	controller.state.checkpoint = func(at string) error {
		if at == point {
			return ErrStateDurability
		}
		return nil
	}
	clock.set(info.LeafNotAfter.Add(-TLSLeafRenewBefore))
	if err := registry.WithTLSMaintenance(ctx, controller.Refresh); err != ErrTLSCertificateReload {
		t.Fatal("fault not observed", err)
	}
	return fixture
}

func TestTLSPendingEnrollmentViewPreservesAuthorityUntilExplicitRecovery(t *testing.T) {
	points := []string{"pair:intent", "pair:runtime.json:before", "pair:runtime.json:prepared", "pair:runtime.json:after",
		"pair:installation.json:before", "pair:installation.json:prepared", "pair:installation.json:after", "pair:commit:before", "pair:commit:after", "runtime"}
	for _, renewed := range []bool{false, true} {
		for _, point := range points {
			t.Run(map[bool]string{false: "first/", true: "later/"}[renewed]+point, func(t *testing.T) {
				fixture := newPendingEnrollmentFixture(t, point, renewed)
				ctx := context.Background()
				receipts := map[string][]byte{}
				for _, name := range []string{initialPublicationFile, tlsLeafPublicationFile, runtimeFile, installationFile} {
					raw, err := os.ReadFile(filepath.Join(fixture.runtime.StateDir, name))
					if err != nil {
						t.Fatal(err)
					}
					receipts[name] = raw
				}
				fixture.registry.CheckTransport(ctx)
				loaded, err := fixture.store.Load(ctx)
				if err != nil || !reflect.DeepEqual(loaded, fixture.before) || fixture.lease.Context().Err() != nil || fixture.disconnected != 0 {
					t.Fatal("proven TLS-only interruption invalidated auth", err)
				}
				if err := fixture.lease.WithSession(enrollmentSessionFixture(23), nil); err != nil {
					t.Fatal(err)
				}
				for _, use := range []RuntimeUse{RuntimeServe, RuntimeMCP, RuntimeDoctor, RuntimeIdentity} {
					if _, err := LoadManagedRuntime(filepath.Join(fixture.runtime.StateDir, runtimeFile), fixture.platform, nil, use); err == nil {
						t.Fatal("auth exception leaked to ordinary runtime", use)
					}
				}
				for name, raw := range receipts {
					after, err := os.ReadFile(filepath.Join(fixture.runtime.StateDir, name))
					if err != nil || !bytes.Equal(after, raw) {
						t.Fatal("view replayed publication", name, err)
					}
				}
				for name, raw := range fixture.retained {
					after, err := os.ReadFile(filepath.Join(fixture.runtime.StateDir, name))
					if err != nil || !bytes.Equal(after, raw) {
						t.Fatal("view changed key/auth bytes", name, err)
					}
				}
				// An independent registry must durably revoke using a fresh ledger,
				// even while runtime publication is pending. No stale auth cache.
				other, err := NewEnrollmentRegistry(fixture.store, fixture.runtime, fixture.clock.now, nil)
				if err != nil || other.Revoke(ctx, fixture.before.Document.Credentials[0].Digest) != nil {
					t.Fatal("pending view prevented durable revoke", err)
				}
				fixture.registry.CheckTransport(ctx)
				if fixture.lease.Context().Err() == nil || fixture.disconnected != 1 {
					t.Fatal("revoke did not close pending-view transport")
				}
				state, err := OpenPrivatePublicationRecovery(fixture.platform, nil)
				if err != nil {
					t.Fatal(err)
				}
				leaf, _, err := readTLSLeafPublication(state)
				if err != nil {
					t.Fatal(err)
				}
				store, err := NewPrivateTLSLeafStore(state)
				if err != nil {
					t.Fatal(err)
				}
				material, err := store.Recover(fixture.clock.now())
				if err != nil {
					t.Fatal("explicit exact recovery", err)
				}
				state.Close()
				info, err := ValidateTLSMaterial(material, fixture.clock.now())
				if err != nil || info != leaf.Leaf.Info {
					t.Fatal("recovery reissued leaf", err)
				}
				fixture.controller.state.checkpoint = nil
				if err := fixture.controller.Refresh(ctx); err != nil || fixture.controller.Info() != info {
					t.Fatal("provider did not load recovered pair", err)
				}
				fixture.registry.CheckTransport(ctx)
				if fixture.lease.Context().Err() == nil {
					t.Fatal("recovery resurrected revoked authority")
				}
			})
		}
	}
}

func TestTLSPendingEnrollmentViewRejectsTampering(t *testing.T) {
	for _, variant := range []string{"foreign-root", "foreign-prepared", "foreign-stage", "leaf-content", "leaf-inode", "missing-runtime", "owner-corrupt", "owner-missing", "ledger-corrupt", "pending-auth", "non-TLS-pair"} {
		t.Run(variant, func(t *testing.T) {
			fixture := newPendingEnrollmentFixture(t, "pair:runtime.json:after")
			root := fixture.runtime.StateDir
			write := func(name string, raw []byte) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, name), raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			switch variant {
			case "foreign-root":
				write("foreign.json", []byte("retained"))
			case "foreign-prepared":
				write(".setup-publish-0123456789abcdef0123456789abcdef", []byte("retained"))
			case "foreign-stage":
				if err := os.Mkdir(filepath.Join(root, tlsLeafStageDirectory), 0o700); err != nil {
					t.Fatal(err)
				}
			case "leaf-content":
				write("tls-leaf-2/server-key.pem", []byte("changed"))
			case "leaf-inode":
				name := "tls-leaf-2/server-chain.pem"
				raw, err := os.ReadFile(filepath.Join(root, name))
				if err != nil {
					t.Fatal(err)
				}
				write("replacement", raw)
				if err := os.Rename(filepath.Join(root, "replacement"), filepath.Join(root, name)); err != nil {
					t.Fatal(err)
				}
			case "missing-runtime":
				if err := os.Remove(filepath.Join(root, runtimeFile)); err != nil {
					t.Fatal(err)
				}
			case "owner-corrupt":
				write("auth/pairing.json", []byte("{}"))
			case "owner-missing":
				if err := os.Remove(filepath.Join(root, "auth/pairing.json")); err != nil {
					t.Fatal(err)
				}
			case "ledger-corrupt":
				write("auth/bootstrap/enrollments.json", []byte("{}"))
			case "pending-auth":
				raw, err := os.ReadFile(filepath.Join(root, "auth/bootstrap/"+enrollmentPublicationFile))
				if err != nil {
					t.Fatal(err)
				}
				var record EnrollmentPublication
				if json.Unmarshal(raw, &record) != nil {
					t.Fatal("auth fixture")
				}
				record.Phase = EffectIntent
				raw, _ = json.Marshal(record)
				write("auth/bootstrap/"+enrollmentPublicationFile, raw)
			case "non-TLS-pair":
				raw, err := os.ReadFile(filepath.Join(root, initialPublicationFile))
				if err != nil {
					t.Fatal(err)
				}
				var record InitialPublication
				if json.Unmarshal(raw, &record) != nil {
					t.Fatal("pair fixture")
				}
				record.Runtime.TLS = record.Before.Runtime.TLS
				runtimeRaw, _ := json.Marshal(record.Runtime)
				record.Installation.RuntimeSHA256 = contentDigest(runtimeRaw)
				record.PreparedRuntime = nil
				record.PreparedInstallation = nil
				if record.Validate(fixture.platform) != nil {
					t.Fatal("non-TLS pending fixture invalid")
				}
				raw, _ = json.Marshal(record)
				write(initialPublicationFile, raw)
			}
			fixture.registry.CheckTransport(context.Background())
			if fixture.lease.Context().Err() == nil || fixture.disconnected != 1 {
				t.Fatal("tampering retained active authority")
			}
			if _, err := fixture.store.Load(context.Background()); err == nil {
				t.Fatal("tampering bypassed durable validation")
			}
		})
	}
}
