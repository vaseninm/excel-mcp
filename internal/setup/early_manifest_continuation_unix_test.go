//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func earlyManifestFixture(t *testing.T, wef bool) (DiscoveryEnvironment, Snapshot, resourceRepairFixtureBoundary, *LocalManifestFiles) {
	t.Helper()
	platform, before, startBoundary := ownedInitialServiceFixture(t, false)
	launchd := startBoundary.launchd.(*firstStartLaunchdFixture)
	var requests atomic.Int32
	launchd.start = anchorStartLocalRelay(t, platform, before.Runtime, &requests)
	session, preview, sha, err := beginOwnedSelectedAnchorService(context.Background(), platform, func() time.Time { return time.Now().UTC() }, nil, startBoundary)
	if err != nil {
		t.Fatal(err)
	}
	result, err := StartApprovedSelectedAnchorService(context.Background(), session, anchorStartChoice(preview, sha))
	session.Close()
	if err != nil || !result.ServiceReady {
		t.Fatal("fixture owner HTTPS", err)
	}
	files, err := NewLocalManifestFiles(before.Runtime, platform)
	if err != nil || os.MkdirAll(path.Dir(path.Dir(files.Target().Path)), 0700) != nil {
		t.Fatal("fixture Office parent", err)
	}
	if wef && os.Mkdir(path.Dir(files.Target().Path), 0700) != nil {
		t.Fatal("fixture shared WEF")
	}
	return DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return time.Now().UTC() }}}, before,
		resourceRepairFixtureBoundary{launchd: launchd, run: startBoundary.run}, files
}

func TestEarlyManifestContinuationFreshPublicScopePreservesKeysAndSharedFiles(t *testing.T) {
	for _, wef := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing-wef", true: "shared-wef"}[wef], func(t *testing.T) {
			env, before, boundary, files := earlyManifestFixture(t, wef)
			protected := map[string][]byte{}
			for _, relative := range []string{"auth/pairing.json", "recovery/signing-keyring.json"} {
				raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, relative))
				if err != nil {
					t.Fatal(err)
				}
				protected[relative] = raw
			}
			foreign := path.Join(path.Dir(files.Target().Path), "foreign.xml")
			if wef {
				writeFixture(t, foreign, []byte("retain foreign manifest"))
			}
			prior := maintenanceFixtureTree(t, env.Platform.HomeDir)
			request := SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "continue-early-manifest"}}
			session, preview, err := beginSetupMaintenance(context.Background(), env, request, "repair", maintenanceBoundary{resource: boundary})
			if err != nil || preview.ResourcePreview.Scope != "interrupted-original-manifest-phase-only" {
				t.Fatal("early public preview", err)
			}
			assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
			result, err := session.ApplyResource(context.Background(), resourceEffectChoice(preview))
			session.Close()
			if err != nil || result.Complete || !result.ResourceOutcome.StepComplete || !result.ResourceOutcome.FileCommitted || !result.ResourceOutcome.InvitationIssued || result.ResourceOutcome.OwnershipPending || result.ResourceOutcome.ServiceReady {
				t.Fatal("early public result", result.Stage, err)
			}
			state, err := OpenPrivateState(env.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			after, err := state.Load()
			if err != nil {
				t.Fatal(err)
			}
			ledger, err := readManifestEnrollment(state)
			state.Close()
			if err != nil {
				t.Fatal(err)
			}
			file, err := files.Read(files.Target())
			if err != nil {
				t.Fatal(err)
			}
			revision, invite, err := ownedManifestFile(after, files.Target(), file)
			if err != nil || revision != 1 || !manifestInvitationValid(files.Target(), ledger, invite, env.Clock()) || after.Runtime.Origin != before.Runtime.Origin || after.Runtime.TLS != before.Runtime.TLS || after.Runtime.Generation != before.Runtime.Generation+1 {
				t.Fatal("fresh original manifest authority", err)
			}
			raw, _ := json.Marshal(result)
			if bytes.Contains(raw, []byte(invite.Reveal())) {
				t.Fatal("invitation leaked in boundary")
			}
			for relative, expected := range protected {
				raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, relative))
				if err != nil || !bytes.Equal(raw, expected) {
					t.Fatal("key changed", relative, err)
				}
			}
			if wef {
				raw, err := os.ReadFile(foreign)
				if err != nil || string(raw) != "retain foreign manifest" {
					t.Fatal("shared file changed", err)
				}
			}
			if boundary.launchd.(*firstStartLaunchdFixture).bootstraps != 1 {
				t.Fatal("manifest replayed service start")
			}
			if _, _, err := beginSetupMaintenance(context.Background(), env, request, "repair", maintenanceBoundary{resource: boundary}); err == nil {
				t.Fatal("early scope reopened after ownership")
			}
		})
	}
}

func TestEarlyManifestContinuationRejectsCancelStaleNativeAndExpiredConsentWithoutWrites(t *testing.T) {
	for _, mode := range []string{"cancel", "expired", "wrong-digest", "helper-inode", "owner-inode", "keyring-inode", "foreign-manifest", "service-lost"} {
		t.Run(mode, func(t *testing.T) {
			env, before, boundary, files := earlyManifestFixture(t, true)
			now := env.Clock()
			env.Clock = func() time.Time { return now }
			child, p, sha, err := beginEarlyManifestContinuation(context.Background(), env, boundary)
			if err != nil {
				t.Fatal(err)
			}
			defer child.Close()
			choice := maintenanceChildChoice(p.PlanID, sha)
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "expired":
				now = p.ExpiresAt
			case "wrong-digest":
				choice.PreviewSHA256 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			case "helper-inode":
				repairReplaceFixture(t, path.Join(before.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName))
			case "owner-inode":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "auth/pairing.json"))
			case "keyring-inode":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json"))
			case "foreign-manifest":
				writeFixture(t, files.Target().Path, []byte("unrelated XML"))
			case "service-lost":
				boundary.launchd.(*firstStartLaunchdFixture).status = ServiceObservation{}
			}
			prior := maintenanceFixtureTree(t, env.Platform.HomeDir)
			result, err := child.Apply(context.Background(), choice)
			if mode == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("unsafe early continuation accepted")
			}
			assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
			if _, err := child.Apply(context.Background(), choice); err == nil {
				t.Fatal("decision reused")
			}
		})
	}
}

func TestEarlyManifestContinuationResumesCommittedBootstrapAndInvitationWithoutReplayingEffects(t *testing.T) {
	for _, point := range []string{"enrollment-committed", "wef-directory-committed", "invitation-committed", "file-committed"} {
		t.Run(point, func(t *testing.T) {
			env, before, boundary, _ := earlyManifestFixture(t, false)
			child, p, sha, err := beginEarlyManifestContinuation(context.Background(), env, boundary)
			if err != nil {
				t.Fatal(err)
			}
			child.native.checkpoint = func(actual string) error {
				if actual == point {
					return ErrStateDurability
				}
				return nil
			}
			if _, err := child.Apply(context.Background(), maintenanceChildChoice(p.PlanID, sha)); err == nil {
				t.Fatal("fixture stop not reached")
			}
			child.Close()
			if point == "file-committed" {
				state, err := OpenPrivateState(env.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				store, _ := NewPrivateFileEffectJournal(state)
				journal, err := store.Load()
				if err != nil {
					t.Fatal(err)
				}
				id := journal.Journal.Effects[len(journal.Journal.Effects)-1].ID
				state.Close()
				s, review, err := BeginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, Repair: &SetupResourceRepairRequest{Operation: "complete-recorded-file", EffectID: id}}, "repair")
				if err != nil {
					t.Fatal(err)
				}
				result, err := s.ApplyResource(context.Background(), resourceEffectChoice(review))
				s.Close()
				if err != nil || result.ResourceOutcome.OwnershipPending {
					t.Fatal("original metadata continuation", err)
				}
			} else {
				fresh, p, sha, err := beginEarlyManifestContinuation(context.Background(), env, boundary)
				if err != nil {
					t.Fatal("fresh continuation", err)
				}
				result, err := fresh.Apply(context.Background(), maintenanceChildChoice(p.PlanID, sha))
				fresh.Close()
				if err != nil || !result.FileCommitted || result.OwnershipPending {
					t.Fatal("fresh continuation result", err)
				}
			}
			for _, relative := range []string{"auth/pairing.json", "recovery/signing-keyring.json"} {
				if _, err := os.Stat(path.Join(before.Runtime.StateDir, relative)); err != nil {
					t.Fatal(err)
				}
			}
			if boundary.launchd.(*firstStartLaunchdFixture).bootstraps != 1 {
				t.Fatal("service replayed")
			}
		})
	}
}

func TestEarlyManifestContinuationPreservesPreviouslyRedeemedAddinIdentity(t *testing.T) {
	env, before, boundary, files := earlyManifestFixture(t, true)
	store := PrivateEnrollmentStore{Platform: env.Platform, Expected: before.Runtime}
	registry, err := NewEnrollmentRegistry(store, before.Runtime, env.Clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	invite, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := ParseAddinCredential(AddinCredentialPrefix + strings.Repeat("c", 43))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Redeem(context.Background(), invite, credential); err != nil {
		t.Fatal(err)
	}
	child, p, sha, err := beginEarlyManifestContinuation(context.Background(), env, boundary)
	if err != nil {
		t.Fatal(err)
	}
	result, err := child.Apply(context.Background(), maintenanceChildChoice(p.PlanID, sha))
	child.Close()
	if err != nil || !result.FileCommitted || result.OwnershipPending {
		t.Fatal("early scope with healthy identity", err)
	}
	fresh, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: env.Platform, Expected: result.Snapshot.Runtime}, result.Snapshot.Runtime, env.Clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if status, err := fresh.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
		t.Fatal("healthy Add-in identity revoked", status, err)
	}
	file, err := files.Read(files.Target())
	if err != nil {
		t.Fatal(err)
	}
	_, newInvite, err := ownedManifestFile(result.Snapshot, files.Target(), file)
	if err != nil || newInvite.Reveal() == invite.Reveal() {
		t.Fatal("old invitation was replayed", err)
	}
}

func TestEarlyManifestPublicSequenceRequiresIndependentApprovalAfterBootstrapClassification(t *testing.T) {
	env, _, boundary, _ := earlyManifestFixture(t, false)
	state, err := OpenPrivateState(env.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := state.Load()
	state.Close()
	if err != nil {
		t.Fatal(err)
	}
	store := PrivateEnrollmentStore{Platform: env.Platform, Backend: &enrollmentFaultBackend{stage: "authority-after"}, Expected: before.Runtime}
	registry, err := NewEnrollmentRegistry(store, before.Runtime, env.Clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if registry.Initialize(context.Background()) == nil {
		t.Fatal("fixture interruption did not fire")
	}
	request := SetupMaintenanceRequest{Version: ModelVersion, RepairSequence: &SetupResourceRepairSequence{Steps: []SetupResourceRepairRequest{{Operation: "classify-enrollment"}, {Operation: "continue-early-manifest"}}}}
	session, preview, err := beginSetupMaintenance(context.Background(), env, request, "repair", maintenanceBoundary{resource: boundary})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	first, err := session.ApplyResource(context.Background(), resourceEffectChoice(preview))
	if err != nil || first.ResourcePreview == nil || first.ResourcePreview.Operation != "continue-early-manifest" || first.ResourceSequence.SequenceComplete || len(first.ResourceSequence.Outcomes) != 1 {
		t.Fatal("early dependent sequence", err)
	}
	prior := maintenanceFixtureTree(t, env.Platform.HomeDir)
	choice := resourceEffectChoice(first)
	choice.Action, choice.ApproveEffects = "cancel", false
	final, err := session.ApplyResource(context.Background(), choice)
	if err != nil || final.Stage != "cancelled" || final.ResourceSequence.SequenceComplete || final.Complete {
		t.Fatal("dependent cancellation", err)
	}
	assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
}
