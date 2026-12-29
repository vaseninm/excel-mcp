//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"runtime"
	"strings"
	"testing"
	"time"
)

func anchorTrustReviewFixture(t *testing.T) (*PrivateState, Snapshot, *time.Time) {
	t.Helper()
	state, before, now := expiredAnchorPublicationFixture(t)
	session, preview, digest := beginExpiredAnchorPublication(t, state, now)
	if result, err := StageApprovedExpiredAnchor(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest)); err != nil || !result.BundleCommitted {
		t.Fatal("fixture bundle", err)
	}
	helper := path.Join(before.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName)
	if err := os.MkdirAll(path.Dir(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helper, []byte("native read-only helper fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	return state, before, now
}

func TestExpiredAnchorTrustReviewReadOnlyPublicTargetAndNoWriteInterfaces(t *testing.T) {
	state, before, now := anchorTrustReviewFixture(t)
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	session, preview, digest, err := BeginExpiredAnchorTrustReview(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil || session == nil {
		t.Fatal("SSL review", err)
	}
	defer session.Close()
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
	raw, _ := json.Marshal(preview)
	if contentDigest(raw) != digest || preview.Scope != "committed-expired-anchor-ssl-observation-only" || preview.ExpiresAt != preview.CreatedAt.Add(15*time.Minute) ||
		preview.Candidate.Certificate.Path != path.Join(before.Runtime.StateDir, "tls-anchor-2/ca.pem") || preview.Candidate.Fingerprint == preview.Previous.Fingerprint ||
		preview.Candidate.Domain != "user" || preview.Candidate.Purpose != "ssl" || preview.Candidate.Hostname != "127.0.0.1" {
		t.Fatal("incorrect public exact SSL target")
	}
	if _, ok := any(session).(MacSSLTrustNative); ok {
		t.Fatal("observer gained SSL writer interface")
	}
	if _, ok := any(session).(TrustEffectAdapter); ok {
		t.Fatal("observer gained journalled SSL writer interface")
	}
	raw, _ = json.Marshal(session)
	if string(raw) != `"expired anchor SSL review session [OBSERVATION ONLY]"` {
		t.Fatal("opaque review serialized")
	}
	if runtime.GOOS != "darwin" {
		return
	}
	observed := 0
	// Changing public descriptions cannot switch the native certificate/helper.
	preview.Candidate.Certificate.Path, preview.Candidate.Fingerprint = "/foreign/certificate", strings.Repeat("a", 64)
	actualFingerprint := session.native.target.Fingerprint
	session.native.run = func(ctx context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
		observed++
		var request macTrustRequest
		// Native-helper requests encode DER []byte as base64 strings, unlike the
		// Go model decoder's JSON arrays. Inspect the fixture request directly.
		if json.Unmarshal(raw, &request) != nil || applying || request.Action != "observe" || request.Target != session.native.target ||
			request.Before != nil || request.Consent != nil || request.RemovalConsent != nil || contentDigest(request.CA) != actualFingerprint || len(request.Leaf) == 0 ||
			bytes.Contains(raw, []byte("PRIVATE KEY")) || executable != session.native.helper.Path {
			t.Fatal("observer gained write/private/foreign authority")
		}
		observation := macTrustedObservation(request.Target)
		return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &observation})
	}
	observation, err := session.Observe(context.Background())
	if err != nil || observation.Fingerprint != actualFingerprint || observed != 1 {
		t.Fatal("exact fixture observation", err)
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
	if session.Close() != nil {
		t.Fatal("close review")
	}
	if _, err := session.Observe(context.Background()); err == nil || observed != 1 {
		t.Fatal("closed observer dispatched")
	}
}

func TestExpiredAnchorTrustReviewRefusesUnsafeUncommittedAndSlowInputsWithoutWrites(t *testing.T) {
	for _, issue := range []string{"uncommitted", "leaf-expired", "CA-replaced", "helper-replaced-during-entropy", "helper-mode", "helper-missing", "receipt-replaced-during-entropy", "slow-entropy", "entropy", "cancelled-context", "closed-state"} {
		t.Run(issue, func(t *testing.T) {
			state, before, now := anchorTrustReviewFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			random := &repairFixtureEntropy{reader: bytes.NewReader(bytes.Repeat([]byte{1}, 64))}
			helper := path.Join(before.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName)
			switch issue {
			case "uncommitted":
				record, stamp, err := readTLSAnchorPublication(state)
				if err != nil {
					t.Fatal(err)
				}
				record.Phase = tlsPreparedPhase
				raw, _ := json.Marshal(record)
				if state.directory.Publish(tlsAnchorPublicationFile, raw, &stamp) != nil {
					t.Fatal("fixture uncommitted receipt")
				}
			case "leaf-expired":
				record, _, _ := readTLSAnchorPublication(state)
				*now = record.Info.LeafNotAfter
			case "CA-replaced":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "tls-anchor-2/ca.pem"))
			case "helper-mode":
				if os.Chmod(helper, 0o777) != nil {
					t.Fatal("fixture helper mode")
				}
			case "helper-missing":
				if os.Rename(helper, helper+"-retained-fixture") != nil {
					t.Fatal("fixture absent helper")
				}
			case "closed-state":
				_ = state.Close()
			case "cancelled-context":
				cancel()
			case "entropy":
				random.fail = true
			case "slow-entropy":
				random.after = func() { *now = now.Add(15 * time.Minute) }
			case "helper-replaced-during-entropy":
				random.after = func() { repairReplaceFixture(t, helper) }
			case "receipt-replaced-during-entropy":
				random.after = func() { repairReplaceFixture(t, path.Join(before.Runtime.StateDir, tlsAnchorPublicationFile)) }
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			if session, _, _, err := BeginExpiredAnchorTrustReview(ctx, state, func() time.Time { return *now }, random); err == nil || session != nil {
				t.Fatal("unproved SSL preview exposed")
			}
			if !strings.Contains(issue, "during-entropy") {
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			}
		})
	}
}

func TestExpiredAnchorTrustReviewHelperReplyCannotBypassFreshNativeProofs(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac observer dispatch gate")
	}
	for _, issue := range []string{"helper-change", "CA-change", "receipt-change", "expiry", "cancel", "unbound-reply", "unknown-reply", "oversized-reply", "native-error"} {
		t.Run(issue, func(t *testing.T) {
			state, _, now := anchorTrustReviewFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			session, preview, _, err := BeginExpiredAnchorTrustReview(ctx, state, func() time.Time { return *now }, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			calls := 0
			session.native.run = func(context.Context, string, []byte, bool) ([]byte, error) {
				calls++
				observation := macTrustedObservation(session.native.target)
				switch issue {
				case "helper-change":
					repairReplaceFixture(t, session.native.helper.Path)
				case "CA-change":
					repairReplaceFixture(t, session.native.target.Certificate.Path)
				case "receipt-change":
					repairReplaceFixture(t, path.Join(state.platform.ConfigDir, "excel-live-mcp", tlsAnchorPublicationFile))
				case "expiry":
					*now = preview.ExpiresAt
				case "cancel":
					cancel()
				case "unbound-reply":
					observation.Fingerprint = strings.Repeat("a", 64)
				case "unknown-reply":
					return []byte(`{"version":1,"status":"unknown"}`), nil
				case "oversized-reply":
					return bytes.Repeat([]byte("a"), MaxDocumentBytes+1), nil
				case "native-error":
					return nil, ErrStateIO
				}
				return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &observation})
			}
			if _, err := session.Observe(ctx); err == nil || calls != 1 {
				t.Fatal("stale/unbound child evidence accepted or retried")
			}
		})
	}
}
