//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const manifestEffectFixtureID = "effect-v1.123456789abcdef0123456789abcde71"

func manifestEffectFixture(t *testing.T) (*PrivateState, Snapshot, *LocalManifestFiles, EnrollmentSecret) {
	t.Helper()
	platform := statePlatform(t)
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := state.InitializeJournalled(stateRuntime(platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	if state.Close() != nil {
		t.Fatal("close fixture state")
	}
	for _, folder := range []string{"auth", "recovery"} {
		if err := os.Mkdir(filepath.Join(snapshot.Runtime.StateDir, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(snapshot.Runtime.StateDir, folder, "retained-key"), []byte("protected existing "+folder+" key"))
	}
	store := PrivateEnrollmentStore{Platform: platform, Expected: snapshot.Runtime}
	registry, err := NewEnrollmentRegistry(store, snapshot.Runtime, testNow, bytes.NewReader(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if registry.Initialize(context.Background()) != nil {
		t.Fatal("initialize fixture ledger")
	}
	secret, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	files, err := NewLocalManifestFiles(snapshot.Runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(files.Target().Path), 0o700); err != nil {
		t.Fatal(err)
	}
	return state, snapshot, files, secret
}

func ownJournalledManifestFixture(t *testing.T, state *PrivateState, before Snapshot, file ManifestFile) Snapshot {
	t.Helper()
	runtime, installation := before.Runtime, before.Installation
	runtime.Generation++
	installation.Generation = runtime.Generation
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	installation.Resources = []OwnedResource{{Kind: ResourceManifest, Stamp: ResourceStamp{Path: file.Target.Path, Identity: file.Proof.Identity, SHA256: file.Proof.SHA256}}}
	next, err := state.PublishJournalled(before, runtime, installation, testNow())
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func TestManifestNativeJournalDurableProofAndPrivateOwnershipReceipt(t *testing.T) {
	state, snapshot, files, secret := manifestEffectFixture(t)
	beforeLedger, err := readManifestEnrollment(state)
	if err != nil {
		t.Fatal(err)
	}
	checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), manifestEffectFixtureID, testNow)
	if err != nil {
		t.Fatal(err)
	}
	after, err := files.Install(context.Background(), snapshot, secret, testNow, checkpoints)
	if err != nil {
		t.Fatal(err)
	}
	journal, _ := NewPrivateFileEffectJournal(state)
	loaded, err := journal.Load()
	if err != nil || loaded.Journal.Sequence != 3 || len(loaded.Journal.Effects) != 1 {
		t.Fatal("intent/prepared/commit not durable", err)
	}
	effect := loaded.Journal.Effects[0]
	if effect.Kind != ResourceManifest || effect.Prepared == nil || effect.After == nil || *effect.After != after.Proof || effect.Prepared.Proof != after.Proof || effect.Backup != nil || effect.Validate() != nil {
		t.Fatal("invalid native receipt")
	}
	raw, _ := json.Marshal(loaded)
	if bytes.Contains(raw, []byte(secret.Reveal())) || bytes.Contains(raw, []byte(InvitationPrefix)) || bytes.Contains(raw, []byte("#bootstrap=")) || bytes.Contains(raw, []byte("<OfficeApp")) {
		t.Fatal("journal contains invitation/XML")
	}
	afterLedger, err := readManifestEnrollment(state)
	if err != nil || !reflect.DeepEqual(beforeLedger, afterLedger) {
		t.Fatal("manifest publication changed authority", err)
	}
	// A committed file effect is not implicit ownership adoption. The caller's
	// private-pair publication must record the exact resource stamp separately.
	if _, err := files.Install(context.Background(), snapshot, secret, testNow, checkpoints); !errors.Is(err, ErrManifestConflict) {
		t.Fatal("unrecorded owned resource silently adopted", err)
	}
	owned := ownJournalledManifestFixture(t, state, snapshot, after)
	noop, err := NewJournalledManifestCheckpoints(state, files.Target(), "effect-v1.123456789abcdef0123456789abcde72", testNow)
	if err != nil {
		t.Fatal(err)
	}
	again, err := files.Install(context.Background(), owned, EnrollmentSecret{}, testNow, noop)
	if err != nil || again.Proof != after.Proof {
		t.Fatal("healthy reinstall changed file", err)
	}
	unchanged, err := journal.Load()
	if err != nil || !reflect.DeepEqual(loaded, unchanged) {
		t.Fatal("healthy reinstall wrote journal", err)
	}
	for _, folder := range []string{"auth", "recovery"} {
		raw, err := os.ReadFile(filepath.Join(snapshot.Runtime.StateDir, folder, "retained-key"))
		if err != nil || string(raw) != "protected existing "+folder+" key" {
			t.Fatal("protected key changed")
		}
	}
}

func TestManifestNativeJournalInterruptedPublicationNeverReplays(t *testing.T) {
	for _, stage := range []string{"intent", "prepared", "commit", "ledger-pending-after-prepared"} {
		t.Run(stage, func(t *testing.T) {
			state, snapshot, files, secret := manifestEffectFixture(t)
			checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), manifestEffectFixtureID, testNow)
			if err != nil {
				t.Fatal(err)
			}
			injected := errors.New("DO-NOT-ECHO " + secret.Reveal())
			switch stage {
			case "intent":
				checkpoint := checkpoints.Intent
				checkpoints.Intent = func(target ManifestTarget, before, desired FileProof) error {
					if err := checkpoint(target, before, desired); err != nil {
						return err
					}
					return injected
				}
			case "prepared":
				checkpoint := checkpoints.Prepared
				checkpoints.Prepared = func(target ManifestTarget, prepared ClientPreparedFile) error {
					if err := checkpoint(target, prepared); err != nil {
						return err
					}
					return injected
				}
			case "commit":
				checkpoints.Commit = func(ManifestFile) error { return injected }
			case "ledger-pending-after-prepared":
				checkpoint := checkpoints.Prepared
				checkpoints.Prepared = func(target ManifestTarget, prepared ClientPreparedFile) error {
					if err := checkpoint(target, prepared); err != nil {
						return err
					}
					name := filepath.Join(snapshot.Runtime.StateDir, "auth/bootstrap", enrollmentPublicationFile)
					raw, err := os.ReadFile(name)
					if err != nil {
						t.Fatal(err)
					}
					var publication EnrollmentPublication
					if json.Unmarshal(raw, &publication) != nil {
						t.Fatal("fixture ledger decode")
					}
					publication.Phase = EffectIntent
					raw, _ = json.Marshal(publication)
					writeFixture(t, name, raw)
					return nil
				}
			}
			if _, err := files.Install(context.Background(), snapshot, secret, testNow, checkpoints); err == nil || strings.Contains(err.Error(), secret.Reveal()) || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("interruption not redacted", err)
			}
			journal, _ := NewPrivateFileEffectJournal(state)
			loaded, err := journal.Load()
			if err != nil || len(loaded.Journal.Effects) != 1 {
				t.Fatal("lost durable intent", err)
			}
			effect := loaded.Journal.Effects[0]
			if effect.Phase != EffectIntent {
				t.Fatal("interrupted effect declared committed")
			}
			current, err := files.Read(files.Target())
			if err != nil {
				t.Fatal(err)
			}
			decision, err := ReconcileFileEffect(effect, current.Proof, testNow())
			want := EffectNotApplied
			if stage == "commit" {
				want = EffectCommitted
			}
			if err != nil || decision.Phase != want {
				t.Fatal("wrong classification of interrupted native effect", decision, err)
			}
			if stage == "commit" {
				copy := current.Proof
				copy.Identity = "foreign:inode"
				decision, err := ReconcileFileEffect(effect, copy, testNow())
				if err != nil || decision.Phase != EffectConflict || decision.RetrySafe {
					t.Fatal("matching foreign bytes adopted")
				}
			}
			// Unresolved target cannot acquire another intent, regardless of
			// matching contents. No external effect occurs from journal publication.
			other := loaded.Journal
			other.Sequence++
			other.Effects = append(append([]FileEffect(nil), other.Effects...), effect)
			other.Effects[1].ID = "effect-v1.123456789abcdef0123456789abcde72"
			other.Effects[1].Prepared = nil
			if _, err := journal.Publish(&loaded, other); err == nil {
				t.Fatal("blind new intent bypassed reconciliation")
			}
			if stage == "ledger-pending-after-prepared" {
				if _, err := readManifestEnrollment(state); !errors.Is(err, ErrEnrollmentOutcome) {
					t.Fatal("unresolved authority permitted", err)
				}
			}
		})
	}
}

func TestManifestNativeJournalRefreshUsesFreshLedgerAndSameAddinID(t *testing.T) {
	state, snapshot, files, secret := manifestEffectFixture(t)
	checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), manifestEffectFixtureID, testNow)
	if err != nil {
		t.Fatal(err)
	}
	first, err := files.Install(context.Background(), snapshot, secret, testNow, checkpoints)
	if err != nil {
		t.Fatal(err)
	}
	owned := ownJournalledManifestFixture(t, state, snapshot, first)
	if state.Close() != nil {
		t.Fatal("release fixture installation lock")
	}
	now := testNow().Add(MaxInvitationLifetime)
	clock := func() time.Time { return now }
	store := PrivateEnrollmentStore{Platform: state.platform, Expected: owned.Runtime}
	registry, err := NewEnrollmentRegistry(store, owned.Runtime, clock, bytes.NewReader(bytes.Repeat([]byte{8}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	beforeLedger, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	locked, err := OpenPrivateState(state.platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Close()
	checkpoints, err = NewJournalledManifestCheckpoints(locked, files.Target(), "effect-v1.123456789abcdef0123456789abcde72", clock)
	if err != nil {
		t.Fatal(err)
	}
	after, err := files.Install(context.Background(), owned, fresh, clock, checkpoints)
	if err != nil {
		t.Fatal(err)
	}
	revision, fragment, err := parseOwnedManifest(after.Target, after.XML)
	if err != nil || revision != 2 || fragment != fresh || after.Target != first.Target {
		t.Fatal("refresh identity or version changed incorrectly", err)
	}
	afterLedger, err := readManifestEnrollment(locked)
	if err != nil || !reflect.DeepEqual(afterLedger, beforeLedger.Document) {
		t.Fatal("refresh altered ledger", err)
	}
	journal, _ := NewPrivateFileEffectJournal(locked)
	loaded, err := journal.Load()
	if err != nil || len(loaded.Journal.Effects) != 2 || loaded.Journal.Sequence != 6 || loaded.Journal.Effects[1].Generation != owned.Runtime.Generation {
		t.Fatal("refresh lost journal lineage", err)
	}
	for _, effect := range loaded.Journal.Effects {
		if effect.Phase != EffectCommitted || effect.Prepared == nil || effect.After == nil {
			t.Fatal("refresh omitted native evidence")
		}
	}
}

func TestManifestNativeJournalStalePrivateSnapshotFailsBeforeFileEffect(t *testing.T) {
	state, snapshot, files, secret := manifestEffectFixture(t)
	checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), manifestEffectFixtureID, testNow)
	if err != nil {
		t.Fatal(err)
	}
	runtime, installation := snapshot.Runtime, snapshot.Installation
	runtime.Generation++
	installation.Generation = runtime.Generation
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	if _, err := state.PublishJournalled(snapshot, runtime, installation, testNow()); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Install(context.Background(), snapshot, secret, testNow, checkpoints); !errors.Is(err, ErrManifestUnavailable) {
		t.Fatal("stale intent accepted", err)
	}
	current, err := files.Read(files.Target())
	if err != nil || current.Proof.Exists {
		t.Fatal("stale intent published file", err)
	}
	journal, _ := NewPrivateFileEffectJournal(state)
	if _, err := journal.Load(); !errors.Is(err, ErrStateMissing) {
		t.Fatal("stale intent wrote journal", err)
	}
}

func TestManifestJournalExactTargetBindingAndClientBackupRules(t *testing.T) {
	state, snapshot, files, _ := manifestEffectFixture(t)
	journal, _ := NewPrivateFileEffectJournal(state)
	desired := FileProof{Exists: true, SHA256: strings.Repeat("a", 64), Mode: 0o600}
	effect := FileEffect{ID: manifestEffectFixtureID, Generation: 1, Kind: ResourceManifest, Path: filepath.Join(state.platform.HomeDir, "foreign.xml"), Desired: desired, Phase: EffectIntent, CreatedAt: testNow(), UpdatedAt: testNow()}
	next := FileEffectJournal{Version: ModelVersion, InstallationID: snapshot.Runtime.InstallationID, Generation: 1, Sequence: 1, UpdatedAt: testNow(), Effects: []FileEffect{effect}}
	if next.Validate() != nil {
		t.Fatal("fixture journal model invalid")
	}
	if _, err := journal.Publish(nil, next); err == nil {
		t.Fatal("foreign manifest path accepted")
	}
	wrong := files.Target()
	wrong.Origin = "https://127.0.0.1:44444"
	if _, err := NewJournalledManifestCheckpoints(state, wrong, manifestEffectFixtureID, testNow); err == nil {
		t.Fatal("foreign target accepted")
	}
	client := testFileEffect()
	prepared := ClientPreparedFile{Name: ".excel-mcp-client-" + strings.Repeat("1", 32), Proof: client.Desired}
	prepared.Proof.Identity = "dev:prepared"
	client.Prepared = &prepared
	if client.Validate() == nil {
		t.Fatal("manifest extension removed mandatory client backup")
	}
	manifest := testFileEffect()
	manifest.Kind, manifest.Client, manifest.Path = ResourceManifest, "", files.Target().Path
	after := manifest.Desired
	after.Identity = "foreign:inode"
	manifest.After, manifest.Phase = &after, EffectCommitted
	if manifest.Validate() == nil {
		t.Fatal("manifest commit accepted without pre-publication native proof")
	}
	effect.Path = files.Target().Path
	effect.Desired.Mode = 0o644
	next.Effects[0] = effect
	if _, err := journal.Publish(nil, next); err == nil {
		t.Fatal("readable manifest admitted into journal")
	}
}

func TestManifestRefreshPreservesActiveCredentialsAndRejectsOverflow(t *testing.T) {
	f := newManifestFixture(t, true)
	first, err := f.install(f.checkpoints())
	if err != nil {
		t.Fatal(err)
	}
	f.own(first)
	credential, err := ParseAddinCredential(AddinCredentialPrefix + strings.TrimPrefix(manifestSecret(t, 9).Reveal(), InvitationPrefix))
	if err != nil {
		t.Fatal(err)
	}
	digest := enrollmentDigest(f.document.InstallationID, f.document.Origin, credential)
	f.document.Invitations[0].Phase = InvitationConsumed
	f.document.Invitations[0].CredentialDigest = digest
	f.document.Credentials = []EnrollmentRecord{{Digest: digest, InvitationDigest: f.document.Invitations[0].Digest, CreatedAt: f.now}}
	f.now = f.now.Add(time.Minute)
	f.secret = manifestSecret(t, 2)
	f.document.Sequence++
	f.document.UpdatedAt = f.now
	f.document.Invitations = append(f.document.Invitations, InvitationRecord{Digest: enrollmentDigest(f.document.InstallationID, f.document.Origin, f.secret), Phase: InvitationPending, CreatedAt: f.now, UpdatedAt: f.now, ExpiresAt: f.now.Add(MaxInvitationLifetime)})
	before := cloneEnrollment(f.document)
	if _, err := f.install(f.checkpoints()); err != nil || !reflect.DeepEqual(before, f.document) {
		t.Fatal("refresh revoked healthy credential", err)
	}
	maximum, _ := generateManifest(f.files.Target(), ^uint16(0), manifestSecret(t, 1))
	writeFixture(t, f.files.Target().Path, maximum.Bytes())
	file, err := f.files.Read(f.files.Target())
	if err != nil {
		t.Fatal(err)
	}
	f.own(file)
	if _, err := f.install(f.checkpoints()); !errors.Is(err, ErrManifestConflict) {
		t.Fatal("manifest version overflow wrapped", err)
	}
}
