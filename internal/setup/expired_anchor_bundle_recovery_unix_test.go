//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

func interruptedAnchorFixture(t *testing.T, point string) (*PrivateState, Snapshot, *time.Time, ExpiredAnchorPublicationPreview) {
	t.Helper()
	state, before, now := expiredAnchorPublicationFixture(t)
	session, preview, digest := beginExpiredAnchorPublication(t, state, now)
	session.native.checkpoint = func(at string) error {
		if at == point {
			return ErrStateIO
		}
		return nil
	}
	_, err := StageApprovedExpiredAnchor(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
	if err == nil {
		t.Fatal("interrupted fixture did not stop", point)
	}
	// Reopen the native installation, proving fresh-process continuation rather
	// than reliance on the original generated keys or the old opaque capability.
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("release interrupted fixture")
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal("fresh fixture state", err)
	}
	t.Cleanup(func() { _ = state.Close() })
	*now = preview.ExpiresAt.Add(time.Minute)
	return state, before, now, preview
}

func TestExpiredAnchorBundleRecoveryFreshConsentCompletesOnlyNativePreparedBundle(t *testing.T) {
	for _, point := range []string{"file:server-key.pem", "prepared", "before-publish", "published", "committed"} {
		t.Run(point, func(t *testing.T) {
			state, before, now, original := interruptedAnchorFixture(t, point)
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			recordBefore, _, err := readTLSAnchorPublication(state)
			if err != nil {
				t.Fatal(err)
			}
			random := &repairFixtureEntropy{fail: true}
			if session, _, _, err := BeginExpiredAnchorBundleRecovery(context.Background(), state, func() time.Time { return *now }, random); err == nil || session != nil {
				t.Fatal("entropy failure ignored")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			session, preview, digest, err := BeginExpiredAnchorBundleRecovery(context.Background(), state, func() time.Time { return *now }, nil)
			if err != nil || session == nil || session.native.candidate.material != nil || preview.Scope != "prepared-expired-anchor-bundle-continuation-only" ||
				preview.PlanID == original.PlanID || preview.CreatedAt != *now || preview.ExpiresAt != now.Add(15*time.Minute) || preview.Candidate != original.Candidate {
				t.Fatal("fresh exact continuation", err)
			}
			defer session.Close()
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			serialized, _ := json.Marshal(session)
			if strings.Contains(string(serialized), "BEGIN") {
				t.Fatal("continuation leaked material")
			}
			result, err := ResumeApprovedExpiredAnchorBundle(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
			if err != nil || result.BundlePending || !result.BundleCommitted {
				t.Fatal("prepared continuation", result, err)
			}
			recordAfter, _, err := readTLSAnchorPublication(state)
			if err != nil || recordAfter.Phase != EffectCommitted || recordAfter.Info != recordBefore.Info ||
				!reflect.DeepEqual(recordAfter.Files, recordBefore.Files) || *recordAfter.Directory != *recordBefore.Directory ||
				!reflect.DeepEqual(recordAfter.Source, recordBefore.Source) || !reflect.DeepEqual(recordAfter.Initial, recordBefore.Initial) {
				t.Fatal("continued receipt changed provenance/material", err)
			}
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, before) {
				t.Fatal("continuation changed runtime/ownership", err)
			}
			after := maintenanceFixtureTree(t, state.platform.HomeDir)
			for name, node := range prior {
				if name == path.Join(before.Runtime.StateDir, tlsAnchorPublicationFile) || strings.HasPrefix(name, path.Join(before.Runtime.StateDir, tlsAnchorStageDirectory)) {
					continue
				}
				actual := after[name]
				if !os.SameFile(node.info, actual.info) || !bytes.Equal(node.data, actual.data) || node.info.Mode() != actual.info.Mode() {
					t.Fatal("continuation changed unrelated data")
				}
			}
			if point == "committed" {
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			}
			if _, err := ResumeApprovedExpiredAnchorBundle(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest)); err == nil {
				t.Fatal("recovery replayed")
			}
		})
	}
}

func TestExpiredAnchorBundleRecoveryRefusesUnacknowledgedOrExpiredEvidence(t *testing.T) {
	for _, point := range []string{"intent", "native-mkdir", "mkdir", "native-file:ca.pem", "file:ca.pem", "file:ca-key.pem", "file:server-chain.pem", "native-file:server-key.pem"} {
		t.Run(point, func(t *testing.T) {
			state, _, now, _ := interruptedAnchorFixture(t, point)
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			if session, _, _, err := BeginExpiredAnchorBundleRecovery(context.Background(), state, func() time.Time { return *now }, nil); err == nil || session != nil {
				t.Fatal("partial or unacknowledged native evidence adopted")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
	for _, issue := range []string{"target-replaced", "old-CA-replaced", "pair-replaced", "receipt-replaced-after-preview", "leaf-expired", "cancel", "expired-consent", "cancelled-context", "wrong-public-digest", "stage-through-recovery-capability"} {
		t.Run(issue, func(t *testing.T) {
			state, before, now, original := interruptedAnchorFixture(t, "prepared")
			if issue == "target-replaced" {
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, tlsAnchorStageDirectory, "ca.pem"))
			}
			if issue == "old-CA-replaced" {
				repairReplaceFixture(t, before.Runtime.TLS.CA)
			}
			if issue == "pair-replaced" {
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, initialPublicationFile))
			}
			if issue == "leaf-expired" {
				*now = original.Candidate.LeafNotAfter
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			session, preview, digest, err := BeginExpiredAnchorBundleRecovery(context.Background(), state, func() time.Time { return *now }, nil)
			if issue == "target-replaced" || issue == "old-CA-replaced" || issue == "pair-replaced" || issue == "leaf-expired" {
				if err == nil || session != nil {
					t.Fatal("changed/expired native evidence exposed")
				}
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
				return
			}
			if err != nil {
				t.Fatal("recovery preview", err)
			}
			defer session.Close()
			choice := maintenanceChildChoice(preview.PlanID, digest)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "expired-consent":
				*now = preview.ExpiresAt
			case "cancelled-context":
				cancel()
			case "wrong-public-digest":
				choice.PreviewSHA256 = strings.Repeat("a", 64)
			case "receipt-replaced-after-preview":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, tlsAnchorPublicationFile))
				prior = maintenanceFixtureTree(t, state.platform.HomeDir)
			}
			var result ExpiredAnchorPublicationResult
			if issue == "stage-through-recovery-capability" {
				result, err = StageApprovedExpiredAnchor(ctx, state, session, choice)
			} else {
				result, err = ResumeApprovedExpiredAnchorBundle(ctx, state, session, choice)
			}
			if issue == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("recovery cancel", err)
				}
			} else if err == nil {
				t.Fatal("stale consent or widened capability accepted")
			}
			if result.BundlePending || result.BundleCommitted {
				t.Fatal("stale continuation acknowledged a native effect")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func TestExpiredAnchorBundleRecoveryRetainsOriginalDeadlineAcrossEntropyAndPrivatePreparation(t *testing.T) {
	for _, issue := range []string{"slow-entropy", "slow-receipt", "receipt-source-change"} {
		t.Run(issue, func(t *testing.T) {
			state, before, now, _ := interruptedAnchorFixture(t, "file:server-key.pem")
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			random := &repairFixtureEntropy{reader: bytes.NewReader(bytes.Repeat([]byte{1}, 64))}
			if issue == "slow-entropy" {
				random.after = func() { *now = now.Add(15 * time.Minute) }
			}
			session, preview, digest, err := BeginExpiredAnchorBundleRecovery(context.Background(), state, func() time.Time { return *now }, random)
			if issue == "slow-entropy" {
				if err == nil || session != nil {
					t.Fatal("slow entropy refreshed consent")
				}
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			changed := false
			session.native.checkpoint = func(point string) error {
				if point == "receipt-prepared" && !changed {
					changed = true
					if issue == "slow-receipt" {
						*now = preview.ExpiresAt
					} else {
						repairReplaceFixture(t, before.Runtime.TLS.CA)
					}
				}
				return nil
			}
			result, err := ResumeApprovedExpiredAnchorBundle(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
			if err == nil || result.BundleCommitted || !result.BundlePending {
				t.Fatal("private checkpoint stale consent/source ignored")
			}
			record, _, err := readTLSAnchorPublication(state)
			if err != nil || record.Phase != EffectIntent {
				t.Fatal("stale private preparation published", err)
			}
			if issue == "slow-receipt" {
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			}
		})
	}
}
