//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"path"
	"runtime"
	"strings"
	"testing"
	"time"
)

func activationReviewFixture(t *testing.T) (*PrivateState, *ExpiredAnchorActivationReviewSession, *anchorSSLHelperFixture, *uninstallFilesServiceFixture, *time.Time) {
	t.Helper()
	state, before, now := anchorTrustReviewFixture(t)
	ssl, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ssl.Close() })
	writer := installAnchorSSLHelperFixture(t, ssl)
	if result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, ssl, anchorSSLChoice(preview, sha)); err != nil || !result.TrustCommitted {
		t.Fatal("fixture committed trust", err)
	}
	agent, _ := ManagedLaunchAgent(before.Runtime, state.platform)
	service := &uninstallFilesServiceFixture{agent: agent}
	review, _, err := BeginExpiredAnchorActivationReview(context.Background(), state, service, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = review.Close() })
	reader := installAnchorSSLHelperFixture(t, &ExpiredAnchorSSLTrustSession{native: review.native.ssl})
	reader.current = writer.current
	return state, review, reader, service, now
}

func TestExpiredAnchorActivationReviewVerifiesExactSSLAndUnloadedJobWithoutWriting(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac observation gate")
	}
	state, review, helper, service, _ := activationReviewFixture(t)
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	result, err := review.Observe(context.Background())
	if err != nil || !result.ReplacementSSLVerified || !result.ServiceUnloaded || result.ServiceState != "unloaded" || helper.calls != 1 || helper.writes != 0 || service.calls != 2 {
		t.Fatal("exact activation prerequisite review", result, err)
	}
	if _, ok := any(review).(LaunchdStopAdapter); ok {
		t.Fatal("read-only review gained service stop capability")
	}
	if _, ok := any(review).(MacSSLTrustNative); ok {
		t.Fatal("read-only review gained SSL write capability")
	}
	raw, _ := json.Marshal(review)
	if string(raw) != `"expired anchor activation review [OBSERVATION ONLY]"` {
		t.Fatal("activation private capability escaped")
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
	_ = review.Close()
	if _, err := review.Observe(context.Background()); err == nil || helper.calls != 1 || service.calls != 2 {
		t.Fatal("closed activation observer continued")
	}
}

type activationServiceCallback struct {
	base  *uninstallFilesServiceFixture
	after func()
}

func (observer activationServiceCallback) Inspect(ctx context.Context, agent LaunchAgent) (ServiceObservation, error) {
	observed, err := observer.base.Inspect(ctx, agent)
	if observer.after != nil {
		observer.after()
	}
	return observed, err
}

func TestExpiredAnchorActivationReviewRejectsLoadedUnknownChangedOrStaleEvidence(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac observation gate")
	}
	for _, issue := range []string{"loaded-PID", "loaded-no-PID", "service-error", "invalid-service", "load-between-observations", "source-change", "SSL-native-identity", "SSL-import-only", "deadline-during-service", "cancel-during-service", "receipt-change"} {
		t.Run(issue, func(t *testing.T) {
			state, review, helper, service, now := activationReviewFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch issue {
			case "loaded-PID":
				service.value = ServiceObservation{Loaded: true, ProcessID: 123}
			case "loaded-no-PID":
				service.value.Loaded = true
			case "service-error":
				service.err = ErrServiceUnavailable
			case "invalid-service":
				service.value.ProcessID = 123
			case "SSL-native-identity":
				helper.current.Proof.RecordIdentity = "changed:record"
			case "SSL-import-only":
				helper.current.SystemSSLVerified = false
			default:
				review.native.service = activationServiceCallback{base: service, after: func() {
					switch issue {
					case "load-between-observations":
						service.value = ServiceObservation{Loaded: true, ProcessID: 123}
					case "source-change":
						repairReplaceFixture(t, path.Join(state.platform.ConfigDir, "excel-live-mcp", runtimeFile))
					case "deadline-during-service":
						*now = review.native.preview.ExpiresAt
					case "cancel-during-service":
						cancel()
					case "receipt-change":
						repairReplaceFixture(t, path.Join(state.platform.ConfigDir, "excel-live-mcp", tlsAnchorSSLTrustFile))
					}
				}}
			}
			result, err := review.Observe(ctx)
			if err == nil || result.ServiceUnloaded || helper.writes != 0 {
				t.Fatal("loaded/unknown/stale prerequisite became activation authority", result, err)
			}
			if strings.HasPrefix(issue, "loaded-") || issue == "load-between-observations" {
				if result.ServiceState != "loaded-manual-review" || err != ErrServiceRepair {
					t.Fatal("loaded expired-TLS job was not explicitly refused")
				}
			}
		})
	}
}

func TestExpiredAnchorActivationReviewRequiresCommittedTrustNotMatchingDesiredSettings(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac observation gate")
	}
	state, _, now := anchorTrustReviewFixture(t)
	ssl, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ssl.Close()
	helper := installAnchorSSLHelperFixture(t, ssl)
	ssl.native.checkpoint = func(point string) error {
		if point == "native-trust-verified" {
			return ErrStateDurability
		}
		return nil
	}
	if _, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, ssl, anchorSSLChoice(preview, sha)); err == nil || helper.writes != 1 {
		t.Fatal("fixture pending trust")
	}
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	if review, _, err := BeginExpiredAnchorActivationReview(context.Background(), state, nil, func() time.Time { return *now }, nil); err == nil || review != nil {
		t.Fatal("matching native settings adopted without acknowledged commit")
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
}
