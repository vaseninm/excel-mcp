//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"excel-mcp/internal/auth"
)

func TestJournalledServiceReadinessUsesRealTLSOwnerAndReloadingProviderWithoutLock(t *testing.T) {
	platform := statePlatform(t)
	ca, cert := identityTLSFixture(t, "127.0.0.1")
	var started RuntimeConfig
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
		credential, err := auth.OpenExistingPairing(auth.PairingConfig{Directory: filepath.Join(started.StateDir, "auth")})
		if err != nil || !credential.ValidateBearer(request.Context(), strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")) {
			out.WriteHeader(401)
			return
		}
		source := ManagedIdentitySource{Started: started, Load: func() (RuntimeConfig, error) {
			current, err := LoadManagedRuntime(filepath.Join(started.StateDir, runtimeFile), platform, nil, RuntimeIdentity)
			return current.Config, err
		}}
		status, err := source.InstallationStatus(request.Context())
		if err != nil {
			t.Error("provider could not acquire setup lock", err)
			out.WriteHeader(503)
			return
		}
		json.NewEncoder(out).Encode(status)
	}))
	server.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	t.Cleanup(server.Close)
	started = stateRuntime(platform)
	started.Origin = server.URL
	started.Listen = strings.TrimPrefix(server.URL, "https://")
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := state.InitializeJournalled(started, testNow())
	if err != nil {
		t.Fatal(err)
	}
	if err = state.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = auth.OpenPairing(auth.PairingConfig{Directory: filepath.Join(started.StateDir, "auth"), Random: bytes.NewReader(bytes.Repeat([]byte{42}, 32))}); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(started.StateDir, "tls"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, started.TLS.CA, ca)
	if err = os.Mkdir(filepath.Join(platform.HomeDir, "Library"), 0o700); err != nil {
		t.Fatal(err)
	}
	files, err := NewLocalLaunchAgentFiles(started, platform)
	if err != nil {
		t.Fatal(err)
	}
	if err = files.PrepareDirectory(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	journal, err := NewPrivateServiceEffectJournal(platform, nil, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	clock := func() time.Time { now = now.Add(time.Second); return now }
	file, err := InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, journal, serviceFixtureID, clock)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, journal = recordServiceFixtureOwnership(t, platform, snapshot, file.File, clock())
	launchd := &fakeLaunchd{}
	launchd.bootstrapHook = func() { launchd.observation.ProcessID = os.Getpid() }
	verifier := LocalRelayIdentityVerifier{Platform: platform}
	fault := &faultServiceJournal{ServiceEffectJournalAccess: journal, fail: 2}
	publication, err := StartJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, fault, serviceEffectID("3"), clock)
	if !errors.Is(err, ErrServiceOutcome) || !publication.Status.Ready || launchd.bootstraps != 1 {
		t.Fatal("real TLS readiness not proved before lost commit", err)
	}
	committed, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, launchd, verifier, journal, serviceEffectID("3"), clock())
	if err != nil || decision.Phase != EffectCommitted || launchd.bootstraps != 1 || committed.Journal.Services[1].AfterService.Service.ProcessID != os.Getpid() {
		t.Fatal("real TLS recovery", decision, err)
	}
}
