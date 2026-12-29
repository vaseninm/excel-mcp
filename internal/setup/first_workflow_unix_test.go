//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func firstWorkflowFixture(t *testing.T) (DiscoveryEnvironment, *ApprovedSetupPreview, *EndpointLease, firstWorkflowBoundary, *macTrustFixture, *firstStartLaunchdFixture) {
	t.Helper()
	environment, request, catalog := discoveryFixture(t)
	environment.Clock = func() time.Time { return time.Now().UTC() }
	for _, name := range []string{path.Join(environment.Platform.HomeDir, ".codex"), path.Join(environment.Platform.ConfigDir, "Claude"), path.Join(environment.Platform.HomeDir, "Library/Containers/com.microsoft.Excel/Data/Documents")} {
		if err := os.MkdirAll(name, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, anchor := range []string{environment.Platform.HomeDir, environment.Platform.ConfigDir, path.Join(environment.Platform.HomeDir, ".codex"), path.Join(environment.Platform.ConfigDir, "Claude")} {
		for anchor != "/" {
			catalog.files[anchor] = anchor
			anchor = path.Dir(anchor)
		}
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
	approval, err := ApproveSetupPreview(preview, environment.Platform, environment.Clock())
	if err != nil {
		t.Fatal(err)
	}
	environment.Random = nil
	native := &macTrustFixture{}
	launchd := &firstStartLaunchdFixture{}
	var requests atomic.Int32
	service := firstServiceStartBoundary{
		trust: firstTrustFixtureBoundary(native).adapter,
		launchd: func(platform Platform, snapshot Snapshot) (LaunchdAdapter, error) {
			launchd.start = firstStartLocalRelayConfig(t, platform, func() RuntimeConfig { return snapshot.Runtime }, &requests)
			return launchd, nil
		},
	}
	return environment, approval, lease, firstWorkflowBoundary{trust: firstTrustFixtureBoundary(native), serviceStart: service}, native, launchd
}

func firstWorkflowApprove(_ context.Context, preview FirstSSLTrustPreview) (FirstSSLTrustChoice, error) {
	return FirstSSLTrustChoice{Version: ModelVersion, Fingerprint: preview.Target.Fingerprint, ApproveSSL: true, NoConcurrentTrustEdits: true}, nil
}

func TestFirstWorkflowOrdersSeparateTrustServiceManifestAndSelectedClients(t *testing.T) {
	environment, approval, lease, boundary, native, launchd := firstWorkflowFixture(t)
	calls := 0
	var protected map[string][]byte
	result, err := applyApprovedFirstSetup(context.Background(), environment, approval, lease, func(ctx context.Context, preview FirstSSLTrustPreview) (FirstSSLTrustChoice, error) {
		calls++
		if preview.Target.Validate() != nil || preview.PlanID != approval.preview.Plan.PlanID || preview.OriginalExpiry != approval.preview.Plan.ExpiresAt || !preview.NoAtomicTrustCAS || native.writes != 0 || launchd.bootstraps != 0 {
			t.Fatal("trust preview widened scope or dispatched before separate choice")
		}
		protected = firstPreparationProtectedFiles(t, Snapshot{Runtime: approval.preview.Plan.Runtime})
		for _, client := range approval.preview.Discovery.Clients {
			if _, err := os.Lstat(client.ConfigPath); !os.IsNotExist(err) {
				t.Fatal("client written before trust choice")
			}
		}
		return firstWorkflowApprove(ctx, preview)
	}, boundary)
	if err != nil || !result.ConfigurationComplete || result.Stage != "configured-waiting-for-activation" || calls != 1 || native.writes != 1 || launchd.bootstraps != 1 || !result.Trust.SSLVerified || !result.ServiceFiles.FileCommitted || !result.ServiceStart.ServiceReady || !result.Manifest.ManifestCommitted || !result.Clients.Configured || len(result.Clients.Changed) != 3 {
		t.Fatal("ordered first workflow did not complete configuration", err, result.Stage)
	}
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal("workflow retained installation lock", err)
	}
	current, err := state.Load()
	_ = state.Close()
	if err != nil || !reflect.DeepEqual(current, result.Clients.Snapshot) || current.Runtime.Generation != 5 || len(current.Installation.Resources) != 6 || current.Runtime.Listen != approval.preview.Plan.Runtime.Listen || current.Runtime.TLS != approval.preview.Plan.Runtime.TLS {
		t.Fatal("workflow mixed generations or changed endpoint", err)
	}
	public, _ := json.Marshal(result)
	if bytes.Contains(public, []byte(InvitationPrefix)) || bytes.Contains(public, []byte("PRIVATE KEY")) {
		t.Fatal("workflow result exposed secret material")
	}
	checkPairProtected(t, protected)
	retryCalls := 0
	if _, err := applyApprovedFirstSetup(context.Background(), environment, approval, lease, func(context.Context, FirstSSLTrustPreview) (FirstSSLTrustChoice, error) {
		retryCalls++
		return FirstSSLTrustChoice{}, nil
	}, boundary); err == nil || retryCalls != 0 || native.writes != 1 || launchd.bootstraps != 1 {
		t.Fatal("old first setup replayed")
	}
	checkPairProtected(t, protected)
}

func TestFirstWorkflowSeparateTrustDeclineCancelExpiryAndRedactionStopDependencies(t *testing.T) {
	for _, mode := range []string{"decline", "missing-ack", "cancel", "expiry", "rewind", "error"} {
		t.Run(mode, func(t *testing.T) {
			environment, approval, lease, boundary, native, launchd := firstWorkflowFixture(t)
			baseClock := environment.Clock
			override := time.Time{}
			environment.Clock = func() time.Time {
				if !override.IsZero() {
					return override
				}
				return baseClock()
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var protected map[string][]byte
			result, err := applyApprovedFirstSetup(ctx, environment, approval, lease, func(ctx context.Context, preview FirstSSLTrustPreview) (FirstSSLTrustChoice, error) {
				protected = firstPreparationProtectedFiles(t, Snapshot{Runtime: approval.preview.Plan.Runtime})
				choice, _ := firstWorkflowApprove(ctx, preview)
				switch mode {
				case "decline":
					choice.ApproveSSL = false
				case "missing-ack":
					choice.NoConcurrentTrustEdits = false
				case "cancel":
					cancel()
				case "expiry":
					override = approval.preview.Plan.ExpiresAt
				case "rewind":
					override = approval.approvedAt.Add(-time.Second)
				case "error":
					return choice, errors.New("DO-NOT-ECHO")
				}
				return choice, nil
			}, boundary)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || result.ConfigurationComplete || result.Stage != "trust-consent" || !result.Preparation.RecoveryPrepared || result.Trust.SSLVerified || native.writes != 0 || launchd.bootstraps != 0 {
				t.Fatal("declined/invalid separate trust dispatched dependencies", err)
			}
			for _, client := range approval.preview.Discovery.Clients {
				if _, err := os.Lstat(client.ConfigPath); !os.IsNotExist(err) {
					t.Fatal("trust refusal configured selected client")
				}
			}
			for _, name := range []string{path.Join(result.Preparation.Snapshot.Runtime.StateDir, "auth/bootstrap"), path.Join(environment.Platform.HomeDir, "Library/LaunchAgents")} {
				if _, err := os.Lstat(name); !os.IsNotExist(err) {
					t.Fatal("trust refusal dispatched service/enrollment")
				}
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstWorkflowFailedPhaseNeverDispatchesDependentsOrReplaysKnownEffects(t *testing.T) {
	for _, stage := range []string{"private", "trust", "service-files", "service-start", "manifest", "clients"} {
		t.Run(stage, func(t *testing.T) {
			environment, approval, lease, boundary, native, launchd := firstWorkflowFixture(t)
			fault := func(string) error { return errors.New("DO-NOT-ECHO") }
			expectedStage := stage
			switch stage {
			case "private":
				boundary.private.checkpoint = fault
				expectedStage = "private-preparation"
			case "trust":
				boundary.trust.checkpoint = fault
				expectedStage = "ssl-trust"
			case "service-files":
				boundary.serviceFiles.checkpoint = fault
			case "service-start":
				boundary.serviceStart.checkpoint = fault
			case "manifest":
				boundary.manifest.checkpoint = fault
			case "clients":
				boundary.clients.checkpoint = fault
			}
			result, err := applyApprovedFirstSetup(context.Background(), environment, approval, lease, firstWorkflowApprove, boundary)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || result.ConfigurationComplete || result.Stage != expectedStage {
				t.Fatal("failure stage hidden or completed", err, result.Stage)
			}
			if stage != "manifest" && stage != "clients" && result.Manifest.InvitationIssued {
				t.Fatal("dependent invitation issued after failure")
			}
			if stage != "clients" && result.Clients.Configured {
				t.Fatal("dependent clients configured after failure")
			}
			wantTrust := 1
			if stage == "private" || stage == "trust" {
				wantTrust = 0
			}
			wantStart := 0
			if stage == "manifest" || stage == "clients" {
				wantStart = 1
			}
			if native.writes != wantTrust || launchd.bootstraps != wantStart {
				t.Fatal("dependent native effect dispatched")
			}
			for _, client := range approval.preview.Discovery.Clients {
				if _, err := os.Lstat(client.ConfigPath); !os.IsNotExist(err) {
					t.Fatal("failed workflow configured selected client")
				}
			}
			if _, err := applyApprovedFirstSetup(context.Background(), environment, approval, lease, firstWorkflowApprove, boundary); err == nil || native.writes != wantTrust || launchd.bootstraps != wantStart {
				t.Fatal("failed phase was blindly replayed")
			}
		})
	}
}
