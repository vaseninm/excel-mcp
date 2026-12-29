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
)

// Give resumable installations an isolated high port before any publication.
// A separate test deliberately covers 3000's actual probe/reserve race. Other
// test binaries must not accidentally occupy this fixture's published origin.
func isolatedFirstResumeWorkflowFixture(t *testing.T) (DiscoveryEnvironment, *ApprovedSetupPreview, *EndpointLease, firstWorkflowBoundary, *macTrustFixture, *firstStartLaunchdFixture) {
	t.Helper()
	env, original, oldLease, boundary, native, launchd := firstWorkflowFixture(t)
	_ = oldLease.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	lease := &EndpointLease{listener: listener, endpoint: EndpointCandidate{Listen: listener.Addr().String(), Origin: "https://" + listener.Addr().String()}}
	t.Cleanup(func() { _ = lease.Close() })
	preview, err := RebindUnpublishedPreview(original.preview, lease, env.Clock())
	if err != nil {
		t.Fatal(err)
	}
	approval, err := ApproveSetupPreview(preview, env.Platform, env.Clock())
	if err != nil {
		t.Fatal(err)
	}
	return env, approval, lease, boundary, native, launchd
}

func TestPreparedFirstResumeReusesCommittedTrustAndPlistWithoutReplay(t *testing.T) {
	for _, stage := range []string{"trust-committed", "ownership-committed", "directory-committed", "service-ownership-committed"} {
		t.Run(stage, func(t *testing.T) {
			env, original, lease, boundary, native, launchd := isolatedFirstResumeWorkflowFixture(t)
			fail := func(point string) error {
				if point == stage {
					return errors.New("fixture interrupted")
				}
				return nil
			}
			if stage == "trust-committed" || stage == "ownership-committed" {
				boundary.trust.checkpoint = fail
			} else {
				boundary.serviceFiles.checkpoint = fail
			}
			result, err := applyApprovedFirstSetup(context.Background(), env, original, lease, firstWorkflowApprove, boundary)
			if err == nil || result.ConfigurationComplete || native.writes != 1 || launchd.bootstraps != 0 {
				t.Fatal("fixture did not interrupt a committed pre-start phase", err)
			}
			_ = lease.Close()
			state, err := OpenPrivateState(env.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			before, err := state.Load()
			_ = state.Close()
			if err != nil {
				t.Fatal(err)
			}
			protected := firstPreparationProtectedFiles(t, before)
			boundary.trust.checkpoint, boundary.serviceFiles.checkpoint = nil, nil
			session, preview, err := BeginSetupApply(context.Background(), env, SetupReadRequest{Version: ModelVersion, Discovery: original.preview.discoveryRequest})
			if err != nil {
				t.Fatal("fresh committed-prefix continuation", err)
			}
			defer session.Close()
			if !preview.ResumePrepared || WriteSetupApplyResponse(&bytes.Buffer{}, preview) != nil {
				t.Fatal("committed prefix lost resumed scope")
			}
			final, err := session.apply(context.Background(), setupFirstEffects(preview), func(_ context.Context, ssl SetupApplyResponse) (SetupSSLTrustChoice, error) {
				return setupFirstSSL(ssl), nil
			}, boundary)
			if err != nil || final.Stage != "configured-waiting-for-activation" || native.writes != 1 || launchd.bootstraps != 1 {
				t.Fatal("committed prefix replayed or failed", err, final.FirstProgress.Step)
			}
			checkPairProtected(t, protected)
		})
	}
}

// Declining the macOS password window applied nothing. Setup must be able to
// continue with a fresh approval, however many times the window was declined.
func TestPreparedFirstResumeContinuesAfterDeclinedSystemAuthorization(t *testing.T) {
	env, original, lease, boundary, native, launchd := isolatedFirstResumeWorkflowFixture(t)
	native.applyErr = errors.New("fixture declined authorization")
	if _, err := applyApprovedFirstSetup(context.Background(), env, original, lease, firstWorkflowApprove, boundary); err == nil || native.writes != 1 {
		t.Fatal("fixture did not decline authorization", err)
	}
	_ = lease.Close()
	request := SetupReadRequest{Version: ModelVersion, Discovery: original.preview.discoveryRequest}
	resume := func() (SetupApplyResponse, error) {
		session, preview, err := BeginSetupApply(context.Background(), env, request)
		if err != nil {
			t.Fatal("declined authorization blocked continuation", err)
		}
		defer session.Close()
		if !preview.ResumePrepared {
			t.Fatal("continuation lost resumed scope")
		}
		return session.apply(context.Background(), setupFirstEffects(preview), func(_ context.Context, ssl SetupApplyResponse) (SetupSSLTrustChoice, error) {
			return setupFirstSSL(ssl), nil
		}, boundary)
	}
	if response, err := resume(); err == nil || response.Stage != "failed" || native.writes != 2 || launchd.bootstraps != 0 || WriteSetupApplyResponse(&bytes.Buffer{}, response) != nil {
		t.Fatal("second refusal was not reported", err)
	}
	native.applyErr = nil
	if response, err := resume(); err != nil || response.Stage != "configured-waiting-for-activation" || native.writes != 3 || launchd.bootstraps != 1 {
		t.Fatal("continuation did not finish", err, response.Stage)
	}
	session, noOp, err := BeginSetupApply(context.Background(), env, request)
	if err != nil || !noOp.Preview.Noop {
		t.Fatal("finished setup is not healthy", err)
	}
	_ = session.Close()
}

// A partial or unknown native result still needs review, never a new attempt.
func TestPreparedFirstResumeKeepsPartialSystemTrustForReview(t *testing.T) {
	env, original, lease, boundary, native, _ := isolatedFirstResumeWorkflowFixture(t)
	native.applyErr = errors.New("fixture partial import")
	native.applyHook = func(TrustTarget, TrustProof, TrustConsent) {
		native.current.Proof = TrustProof{CertificatePresent: true, CertificateIdentity: "native:partial-import"}
	}
	if _, err := applyApprovedFirstSetup(context.Background(), env, original, lease, firstWorkflowApprove, boundary); err == nil {
		t.Fatal("fixture did not stop")
	}
	_ = lease.Close()
	if session, _, err := BeginSetupApply(context.Background(), env, SetupReadRequest{Version: ModelVersion, Discovery: original.preview.discoveryRequest}); err == nil || session != nil {
		t.Fatal("partial native trust was treated as declined")
	}
}

func TestPreparedFirstResumeChangedNativeTrustOrPlistNeverReplays(t *testing.T) {
	for _, mode := range []string{"trust-changed", "plist-inode", "pending-handoff"} {
		t.Run(mode, func(t *testing.T) {
			env, original, lease, boundary, native, launchd := isolatedFirstResumeWorkflowFixture(t)
			if mode == "pending-handoff" {
				boundary.serviceStart.checkpoint = func(point string) error {
					if point == "handoff-prepared" {
						return errors.New("fixture interruption")
					}
					return nil
				}
			} else {
				boundary.serviceFiles.checkpoint = func(point string) error {
					if point == "service-ownership-committed" {
						return errors.New("fixture interruption")
					}
					return nil
				}
			}
			if _, err := applyApprovedFirstSetup(context.Background(), env, original, lease, firstWorkflowApprove, boundary); err == nil {
				t.Fatal("fixture did not interrupt")
			}
			_ = lease.Close()
			state, err := OpenPrivateState(env.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			before, err := state.Load()
			_ = state.Close()
			if err != nil {
				t.Fatal(err)
			}
			protected := firstPreparationProtectedFiles(t, before)
			session, preview, err := BeginSetupApply(context.Background(), env, SetupReadRequest{Version: ModelVersion, Discovery: original.preview.discoveryRequest})
			if mode == "pending-handoff" {
				if err == nil || session != nil || launchd.bootstraps != 0 {
					t.Fatal("recorded handoff was treated as a new first start")
				}
				checkPairProtected(t, protected)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			if mode == "trust-changed" {
				native.current.Proof.RecordSHA256 = contentDigest([]byte("changed native record"))
			} else {
				files, err := NewLocalLaunchAgentFiles(before.Runtime, env.Platform)
				if err != nil {
					t.Fatal(err)
				}
				file := files.Agent().Path
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(file, path.Join(env.Platform.HomeDir, "saved-plist")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			boundary.serviceFiles.checkpoint = nil
			result, err := session.apply(context.Background(), setupFirstEffects(preview), func(_ context.Context, ssl SetupApplyResponse) (SetupSSLTrustChoice, error) {
				return setupFirstSSL(ssl), nil
			}, boundary)
			if err == nil || result.Stage != "failed" || native.writes != 1 || launchd.bootstraps != 0 {
				t.Fatal("changed native outcome was replayed or completed")
			}
			state, err = OpenPrivateState(env.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			after, err := state.Load()
			_ = state.Close()
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("refused resume changed ownership metadata")
			}
			checkPairProtected(t, protected)
		})
	}
}

func preparedResumeFixture(t *testing.T) (DiscoveryEnvironment, DiscoveryRequest, Snapshot, firstWorkflowBoundary, *macTrustFixture, *firstStartLaunchdFixture) {
	t.Helper()
	environment, original, lease, boundary, native, launchd := isolatedFirstResumeWorkflowFixture(t)
	result, err := applyApprovedFirstSetup(context.Background(), environment, original, lease, func(context.Context, FirstSSLTrustPreview) (FirstSSLTrustChoice, error) {
		return FirstSSLTrustChoice{}, nil
	}, boundary)
	if err == nil || result.Stage != "trust-consent" || !result.Preparation.RecoveryPrepared || native.writes != 0 || launchd.bootstraps != 0 {
		t.Fatal("fixture did not retain only private preparation")
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	return environment, original.preview.discoveryRequest, result.Preparation.Snapshot, boundary, native, launchd
}

func TestPreparedFirstResumeFreshApprovalCompletesWithoutRegeneratingKeys(t *testing.T) {
	env, request, before, boundary, native, launchd := preparedResumeFixture(t)
	protected := firstPreparationProtectedFiles(t, before)
	state, openErr := OpenPrivateState(env.Platform, nil, false)
	if openErr != nil {
		t.Fatal("fixture lock", openErr)
	}
	publication, runtimeDecision, installationDecision, statusErr := state.InitialPublicationStatus()
	if statusErr != nil || publication.Phase != EffectCommitted || runtimeDecision.Phase != EffectCommitted || installationDecision.Phase != EffectCommitted {
		t.Fatal("fixture lacks native private publication proofs", statusErr)
	}
	_ = state.Close()
	_, keyErr := preparedResumeKeys(env, before.Runtime, true)
	if keyErr != nil {
		t.Fatal("fixture key proofs", keyErr)
	}
	session, preview, err := BeginSetupApply(context.Background(), env, SetupReadRequest{Version: ModelVersion, Discovery: request})
	if err != nil {
		t.Fatal("fresh continuation preview", err)
	}
	defer session.Close()
	if !preview.FirstInstall || !preview.ResumePrepared || !preview.Preview.ResumePrepared || !session.ResumePrepared() ||
		preview.Preview.Plan.BasedOnGeneration != before.Runtime.Generation || preview.Preview.Plan.Runtime.Listen != before.Runtime.Listen ||
		WriteSetupApplyResponse(&bytes.Buffer{}, preview) != nil {
		t.Fatal("continuation did not describe reused protected state")
	}
	if _, err := ApproveSetupPreview(*preview.Preview, env.Platform, env.Clock()); err == nil {
		t.Fatal("public preview became continuation authority")
	}
	if _, _, err := BeginSetupClientApply(context.Background(), env, SetupReadRequest{Version: ModelVersion, Discovery: request}); err == nil {
		t.Fatal("add-client scope accepted missing prerequisites")
	}
	var roundtrip SetupApplySession
	raw, _ := json.Marshal(session)
	_ = json.Unmarshal(raw, &roundtrip)
	if _, err := roundtrip.Apply(context.Background(), setupFirstEffects(preview), nil); err == nil {
		t.Fatal("serialized session gained authority")
	}
	trustChoices := 0
	response, err := session.apply(context.Background(), setupFirstEffects(preview), func(_ context.Context, ssl SetupApplyResponse) (SetupSSLTrustChoice, error) {
		trustChoices++
		if !ssl.ResumePrepared || ssl.PlanID != preview.PlanID || WriteSetupApplyResponse(&bytes.Buffer{}, ssl) != nil {
			t.Fatal("continuation lost separate trust scope")
		}
		return setupFirstSSL(ssl), nil
	}, boundary)
	if err != nil || response.Stage != "configured-waiting-for-activation" || !response.ResumePrepared || !response.FirstProgress.complete() ||
		trustChoices != 1 || native.writes != 1 || launchd.bootstraps != 1 || WriteSetupApplyResponse(&bytes.Buffer{}, response) != nil {
		t.Fatal("continuation failed or hid partial state", err, response.Stage)
	}
	checkPairProtected(t, protected)
	if _, err := session.apply(context.Background(), setupFirstEffects(preview), nil, boundary); err == nil {
		t.Fatal("consumed continuation replayed")
	}
	checkPairProtected(t, protected)
	_ = session.Close()
	rerun, noOp, err := BeginSetupApply(context.Background(), env, SetupReadRequest{Version: ModelVersion, Discovery: request})
	if err != nil {
		t.Fatal("healthy fresh rerun", err)
	}
	defer rerun.Close()
	if noOp.FirstInstall || noOp.ResumePrepared || !noOp.Preview.Noop {
		t.Fatal("healthy rerun became first-install continuation")
	}
	final, err := rerun.Apply(context.Background(), setupFirstEffects(noOp), nil)
	if err != nil || final.Stage != "clients-configured" || len(final.Changed) != 0 || native.writes != 1 || launchd.bootstraps != 1 {
		t.Fatal("healthy rerun changed configuration", err)
	}
	checkPairProtected(t, protected)
}

func TestPreparedFirstResumeRefusesChangedKeysExpiredApprovalAndOccupiedOrigin(t *testing.T) {
	for _, mode := range []string{"cancel", "expiry", "tampered", "owner-inode", "recovery-inode", "occupied", "unrecorded-data", "old-choice"} {
		t.Run(mode, func(t *testing.T) {
			env, request, before, boundary, native, launchd := preparedResumeFixture(t)
			protected := firstPreparationProtectedFiles(t, before)
			if mode == "occupied" {
				foreign, err := net.Listen("tcp4", before.Runtime.Listen)
				if err != nil {
					t.Fatal(err)
				}
				defer foreign.Close()
				if session, _, err := BeginSetupApply(context.Background(), env, SetupReadRequest{Version: ModelVersion, Discovery: request}); err == nil || session != nil {
					t.Fatal("published origin moved around foreign listener")
				}
				conn, err := net.Dial("tcp4", before.Runtime.Listen)
				if err != nil {
					t.Fatal("foreign listener stopped")
				}
				_ = conn.Close()
				checkPairProtected(t, protected)
				return
			}
			if mode == "unrecorded-data" {
				if err := os.WriteFile(path.Join(before.Runtime.StateDir, "unrecorded"), []byte("retain"), 0o600); err != nil {
					t.Fatal(err)
				}
				if _, _, err := BeginSetupApply(context.Background(), env, SetupReadRequest{Version: ModelVersion, Discovery: request}); err == nil {
					t.Fatal("unrecorded partial state adopted")
				}
				checkPairProtected(t, protected)
				return
			}
			clock := env.Clock
			var later time.Time
			env.Clock = func() time.Time {
				if !later.IsZero() {
					return later
				}
				return clock()
			}
			session, preview, err := BeginSetupApply(context.Background(), env, SetupReadRequest{Version: ModelVersion, Discovery: request})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			choice := setupFirstEffects(preview)
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "expiry":
				later = session.ExpiresAt()
			case "tampered":
				choice.PreviewSHA256 = contentDigest([]byte("wrong"))
			case "old-choice":
				choice.PlanID = before.Runtime.InstallationID
			case "owner-inode", "recovery-inode":
				name := "auth/pairing.json"
				if mode == "recovery-inode" {
					name = "recovery/signing-keyring.json"
				}
				file := path.Join(before.Runtime.StateDir, name)
				if err := os.Rename(file, path.Join(env.Platform.HomeDir, "saved-"+mode)); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, protected[file], 0o600); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			response, err := session.apply(context.Background(), choice, func(context.Context, SetupApplyResponse) (SetupSSLTrustChoice, error) {
				calls++
				return SetupSSLTrustChoice{}, nil
			}, boundary)
			if mode == "cancel" {
				if err != nil || response.Stage != "cancelled" {
					t.Fatal("fresh cancel failed", err)
				}
			} else if err == nil {
				t.Fatal("invalid continuation accepted")
			}
			if calls != 0 || native.writes != 0 || launchd.bootstraps != 0 {
				t.Fatal("refused continuation dispatched dependent effects")
			}
			checkPairProtected(t, protected)
			state, err := OpenPrivateState(env.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			after, err := state.Load()
			_ = state.Close()
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("refused continuation changed private pair")
			}
		})
	}
}
