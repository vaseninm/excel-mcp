//go:build darwin || linux

package setup

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func diagnosticTrustState(t *testing.T) (localDiagnosticSSLTrust, TrustTarget) {
	t.Helper()
	platform, state, snapshot, store := privateTLSFixture(t)
	if _, err := store.Initialize(testNow(), nil); err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	// System trust observation needs only public certificates, never private keys.
	for _, name := range []string{"ca-key.pem", "server-key.pem"} {
		if err := os.Remove(filepath.Join(snapshot.Runtime.StateDir, "tls", name)); err != nil {
			t.Fatal(err)
		}
	}
	target, err := LoadManagedTrustTarget(platform, nil, snapshot, testNow())
	if err != nil {
		t.Fatal(err)
	}
	return localDiagnosticSSLTrust{platform: platform, snapshot: snapshot, clock: testNow}, target
}

func diagnosticStateBytes(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	result := map[string][32]byte{}
	err := filepath.WalkDir(root, func(name string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		raw, err := os.ReadFile(name)
		if err == nil {
			result[name] = sha256.Sum256(raw)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestLocalDiagnosticSSLTrustRequiresFreshBoundNativeEvidenceWithoutWrites(t *testing.T) {
	for _, mode := range []string{"trusted", "absent", "unevaluated", "constraints", "foreign-host", "foreign-policy", "foreign-domain", "foreign-ca", "multiple-rules", "forged-verdict", "native-error", "cancelled", "wrong-runtime", "wrong-fingerprint", "changed-ca", "changed-state", "expired"} {
		t.Run(mode, func(t *testing.T) {
			probe, target := diagnosticTrustState(t)
			now := testNow()
			probe.clock = func() time.Time { return now }
			before := diagnosticStateBytes(t, probe.snapshot.Runtime.StateDir)
			calls := 0
			probe.observe = func(ctx context.Context, got TrustTarget) (MacTrustObservation, error) {
				calls++
				if got != target || ctx.Err() != nil {
					t.Fatal("unbound native observation")
				}
				observation := macTrustedObservation(target)
				switch mode {
				case "absent":
					observation.Proof, observation.Rules, observation.SystemSSLVerified = TrustProof{}, nil, false
				case "unevaluated":
					observation.SystemSSLVerified = false
				case "constraints":
					observation.Rules[0].OtherConstraints = true
				case "foreign-host":
					observation.Rules[0].Hostname = "localhost"
				case "foreign-policy":
					observation.Rules[0].Policy = "basic"
				case "foreign-domain":
					observation.ForeignDomainRecord = true
				case "foreign-ca":
					observation.Fingerprint = strings.Repeat("b", 64)
				case "multiple-rules":
					observation.Rules = append(observation.Rules, observation.Rules[0])
				case "forged-verdict":
					observation.Proof.NarrowSSL = true
				case "native-error":
					return MacTrustObservation{}, errors.New("DO-NOT-ECHO native failure")
				case "changed-ca":
					name := target.Certificate.Path
					raw, err := os.ReadFile(name)
					if err != nil || os.WriteFile(name+".replacement", raw, 0o600) != nil || os.Rename(name+".replacement", name) != nil {
						t.Fatal("external CA replacement fixture", err)
					}
				case "changed-state":
					writeFixture(t, filepath.Join(probe.snapshot.Runtime.StateDir, runtimeFile), []byte("{}"))
				case "expired":
					now = target.NotAfter
				}
				return observation, nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			expected, fingerprint := probe.snapshot.Runtime, target.Fingerprint
			switch mode {
			case "cancelled":
				cancel()
			case "wrong-runtime":
				expected.Generation++
			case "wrong-fingerprint":
				fingerprint = strings.Repeat("f", 64)
			}
			observed, err := probe.ObserveSSLTrust(ctx, expected, fingerprint)
			refused := mode == "cancelled" || mode == "wrong-runtime" || mode == "wrong-fingerprint" || mode == "foreign-ca" || mode == "foreign-domain" || mode == "forged-verdict" || mode == "native-error" || mode == "changed-ca" || mode == "changed-state" || mode == "expired"
			if (err != nil) != refused || observed.Trusted != (mode == "trusted") {
				t.Fatal("incorrect system trust observation", observed, err)
			}
			if mode == "trusted" && (!observed.Imported || !observed.Evaluated || observed.Fingerprint != target.Fingerprint) {
				t.Fatal("missing exact independent system evidence", observed)
			}
			if err != nil && err != ErrDiagnostic {
				t.Fatal("raw native error escaped")
			}
			if (mode == "cancelled" || mode == "wrong-runtime" || mode == "wrong-fingerprint") && calls != 0 {
				t.Fatal("native observer called before preflight")
			}
			if mode != "changed-ca" && mode != "changed-state" && !reflect.DeepEqual(before, diagnosticStateBytes(t, probe.snapshot.Runtime.StateDir)) {
				t.Fatal("read-only status changed private files")
			}
		})
	}
}
