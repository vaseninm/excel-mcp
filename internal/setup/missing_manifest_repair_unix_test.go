//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

func missingManifestRepairFixture(t *testing.T) (DiscoveryEnvironment, Snapshot, *LocalManifestFiles, EnrollmentSecret, *time.Time) {
	t.Helper()
	state, before, files, invitation := manifestEffectFixture(t)
	checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), manifestEffectFixtureID, testNow)
	if err != nil {
		t.Fatal(err)
	}
	file, err := files.Install(context.Background(), before, invitation, testNow, checkpoints)
	if err != nil {
		t.Fatal(err)
	}
	owned := ownJournalledManifestFixture(t, state, before, file)
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("release manifest fixture")
	}
	now := testNow()
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: owned.Runtime}, owned.Runtime, func() time.Time { return now }, nil)
	credential, parseErr := ParseAddinCredential(AddinCredentialPrefix + strings.Repeat("c", 43))
	if err != nil || parseErr != nil || registry.Redeem(context.Background(), invitation, credential) != nil {
		t.Fatal("manifest credential fixture", err)
	}
	if os.Rename(files.Target().Path, files.Target().Path+"-retained-fixture") != nil {
		t.Fatal("retain old manifest fixture")
	}
	return DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return now }}}, owned, files, credential, &now
}

func beginMissingManifest(t *testing.T, environment DiscoveryEnvironment) (*MissingManifestRepairSession, MissingManifestRepairPreview, string) {
	t.Helper()
	session, preview, digest, err := BeginMissingManifestRepair(context.Background(), environment)
	if err != nil {
		t.Fatal("missing manifest preview", err)
	}
	return session, preview, digest
}

func TestMissingManifestRepairFreshInvitationExactOwnershipAndPreservedCredentials(t *testing.T) {
	environment, before, files, credential, now := missingManifestRepairFixture(t)
	foreign := path.Join(path.Dir(files.Target().Path), "foreign.xml")
	writeFixture(t, foreign, []byte("unrelated manifest"))
	prior := maintenanceFixtureTree(t, environment.Platform.HomeDir)
	session, preview, digest := beginMissingManifest(t, environment)
	if preview.Scope != "missing-owned-manifest-only" || preview.Revision != 2 || !preview.PreserveActiveCredentials ||
		preview.InvitationLifetimeSeconds != 900 || preview.ExpiresAt != now.Add(MaxInvitationLifetime) {
		t.Fatal("incorrect manifest repair scope")
	}
	assertMaintenanceFixtureTree(t, environment.Platform.HomeDir, prior)
	raw, _ := json.Marshal(session)
	if string(raw) != `"missing manifest repair session [INTERNAL]"` {
		t.Fatal("serialized native capability")
	}
	preview.ManifestPath, preview.Revision, preview.ExpiresAt = foreign, 60000, preview.ExpiresAt.Add(365*24*time.Hour)
	choice := maintenanceChildChoice(preview.PlanID, digest)
	result, err := session.Apply(context.Background(), choice)
	if err != nil || !result.InvitationIssued || result.PairingPending || result.ManifestPending || !result.FileCommitted || result.OwnershipPending ||
		result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 || result.Snapshot.Runtime.Origin != before.Runtime.Origin ||
		result.Snapshot.Runtime.TLS != before.Runtime.TLS || result.InvitationExpiry == nil || *result.InvitationExpiry != now.Add(MaxInvitationLifetime) {
		t.Fatal("missing manifest repair result", result.InvitationIssued, result.FileCommitted, result.OwnershipPending, err)
	}
	actual, err := files.Read(files.Target())
	revision, invitation, ownedErr := ownedManifestFile(result.Snapshot, files.Target(), actual)
	if err != nil || ownedErr != nil || revision != 2 {
		t.Fatal("repaired manifest lacks canonical ownership", err, ownedErr)
	}
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	store, _ := NewPrivateFileEffectJournal(state)
	journal, err := store.Load()
	if err != nil || len(journal.Journal.Effects) != 2 {
		t.Fatal("repair receipts", err)
	}
	receipt := journal.Journal.Effects[1]
	if receipt.Repair == nil || receipt.Repair.Resource != before.Installation.Resources[0] || receipt.Before.Exists || receipt.Phase != EffectCommitted ||
		receipt.Prepared == nil || receipt.After == nil || *receipt.After != actual.Proof || receipt.Prepared.Proof != actual.Proof {
		t.Fatal("repair native evidence lost")
	}
	ledger, err := readManifestEnrollment(state)
	if err != nil || !manifestInvitationValid(files.Target(), ledger, invitation, *now) {
		t.Fatal("new invitation not bound to committed ledger", err)
	}
	raw, _ = json.Marshal(journal)
	resultRaw, _ := json.Marshal(result)
	if bytes.Contains(raw, []byte(invitation.Reveal())) || bytes.Contains(resultRaw, []byte(invitation.Reveal())) || bytes.Contains(raw, []byte("<OfficeApp")) {
		t.Fatal("manifest repair leaked invitation/XML")
	}
	if state.Close() != nil {
		t.Fatal("release repair state")
	}
	registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: environment.Platform, Expected: result.Snapshot.Runtime}, result.Snapshot.Runtime, environment.Clock, nil)
	if status, err := registry.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
		t.Fatal("active credential revoked", err)
	}
	if _, err := session.Apply(context.Background(), choice); err == nil {
		t.Fatal("repair replayed")
	}
	after := maintenanceFixtureTree(t, environment.Platform.HomeDir)
	allowed := map[string]bool{}
	for _, name := range []string{runtimeFile, installationFile, initialPublicationFile, "setup/" + journalFile,
		"auth/bootstrap/" + enrollmentFile, "auth/bootstrap/" + enrollmentPublicationFile} {
		allowed[path.Join(before.Runtime.StateDir, name)] = true
	}
	for name, node := range prior {
		if allowed[name] {
			continue
		}
		current := after[name]
		if !os.SameFile(node.info, current.info) || node.info.Mode() != current.info.Mode() || !bytes.Equal(node.data, current.data) {
			t.Fatal("unrelated resource changed", path.Base(name))
		}
	}
}

func TestMissingManifestRepairRefusesStaleForeignUnsafeOrClosedBeforeIssuance(t *testing.T) {
	for _, issue := range []string{"cancel", "digest", "expiry", "rewind", "context", "foreign-target", "matching-old-bytes", "directory-replaced", "closed-bootstrap", "changed-generation", "journal-replaced", "ledger-replaced", "entropy", "slow-entropy"} {
		t.Run(issue, func(t *testing.T) {
			environment, before, files, _, now := missingManifestRepairFixture(t)
			random := &repairFixtureEntropy{reader: bytes.NewReader(bytes.Repeat([]byte{19}, 4096))}
			environment.Random = random
			session, preview, digest := beginMissingManifest(t, environment)
			choice := maintenanceChildChoice(preview.PlanID, digest)
			ctx := context.Background()
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "digest":
				choice.PreviewSHA256 = contentDigest([]byte("untrusted"))
			case "expiry":
				*now = preview.ExpiresAt
			case "rewind":
				*now = now.Add(-time.Second)
			case "context":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			case "foreign-target":
				writeFixture(t, files.Target().Path, []byte("manual manifest"))
			case "matching-old-bytes":
				raw, _ := os.ReadFile(files.Target().Path + "-retained-fixture")
				writeFixture(t, files.Target().Path, raw)
			case "directory-replaced":
				folder := path.Dir(files.Target().Path)
				if os.Rename(folder, folder+"-retained-fixture") != nil || os.Mkdir(folder, 0o700) != nil {
					t.Fatal("fixture directory replacement")
				}
			case "closed-bootstrap":
				registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: environment.Platform, Expected: before.Runtime}, before.Runtime, environment.Clock, nil)
				if registry.CloseBootstrap(ctx) != nil {
					t.Fatal("close fixture bootstrap")
				}
			case "changed-generation":
				state, err := OpenPrivateState(environment.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				runtime, installation := nextPrivatePair(t, before, *now)
				_, err = state.PublishJournalled(before, runtime, installation, *now)
				if err != nil || state.Close() != nil {
					t.Fatal("fixture generation change", err)
				}
			case "journal-replaced":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "setup", journalFile))
			case "ledger-replaced":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile))
			case "entropy":
				random.fail = true
			case "slow-entropy":
				random.after = func() { *now = preview.ExpiresAt }
			}
			prior := maintenanceFixtureTree(t, environment.Platform.HomeDir)
			result, err := session.Apply(ctx, choice)
			if issue == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("cancel failed", err)
				}
			} else if err == nil || result.InvitationIssued || result.FileCommitted {
				t.Fatal("unsafe repair applied", err)
			}
			assertMaintenanceFixtureTree(t, environment.Platform.HomeDir, prior)
		})
	}
}

func TestMissingManifestRepairRejectsSymlinkWithoutFollowingIt(t *testing.T) {
	environment, _, files, _, _ := missingManifestRepairFixture(t)
	session, preview, digest := beginMissingManifest(t, environment)
	prior := maintenanceFixtureTree(t, environment.Platform.HomeDir)
	target := files.Target().Path + "-retained-fixture"
	if os.Symlink(target, files.Target().Path) != nil {
		t.Fatal("fixture symlink")
	}
	result, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, digest))
	link, linkErr := os.Readlink(files.Target().Path)
	if err == nil || result.InvitationIssued || result.FileCommitted || linkErr != nil || link != target {
		t.Fatal("symlink changed or followed", err)
	}
	// Remove only the symlink created by this isolated test to compare all other
	// native nodes with the original tree (the shared helper rejects symlinks).
	if os.Remove(files.Target().Path) != nil {
		t.Fatal("fixture symlink cleanup")
	}
	assertMaintenanceFixtureTree(t, environment.Platform.HomeDir, prior)
}

type repairFixtureEntropy struct {
	reader io.Reader
	fail   bool
	after  func()
}

func (random *repairFixtureEntropy) Read(buffer []byte) (int, error) {
	if random.fail {
		return 0, io.ErrUnexpectedEOF
	}
	n, err := random.reader.Read(buffer)
	if random.after != nil {
		random.after()
	}
	return n, err
}

func repairReplaceFixture(t *testing.T, name string) {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil || os.Rename(name, name+"-retained-fixture") != nil {
		t.Fatal("fixture replacement", err)
	}
	writeFixture(t, name, raw)
}

func TestMissingManifestRepairInterruptedEffectsAreNotReplayed(t *testing.T) {
	for _, stage := range []string{"before-issue", "invitation-committed", "before-intent", "intent", "prepared", "native-published", "file-committed", "ownership:before-publication", "ownership:pair:intent", "ownership:pair:installation.json:after", "ownership:committed"} {
		t.Run(stage, func(t *testing.T) {
			environment, before, files, credential, now := missingManifestRepairFixture(t)
			session, preview, digest := beginMissingManifest(t, environment)
			session.native.checkpoint = func(point string) error {
				if point == stage {
					return errors.New("DO-NOT-ECHO fixture secret")
				}
				return nil
			}
			choice := maintenanceChildChoice(preview.PlanID, digest)
			result, err := session.Apply(context.Background(), choice)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("interruption ignored/leaked", err)
			}
			if result.InvitationIssued != (stage != "before-issue") {
				t.Fatal("issuance result untruthful")
			}
			actual, readErr := files.Read(files.Target())
			if readErr != nil {
				t.Fatal(readErr)
			}
			wantFile := stage == "native-published" || stage == "file-committed" || strings.HasPrefix(stage, "ownership:")
			if actual.Proof.Exists != wantFile {
				t.Fatal("native effect outcome differs", stage)
			}
			wantCommit := stage == "file-committed" || strings.HasPrefix(stage, "ownership:")
			if result.FileCommitted != wantCommit {
				t.Fatal("file receipt result differs", stage)
			}
			prior := maintenanceFixtureTree(t, environment.Platform.HomeDir)
			if _, err := session.Apply(context.Background(), choice); err == nil {
				t.Fatal("old repair capability replayed")
			}
			assertMaintenanceFixtureTree(t, environment.Platform.HomeDir, prior)
			// Outside private-pair interruption the old active identity survives;
			// other pending publication types deliberately remain unavailable.
			if !strings.HasPrefix(stage, "ownership:pair:") && stage != "ownership:committed" {
				registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: environment.Platform, Expected: before.Runtime}, before.Runtime, func() time.Time { return *now }, nil)
				if status, err := registry.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
					t.Fatal("interruption revoked credential", err)
				}
			}
		})
	}
}

func TestMissingManifestRevisionRequiresCompleteNativeHistory(t *testing.T) {
	environment, _, _, _, _ := missingManifestRepairFixture(t)
	session, _, _ := beginMissingManifest(t, environment)
	journal, source := session.native.journal.Journal, session.native.source
	if revision, err := missingManifestRevision(journal, source); err != nil || revision != 2 {
		t.Fatal("root receipt not accepted", err)
	}
	for _, issue := range []string{"empty", "root-has-before", "prepared-mismatch", "ownership-mismatch", "deleted", "pending"} {
		t.Run(issue, func(t *testing.T) {
			candidate := journal
			candidate.Effects = append([]FileEffect(nil), journal.Effects...)
			otherSource := source
			switch issue {
			case "empty":
				candidate.Effects = nil
			case "root-has-before":
				candidate.Effects[0].Before = *candidate.Effects[0].After
			case "prepared-mismatch":
				prepared := *candidate.Effects[0].Prepared
				prepared.Proof.Identity = "unrelated-native-inode"
				candidate.Effects[0].Prepared = &prepared
			case "ownership-mismatch":
				otherSource.Resource.Stamp.Identity = "foreign-native-inode"
			case "deleted":
				candidate.Effects[0].Desired.Exists = false
			case "pending":
				candidate.Effects[0].Phase = EffectIntent
			}
			if _, err := missingManifestRevision(candidate, otherSource); err == nil {
				t.Fatal("revision guessed from incomplete history")
			}
		})
	}
	if !reflect.DeepEqual(journal, session.native.journal.Journal) {
		t.Fatal("revision validation changed history")
	}
}
