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
	"testing"
	"time"
)

func resourceClientFixture(t *testing.T, client Client) (Platform, *PrivateState, Snapshot, *LocalClientFiles, *PrivateClientBackups, *PrivateFileEffectJournal, ClientFileSnapshot, ClientEdit, func() time.Time) {
	t.Helper()
	platform := statePlatform(t)
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	snapshot, err := state.InitializeJournalled(stateRuntime(platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"auth", "recovery"} {
		if err := os.Mkdir(filepath.Join(snapshot.Runtime.StateDir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(snapshot.Runtime.StateDir, name, "retained-key"), []byte("opaque retained fixture"))
	}
	target := ClientTarget{Client: client, Path: filepath.Join(platform.HomeDir, map[Client]string{ClientCodex: "config.toml", ClientClaudeDesktop: "claude_desktop_config.json", ClientClaudeCode: ".claude.json", ClientGeminiCLI: ".gemini/settings.json", ClientAntigravity: ".gemini/config/mcp_config.json"}[client])}
	if googleClient(client) {
		if err := os.MkdirAll(filepath.Dir(target.Path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	data := []byte(`{"untouched":true,"mcpServers":{"other":{"command":"other","args":[]}}}`)
	if client == ClientCodex {
		data = []byte("# preserve\nmodel = 'keep'\n")
	}
	writeFixture(t, target.Path, data)
	files, err := NewLocalClientFiles(platform.UserID, []ClientTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	before, err := files.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	var edit ClientEdit
	switch client {
	case ClientCodex:
		edit, err = EditCodex(before.Data, snapshot.Runtime, nil, false)
	case ClientClaudeDesktop:
		edit, err = EditClaudeDesktop(before.Data, snapshot.Runtime, nil, false)
	case ClientClaudeCode:
		edit, err = EditClaudeCode(before.Data, snapshot.Runtime, defaultClaudeProfile(), nil, false)
	case ClientGeminiCLI, ClientAntigravity:
		edit, err = editGoogleJSON(before.Data, snapshot.Runtime, client, nil, false)
	}
	if err != nil {
		t.Fatal(err)
	}
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	now := testNow()
	clock := func() time.Time { now = now.Add(time.Second); return now }
	return platform, state, snapshot, files, backups, store, before, edit, clock
}

func TestResourceOwnershipAllClientsRequiresReceiptAndHealthyRerunWritesNothing(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		t.Run(string(client), func(t *testing.T) {
			_, state, snapshot, files, backups, store, before, edit, clock := resourceClientFixture(t, client)
			published, err := ApplyJournalledClientEdit(files, backups, store, snapshot.Runtime, before, edit, clientEffectFixtureID, clock)
			if err != nil {
				t.Fatal(err)
			}
			fileBefore, _ := files.Read(before.Target)
			owned, err := PublishCommittedFileResources(context.Background(), state, snapshot, []string{clientEffectFixtureID}, ResourceFileEvidence{Clients: files, Backups: backups}, clock())
			if err != nil || owned.Runtime.Generation != 2 || owned.Runtime.Origin != snapshot.Runtime.Origin || len(owned.Installation.Resources) != 1 || owned.Installation.Resources[0].Client != client || owned.Installation.State != StateConfigured {
				t.Fatal("resource ownership not journalled", err)
			}
			journal, err := store.Load()
			if err != nil || !reflect.DeepEqual(journal, *published.Journal) {
				t.Fatal("ownership replayed file effect", err)
			}
			healthy, err := PublishCommittedFileResources(context.Background(), state, owned, []string{clientEffectFixtureID}, ResourceFileEvidence{Clients: files, Backups: backups}, clock())
			if err != nil || !reflect.DeepEqual(healthy, owned) {
				t.Fatal("healthy ownership rerun republished pair", err)
			}
			fileAfter, _ := files.Read(before.Target)
			if !sameClientFile(fileBefore, fileAfter) || !bytes.Equal(fileAfter.Data, edit.After) {
				t.Fatal("ownership changed external file")
			}
			for _, name := range []string{"auth", "recovery"} {
				data, err := os.ReadFile(filepath.Join(snapshot.Runtime.StateDir, name, "retained-key"))
				if err != nil || string(data) != "opaque retained fixture" {
					t.Fatal("private auth/recovery changed")
				}
			}
		})
	}
}

func TestResourceOwnershipRejectsMissingPreparedUnknownChangedAndStaleEvidence(t *testing.T) {
	for _, failure := range []string{"intent", "changed-inode", "changed-content", "changed-mode", "unknown-id", "duplicate-id", "missing-capability", "missing-backup", "stale-snapshot", "cancelled", "no-prepared"} {
		t.Run(failure, func(t *testing.T) {
			_, state, snapshot, files, backups, store, before, edit, clock := resourceClientFixture(t, ClientCodex)
			if failure == "intent" {
				fault := &failingEffectStore{ClientEffectJournalAccess: store, fail: 2}
				if _, err := ApplyJournalledClientEdit(files, backups, fault, snapshot.Runtime, before, edit, clientEffectFixtureID, clock); err == nil {
					t.Fatal("fixture did not interrupt")
				}
			} else if _, err := ApplyJournalledClientEdit(files, backups, store, snapshot.Runtime, before, edit, clientEffectFixtureID, clock); err != nil {
				t.Fatal(err)
			}
			ids := []string{clientEffectFixtureID}
			evidence := ResourceFileEvidence{Clients: files, Backups: backups}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch failure {
			case "changed-inode":
				if err := os.Rename(before.Target.Path, before.Target.Path+".saved"); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, before.Target.Path, edit.After)
			case "changed-content":
				writeFixture(t, before.Target.Path, append(bytes.Clone(edit.After), []byte("# user change\n")...))
			case "changed-mode":
				if os.Chmod(before.Target.Path, 0o640) != nil {
					t.Fatal("chmod fixture")
				}
			case "unknown-id":
				ids = []string{manifestEffectFixtureID}
			case "duplicate-id":
				ids = append(ids, ids[0])
			case "missing-capability":
				evidence.Clients = nil
			case "missing-backup":
				evidence.Backups = nil
			case "stale-snapshot":
				snapshot.RuntimeFile.Identity = "fixture:stale"
			case "cancelled":
				cancel()
			case "no-prepared":
				loaded, err := store.Load()
				if err != nil {
					t.Fatal(err)
				}
				// Private-file corruption is an explicit adversarial fixture, not
				// a permitted journal advance or an external input capability.
				loaded.Journal.Effects[0].Prepared = nil
				raw, _ := json.Marshal(loaded.Journal)
				writeFixture(t, filepath.Join(snapshot.Runtime.StateDir, "setup", journalFile), raw)
			}
			actualBefore, _ := state.Load()
			fileBefore, _ := files.Read(before.Target)
			if _, err := PublishCommittedFileResources(ctx, state, snapshot, ids, evidence, clock()); err == nil {
				t.Fatal("unproven receipt acquired ownership")
			}
			actualAfter, _ := state.Load()
			fileAfter, _ := files.Read(before.Target)
			if !reflect.DeepEqual(actualBefore, actualAfter) || !sameClientFile(fileBefore, fileAfter) {
				t.Fatal("refusal mutated resources")
			}
		})
	}
}

func TestResourceOwnershipManifestRetainsEnrollmentAndRequiresExactStamp(t *testing.T) {
	state, snapshot, files, secret := manifestEffectFixture(t)
	checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), manifestEffectFixtureID, testNow)
	if err != nil {
		t.Fatal(err)
	}
	file, err := files.Install(context.Background(), snapshot, secret, testNow, checkpoints)
	if err != nil {
		t.Fatal(err)
	}
	ledger, _ := readManifestEnrollment(state)
	owned, err := PublishCommittedFileResources(context.Background(), state, snapshot, []string{manifestEffectFixtureID}, ResourceFileEvidence{Manifest: files}, testNow())
	if err != nil || owned.Installation.Resources[0].Stamp.Identity != file.Proof.Identity || owned.Runtime.Origin != snapshot.Runtime.Origin {
		t.Fatal("manifest ownership", err)
	}
	after, _ := readManifestEnrollment(state)
	if !reflect.DeepEqual(after, ledger) {
		t.Fatal("ownership issued/changed invitation")
	}
	if _, err := PublishCommittedFileResources(context.Background(), state, owned, []string{manifestEffectFixtureID}, ResourceFileEvidence{Manifest: files}, testNow()); err != nil {
		t.Fatal("manifest healthy rerun", err)
	}
	_ = state.Close()
	now := testNow().Add(time.Minute)
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: state.platform, Expected: owned.Runtime}, owned.Runtime, func() time.Time { return now }, bytes.NewReader(bytes.Repeat([]byte{8}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	state, err = OpenPrivateState(state.platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	updateID := manifestEffectFixtureID[:len(manifestEffectFixtureID)-1] + "2"
	checkpoints, err = NewJournalledManifestCheckpoints(state, files.Target(), updateID, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	updated, err := files.Install(context.Background(), owned, fresh, func() time.Time { return now }, checkpoints)
	if err != nil {
		t.Fatal("manifest refresh", err)
	}
	newOwnership, err := PublishCommittedFileResources(context.Background(), state, owned, []string{updateID}, ResourceFileEvidence{Manifest: files}, now)
	if err != nil || len(newOwnership.Installation.Resources) != 1 || newOwnership.Runtime.Generation != 3 || newOwnership.Installation.Resources[0].Stamp.Identity != updated.Proof.Identity {
		t.Fatal("exact prior stamp refresh", err)
	}
	if _, err := PublishCommittedFileResources(context.Background(), state, newOwnership, []string{manifestEffectFixtureID}, ResourceFileEvidence{Manifest: files}, now); !errors.Is(err, ErrResourceReceipt) {
		t.Fatal("superseded receipt acquired ownership", err)
	}
}

func TestResourceOwnershipServiceTrustAndTLSHistoryRemainBoundWithoutReplay(t *testing.T) {
	platform, state, snapshot, initial, _ := tlsLeafPublicationFixture(t)
	info, err := initial.Load(testNow())
	if err != nil {
		t.Fatal(err)
	}
	_ = state.Close()
	if err := os.Mkdir(filepath.Join(platform.HomeDir, "Library"), 0o700); err != nil {
		t.Fatal(err)
	}
	files, err := NewLocalLaunchAgentFiles(snapshot.Runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	serviceJournal, err := NewPrivateServiceEffectJournal(platform, nil, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	now := testNow()
	clock := func() time.Time { now = now.Add(time.Second); return now }
	if _, err := PrepareJournalledLaunchAgentDirectory(context.Background(), snapshot, platform, files, serviceJournal, serviceEffectID("0"), clock); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, serviceJournal, serviceEffectID("1"), clock); err != nil {
		t.Fatal(err)
	}
	target, err := LoadManagedTrustTarget(platform, nil, snapshot, clock())
	if err != nil {
		t.Fatal(err)
	}
	trustJournal, err := NewPrivateTrustEffectJournal(platform, nil, snapshot, target)
	if err != nil {
		t.Fatal(err)
	}
	adapter := &fixtureTrustAdapter{target: target}
	consent := TrustConsent{Target: target, ApprovedAt: clock()}
	if _, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, trustJournal, consent, trustFixtureID, clock); err != nil {
		t.Fatal(err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	ownedService, err := PublishCommittedFileResources(context.Background(), state, snapshot, []string{serviceEffectID("1")}, ResourceFileEvidence{Service: files}, clock())
	if err != nil {
		t.Fatal("service ownership", err)
	}
	owned, err := PublishCommittedTrustResource(context.Background(), state, ownedService, trustFixtureID, adapter, clock())
	if err != nil || len(owned.Installation.Resources) != 2 || owned.Runtime.Generation != 3 || adapter.writes != 1 {
		t.Fatal("trust ownership", err)
	}
	healthy, err := PublishCommittedTrustResource(context.Background(), state, owned, trustFixtureID, adapter, clock())
	if err != nil || !reflect.DeepEqual(healthy, owned) || adapter.writes != 1 {
		t.Fatal("healthy native trust replayed", err)
	}
	_ = state.Close()
	serviceJournal, err = NewPrivateServiceEffectJournal(platform, nil, owned)
	if err != nil {
		t.Fatal(err)
	}
	launchd := &fakeLaunchd{}
	verifier := &fakeServiceIdentity{value: RelayIdentity{InstallationID: owned.Runtime.InstallationID, Generation: owned.Runtime.Generation, Origin: owned.Runtime.Origin, ProcessID: 777}}
	if _, err := StartJournalledLaunchAgent(context.Background(), owned, platform, files, launchd, verifier, serviceJournal, serviceEffectID("2"), clock); err != nil {
		t.Fatal(err)
	}
	beforeJournal, err := serviceJournal.Load()
	if err != nil {
		t.Fatal(err)
	}
	// Renewal advances the runtime's selected leaf, not the old effect hashes.
	now = info.LeafNotAfter.Add(time.Hour)
	if _, err := NewManagedTLSController(context.Background(), platform, nil, owned.Runtime, clock); err != nil {
		t.Fatal("offline renewal", err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	renewed, err := state.Load()
	if err != nil || renewed.Runtime.Generation != 4 || !reflect.DeepEqual(renewed.Installation.Resources, owned.Installation.Resources) {
		t.Fatal("renewal ownership changed", err)
	}
	store, _ := NewPrivateFileEffectJournal(state)
	afterJournal, err := store.Load()
	if err != nil || !reflect.DeepEqual(afterJournal, beforeJournal) {
		t.Fatal("renewal invalidated historical effects", err)
	}
	_ = state.Close()
	serviceJournal, err = NewPrivateServiceEffectJournal(platform, nil, renewed)
	if err != nil {
		t.Fatal(err)
	}
	verifier.value.Generation = renewed.Runtime.Generation
	if _, err := StartJournalledLaunchAgent(context.Background(), renewed, platform, files, launchd, verifier, serviceJournal, serviceEffectID("3"), clock); err != nil || launchd.bootstraps != 1 {
		t.Fatal("healthy post-renewal setup replayed service", err)
	}
	if after, err := serviceJournal.Load(); err != nil || !reflect.DeepEqual(after, beforeJournal) {
		t.Fatal("healthy post-renewal setup changed journal", err)
	}
	if after, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, launchd, verifier, serviceJournal, serviceEffectID("2"), clock()); err != nil || decision.Phase != EffectCommitted || !reflect.DeepEqual(after, beforeJournal) || launchd.bootstraps != 1 {
		t.Fatal("committed service observation after renewal", decision, err)
	}
	// Reconstructed hashes based on the newer leaf are not old-generation proof.
	bad := beforeJournal.Journal
	bad.Services = append([]ServiceEffect(nil), bad.Services...)
	reconstructed := renewed.Runtime
	reconstructed.Generation = bad.Services[0].Generation
	raw, _ := json.Marshal(reconstructed)
	bad.Services[0].RuntimeSHA256 = contentDigest(raw)
	raw, _ = json.Marshal(bad)
	writeFixture(t, filepath.Join(renewed.Runtime.StateDir, "setup", journalFile), raw)
	if _, err := serviceJournal.Load(); !errors.Is(err, ErrStateCorrupt) {
		t.Fatal("unproven historical runtime accepted", err)
	}
}

func TestResourceOwnershipChangedClientClassifiesInCurrentGenerationWithoutWrite(t *testing.T) {
	_, state, snapshot, files, backups, store, before, edit, clock := resourceClientFixture(t, ClientCodex)
	if _, err := ApplyJournalledClientEdit(files, backups, store, snapshot.Runtime, before, edit, clientEffectFixtureID, clock); err != nil {
		t.Fatal(err)
	}
	owned, err := PublishCommittedFileResources(context.Background(), state, snapshot, []string{clientEffectFixtureID}, ResourceFileEvidence{Clients: files, Backups: backups}, clock())
	if err != nil {
		t.Fatal(err)
	}
	changed := append(bytes.Clone(edit.After), []byte("# preserve user edit\n")...)
	writeFixture(t, before.Target.Path, changed)
	fileBefore, _ := files.Read(before.Target)
	classified, decision, err := ReconcileJournalledClientEffect(files, backups, store, clientEffectFixtureID, clock())
	if err != nil || decision.Phase != EffectConflict || decision.RetrySafe || classified.Journal.Generation != owned.Runtime.Generation || classified.Journal.Effects[0].Generation != snapshot.Runtime.Generation {
		t.Fatal("old resource could not be safely classified", decision, err)
	}
	fileAfter, _ := files.Read(before.Target)
	if !sameClientFile(fileBefore, fileAfter) || !bytes.Equal(fileAfter.Data, changed) {
		t.Fatal("classification overwrote user edit")
	}
	if _, err := PublishCommittedFileResources(context.Background(), state, owned, []string{clientEffectFixtureID}, ResourceFileEvidence{Clients: files, Backups: backups}, clock()); !errors.Is(err, ErrResourceReceipt) {
		t.Fatal("conflict receipt adopted")
	}
}

func TestResourceOwnershipManifestLostCommitClassifiesNativePreparedProofOnly(t *testing.T) {
	for _, failure := range []string{"lost-commit", "same-bytes-new-inode", "before-publish"} {
		t.Run(failure, func(t *testing.T) {
			state, snapshot, files, secret := manifestEffectFixture(t)
			checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), manifestEffectFixtureID, testNow)
			if err != nil {
				t.Fatal(err)
			}
			if failure == "before-publish" {
				checkpoint := checkpoints.Prepared
				checkpoints.Prepared = func(target ManifestTarget, prepared ClientPreparedFile) error {
					if err := checkpoint(target, prepared); err != nil {
						return err
					}
					return ErrStateDurability
				}
			} else {
				checkpoints.Commit = func(ManifestFile) error { return ErrStateDurability }
			}
			file, installErr := files.Install(context.Background(), snapshot, secret, testNow, checkpoints)
			if installErr == nil {
				t.Fatal("fixture did not interrupt")
			}
			if failure == "same-bytes-new-inode" {
				if err := os.Rename(files.Target().Path, files.Target().Path+".saved"); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, files.Target().Path, file.XML.Bytes())
			}
			before, err := files.Read(files.Target())
			if err != nil {
				t.Fatal(err)
			}
			_, decision, err := ReconcileJournalledManifestEffect(context.Background(), state, files, manifestEffectFixtureID, testNow())
			want := EffectCommitted
			if failure == "same-bytes-new-inode" {
				want = EffectConflict
			} else if failure == "before-publish" {
				want = EffectNotApplied
			}
			if err != nil || decision.Phase != want {
				t.Fatal("manifest classification", decision, err)
			}
			after, _ := files.Read(files.Target())
			if after.Proof != before.Proof || !bytes.Equal(after.XML.Bytes(), before.XML.Bytes()) {
				t.Fatal("classification replayed manifest")
			}
			_, ownershipErr := PublishCommittedFileResources(context.Background(), state, snapshot, []string{manifestEffectFixtureID}, ResourceFileEvidence{Manifest: files}, testNow())
			if (ownershipErr == nil) != (failure == "lost-commit") {
				t.Fatal("unproven manifest receipt adopted", ownershipErr)
			}
		})
	}
}

func TestResourceOwnershipTrustChangedNativeReceiptNeverAdoptsOrWrites(t *testing.T) {
	for _, failure := range []string{"uncommitted", "changed-proof", "wrong-target", "observe-error", "owned-then-changed"} {
		t.Run(failure, func(t *testing.T) {
			platform, state, snapshot, _, _ := tlsLeafPublicationFixture(t)
			_ = state.Close()
			target, err := LoadManagedTrustTarget(platform, nil, snapshot, testNow())
			if err != nil {
				t.Fatal(err)
			}
			journal, _ := NewPrivateTrustEffectJournal(platform, nil, snapshot, target)
			adapter := &fixtureTrustAdapter{target: target}
			now := testNow()
			clock := func() time.Time { now = now.Add(time.Second); return now }
			consent := TrustConsent{Target: target, ApprovedAt: testNow()}
			access := TrustEffectJournalAccess(journal)
			if failure == "uncommitted" {
				access = &faultTrustJournal{TrustEffectJournalAccess: journal, fail: 2}
			}
			_, applyErr := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, access, consent, trustFixtureID, clock)
			if (applyErr != nil) != (failure == "uncommitted") {
				t.Fatal("fixture outcome", applyErr)
			}
			switch failure {
			case "changed-proof":
				adapter.proof.RecordIdentity = "fixture:replacement"
			case "wrong-target":
				adapter.target.Fingerprint = contentDigest(nil)
			case "observe-error":
				adapter.observeError = errors.New("PRIVATE-NATIVE-ERROR")
			}
			state, err = OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			if failure == "owned-then-changed" {
				snapshot, err = PublishCommittedTrustResource(context.Background(), state, snapshot, trustFixtureID, adapter, clock())
				if err != nil {
					t.Fatal(err)
				}
				_ = state.Close()
				journal, err = NewPrivateTrustEffectJournal(platform, nil, snapshot, target)
				if err != nil {
					t.Fatal(err)
				}
				adapter.proof.RecordIdentity = "fixture:changed-after-ownership"
				classified, decision, err := ReconcileJournalledTrustEffect(context.Background(), adapter, journal, trustFixtureID, clock())
				if err != nil || decision.Phase != EffectConflict || decision.RetrySafe || classified.Journal.Generation != snapshot.Runtime.Generation || classified.Journal.Trusts[0].Generation != 1 {
					t.Fatal("historical trust classification", decision, err)
				}
				state, err = OpenPrivateState(platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Close()
			}
			if _, err := PublishCommittedTrustResource(context.Background(), state, snapshot, trustFixtureID, adapter, clock()); !errors.Is(err, ErrResourceReceipt) || adapter.writes != 1 {
				t.Fatal("unknown native record adopted or rewritten", err)
			}
			after, _ := state.Load()
			if !reflect.DeepEqual(after, snapshot) {
				t.Fatal("trust rejection published metadata")
			}
		})
	}
}

func TestResourceOwnershipFailuresReconcilePrivatePairWithoutReplayingFile(t *testing.T) {
	for _, stage := range []string{"intent-before", "intent-after", "runtime-before", "runtime-prepared", "runtime-after", "installation-before", "installation-prepared", "installation-after", "commit-before"} {
		t.Run(stage, func(t *testing.T) {
			platform, state, snapshot, files, backups, store, before, edit, clock := resourceClientFixture(t, ClientClaudeDesktop)
			if _, err := ApplyJournalledClientEdit(files, backups, store, snapshot.Runtime, before, edit, clientEffectFixtureID, clock); err != nil {
				t.Fatal(err)
			}
			actual, _ := files.Read(before.Target)
			journal, _ := store.Load()
			_ = state.Close()
			writer, err := OpenPrivateState(platform, initialFailureBackend{stage: stage}, false)
			if err != nil {
				t.Fatal(err)
			}
			writerBackups, _ := NewPrivateClientBackups(writer)
			if _, err := PublishCommittedFileResources(context.Background(), writer, snapshot, []string{clientEffectFixtureID}, ResourceFileEvidence{Clients: files, Backups: writerBackups}, clock()); !errors.Is(err, ErrStateDurability) {
				t.Fatal("injected pair failure", err)
			}
			_ = writer.Close()
			var recovery *PrivateState
			if stage == "intent-before" {
				// No new durable intent exists: this is an ordinary healthy open,
				// not recovery authority over a still-first-generation record.
				recovery, err = OpenPrivateState(platform, nil, false)
			} else {
				recovery, err = OpenPrivatePublicationRecovery(platform, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer recovery.Close()
			recovered, err := recovery.ResumePrivatePublication(clock())
			if err != nil {
				t.Fatal("private recovery", err)
			}
			if stage == "intent-before" {
				if recovered.Runtime.Generation != 1 || len(recovered.Installation.Resources) != 0 {
					t.Fatal("unpublished ownership invented")
				}
				backups, _ := NewPrivateClientBackups(recovery)
				recovered, err = PublishCommittedFileResources(context.Background(), recovery, recovered, []string{clientEffectFixtureID}, ResourceFileEvidence{Clients: files, Backups: backups}, clock())
			}
			if err != nil || recovered.Runtime.Generation != 2 || len(recovered.Installation.Resources) != 1 {
				t.Fatal("ownership not recovered", err)
			}
			fileAfter, _ := files.Read(before.Target)
			if !sameClientFile(actual, fileAfter) {
				t.Fatal("private recovery replayed external file")
			}
			newStore, _ := NewPrivateFileEffectJournal(recovery)
			afterJournal, err := newStore.Load()
			if err != nil || !reflect.DeepEqual(afterJournal, journal) {
				t.Fatal("private recovery replayed effect journal", err)
			}
		})
	}
}
