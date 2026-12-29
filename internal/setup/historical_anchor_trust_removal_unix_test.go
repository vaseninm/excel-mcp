//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

type historicalRemovalFixtureHelper struct {
	review       *historicalAnchorReviewHelper
	calls        int
	lost         bool
	beforeRemove func()
}

func (helper *historicalRemovalFixtureHelper) run(ctx context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
	var request macTrustRequest
	if json.Unmarshal(raw, &request) != nil {
		helper.review.t.Fatal("invalid removal request")
	}
	if request.Action == "observe" {
		return helper.review.run(ctx, executable, raw, applying)
	}
	if request.Action != "remove_ssl" || !applying || executable != helper.review.facts.proofs.Helper.Path ||
		request.Target != helper.review.facts.oldTarget || request.Target == helper.review.facts.newTarget ||
		request.Before == nil || *request.Before != helper.review.old.Proof || request.Consent != nil || request.RemovalConsent == nil ||
		request.RemovalConsent.Target != request.Target || !request.RemovalConsent.valid(time.Now().UTC()) ||
		!bytes.Equal(request.CA, helper.review.facts.oldCA) || !bytes.Equal(request.Leaf, helper.review.facts.oldLeaf) || bytes.Contains(raw, []byte("PRIVATE KEY")) {
		helper.review.t.Fatal("historical removal expanded authority")
	}
	helper.calls++
	if helper.beforeRemove != nil {
		helper.beforeRemove()
	}
	helper.review.old.Proof.RecordPresent = false
	helper.review.old.Proof.RecordIdentity, helper.review.old.Proof.RecordSHA256 = "", ""
	helper.review.old.Rules = nil
	if helper.lost {
		return nil, ErrTrustOutcome
	}
	return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &helper.review.old})
}

func historicalRemovalFixture(t *testing.T) (Platform, *historicalRemovalFixtureHelper, historicalAnchorTrustBoundary) {
	t.Helper()
	platform, _, review, boundary, _ := historicalAnchorReviewFixture(t, true)
	helper := &historicalRemovalFixtureHelper{review: review}
	boundary.run = helper.run
	return platform, helper, boundary
}

func beginHistoricalRemovalFixture(t *testing.T, platform Platform, boundary historicalAnchorTrustBoundary, reconcile bool) (*HistoricalAnchorTrustRemovalSession, HistoricalAnchorTrustRemovalPreview, string) {
	t.Helper()
	session, preview, sha, err := beginHistoricalAnchorTrustRemoval(context.Background(), platform, func() time.Time { return time.Now().UTC() }, rand.Reader, boundary, reconcile)
	if err != nil {
		t.Fatal("begin historical removal", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, preview, sha
}

func historicalRemovalChoice(preview HistoricalAnchorTrustRemovalPreview, sha string) SSLTrustRemovalChoice {
	return SSLTrustRemovalChoice{Version: ModelVersion, Action: "approve-ssl-removal", PlanID: preview.PlanID,
		PreviewSHA256: sha, ApproveRemoval: true, NoConcurrentTrustEdits: true}
}

func readHistoricalRemovalFixture(t *testing.T, platform Platform) (historicalAnchorTrustRemovalRecord, FileStamp) {
	t.Helper()
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	state.mu.Lock()
	defer state.mu.Unlock()
	pair, _, err := readInitialPublication(state.directory, platform)
	if err != nil {
		t.Fatal(err)
	}
	_, bundle, ssl, err := nativeAnchorSelection(state.directory, platform, pair)
	if err != nil {
		t.Fatal(err)
	}
	record, stamp, err := readHistoricalAnchorTrustRemovalLocked(state, pair, bundle, ssl)
	if err != nil {
		t.Fatal(err)
	}
	names, err := ownedTLSRecoveryNames(state, pair)
	if err != nil || !names[historicalAnchorTrustRemovalName(bundle.Generation)] {
		t.Fatal("receipt recovery provenance", err)
	}
	return record, stamp
}

func TestHistoricalAnchorTrustRemovalKeepsNewOwnershipAndAllOtherState(t *testing.T) {
	platform, helper, boundary := historicalRemovalFixture(t)
	before := maintenanceFixtureTree(t, platform.HomeDir)
	session, preview, sha := beginHistoricalRemovalFixture(t, platform, boundary, false)
	assertMaintenanceFixtureTree(t, platform.HomeDir, before)
	if preview.Scope != "remove-historical-owned-user-ssl-record-only" || preview.Fingerprint != helper.review.facts.oldTarget.Fingerprint ||
		preview.ReplacementFingerprint != helper.review.facts.newTarget.Fingerprint || !preview.CANotAfter.Before(preview.CreatedAt) || !preview.NoAtomicTrustCAS || helper.calls != 0 {
		t.Fatal("incorrect historical scope")
	}
	result, err := RemoveApprovedHistoricalAnchorTrust(context.Background(), session, historicalRemovalChoice(preview, sha))
	if err != nil || !result.IntentRecorded || !result.NativeDispatched || !result.RemovalCommitted || result.EffectPending || result.OwnershipPending || helper.calls != 1 {
		t.Fatal("historical removal", result, err)
	}
	record, _ := readHistoricalRemovalFixture(t, platform)
	if record.Phase != EffectCommitted || record.After == nil || record.AcknowledgedAt == nil || !removedSSLProof(record.Before, *record.After) ||
		!reflect.DeepEqual(record.Install, helper.review.facts.oldEffect) || record.Runtime.TLS.CA != helper.review.facts.newTarget.Certificate.Path {
		t.Fatal("missing exact removal receipt")
	}
	after := maintenanceFixtureTree(t, platform.HomeDir)
	delete(after, path.Join(record.Runtime.StateDir, historicalAnchorTrustRemovalName(record.Runtime.TLS.AnchorGeneration)))
	if len(after) != len(before) {
		t.Fatal("removal changed non-receipt membership")
	}
	for name, node := range before {
		current, ok := after[name]
		if !ok || !os.SameFile(node.info, current.info) || node.info.Mode() != current.info.Mode() || !bytes.Equal(node.data, current.data) {
			t.Fatal("removal changed non-receipt private state", name)
		}
	}
	copy := *session
	if _, err := RemoveApprovedHistoricalAnchorTrust(context.Background(), &copy, historicalRemovalChoice(preview, sha)); err == nil || helper.calls != 1 {
		t.Fatal("copied session replay")
	}
	if _, _, _, err := beginHistoricalAnchorTrustRemoval(context.Background(), platform, func() time.Time { return time.Now().UTC() }, rand.Reader, boundary, false); err == nil {
		t.Fatal("recorded removal became another native attempt")
	}
	fresh, freshPreview, freshSHA := beginHistoricalRemovalFixture(t, platform, boundary, true)
	classified, err := ReconcileApprovedHistoricalAnchorTrustRemoval(context.Background(), fresh, SetupApplyChoice{Version: ModelVersion,
		Action: "approve-effects", PlanID: freshPreview.PlanID, PreviewSHA256: freshSHA, ApproveEffects: true})
	if err != nil || !classified.RemovalCommitted || classified.Phase != EffectCommitted || helper.calls != 1 {
		t.Fatal("fresh committed classification", classified, err)
	}
}

func TestHistoricalAnchorTrustRemovalClassifiesLostRepliesAndAcknowledgedCrashesWithoutReplay(t *testing.T) {
	for _, mode := range []string{"before-native", "lost-native-reply", "before-ack", "after-ack", "after-commit"} {
		t.Run(mode, func(t *testing.T) {
			platform, helper, boundary := historicalRemovalFixture(t)
			session, preview, sha := beginHistoricalRemovalFixture(t, platform, boundary, false)
			point := map[string]string{"before-native": "before-native-removal", "before-ack": "native-removal-returned", "after-ack": "removal-acknowledged", "after-commit": "removal-committed"}[mode]
			session.native.checkpoint = func(actual string) error {
				if actual == point {
					return ErrStateDurability
				}
				return nil
			}
			helper.lost = mode == "lost-native-reply"
			if _, err := RemoveApprovedHistoricalAnchorTrust(context.Background(), session, historicalRemovalChoice(preview, sha)); err == nil {
				t.Fatal("injected failure was hidden")
			}
			expectedCalls := 1
			if mode == "before-native" {
				expectedCalls = 0
			}
			if helper.calls != expectedCalls {
				t.Fatal("unexpected removal calls", helper.calls)
			}
			recorded, _ := readHistoricalRemovalFixture(t, platform)
			if _, _, _, err := beginHistoricalAnchorTrustRemoval(context.Background(), platform, func() time.Time { return time.Now().UTC() }, rand.Reader, boundary, false); err == nil {
				t.Fatal("pending attempt replay")
			}
			fresh, next, digest := beginHistoricalRemovalFixture(t, platform, boundary, true)
			result, err := ReconcileApprovedHistoricalAnchorTrustRemoval(context.Background(), fresh, SetupApplyChoice{Version: ModelVersion, Action: "approve-effects",
				PlanID: next.PlanID, PreviewSHA256: digest, ApproveEffects: true})
			want := EffectUnknown
			if mode == "before-native" {
				want = EffectNotApplied
			}
			if mode == "after-ack" || mode == "after-commit" {
				want = EffectCommitted
			}
			if err != nil || result.Phase != want || helper.calls != expectedCalls {
				t.Fatal("classification", result, want, err)
			}
			final, _ := readHistoricalRemovalFixture(t, platform)
			if final.Consent != recorded.Consent || !reflect.DeepEqual(final.Install, recorded.Install) || !reflect.DeepEqual(final.AcknowledgedAt, recorded.AcknowledgedAt) ||
				want == EffectUnknown && final.After != nil {
				t.Fatal("classifier fabricated authority or ACK")
			}
		})
	}
}

func TestHistoricalAnchorTrustRemovalRejectsStaleChoicesAndChangesBeforeDispatch(t *testing.T) {
	platform, helper, boundary := historicalRemovalFixture(t)
	before := maintenanceFixtureTree(t, platform.HomeDir)
	for _, mode := range []string{"cancel", "digest", "no-acknowledgment", "expiry", "old-edited", "replacement-untrusted", "wrong-service"} {
		t.Run(mode, func(t *testing.T) {
			session, preview, sha := beginHistoricalRemovalFixture(t, platform, boundary, false)
			choice := historicalRemovalChoice(preview, sha)
			old, current := helper.review.old, helper.review.current
			defer func() { helper.review.old, helper.review.current = old, current }()
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveRemoval = "cancel", false
			case "digest":
				choice.PreviewSHA256 = strings.Repeat("a", 64)
			case "no-acknowledgment":
				choice.NoConcurrentTrustEdits = false
			case "expiry":
				session.native.boundary.clock = func() time.Time { return preview.ExpiresAt }
			case "old-edited":
				helper.review.old.Proof.RecordSHA256 = strings.Repeat("a", 64)
			case "replacement-untrusted":
				helper.review.current.SystemSSLVerified = false
			case "wrong-service":
				session.native.job.ProcessID++
			}
			result, err := RemoveApprovedHistoricalAnchorTrust(context.Background(), session, choice)
			if mode == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("cancel", result, err)
				}
			} else if err == nil {
				t.Fatal("unsafe choice accepted")
			}
			if helper.calls != 0 || result.IntentRecorded || result.NativeDispatched {
				t.Fatal("effect before valid choice")
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, before)
		})
	}
}

func TestHistoricalAnchorTrustRemovalReceiptCannotBecomeCurrentUninstallConsent(t *testing.T) {
	platform, helper, boundary := historicalRemovalFixture(t)
	session, preview, sha := beginHistoricalRemovalFixture(t, platform, boundary, false)
	session.native.checkpoint = func(point string) error {
		if point == "removal-acknowledged" {
			return ErrStateDurability
		}
		return nil
	}
	_, err := RemoveApprovedHistoricalAnchorTrust(context.Background(), session, historicalRemovalChoice(preview, sha))
	if !errors.Is(err, ErrStateDurability) {
		t.Fatal(err)
	}
	record, _ := readHistoricalRemovalFixture(t, platform)
	for _, mode := range []string{"active-target", "no-ack", "extended-consent", "changed-selection", "unknown-phase"} {
		copy := record
		switch mode {
		case "active-target":
			copy.Consent.Target = helper.review.facts.newTarget
		case "no-ack":
			copy.AcknowledgedAt = nil
		case "extended-consent":
			copy.Consent.ExpiresAt = copy.Consent.ExpiresAt.Add(time.Hour)
		case "changed-selection":
			copy.Selection.Identity = "other-inode"
		case "unknown-phase":
			copy.Phase = "invented"
		}
		if copy.validate(helper.review.facts.pair, helper.review.facts.bundle, helper.review.facts.ssl, platform) == nil {
			t.Fatal("invalid receipt", mode)
		}
	}
	raw, err := json.Marshal(session)
	if err != nil || bytes.Contains(raw, []byte("removal_consent")) || bytes.Contains(raw, []byte("record_identity")) {
		t.Fatal("serialized native authority")
	}
	previewRaw, _ := json.Marshal(preview)
	var decoded HistoricalAnchorTrustRemovalPreview
	if decode(bytes.NewReader(previewRaw), &decoded) != nil || !reflect.DeepEqual(decoded, preview) {
		t.Fatal("preview is incompatible with strict bounded codec")
	}
	for _, raw := range [][]byte{append([]byte(`{"Version":1,`), previewRaw[1:]...), append(previewRaw, []byte(` {}`)...)} {
		if decode(bytes.NewReader(raw), &decoded) == nil {
			t.Fatal("untrusted preview accepted")
		}
	}
}

func TestHistoricalAnchorTrustRemovalPreparedGuardAndFreshClassificationAfterConsentExpiry(t *testing.T) {
	for _, mode := range []string{"changed-helper-at-preparation", "changed-old-before-dispatch", "late-replacement-failure", "classify-after-expiry"} {
		t.Run(mode, func(t *testing.T) {
			platform, helper, boundary := historicalRemovalFixture(t)
			session, preview, sha := beginHistoricalRemovalFixture(t, platform, boundary, false)
			prepared := false
			session.native.checkpoint = func(point string) error {
				if mode == "changed-helper-at-preparation" && point == "receipt-prepared" && !prepared {
					prepared = true
					repairReplaceFixture(t, helper.review.facts.proofs.Helper.Path)
				}
				if mode == "changed-old-before-dispatch" && point == "removal-intent-committed" {
					helper.review.old.Proof.RecordSHA256 = strings.Repeat("a", 64)
				}
				if mode == "classify-after-expiry" && point == "removal-acknowledged" {
					return ErrStateDurability
				}
				return nil
			}
			if mode == "late-replacement-failure" {
				helper.beforeRemove = func() { helper.review.current.SystemSSLVerified = false }
			}
			result, err := RemoveApprovedHistoricalAnchorTrust(context.Background(), session, historicalRemovalChoice(preview, sha))
			if err == nil || result.RemovalCommitted {
				t.Fatal("unsafe/partial removal committed", result, err)
			}
			if mode == "changed-helper-at-preparation" || mode == "changed-old-before-dispatch" {
				if helper.calls != 0 || result.NativeDispatched {
					t.Fatal("changed before proof dispatched")
				}
				return
			}
			if helper.calls != 1 {
				t.Fatal("native effect count", helper.calls)
			}
			if mode == "late-replacement-failure" {
				record, _ := readHistoricalRemovalFixture(t, platform)
				if record.Phase != EffectIntent || record.After == nil {
					t.Fatal("lost acknowledged partial proof")
				}
				return
			}
			clock := func() time.Time { return preview.ExpiresAt.Add(time.Minute) }
			fresh, next, digest, err := beginHistoricalAnchorTrustRemoval(context.Background(), platform, clock, rand.Reader, boundary, true)
			if err != nil {
				t.Fatal("fresh after expiry", err)
			}
			defer fresh.Close()
			classified, err := ReconcileApprovedHistoricalAnchorTrustRemoval(context.Background(), fresh, SetupApplyChoice{Version: ModelVersion,
				Action: "approve-effects", PlanID: next.PlanID, PreviewSHA256: digest, ApproveEffects: true})
			if err != nil || !classified.RemovalCommitted || helper.calls != 1 {
				t.Fatal("fresh classification", classified, err)
			}
			record, _ := readHistoricalRemovalFixture(t, platform)
			if record.Consent.ExpiresAt != preview.ExpiresAt || !record.AcknowledgedAt.Before(preview.ExpiresAt) || !record.UpdatedAt.After(preview.ExpiresAt) {
				t.Fatal("classification refreshed old native consent")
			}
		})
	}
}
