//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func anchorSSLChoice(preview ExpiredAnchorSSLTrustPreview, sha string) SetupSSLTrustChoice {
	return SetupSSLTrustChoice{Version: ModelVersion, Action: "approve-ssl", PlanID: preview.PlanID, PreviewSHA256: sha,
		Fingerprint: preview.SSL.Fingerprint, ApproveSSL: true, NoConcurrentTrustEdits: true}
}

type anchorSSLHelperFixture struct {
	current MacTrustObservation
	calls   int
	writes  int
	onCall  func(macTrustRequest)
}

func installAnchorSSLHelperFixture(t *testing.T, session *ExpiredAnchorSSLTrustSession) *anchorSSLHelperFixture {
	t.Helper()
	target := session.native.observer.target
	helper := &anchorSSLHelperFixture{current: MacTrustObservation{Fingerprint: target.Fingerprint, UserID: target.UserID, Domain: "user"}}
	session.native.observer.run = func(ctx context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
		helper.calls++
		var request macTrustRequest
		if json.Unmarshal(raw, &request) != nil || executable != session.native.observer.helper.Path || request.Target != target ||
			contentDigest(request.CA) != target.Fingerprint || len(request.Leaf) == 0 || request.RemovalConsent != nil || bytes.Contains(raw, []byte("PRIVATE KEY")) {
			t.Fatal("foreign/private native request")
		}
		switch request.Action {
		case "observe":
			if applying || request.Before != nil || request.Consent != nil {
				t.Fatal("observation gained write authority")
			}
		case "apply_ssl":
			if !applying || request.Before == nil || request.Consent == nil || request.Consent.Target != target {
				t.Fatal("missing separate native consent")
			}
			record, _, err := readAnchorSSLTrustRecord(session.native.observer.publication.candidate.state, session.native.observer.publication.record)
			if err != nil || record.Effect.Phase != EffectIntent || record.Effect.Before != *request.Before || record.Effect.Consent != *request.Consent {
				t.Fatal("native mutation before exact durable intent", err)
			}
			helper.writes++
			helper.current = macTrustedObservation(target)
		default:
			t.Fatal("unallowlisted action")
		}
		if helper.onCall != nil {
			helper.onCall(request)
		}
		return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &helper.current})
	}
	return helper
}

func TestExpiredAnchorSSLTrustSeparateConsentReadOnlyPreviewAndCommittedReceipt(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac trust dispatch gate")
	}
	state, before, now := anchorTrustReviewFixture(t)
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	session, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal("separate SSL preview", err)
	}
	defer session.Close()
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
	raw, _ := json.Marshal(preview)
	if contentDigest(raw) != sha || preview.Scope != "committed-expired-anchor-separate-ssl-write-only" ||
		preview.ExpiresAt != preview.CreatedAt.Add(15*time.Minute) || !preview.SSL.NoAtomicTrustCAS || preview.SSL.OriginalExpiry != preview.ExpiresAt ||
		preview.PreviousFingerprint == preview.SSL.Fingerprint {
		t.Fatal("wrong separate SSL scope/deadline")
	}
	raw, _ = json.Marshal(session)
	if string(raw) != `"expired anchor SSL trust session [INTERNAL]"` {
		t.Fatal("native capability exposed")
	}
	if _, ok := any(session).(MacSSLTrustNative); ok {
		t.Fatal("session exposes unrestricted native writer")
	}
	helper := installAnchorSSLHelperFixture(t, session)
	choice := anchorSSLChoice(preview, sha)
	preview.SSL.Fingerprint, preview.ExpiresAt = strings.Repeat("f", 64), preview.ExpiresAt.AddDate(1, 0, 0)
	result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, session, choice)
	if err != nil || !result.TrustCommitted || result.TrustPending || !result.Proof.NarrowSSL || helper.writes != 1 || helper.calls != 4 {
		t.Fatal("exact native trust phase", result, helper.calls, helper.writes, err)
	}
	publication, _, _ := readTLSAnchorPublication(state)
	record, _, err := readAnchorSSLTrustRecord(state, publication)
	if err != nil || record.Effect.Phase != EffectCommitted || record.Effect.After == nil || *record.Effect.After != result.Proof ||
		record.Effect.Target != session.native.observer.target || record.PreviousLeaf != nil || record.PreviousJournal != nil {
		t.Fatal("exact trust receipt", err)
	}
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, before) {
		t.Fatal("trust switched runtime/ownership", err)
	}
	after := maintenanceFixtureTree(t, state.platform.HomeDir)
	for name, node := range prior {
		actual := after[name]
		if !os.SameFile(node.info, actual.info) || !bytes.Equal(node.data, actual.data) || node.info.Mode() != actual.info.Mode() {
			t.Fatal("changed previous resource", path.Base(name))
		}
	}
	if len(after) != len(prior)+1 {
		t.Fatal("unexpected trust phase files", len(after)-len(prior))
	}
	copy := *session
	if _, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, &copy, choice); err == nil || helper.writes != 1 {
		t.Fatal("copied SSL approval replayed")
	}
	if _, _, _, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil); err == nil {
		t.Fatal("committed native trust replayed")
	}
	fresh, public, digest, err := BeginExpiredAnchorSSLTrustReconciliation(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal("fresh classification", err)
	}
	defer fresh.Close()
	observer := installAnchorSSLHelperFixture(t, fresh)
	observer.current = helper.current
	result, err = ReconcileApprovedExpiredAnchorSSLTrust(context.Background(), state, fresh, maintenanceChildChoice(public.PlanID, digest))
	if err != nil || !result.TrustCommitted || observer.calls != 1 || observer.writes != 0 {
		t.Fatal("committed receipt classification", err)
	}
}

func TestExpiredAnchorSSLTrustRejectsChangedChoiceDeadlineAndNativePrerequisitesBeforeWrites(t *testing.T) {
	for _, issue := range []string{"fingerprint", "digest", "plan", "acknowledgement", "cancel", "closed", "expiry", "CA", "helper", "publication"} {
		t.Run(issue, func(t *testing.T) {
			state, _, now := anchorTrustReviewFixture(t)
			session, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			choice := anchorSSLChoice(preview, sha)
			switch issue {
			case "fingerprint":
				choice.Fingerprint = preview.PreviousFingerprint
			case "digest":
				choice.PreviewSHA256 = session.native.observer.digest
			case "plan":
				choice.PlanID = "install-v1." + strings.Repeat("a", 32)
			case "acknowledgement":
				choice.NoConcurrentTrustEdits = false
			case "cancel":
				choice.Action, choice.ApproveSSL, choice.NoConcurrentTrustEdits = "cancel", false, false
			case "closed":
				_ = session.Close()
			case "expiry":
				*now = preview.ExpiresAt
			case "CA":
				repairReplaceFixture(t, session.native.observer.target.Certificate.Path)
			case "helper":
				repairReplaceFixture(t, session.native.observer.helper.Path)
			case "publication":
				repairReplaceFixture(t, path.Join(state.platform.ConfigDir, "excel-live-mcp", tlsAnchorPublicationFile))
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			helper := installAnchorSSLHelperFixture(t, session)
			result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, session, choice)
			if issue == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("cancelled SSL choice", err)
				}
			} else if err == nil {
				t.Fatal("invalid/stale SSL authority accepted")
			}
			if helper.calls != 0 {
				t.Fatal("invalid approval reached helper")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func TestExpiredAnchorSSLTrustUnknownNativeOutcomeCannotBeAdoptedOrReplayed(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac trust dispatch gate")
	}
	for _, issue := range []string{"lost-native-reply", "commit-checkpoint", "expired-after-native", "cancel-after-native", "source-substitution", "broad-reply", "import-only", "existing-narrow"} {
		t.Run(issue, func(t *testing.T) {
			state, before, now := anchorTrustReviewFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			session, preview, sha, err := BeginExpiredAnchorSSLTrust(ctx, state, func() time.Time { return *now }, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			helper := installAnchorSSLHelperFixture(t, session)
			if issue == "existing-narrow" {
				helper.current = macTrustedObservation(session.native.observer.target)
			}
			helper.onCall = func(request macTrustRequest) {
				if request.Action != "apply_ssl" {
					return
				}
				switch issue {
				case "expired-after-native":
					*now = preview.ExpiresAt
				case "cancel-after-native":
					cancel()
				case "source-substitution":
					repairReplaceFixture(t, path.Join(before.Runtime.StateDir, runtimeFile))
				case "broad-reply":
					helper.current.Rules[0].Policy = "any"
				case "import-only":
					helper.current.SystemSSLVerified = false
				}
			}
			if issue == "lost-native-reply" {
				run := session.native.observer.run
				session.native.observer.run = func(ctx context.Context, filename string, raw []byte, applying bool) ([]byte, error) {
					reply, err := run(ctx, filename, raw, applying)
					if applying {
						return nil, ErrTrustOutcome
					}
					return reply, err
				}
			}
			if issue == "commit-checkpoint" {
				session.native.checkpoint = func(point string) error {
					if point == "native-trust-verified" {
						return ErrStateDurability
					}
					return nil
				}
			}
			result, err := ApplyApprovedExpiredAnchorSSLTrust(ctx, state, session, anchorSSLChoice(preview, sha))
			if err == nil || result.TrustCommitted || helper.writes > 1 {
				t.Fatal("uncertain/broad trust became committed or replayed", result, err)
			}
			publication, _, _ := readTLSAnchorPublication(state)
			record, _, err := readAnchorSSLTrustRecord(state, publication)
			if issue == "existing-narrow" {
				if err != ErrStateMissing || helper.writes != 0 {
					t.Fatal("unowned narrow trust adopted")
				}
				return
			}
			if err != nil || record.Effect.Phase != EffectIntent || record.Effect.After != nil || helper.writes != 1 {
				t.Fatal("unknown receipt discarded/committed", err)
			}
			calls := helper.calls
			if _, err := (&expiredAnchorSSLNative{state: session.native}).AuthorizeAndApplySSL(context.Background(), record.Effect.Target, record.Effect.Before, record.Effect.Consent); err == nil || helper.calls != calls {
				t.Fatal("lost-reply native dispatch capability replayed")
			}
			if issue == "source-substitution" {
				return // Proven source mismatch is review-only, not repair adoption.
			}
			if _, _, _, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil); err == nil {
				t.Fatal("new approval silently replayed uncertain trust")
			}
			fresh, public, digest, err := BeginExpiredAnchorSSLTrustReconciliation(context.Background(), state, func() time.Time { return *now }, nil)
			if err != nil {
				t.Fatal("fresh pending review", err)
			}
			defer fresh.Close()
			observer := installAnchorSSLHelperFixture(t, fresh)
			observer.current = helper.current
			result, err = ReconcileApprovedExpiredAnchorSSLTrust(context.Background(), state, fresh, maintenanceChildChoice(public.PlanID, digest))
			if err != nil || result.TrustCommitted || observer.writes != 0 || result.Phase == EffectCommitted {
				t.Fatal("matching settings supplied lost native ownership", err)
			}
		})
	}
}

func TestExpiredAnchorSSLTrustClassificationCapabilityCannotApplySSL(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac trust dispatch gate")
	}
	state, _, now := anchorTrustReviewFixture(t)
	session, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	helper := installAnchorSSLHelperFixture(t, session)
	session.native.checkpoint = func(point string) error {
		if point == "trust-intent" {
			return ErrStateDurability
		}
		return nil
	}
	if result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, session, anchorSSLChoice(preview, sha)); err == nil || !result.TrustPending || helper.writes != 0 {
		t.Fatal("intent fault reached native write")
	}
	fresh, public, digest, err := BeginExpiredAnchorSSLTrustReconciliation(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	observer := installAnchorSSLHelperFixture(t, fresh)
	result, err := ReconcileApprovedExpiredAnchorSSLTrust(context.Background(), state, fresh, maintenanceChildChoice(public.PlanID, digest))
	if err != nil || result.Phase != EffectNotApplied || result.TrustPending || result.TrustCommitted || observer.writes != 0 {
		t.Fatal("exact absence classification", err)
	}
	writer, public, digest, err := BeginExpiredAnchorSSLTrustReconciliation(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	blocked := installAnchorSSLHelperFixture(t, writer)
	if _, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, writer, anchorSSLChoice(public, digest)); err == nil || blocked.calls != 0 {
		t.Fatal("classification scope widened to native write")
	}
}

// Build a real protected old trust receipt and a renewed old leaf, then expire
// the old CA. All external native calls remain in-memory fixtures.
func anchorSSLHistoryFixture(t *testing.T) (*PrivateState, Snapshot, *time.Time) {
	t.Helper()
	platform, state, _, _, _, target := uninstallTrustFixture(t)
	leaf, err := NewPrivateTLSLeafStore(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := leaf.Renew(target.NotBefore.Add(26*24*time.Hour), nil); err != nil {
		t.Fatal("historical leaf fixture", err)
	}
	before, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	now := target.NotAfter
	if state.Close() != nil {
		t.Fatal("release history fixture lock")
	}
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: before.Runtime}, before.Runtime, func() time.Time { return now }, nil)
	if err != nil || registry.Initialize(context.Background()) != nil {
		t.Fatal("history fixture enrollment", err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	session, preview, sha := beginExpiredAnchorPublication(t, state, &now)
	if result, err := StageApprovedExpiredAnchor(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, sha)); err != nil || !result.BundleCommitted {
		t.Fatal("history fixture replacement bundle", err)
	}
	helper := path.Join(before.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName)
	if err := os.MkdirAll(path.Dir(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helper, []byte("history helper fixture, never executed"), 0o700); err != nil {
		t.Fatal(err)
	}
	return state, before, &now
}

func TestExpiredAnchorSSLTrustPreservesExactOldTrustJournalLeafAndFullSource(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac trust dispatch gate")
	}
	state, before, now := anchorSSLHistoryFixture(t)
	oldLeaf, _, _ := readTLSLeafPublication(state)
	oldProof, _ := state.directory.(CheckpointStateDirectory).ReadProof(tlsLeafPublicationFile)
	oldJournal, err := readAnchorEffectJournalLocked(state, before)
	if err != nil || oldJournal == nil || len(oldJournal.Journal.Trusts) != 1 || len(before.Installation.Resources) != 1 {
		t.Fatal("missing historical fixture evidence", err)
	}
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	session, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	helper := installAnchorSSLHelperFixture(t, session)
	var checkpoints []string
	session.native.checkpoint = func(point string) error { checkpoints = append(checkpoints, point); return nil }
	if result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, session, anchorSSLChoice(preview, sha)); err != nil || !result.TrustCommitted || helper.writes != 1 {
		publication, _, _ := readTLSAnchorPublication(state)
		record, _, receiptErr := readAnchorSSLTrustRecord(state, publication)
		t.Fatal("history trust write", err, result.TrustPending, result.TrustCommitted, helper.calls, helper.writes, checkpoints, record.Effect.Phase, receiptErr)
	}
	publication, _, _ := readTLSAnchorPublication(state)
	record, _, err := readAnchorSSLTrustRecord(state, publication)
	if err != nil || record.PreviousLeaf == nil || !reflect.DeepEqual(*record.PreviousLeaf, oldLeaf) || record.PreviousLeafProof == nil ||
		*record.PreviousLeafProof != oldProof || !reflect.DeepEqual(record.PreviousJournal, anchorSSLJournalHistory(oldJournal)) ||
		!reflect.DeepEqual(publication.Source.Installation, before.Installation) || publication.Source.Runtime != before.Runtime ||
		record.Effect.Target.Fingerprint == record.PreviousJournal.Journal.Trusts[0].Target.Fingerprint {
		t.Fatal("old exact ownership/leaf history forgotten", err)
	}
	after := maintenanceFixtureTree(t, state.platform.HomeDir)
	for name, node := range prior {
		actual := after[name]
		if !os.SameFile(node.info, actual.info) || !bytes.Equal(node.data, actual.data) || node.info.Mode() != actual.info.Mode() {
			t.Fatal("old history/auth/recovery resource changed", path.Base(name))
		}
	}
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, before) || len(after) != len(prior)+1 {
		t.Fatal("replacement SSL trust replaced active old trust/runtime", err)
	}
}

func TestExpiredAnchorSSLTrustRejectsSlowEntropyAndRecordedLeafSubstitutionWithoutWrites(t *testing.T) {
	for _, issue := range []string{"slow-entropy", "cancelled", "receipt-collision", "leaf-substitution", "effect-id-collision"} {
		t.Run(issue, func(t *testing.T) {
			state, before, now := anchorSSLHistoryFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			random := &repairFixtureEntropy{reader: bytes.NewReader(bytes.Repeat([]byte{1}, 64))}
			if issue == "effect-id-collision" {
				// Preserve the ID of the historical trust write as the second draw.
				id := strings.TrimPrefix(trustFixtureID, "effect-v1.")
				body, err := hex.DecodeString(id)
				if err != nil || len(body) != 16 {
					t.Fatal(err)
				}
				random.reader = bytes.NewReader(append(bytes.Repeat([]byte{1}, 16), body...))
			}
			switch issue {
			case "slow-entropy":
				random.after = func() { *now = now.Add(15 * time.Minute) }
			case "cancelled":
				random.after = cancel
			case "receipt-collision":
				writeFixture(t, path.Join(before.Runtime.StateDir, tlsAnchorSSLTrustFile), []byte("unknown retained data"))
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			session, preview, sha, err := BeginExpiredAnchorSSLTrust(ctx, state, func() time.Time { return *now }, random)
			if issue == "leaf-substitution" {
				if err != nil {
					t.Fatal(err)
				}
				defer session.Close()
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, tlsLeafPublicationFile))
				prior = maintenanceFixtureTree(t, state.platform.HomeDir)
				helper := installAnchorSSLHelperFixture(t, session)
				if _, err := ApplyApprovedExpiredAnchorSSLTrust(ctx, state, session, anchorSSLChoice(preview, sha)); err == nil || helper.calls != 0 {
					t.Fatal("same-byte different-inode leaf history adopted")
				}
			} else if err == nil || session != nil {
				t.Fatal("stale/colliding SSL capability exposed")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func TestExpiredAnchorSSLTrustFreshLateClassificationRetainsNativeAcknowledgementDeadline(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac trust dispatch gate")
	}
	state, _, now := anchorTrustReviewFixture(t)
	session, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	helper := installAnchorSSLHelperFixture(t, session)
	if result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, session, anchorSSLChoice(preview, sha)); err != nil || !result.TrustCommitted {
		t.Fatal(err)
	}
	publication, _, _ := readTLSAnchorPublication(state)
	original, _, _ := readAnchorSSLTrustRecord(state, publication)
	for _, restored := range []bool{false, true} {
		*now = now.Add(16 * time.Minute)
		fresh, public, digest, err := BeginExpiredAnchorSSLTrustReconciliation(context.Background(), state, func() time.Time { return *now }, nil)
		if err != nil {
			t.Fatal("fresh late classification", err)
		}
		defer fresh.Close()
		observer := installAnchorSSLHelperFixture(t, fresh)
		observer.current = macTrustedObservation(fresh.native.observer.target)
		if !restored {
			observer.current.Proof.RecordIdentity = "different:record"
		}
		result, err := ReconcileApprovedExpiredAnchorSSLTrust(context.Background(), state, fresh, maintenanceChildChoice(public.PlanID, digest))
		if err != nil || observer.writes != 0 || observer.calls != 1 || result.TrustCommitted != restored {
			t.Fatal("fresh classification widened old SSL consent or forgot native receipt", result, err)
		}
		record, _, err := readAnchorSSLTrustRecord(state, publication)
		if err != nil || record.ExpiresAt != original.ExpiresAt || record.CreatedAt != original.CreatedAt || record.PlanID != original.PlanID ||
			!reflect.DeepEqual(record.AcknowledgedAt, original.AcknowledgedAt) || !reflect.DeepEqual(record.Effect.After, original.Effect.After) ||
			!record.Effect.UpdatedAt.After(original.ExpiresAt) {
			t.Fatal("classification rewrote original native acknowledgement/approval", err)
		}
	}
	if session, _, _, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil); err == nil || session != nil || helper.writes != 1 {
		t.Fatal("late metadata approval became a new native SSL write")
	}
}
