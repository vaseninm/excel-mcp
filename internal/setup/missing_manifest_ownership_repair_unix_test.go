//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

func TestMissingManifestFreshOwnershipContinuationNeverReissuesOrRewrites(t *testing.T) {
	for _, issue := range []string{"approve", "cancel", "expired-invitation", "edited-file", "uncommitted-file"} {
		t.Run(issue, func(t *testing.T) {
			environment, before, files, credential, now := missingManifestRepairFixture(t)
			session, preview, digest := beginMissingManifest(t, environment)
			stage := "file-committed"
			if issue == "uncommitted-file" {
				stage = "native-published"
			}
			session.native.checkpoint = func(point string) error {
				if point == stage {
					return errors.New("fixture stop")
				}
				return nil
			}
			_, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, digest))
			if err == nil {
				t.Fatal("fixture publication did not stop")
			}
			if issue == "edited-file" {
				writeFixture(t, files.Target().Path, []byte("preserve manual edit"))
			}
			if issue == "expired-invitation" {
				*now = now.Add(MaxInvitationLifetime + time.Minute)
			}
			prior := maintenanceFixtureTree(t, environment.Platform.HomeDir)
			fresh, repairPreview, repairDigest, err := BeginMissingManifestOwnership(context.Background(), environment)
			if issue == "edited-file" || issue == "uncommitted-file" {
				if err == nil || fresh != nil {
					t.Fatal("unproven native file adopted")
				}
				assertMaintenanceFixtureTree(t, environment.Platform.HomeDir, prior)
				return
			}
			if err != nil || repairPreview.Scope != "committed-repaired-manifest-ownership-only" || repairPreview.InvitationLifetimeSeconds != 0 || repairPreview.Revision != 2 {
				t.Fatal("fresh ownership preview", err)
			}
			assertMaintenanceFixtureTree(t, environment.Platform.HomeDir, prior)
			file, err := files.Read(files.Target())
			if err != nil {
				t.Fatal(err)
			}
			choice := maintenanceChildChoice(repairPreview.PlanID, repairDigest)
			if issue == "cancel" {
				choice.Action, choice.ApproveEffects = "cancel", false
			}
			result, err := fresh.Apply(context.Background(), choice)
			if err != nil {
				t.Fatal("ownership continuation", err)
			}
			if issue == "cancel" {
				if !result.Cancelled {
					t.Fatal("not cancelled")
				}
				assertMaintenanceFixtureTree(t, environment.Platform.HomeDir, prior)
				return
			}
			if !result.FileCommitted || result.OwnershipPending || result.InvitationIssued || result.PairingPending || result.ManifestPending || result.InvitationExpiry != nil {
				t.Fatal("metadata-only continuation claimed another effect")
			}
			afterFile, err := files.Read(files.Target())
			if err != nil || afterFile.Proof != file.Proof {
				t.Fatal("native XML rewritten", err)
			}
			if _, _, err := ownedManifestFile(result.Snapshot, files.Target(), afterFile); err != nil {
				t.Fatal("ownership not recorded", err)
			}
			after := maintenanceFixtureTree(t, environment.Platform.HomeDir)
			for name, node := range prior {
				if name == path.Join(before.Runtime.StateDir, runtimeFile) || name == path.Join(before.Runtime.StateDir, installationFile) || name == path.Join(before.Runtime.StateDir, initialPublicationFile) {
					continue
				}
				current := after[name]
				if !os.SameFile(node.info, current.info) || node.info.Mode() != current.info.Mode() || !reflect.DeepEqual(node.data, current.data) {
					t.Fatal("metadata continuation changed unrelated native node", path.Base(name))
				}
			}
			registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: environment.Platform, Expected: result.Snapshot.Runtime}, result.Snapshot.Runtime, environment.Clock, nil)
			if status, err := registry.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
				t.Fatal("active credential lost", err)
			}
			if _, err := fresh.Apply(context.Background(), choice); err == nil {
				t.Fatal("fresh capability replayed")
			}
		})
	}
}

func TestMissingManifestRepairedRevisionRemainsMonotonicAcrossRepairAndPair(t *testing.T) {
	environment, _, files, _, _ := missingManifestRepairFixture(t)
	session, preview, digest := beginMissingManifest(t, environment)
	result, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, digest))
	if err != nil {
		t.Fatal(err)
	}
	// Ordinary replacement continues to increment the canonical revision. It
	// cannot be confused with the preceding absent-resource repair capability.
	registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: environment.Platform, Expected: result.Snapshot.Runtime}, result.Snapshot.Runtime, environment.Clock, nil)
	invitation, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), "effect-v1.123456789abcdef0123456789abcde76", environment.Clock)
	if err != nil {
		t.Fatal(err)
	}
	file, err := files.Install(context.Background(), result.Snapshot, invitation, environment.Clock, checkpoints)
	if err != nil {
		t.Fatal(err)
	}
	owned := ownJournalledManifestFixture(t, state, result.Snapshot, file)
	if revision, _, err := ownedManifestFile(owned, files.Target(), file); err != nil || revision != 3 {
		t.Fatal("ordinary revision diverged", err)
	}
	if state.Close() != nil {
		t.Fatal("release fixture")
	}
	if os.Rename(files.Target().Path, files.Target().Path+"-second-retained-fixture") != nil {
		t.Fatal("fixture second missing manifest")
	}
	fresh, nextPreview, _, err := BeginMissingManifestRepair(context.Background(), environment)
	if err != nil || nextPreview.Revision != 4 {
		t.Fatal("repair revision diverged", err)
	}
	if fresh.Close() != nil {
		t.Fatal("close preview")
	}
}
