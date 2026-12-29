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
	"strings"
	"testing"
)

func setupFirstBoundaryFixture(t *testing.T) (*SetupApplySession, SetupApplyResponse, firstWorkflowBoundary, *macTrustFixture, *firstStartLaunchdFixture) {
	t.Helper()
	environment, original, lease, boundary, native, launchd := firstWorkflowFixture(t)
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	session, preview, err := beginSetupApply(context.Background(), environment, SetupReadRequest{Version: ModelVersion, Discovery: original.preview.discoveryRequest},
		&endpointBinderFixture{steps: []endpointBindStep{{listener: &endpointListenerFixture{address: PreferredManagedListen}}}})
	if err != nil || session == nil || !preview.FirstInstall || preview.Stage != "preview" || !session.FirstInstall() {
		t.Fatal("first child did not own a native preview", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	var output bytes.Buffer
	if WriteSetupApplyResponse(&output, preview) != nil || output.Len() > MaxDocumentBytes ||
		preview.Preview.locallyDerived || preview.Preview.discoveryFiles != nil || preview.Preview.Discovery.snapshot != nil || preview.Preview.edits != nil {
		t.Fatal("preview invalid or leaked native authority")
	}
	return session, preview, boundary, native, launchd
}

func setupFirstEffects(preview SetupApplyResponse) SetupApplyChoice {
	return SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256, ApproveEffects: true}
}

func setupFirstSSL(preview SetupApplyResponse) SetupSSLTrustChoice {
	return SetupSSLTrustChoice{Version: ModelVersion, Action: "approve-ssl", PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256,
		Fingerprint: preview.SSLTrustPreview.Fingerprint, ApproveSSL: true, NoConcurrentTrustEdits: true}
}

func TestSetupFirstBoundaryFullWorkflowUsesSeparateActualTrustAndTruthfulWaiting(t *testing.T) {
	session, preview, boundary, native, launchd := setupFirstBoundaryFixture(t)
	calls := 0
	var protected map[string][]byte
	response, err := session.apply(context.Background(), setupFirstEffects(preview), func(ctx context.Context, trust SetupApplyResponse) (SetupSSLTrustChoice, error) {
		calls++
		var output bytes.Buffer
		if WriteSetupApplyResponse(&output, trust) != nil || trust.Stage != "ssl-trust-preview" || trust.PlanID != preview.PlanID ||
			trust.PreviewSHA256 == preview.PreviewSHA256 || trust.SSLTrustPreview.OriginalExpiry != session.ExpiresAt() || native.writes != 0 || launchd.bootstraps != 0 {
			t.Fatal("trust frame not separately bound or dispatched early")
		}
		if strings.Contains(output.String(), "certificate") || strings.Contains(output.String(), "PRIVATE KEY") {
			t.Fatal("trust preview exposed file authority or private data")
		}
		protected = firstPreparationProtectedFiles(t, Snapshot{Runtime: session.state.preview.Plan.Runtime})
		return setupFirstSSL(trust), nil
	}, boundary)
	if err != nil || response.Stage != "configured-waiting-for-activation" || !response.FirstInstall || response.Report != nil ||
		response.FirstProgress == nil || !response.FirstProgress.complete() || len(response.Changed) != 3 || calls != 1 || native.writes != 1 || launchd.bootstraps != 1 {
		t.Fatal("first IPC configuration did not complete truthfully", err, response.Stage)
	}
	var output bytes.Buffer
	if WriteSetupApplyResponse(&output, response) != nil || strings.Contains(output.String(), InvitationPrefix) || strings.Contains(output.String(), "PRIVATE KEY") {
		t.Fatal("invalid or secret final frame")
	}
	checkPairProtected(t, protected)
	copy := *session
	if _, err := copy.apply(context.Background(), setupFirstEffects(preview), nil, boundary); err == nil || native.writes != 1 || launchd.bootstraps != 1 {
		t.Fatal("copied child session replayed effects")
	}
}

func TestSetupFirstBoundaryEffectRefusalsNeverPrepareState(t *testing.T) {
	for _, mode := range []string{"cancel", "false", "wrong-plan", "wrong-digest", "missing-trust-callback", "cancelled-context", "closed-lease"} {
		t.Run(mode, func(t *testing.T) {
			session, preview, boundary, native, launchd := setupFirstBoundaryFixture(t)
			choice := setupFirstEffects(preview)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var callback SetupSSLTrustApprover = func(context.Context, SetupApplyResponse) (SetupSSLTrustChoice, error) {
				t.Fatal("refused effects reached trust callback")
				return SetupSSLTrustChoice{}, nil
			}
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "false":
				choice.ApproveEffects = false
			case "wrong-plan":
				choice.PlanID = "install-v1." + strings.Repeat("f", 32)
			case "wrong-digest":
				choice.PreviewSHA256 = strings.Repeat("f", 64)
			case "missing-trust-callback":
				callback = nil
			case "cancelled-context":
				cancel()
			case "closed-lease":
				_ = session.Close()
			}
			response, err := session.apply(ctx, choice, callback, boundary)
			cancelled := mode == "cancel" || mode == "false"
			if cancelled && (err != nil || response.Stage != "cancelled") || !cancelled && err == nil || native.writes != 0 || launchd.bootstraps != 0 {
				t.Fatal("effect refusal dispatched workflow", err)
			}
			if _, err := os.Lstat(session.state.preview.Plan.Runtime.StateDir); !os.IsNotExist(err) {
				t.Fatal("refused effects prepared state", err)
			}
			if WriteSetupApplyResponse(&bytes.Buffer{}, response) != nil {
				t.Fatal("refusal frame not bounded/valid")
			}
		})
	}
}

func TestSetupFirstBoundarySeparateTrustRefusalsRetainPrivateStateWithoutDependents(t *testing.T) {
	for _, mode := range []string{"decline", "wrong-plan", "generic-digest", "wrong-fingerprint", "no-ack", "callback-error"} {
		t.Run(mode, func(t *testing.T) {
			session, preview, boundary, native, launchd := setupFirstBoundaryFixture(t)
			var protected map[string][]byte
			response, err := session.apply(context.Background(), setupFirstEffects(preview), func(ctx context.Context, trust SetupApplyResponse) (SetupSSLTrustChoice, error) {
				protected = firstPreparationProtectedFiles(t, Snapshot{Runtime: session.state.preview.Plan.Runtime})
				choice := setupFirstSSL(trust)
				switch mode {
				case "decline":
					choice.Action, choice.ApproveSSL, choice.NoConcurrentTrustEdits = "cancel", false, false
				case "wrong-plan":
					choice.PlanID = "install-v1." + strings.Repeat("f", 32)
				case "generic-digest":
					choice.PreviewSHA256 = preview.PreviewSHA256
				case "wrong-fingerprint":
					choice.Fingerprint = strings.Repeat("f", 64)
				case "no-ack":
					choice.NoConcurrentTrustEdits = false
				case "callback-error":
					return choice, errors.New("DO-NOT-ECHO")
				}
				return choice, nil
			}, boundary)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || response.Stage != "failed" || response.FirstProgress == nil ||
				response.FirstProgress.Step != "trust-consent" || !response.FirstProgress.RecoveryPrepared || response.FirstProgress.SSLVerified ||
				native.writes != 0 || launchd.bootstraps != 0 {
				t.Fatal("separate trust refusal widened approval or hid partial state", err)
			}
			if WriteSetupApplyResponse(&bytes.Buffer{}, response) != nil {
				t.Fatal("partial refusal not valid")
			}
			for _, name := range []string{path.Join(session.state.environment.Platform.HomeDir, "Library/LaunchAgents"), path.Join(session.state.preview.Plan.Runtime.StateDir, "auth/bootstrap")} {
				if _, err := os.Lstat(name); !os.IsNotExist(err) {
					t.Fatal("trust refusal dispatched dependent", err)
				}
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestSetupFirstBoundaryLostOutputRetainsPartialReceiptAndNeverReplays(t *testing.T) {
	for _, stage := range []string{"private", "trust", "service-files", "service-start", "manifest", "clients"} {
		t.Run(stage, func(t *testing.T) {
			session, preview, boundary, native, launchd := setupFirstBoundaryFixture(t)
			fault := func(string) error { return errors.New("DO-NOT-ECHO") }
			switch stage {
			case "private":
				boundary.private.checkpoint = fault
			case "trust":
				boundary.trust.checkpoint = fault
			case "service-files":
				boundary.serviceFiles.checkpoint = fault
			case "service-start":
				boundary.serviceStart.checkpoint = fault
			case "manifest":
				boundary.manifest.checkpoint = fault
			case "clients":
				boundary.clients.checkpoint = fault
			}
			response, err := session.apply(context.Background(), setupFirstEffects(preview), func(ctx context.Context, preview SetupApplyResponse) (SetupSSLTrustChoice, error) {
				return setupFirstSSL(preview), nil
			}, boundary)
			if err == nil || response.FirstProgress == nil || response.Stage != "failed" || WriteSetupApplyResponse(&bytes.Buffer{}, response) != nil {
				t.Fatal("failed first phase hid receipts or gave invalid frame", err)
			}
			writes, starts := native.writes, launchd.bootstraps
			if _, err := session.apply(context.Background(), setupFirstEffects(preview), nil, boundary); err == nil || native.writes != writes || launchd.bootstraps != starts {
				t.Fatal("failed session replayed phase")
			}
		})
	}
}

func TestSetupFirstBoundaryActualLeaseFallsBackWithoutStoppingForeignListener(t *testing.T) {
	environment, original, lease, _, _, _ := firstWorkflowFixture(t)
	_ = lease.Close()
	foreign, err := net.Listen("tcp4", PreferredManagedListen)
	if err != nil {
		// A real unrelated owner can already occupy this exact port. Never stop it.
		if !strings.Contains(err.Error(), "address already in use") {
			t.Fatal(err)
		}
	} else {
		defer foreign.Close()
	}
	session, preview, err := beginSetupApply(context.Background(), environment, SetupReadRequest{Version: ModelVersion, Discovery: original.preview.discoveryRequest},
		&endpointBinderFixture{steps: []endpointBindStep{{listener: &endpointListenerFixture{address: PreferredManagedListen}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if preview.Preview.Plan.Runtime.Listen == PreferredManagedListen || preview.Preview.Plan.Runtime.Origin != "https://"+preview.Preview.Plan.Runtime.Listen ||
		preview.PreviewSHA256 != setupPreviewDigest(*preview.Preview) || session.ExpiresAt() != session.state.preview.Plan.ExpiresAt {
		t.Fatal("actual bind race did not rederive unpublished preview")
	}
	if listener, err := net.Listen("tcp4", preview.Preview.Plan.Runtime.Listen); err == nil {
		listener.Close()
		t.Fatal("child did not retain advertised socket")
	}
	if foreign != nil {
		if conn, err := net.Dial("tcp4", foreign.Addr().String()); err != nil {
			t.Fatal("foreign listener stopped")
		} else {
			conn.Close()
		}
	}
	choice := setupFirstEffects(preview)
	choice.Action, choice.ApproveEffects = "cancel", false
	if _, err := session.Apply(context.Background(), choice, nil); err != nil {
		t.Fatal(err)
	}
	public, _ := json.Marshal(session)
	if bytes.Contains(public, []byte("listener")) || bytes.Contains(public, []byte("state_dir")) {
		t.Fatal("session leaked lease authority")
	}
}
