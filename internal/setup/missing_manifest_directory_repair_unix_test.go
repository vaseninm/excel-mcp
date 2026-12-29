//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

func missingManifestDirectoryFixture(t *testing.T) (*PrivateState, DiscoveryEnvironment, Snapshot, *LocalManifestFiles, *time.Time) {
	t.Helper()
	environment, before, files, _, now := missingManifestRepairFixture(t)
	wef := path.Dir(files.Target().Path)
	if os.Rename(wef, wef+"-retained-fixture") != nil {
		t.Fatal("retain WEF fixture")
	}
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	return state, environment, before, files, now
}

func beginMissingManifestDirectory(t *testing.T, state *PrivateState, now *time.Time) (*MissingManifestDirectorySession, MissingManifestDirectoryPreview, string) {
	t.Helper()
	session, preview, digest, err := BeginMissingManifestDirectory(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal("missing WEF preview", err)
	}
	return session, preview, digest
}

func TestMissingManifestDirectoryRepairsOnlyFinalWEFAndAllowsSeparateFileConsent(t *testing.T) {
	state, environment, before, files, now := missingManifestDirectoryFixture(t)
	foreign := path.Join(path.Dir(path.Dir(files.Target().Path)), "unrelated-office-cache")
	if os.Mkdir(foreign, 0o700) != nil {
		t.Fatal("fixture cache")
	}
	writeFixture(t, path.Join(foreign, "keep.data"), []byte("unrelated Office cache/workbook data"))
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	session, preview, digest := beginMissingManifestDirectory(t, state, now)
	if preview.Scope != "missing-manifest-parent-directory-only" || preview.Path != path.Dir(files.Target().Path) {
		t.Fatal("wrong directory scope")
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
	preview.Path, preview.ExpiresAt = foreign, preview.ExpiresAt.Add(365*24*time.Hour)
	choice := maintenanceChildChoice(preview.PlanID, digest)
	result, err := RepairApprovedMissingManifestDirectory(context.Background(), state, session, choice)
	if err != nil || !result.DirectoryCommitted || result.DirectoryPending {
		t.Fatal("directory repair", err)
	}
	proof, err := files.ReadDirectory()
	if err != nil || !proof.Exists || proof.Mode != 0o700 {
		t.Fatal("directory native proof", err)
	}
	file, err := files.Read(files.Target())
	if err != nil || file.Proof.Exists {
		t.Fatal("directory scope wrote manifest/invitation", err)
	}
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, before) {
		t.Fatal("directory scope changed/forgot ownership", err)
	}
	after := maintenanceFixtureTree(t, state.platform.HomeDir)
	if len(after) != len(prior)+1 {
		t.Fatal("created more than the final WEF directory")
	}
	for name, node := range prior {
		if name == path.Join(before.Runtime.StateDir, "setup", journalFile) {
			continue
		}
		actual := after[name]
		if !os.SameFile(node.info, actual.info) || node.info.Mode() != actual.info.Mode() || !bytes.Equal(node.data, actual.data) {
			t.Fatal("directory repair changed unrelated resource", path.Base(name))
		}
	}
	if _, err := RepairApprovedMissingManifestDirectory(context.Background(), state, session, choice); err == nil {
		t.Fatal("directory repair replayed")
	}
	if state.Close() != nil {
		t.Fatal("release directory fixture")
	}
	fresh, public, hash := beginMissingManifest(t, environment)
	if result, err := fresh.Apply(context.Background(), maintenanceChildChoice(public.PlanID, hash)); err != nil || !result.FileCommitted || result.OwnershipPending {
		t.Fatal("separate manifest repair after directory", err)
	}
}

func TestMissingManifestDirectoryStaleOrChangedPreviewRefusesAllEffects(t *testing.T) {
	for _, issue := range []string{"cancel", "expiry", "rewind", "digest", "created-directory", "changed-parent", "context", "generation", "closed-bootstrap"} {
		t.Run(issue, func(t *testing.T) {
			state, environment, before, files, now := missingManifestDirectoryFixture(t)
			session, preview, digest := beginMissingManifestDirectory(t, state, now)
			choice := maintenanceChildChoice(preview.PlanID, digest)
			ctx := context.Background()
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "expiry":
				*now = preview.ExpiresAt
			case "rewind":
				*now = now.Add(-time.Second)
			case "digest":
				choice.PreviewSHA256 = contentDigest([]byte("untrusted"))
			case "created-directory":
				if os.Mkdir(path.Dir(files.Target().Path), 0o700) != nil {
					t.Fatal("foreign directory fixture")
				}
			case "changed-parent":
				folder := path.Dir(path.Dir(files.Target().Path))
				if os.Rename(folder, folder+"-retained-fixture") != nil || os.Mkdir(folder, 0o700) != nil {
					t.Fatal("parent replacement fixture")
				}
			case "context":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "generation":
				runtime, installation := nextPrivatePair(t, before, *now)
				if _, err := state.PublishJournalled(before, runtime, installation, *now); err != nil {
					t.Fatal(err)
				}
			case "closed-bootstrap":
				if state.Close() != nil {
					t.Fatal("release fixture")
				}
				registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: environment.Platform, Expected: before.Runtime}, before.Runtime, environment.Clock, nil)
				if registry.CloseBootstrap(ctx) != nil {
					t.Fatal("close fixture ledger")
				}
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			result, err := RepairApprovedMissingManifestDirectory(ctx, state, session, choice)
			if issue == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("cancel failed", err)
				}
			} else if err == nil || result.DirectoryCommitted || result.DirectoryPending {
				t.Fatal("unsafe mkdir dispatched", err)
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func TestMissingManifestDirectoryInterruptedMkdirCannotBeAdoptedOrReplayed(t *testing.T) {
	for _, stage := range []string{"before-intent", "intent", "before-mkdir", "native-created", "committed"} {
		t.Run(stage, func(t *testing.T) {
			state, _, _, files, now := missingManifestDirectoryFixture(t)
			session, preview, digest := beginMissingManifestDirectory(t, state, now)
			session.native.checkpoint = func(point string) error {
				if point == stage {
					return errors.New("DO-NOT-ECHO fixture secret")
				}
				return nil
			}
			choice := maintenanceChildChoice(preview.PlanID, digest)
			result, err := RepairApprovedMissingManifestDirectory(context.Background(), state, session, choice)
			if err == nil || result.DirectoryCommitted != (stage == "committed") {
				t.Fatal("interruption outcome differs", err)
			}
			proof, err := files.ReadDirectory()
			if err != nil || proof.Exists != (stage == "native-created" || stage == "committed") {
				t.Fatal("native mkdir outcome differs", err)
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			if _, err := RepairApprovedMissingManifestDirectory(context.Background(), state, session, choice); err == nil {
				t.Fatal("old directory capability replayed")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			if stage == "native-created" {
				journal, decision, err := ReconcileJournalledManifestDirectory(state, files, session.native.effectID, *now)
				if err != nil || decision.Phase != EffectUnknown || len(journal.Journal.ManifestDirectories) != 1 || journal.Journal.ManifestDirectories[0].After != nil {
					t.Fatal("unacknowledged mkdir adopted from matching mode", err)
				}
				if fresh, _, _, err := BeginMissingManifestDirectory(context.Background(), state, func() time.Time { return *now }, nil); err == nil || fresh != nil {
					t.Fatal("uncertain mkdir allowed another attempt")
				}
			}
		})
	}
}

func TestMissingManifestDirectoryDoesNotCreateOfficeParent(t *testing.T) {
	state, _, _, files, now := missingManifestDirectoryFixture(t)
	parent := path.Dir(path.Dir(files.Target().Path))
	if os.Rename(parent, parent+"-retained-fixture") != nil {
		t.Fatal("missing Documents fixture")
	}
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	if session, _, _, err := BeginMissingManifestDirectory(context.Background(), state, func() time.Time { return *now }, nil); err == nil || session != nil {
		t.Fatal("missing Office parent silently accepted")
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
}
