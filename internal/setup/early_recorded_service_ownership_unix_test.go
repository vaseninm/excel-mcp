//go:build darwin || linux

package setup

import (
	"context"
	"os"
	"path"
	"testing"
	"time"
)

func earlyRecordedServiceFixture(t *testing.T) (*PrivateState, Snapshot, string, *time.Time) {
	t.Helper()
	state, before, id, now := recordedFileOutcomeFixture(t, "service", true)
	clock := func() time.Time { return *now }
	session, preview, sha, err := BeginRecordedFileOutcome(context.Background(), state, id, clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ClassifyApprovedResourceRepairOutcome(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, sha)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path.Join(before.Runtime.StateDir, "auth"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, path.Join(before.Runtime.StateDir, "auth", "retained-owner"), []byte("opaque retained owner fixture; metadata-only scope"))
	return state, before, id, now
}

func TestEarlyRecordedServiceOwnershipPreservesMissingBootstrapAndAllExternalFiles(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		t.Run(map[bool]string{false: "approve", true: "cancel"}[cancel], func(t *testing.T) {
			state, before, id, now := earlyRecordedServiceFixture(t)
			clock := func() time.Time { return *now }
			if s, _, _, err := BeginRecordedFileOwnership(context.Background(), state, id, nil, clock, nil); err == nil || s != nil {
				t.Fatal("ordinary scope bypassed bootstrap")
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			session, preview, sha, err := BeginEarlyRecordedServiceOwnership(context.Background(), state, id, clock, nil)
			if err != nil || preview.Scope != "early-committed-service-file-ownership-only" {
				t.Fatal("early preview", err)
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			choice := maintenanceChildChoice(preview.PlanID, sha)
			if cancel {
				choice.Action, choice.ApproveEffects = "cancel", false
			}
			result, err := CompleteApprovedRecordedFileOwnership(context.Background(), state, session, choice)
			if err != nil {
				t.Fatal("early completion", err)
			}
			if cancel {
				if !result.Cancelled {
					t.Fatal("cancel")
				}
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			} else {
				if result.OwnershipPending || !result.FileCommitted || result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 {
					t.Fatal("wrong completion")
				}
				after := maintenanceFixtureTree(t, state.platform.HomeDir)
				for name, node := range prior {
					if name == path.Join(before.Runtime.StateDir, runtimeFile) || name == path.Join(before.Runtime.StateDir, installationFile) || name == path.Join(before.Runtime.StateDir, initialPublicationFile) {
						continue
					}
					got := after[name]
					if got.info == nil || !os.SameFile(node.info, got.info) || string(got.data) != string(node.data) {
						t.Fatal("metadata scope changed external authority", name)
					}
				}
			}
			if _, err := os.Lstat(path.Join(before.Runtime.StateDir, "auth/bootstrap")); !os.IsNotExist(err) {
				t.Fatal("bootstrap invented", err)
			}
			if _, err := CompleteApprovedRecordedFileOwnership(context.Background(), state, session, choice); err == nil {
				t.Fatal("one-shot replay")
			}
		})
	}
}

func TestEarlyRecordedServiceOwnershipRefusesConcurrentBootstrapWithoutWriting(t *testing.T) {
	state, before, id, now := earlyRecordedServiceFixture(t)
	session, preview, sha, err := BeginEarlyRecordedServiceOwnership(context.Background(), state, id, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path.Join(before.Runtime.StateDir, "auth/bootstrap"), 0o700); err != nil {
		t.Fatal(err)
	}
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	if _, err := CompleteApprovedRecordedFileOwnership(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, sha)); err == nil {
		t.Fatal("unknown bootstrap adopted")
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
}
