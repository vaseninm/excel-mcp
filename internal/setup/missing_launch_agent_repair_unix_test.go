//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

func missingAgentRepairFixture(t *testing.T) (*PrivateState, Snapshot, *LocalLaunchAgentFiles, *uninstallFilesServiceFixture, *time.Time, EnrollmentSecret) {
	t.Helper()
	platform, before, files, _, clock := installedServiceEffectFixture(t)
	now := clock()
	for _, folder := range []string{"auth", "recovery"} {
		if err := os.Mkdir(path.Join(before.Runtime.StateDir, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, path.Join(before.Runtime.StateDir, folder, "repair-retained-key"), []byte("opaque "+folder+" fixture key"))
	}
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: before.Runtime}, before.Runtime, func() time.Time { return now }, nil)
	if err != nil || registry.Initialize(context.Background()) != nil {
		t.Fatal("repair fixture enrollment", err)
	}
	invitation, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := ParseAddinCredential(AddinCredentialPrefix + strings.Repeat("c", 43))
	if err != nil || registry.Redeem(context.Background(), invitation, credential) != nil {
		t.Fatal("repair fixture credential", err)
	}
	if err := os.Rename(files.Agent().Path, files.Agent().Path+"-retained-fixture"); err != nil {
		t.Fatal(err)
	}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	return state, before, files, &uninstallFilesServiceFixture{agent: files.Agent()}, &now, credential
}

func beginMissingAgent(t *testing.T, state *PrivateState, service UninstallServiceObserver, now *time.Time) (*MissingLaunchAgentRepairSession, MissingLaunchAgentRepairPreview, string) {
	t.Helper()
	session, preview, digest, err := BeginMissingLaunchAgentRepair(context.Background(), state, service, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal("missing plist preview", err)
	}
	return session, preview, digest
}

func TestMissingLaunchAgentRepairRecreatesOnlyProvenResourceAndPreservesAuthority(t *testing.T) {
	state, before, files, service, now, credential := missingAgentRepairFixture(t)
	foreign := path.Join(path.Dir(files.Agent().Path), "foreign.plist")
	writeFixture(t, foreign, []byte("unrelated plist"))
	priorTree := maintenanceFixtureTree(t, state.platform.HomeDir)
	session, preview, digest := beginMissingAgent(t, state, service, now)
	defer session.Close()
	if preview.Scope != "missing-owned-plist-only" || preview.Path != files.Agent().Path || preview.ExpiresAt != preview.CreatedAt.Add(15*time.Minute) {
		t.Fatal("incorrect repair scope")
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, priorTree)
	raw, _ := json.Marshal(session)
	if string(raw) != `"missing LaunchAgent repair session [INTERNAL]"` {
		t.Fatal("native repair capability serialized")
	}
	// Public values never select the path or lengthen the native consent.
	preview.Path, preview.ExpiresAt = foreign, preview.ExpiresAt.Add(365*24*time.Hour)
	choice := maintenanceChildChoice(preview.PlanID, digest)
	result, err := RepairApprovedMissingLaunchAgent(context.Background(), state, session, choice)
	if err != nil || !result.FileCommitted || result.OwnershipPending || result.Cancelled || result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 ||
		result.Snapshot.Runtime.Origin != before.Runtime.Origin || result.Snapshot.Runtime.TLS != before.Runtime.TLS {
		t.Fatal("missing plist repair", result.FileCommitted, result.OwnershipPending, err)
	}
	current, err := files.Read(files.Agent())
	if err != nil || ownedAgentFile(result.Snapshot, files.Agent(), current) != nil || current.Proof.Identity == before.Installation.Resources[0].Stamp.Identity {
		t.Fatal("recreated plist lacks new exact ownership", err)
	}
	store, _ := NewPrivateFileEffectJournal(state)
	journal, err := store.Load()
	if err != nil || len(journal.Journal.Services) != 2 {
		t.Fatal("repair receipts", err)
	}
	receipt := journal.Journal.Services[1]
	if receipt.Repair == nil || receipt.Repair.Resource != before.Installation.Resources[0] || receipt.BeforeFile == nil || receipt.BeforeFile.Exists ||
		receipt.Phase != EffectCommitted || receipt.Prepared == nil || receipt.AfterFile == nil || receipt.Prepared.Proof != current.Proof || *receipt.AfterFile != current.Proof {
		t.Fatal("old ownership/native before/prepared/commit evidence lost")
	}
	// Everything except the exact recreated file and journal/private pair remains
	// byte-, mode- and inode-identical, including keys and bootstrap credentials.
	afterTree := maintenanceFixtureTree(t, state.platform.HomeDir)
	for name, node := range priorTree {
		if name == path.Join(before.Runtime.StateDir, "setup", journalFile) || name == path.Join(before.Runtime.StateDir, runtimeFile) ||
			name == path.Join(before.Runtime.StateDir, installationFile) || name == path.Join(before.Runtime.StateDir, initialPublicationFile) {
			continue
		}
		actual := afterTree[name]
		if !os.SameFile(node.info, actual.info) || node.info.Mode() != actual.info.Mode() || !bytes.Equal(node.data, actual.data) {
			t.Fatal("plist repair changed an unrelated fixture resource", path.Base(name))
		}
	}
	if _, err := RepairApprovedMissingLaunchAgent(context.Background(), state, session, choice); err == nil {
		t.Fatal("repair capability replayed")
	}
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("release repair fixture")
	}
	registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: result.Snapshot.Runtime}, result.Snapshot.Runtime, func() time.Time { return *now }, nil)
	if status, err := registry.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
		t.Fatal("plist repair revoked an active credential", err)
	}
}

func TestMissingLaunchAgentRepairRefusesStaleEditedClosedOrExpiredScope(t *testing.T) {
	for _, issue := range []string{"cancel", "digest", "expired", "rewind", "context", "foreign-target", "loaded-service", "closed-bootstrap", "changed-generation", "journal-replaced", "directory-replaced"} {
		t.Run(issue, func(t *testing.T) {
			state, before, files, service, now, _ := missingAgentRepairFixture(t)
			session, preview, digest := beginMissingAgent(t, state, service, now)
			defer session.Close()
			choice := maintenanceChildChoice(preview.PlanID, digest)
			ctx := context.Background()
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "digest":
				choice.PreviewSHA256 = contentDigest([]byte("untrusted"))
			case "expired":
				*now = preview.ExpiresAt
			case "rewind":
				*now = now.Add(-time.Second)
			case "context":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "foreign-target":
				writeFixture(t, files.Agent().Path, []byte("preserve owner edit"))
			case "loaded-service":
				service.value = ServiceObservation{Loaded: true, ProcessID: 77}
			case "closed-bootstrap":
				if state.Close() != nil {
					t.Fatal("release fixture")
				}
				registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: state.platform, Expected: before.Runtime}, before.Runtime, func() time.Time { return *now }, nil)
				if registry.CloseBootstrap(context.Background()) != nil {
					t.Fatal("close fixture bootstrap")
				}
				// The original native handle is consumed/fails closed, not silently
				// swapped for a newly opened state after losing its installation lock.
			case "changed-generation":
				runtime, installation := nextPrivatePair(t, before, *now)
				if _, err := state.PublishJournalled(before, runtime, installation, *now); err != nil {
					t.Fatal(err)
				}
			case "journal-replaced":
				name := path.Join(before.Runtime.StateDir, "setup", journalFile)
				raw, _ := os.ReadFile(name)
				if os.Rename(name, name+"-retained-fixture") != nil {
					t.Fatal("fixture journal replacement")
				}
				writeFixture(t, name, raw)
			case "directory-replaced":
				directory := path.Dir(files.Agent().Path)
				if os.Rename(directory, directory+"-retained-fixture") != nil || os.Mkdir(directory, 0o700) != nil {
					t.Fatal("fixture parent replacement")
				}
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			result, err := RepairApprovedMissingLaunchAgent(ctx, state, session, choice)
			if issue == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("cancel failed", err)
				}
			} else if err == nil || result.FileCommitted || result.OwnershipPending {
				t.Fatal("unsafe repair applied", err)
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func TestMissingLaunchAgentRepairInterruptedEffectsAreRetainedAndNotReplayed(t *testing.T) {
	for _, point := range []string{"before-intent", "intent", "prepared", "native-published", "file-committed", "ownership:before-publication", "ownership:pair:intent", "ownership:pair:installation.json:after", "ownership:committed"} {
		t.Run(point, func(t *testing.T) {
			state, before, files, service, now, _ := missingAgentRepairFixture(t)
			session, preview, digest := beginMissingAgent(t, state, service, now)
			defer session.Close()
			reached := false
			session.native.checkpoint = func(stage string) error {
				if stage == point {
					reached = true
					return errors.New("DO-NOT-ECHO")
				}
				return nil
			}
			result, err := RepairApprovedMissingLaunchAgent(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
			if err == nil || !reached || result.Cancelled || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("repair interruption concealed", point, err)
			}
			wantFile := point != "before-intent" && point != "intent" && point != "prepared"
			current, readErr := files.Read(files.Agent())
			if readErr != nil || current.Proof.Exists != wantFile {
				t.Fatal("repair file outcome", point, readErr)
			}
			if _, err := RepairApprovedMissingLaunchAgent(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest)); err == nil {
				t.Fatal("interrupted native capability replayed")
			}
			for _, folder := range []string{"auth", "recovery"} {
				raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, folder, "repair-retained-key"))
				if err != nil || string(raw) != "opaque "+folder+" fixture key" {
					t.Fatal("repair interruption regenerated a key")
				}
			}
			if point == "before-intent" {
				after, _ := state.Load()
				if !reflect.DeepEqual(after, before) {
					t.Fatal("pre-intent interruption changed ownership")
				}
			}
		})
	}
}
