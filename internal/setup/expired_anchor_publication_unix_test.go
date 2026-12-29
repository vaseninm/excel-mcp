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

func expiredAnchorPublicationFixture(t *testing.T) (*PrivateState, Snapshot, *time.Time) {
	t.Helper()
	state, before, _, now := expiredAnchorCandidateFixture(t)
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("release fixture lock")
	}
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: before.Runtime}, before.Runtime, func() time.Time { return *now }, nil)
	if err != nil || registry.Initialize(context.Background()) != nil {
		t.Fatal("fixture enrollment", err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal("reopen fixture", err)
	}
	t.Cleanup(func() { _ = state.Close() })
	return state, before, now
}

func beginExpiredAnchorPublication(t *testing.T, state *PrivateState, now *time.Time) (*ExpiredAnchorPublicationSession, ExpiredAnchorPublicationPreview, string) {
	t.Helper()
	candidate, _, _, err := BeginExpiredAnchorCandidate(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal("candidate", err)
	}
	defer candidate.Close()
	session, preview, digest, err := BeginExpiredAnchorPublication(context.Background(), state, candidate)
	if err != nil {
		t.Fatal("bundle preview", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, preview, digest
}

func TestExpiredAnchorPublicationPreservesOldBundleKeysRuntimeAndExactNewProofs(t *testing.T) {
	state, before, now := expiredAnchorPublicationFixture(t)
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	session, preview, digest := beginExpiredAnchorPublication(t, state, now)
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
	if preview.Scope != "expired-initial-anchor-immutable-bundle-only" || preview.ExpiresAt != preview.CreatedAt.Add(15*time.Minute) {
		t.Fatal("bundle scope/deadline")
	}
	raw, _ := json.Marshal(session)
	if string(raw) != `"expired anchor publication session [PRIVATE KEYS REDACTED]"` {
		t.Fatal("keys/capability serialized")
	}
	// Public copies are descriptive, not path, fingerprint or deadline authority.
	preview.CandidatePath, preview.Candidate.CAFingerprint, preview.ExpiresAt = "/foreign/ca.pem", strings.Repeat("a", 64), preview.ExpiresAt.AddDate(1, 0, 0)
	material := session.native.candidate.material
	result, err := StageApprovedExpiredAnchor(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
	if err != nil || result.BundlePending || !result.BundleCommitted || result.Cancelled {
		t.Fatal("stage bundle", result, err)
	}
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, before) {
		t.Fatal("bundle selected runtime or changed ownership", err)
	}
	record, _, err := readTLSAnchorPublication(state)
	if err != nil || record.Phase != EffectCommitted || record.Source.Runtime != before.Runtime || record.Generation != before.Runtime.Generation+1 ||
		record.Info != session.native.preview.Candidate || len(record.Files) != len(tlsMaterialNames) || record.Directory == nil {
		t.Fatal("bundle receipt", err)
	}
	for _, raw := range material.files() {
		for _, value := range raw {
			if value != 0 {
				t.Fatal("transferred in-memory keys retained")
			}
		}
	}
	if session.native.candidate.material != nil {
		t.Fatal("candidate material not released")
	}
	after := maintenanceFixtureTree(t, state.platform.HomeDir)
	for name, node := range prior {
		actual := after[name]
		if !os.SameFile(node.info, actual.info) || node.info.Mode() != actual.info.Mode() || !bytes.Equal(node.data, actual.data) {
			t.Fatal("changed old/native unrelated resource", path.Base(name))
		}
	}
	if len(after) != len(prior)+6 {
		t.Fatal("unexpected publication writes", len(after)-len(prior))
	}
	if _, err := os.Stat(path.Join(before.Runtime.StateDir, tlsAnchorStageDirectory)); !os.IsNotExist(err) {
		t.Fatal("stage retained after acknowledged rename")
	}
	files := session.native.files
	verified := TLSInitialPublication{Version: ModelVersion, InstallationID: before.Runtime.InstallationID, Generation: record.Generation,
		RuntimeSHA256: before.Installation.RuntimeSHA256, Directory: record.Directory, Files: record.Files, Phase: EffectCommitted,
		CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt}
	newMaterial, err := files.verify(verified, false)
	info, infoErr := ValidateTLSMaterial(newMaterial, *now)
	if err != nil || infoErr != nil || info != record.Info {
		t.Fatal("native immutable bundle crypto", err, infoErr)
	}
	if _, err := StageApprovedExpiredAnchor(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest)); err == nil {
		t.Fatal("publication replayed")
	}
	// Neither the staged receipt nor a public selector can unlock current runtime.
	selected := before.Runtime
	selected.TLS.CA = path.Join(before.Runtime.StateDir, tlsAnchorDirectoryName(record.Generation), "ca.pem")
	if selected.Validate() == nil {
		t.Fatal("untrusted replacement selected by syntax")
	}
	candidate, _, _, err := BeginExpiredAnchorCandidate(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal("fresh candidate", err)
	}
	defer candidate.Close()
	if other, _, _, err := BeginExpiredAnchorPublication(context.Background(), state, candidate); err == nil || other != nil {
		t.Fatal("second stage overwrote receipt")
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, after)
}

func TestExpiredAnchorPublicationCancellationScopesAndStaleApprovalHaveNoWrites(t *testing.T) {
	for _, issue := range []string{"cancel", "wrong-digest", "candidate-digest", "wrong-plan", "nil-context", "expiry", "rewind", "closed-state", "CA-replaced", "pair-replaced", "initial-replaced", "stage-collision", "target-collision", "stage-symlink", "terminal-bootstrap", "bootstrap-substitution"} {
		t.Run(issue, func(t *testing.T) {
			state, before, now := expiredAnchorPublicationFixture(t)
			session, preview, digest := beginExpiredAnchorPublication(t, state, now)
			choice := maintenanceChildChoice(preview.PlanID, digest)
			ctx := context.Background()
			beforeMutation := maintenanceFixtureTree(t, state.platform.HomeDir)
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "wrong-digest":
				choice.PreviewSHA256 = strings.Repeat("a", 64)
			case "candidate-digest":
				choice.PreviewSHA256 = session.native.candidate.digest
			case "wrong-plan":
				choice.PlanID = strings.Repeat("a", 32)
			case "nil-context":
				ctx = nil
			case "expiry":
				*now = preview.ExpiresAt
			case "rewind":
				*now = preview.CreatedAt.Add(-time.Second)
			case "closed-state":
				_ = state.Close()
			case "CA-replaced":
				repairReplaceFixture(t, before.Runtime.TLS.CA)
			case "pair-replaced":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, initialPublicationFile))
			case "initial-replaced":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, tlsInitialFile))
			case "stage-collision", "target-collision":
				name := tlsAnchorStageDirectory
				if issue == "target-collision" {
					name = tlsAnchorDirectoryName(before.Runtime.Generation + 1)
				}
				if os.Mkdir(path.Join(before.Runtime.StateDir, name), 0o700) != nil {
					t.Fatal("fixture collision")
				}
			case "stage-symlink":
				if os.Symlink(path.Dir(before.Runtime.TLS.CA), path.Join(before.Runtime.StateDir, tlsAnchorStageDirectory)) != nil {
					t.Fatal("fixture symlink")
				}
			case "terminal-bootstrap":
				enrollment := session.native.enrollment
				closed := *now
				enrollment.ClosedAt = &closed
				// Test changes a committed ledger through the fixture's own publisher.
				closeFixtureRepairEnrollment(t, state, before.Runtime, enrollment)
			case "bootstrap-substitution":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile))
			}
			prior := beforeMutation
			if issue != "stage-symlink" {
				prior = maintenanceFixtureTree(t, state.platform.HomeDir)
			}
			result, err := StageApprovedExpiredAnchor(ctx, state, session, choice)
			if issue == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("cancel", err)
				}
			} else if err == nil {
				t.Fatal("stale/unsafe stage accepted")
			}
			if result.BundlePending || result.BundleCommitted {
				t.Fatal("effect started before fresh proof")
			}
			if issue == "stage-symlink" {
				name := path.Join(before.Runtime.StateDir, tlsAnchorStageDirectory)
				if target, err := os.Readlink(name); err != nil || target != path.Dir(before.Runtime.TLS.CA) {
					t.Fatal("foreign symlink changed", err)
				}
				// Remove only this test-created link for the regular-file inventory.
				if err := os.Remove(name); err != nil {
					t.Fatal(err)
				}
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func closeFixtureRepairEnrollment(t *testing.T, state *PrivateState, runtime RuntimeConfig, document EnrollmentDocument) {
	t.Helper()
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(runtime.StateDir, "auth/bootstrap"), state.platform.UserID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	native := directory.(CheckpointStateDirectory)
	if directory.Lock(false) != nil {
		t.Fatal("fixture enrollment lock")
	}
	loaded, publication, stamp, err := readCommittedEnrollment(native, runtime)
	if err != nil {
		t.Fatal(err)
	}
	document.Sequence = loaded.Document.Sequence + 1
	document.UpdatedAt = *document.ClosedAt
	record := EnrollmentPublication{Version: ModelVersion, Document: document, Phase: EffectIntent, CreatedAt: document.UpdatedAt,
		Before: &EnrollmentPublicationBefore{Document: loaded.Document, Proof: publication.Prepared.Proof}}
	publish := func() error {
		raw, _ := json.Marshal(record)
		if record.Validate() != nil {
			return ErrEnrollment
		}
		if err := directory.Publish(enrollmentPublicationFile, raw, &stamp); err != nil {
			return err
		}
		_, next, err := readEnrollmentPublication(native, runtime)
		stamp = next
		return err
	}
	if err := publish(); err != nil {
		t.Fatal("fixture closure intent", err)
	}
	raw, _ := json.Marshal(document)
	if err := native.PublishCheckpoint(enrollmentFile, raw, &loaded.Stamp, func(prepared StatePreparedFile) error {
		record.Prepared = &prepared
		return publish()
	}); err != nil {
		t.Fatal("fixture closure document", err)
	}
	record.Phase = EffectCommitted
	if err := publish(); err != nil {
		t.Fatal("fixture closure commit", err)
	}
}

func TestExpiredAnchorPublicationInterruptedEffectsRetainEvidenceWithoutNativeReplay(t *testing.T) {
	for _, point := range []string{"before-intent", "intent", "before-native-mkdir", "native-mkdir", "mkdir", "before-file", "native-file:ca.pem", "file:ca.pem", "native-file:ca-key.pem", "file:ca-key.pem", "file:server-chain.pem", "native-file:server-key.pem", "file:server-key.pem", "prepared", "before-publish", "before-native-publish", "published", "committed"} {
		t.Run(point, func(t *testing.T) {
			state, before, now := expiredAnchorPublicationFixture(t)
			session, preview, digest := beginExpiredAnchorPublication(t, state, now)
			session.native.checkpoint = func(at string) error {
				if at == point {
					return ErrStateIO
				}
				return nil
			}
			result, err := StageApprovedExpiredAnchor(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
			if err == nil {
				t.Fatal("injected boundary ignored", point)
			}
			if result.BundleCommitted != (point == "committed") || result.BundlePending != (point != "before-intent" && point != "committed") {
				t.Fatal("untruthful acknowledgment", result)
			}
			current, loadErr := state.Load()
			if loadErr != nil || !reflect.DeepEqual(current, before) {
				t.Fatal("partial bundle selected runtime", loadErr)
			}
			tree := maintenanceFixtureTree(t, state.platform.HomeDir)
			if _, err := StageApprovedExpiredAnchor(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest)); err == nil {
				t.Fatal("replayed interrupted native effect")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, tree)
		})
	}
}
