//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"reflect"
	"slices"
	"testing"
	"time"
)

func missingAdditionDirectoriesFixture(t *testing.T) (DiscoveryEnvironment, DiscoveryRequest, Snapshot, func() time.Time) {
	t.Helper()
	environment, request, _, snapshot, clock := additionFixture(t)
	catalog := environment.Files.(*discoveryCatalog)
	for _, directory := range []string{path.Join(environment.Platform.HomeDir, ".codex"), path.Join(environment.Platform.ConfigDir, "Claude")} {
		if err := os.Remove(directory); err != nil {
			t.Fatal(err)
		} // Exact empty fixture only.
		delete(catalog.files, directory)
	}
	// Read-only inventory maps native fixture ancestors to their real identity;
	// application/executable/policy inventory remains explicit and virtual.
	for _, anchor := range []string{environment.Platform.HomeDir, environment.Platform.ConfigDir} {
		for anchor != "/" {
			catalog.files[anchor] = anchor
			anchor = path.Dir(anchor)
		}
	}
	return environment, request, snapshot, clock
}

func TestAdditionalClientsCreatesOnlyPreviewedMissingDirectoriesWithReceipts(t *testing.T) {
	for _, nested := range []bool{false, true} {
		t.Run(map[bool]string{false: "defaults", true: "confirmed-nested-override"}[nested], func(t *testing.T) {
			environment, request, before, clock := missingAdditionDirectoriesFixture(t)
			if nested {
				request.Codex.OverrideHome = path.Join(environment.Platform.HomeDir, "chosen/profile/codex")
				request.Codex.ConfirmedConfigFile = path.Join(request.Codex.OverrideHome, "config.toml")
			}
			approval := approvalForAddition(t, environment, request, clock)
			expected := []string{}
			for _, client := range approval.preview.Discovery.Clients {
				expected = append(expected, client.Directories...)
			}
			state, err := OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			entropy := make([]byte, 256)
			for i := range entropy {
				entropy[i] = byte(i + 1)
			}
			result, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, bytes.NewReader(entropy))
			if err != nil || result.DirectoryPending || result.OwnershipPending || !slices.Equal(result.Changed, request.Clients) || !slices.Equal(result.PreparedDirectories, expected) {
				t.Fatal("missing profile workflow", err, result.Changed, result.PreparedDirectories)
			}
			if result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 || !reflect.DeepEqual(result.Snapshot.Installation.Resources[:3], before.Installation.Resources) || result.Snapshot.Runtime.TLS != before.Runtime.TLS {
				t.Fatal("prerequisite identity changed")
			}
			store, _ := NewPrivateFileEffectJournal(state)
			journal, err := store.Load()
			if err != nil || len(journal.Journal.Directories) != len(expected) || len(journal.Journal.Effects) != 3 {
				t.Fatal("typed receipts dropped when publishing client files", err)
			}
			for i, effect := range journal.Journal.Directories {
				if effect.Path != expected[i] || effect.Phase != EffectCommitted || effect.After == nil || effect.After.Mode != 0o700 || !effect.Parent.Exists {
					t.Fatal("bad directory receipt")
				}
				info, err := os.Lstat(effect.Path)
				if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
					t.Fatal("directory permissions", err)
				}
				files, _ := NewLocalClientFiles(environment.Platform.UserID, []ClientTarget{{Client: effect.Client, Path: effect.ConfigPath}})
				loaded, decision, err := ReconcileJournalledClientDirectory(files, store, effect.ID, clock())
				if err != nil || decision.Phase != EffectCommitted || loaded.Stamp != journal.Stamp {
					t.Fatal("historical directory receipt changed after ownership generation", err)
				}
			}
			for _, folder := range []string{"auth", "recovery", "tls"} {
				data, _ := os.ReadFile(path.Join(before.Runtime.StateDir, folder, "retained-fixture"))
				if string(data) != "unchanged fixture" {
					t.Fatal("client directory phase changed private keys")
				}
			}
			// Existing profile contents are shared and never an owned resource.
			for _, resource := range result.Snapshot.Installation.Resources {
				if slices.Contains(expected, resource.Stamp.Path) {
					t.Fatal("shared directory adopted for uninstall")
				}
			}
		})
	}
}

func TestAdditionalClientsMissingDirectoryPreflightNeverAdoptsChangedPaths(t *testing.T) {
	for _, failure := range []string{"appeared", "symlink", "anchor-replaced", "anchor-mode", "expired", "second-config"} {
		t.Run(failure, func(t *testing.T) {
			environment, request, before, clock := missingAdditionDirectoriesFixture(t)
			anchor := path.Join(environment.Platform.HomeDir, "confirmed-anchor")
			if failure == "anchor-replaced" {
				if err := os.Mkdir(anchor, 0o700); err != nil {
					t.Fatal(err)
				}
				environment.Files.(*discoveryCatalog).files[anchor] = anchor
				request.Codex.OverrideHome = path.Join(anchor, "pending")
				request.Codex.ConfirmedConfigFile = path.Join(request.Codex.OverrideHome, "config.toml")
			}
			approval := approvalForAddition(t, environment, request, clock)
			directory := path.Join(environment.Platform.HomeDir, ".codex")
			switch failure {
			case "appeared":
				if err := os.Mkdir(directory, 0o700); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := os.Symlink(environment.Platform.ConfigDir, directory); err != nil {
					t.Fatal(err)
				}
			case "anchor-replaced":
				// Swap only this exact empty fixture profile anchor, preserving the
				// old inode for inspection and leaving private state in place.
				if err := os.Rename(anchor, anchor+"-kept"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(anchor, 0o700); err != nil {
					t.Fatal(err)
				}
			case "anchor-mode":
				if err := os.Chmod(environment.Platform.ConfigDir, 0o500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(environment.Platform.ConfigDir, 0o700)
			case "expired":
				clock = func() time.Time { return testNow().Add(time.Hour) }
			case "second-config":
				writeFixture(t, path.Join(environment.Platform.HomeDir, ".claude.json"), []byte(`{"keep":"external"}`))
			}
			state, err := OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			result, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, distinctAdditionRandom())
			if err == nil || len(result.PreparedDirectories) != 0 || len(result.Changed) != 0 {
				t.Fatal("stale preview caused a directory/config effect", err)
			}
			actual, _ := state.Load()
			if !reflect.DeepEqual(actual, before) {
				t.Fatal("preflight wrote private state")
			}
			if _, err := os.Lstat(path.Join(environment.Platform.ConfigDir, "Claude")); !os.IsNotExist(err) {
				t.Fatal("second directory written before preflight")
			}
		})
	}
}

func TestAdditionalClientsSharedMissingAncestorsUseOneReceiptAndRemainAdditive(t *testing.T) {
	environment, request, before, clock := missingAdditionDirectoriesFixture(t)
	request.Clients = []Client{ClientCodex, ClientClaudeDesktop}
	request.Codex.OverrideHome = path.Join(environment.Platform.ConfigDir, "Claude/codex")
	request.Codex.ConfirmedConfigFile = path.Join(request.Codex.OverrideHome, "config.toml")
	approval := approvalForAddition(t, environment, request, clock)
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	entropy := make([]byte, 96)
	for i := range entropy {
		entropy[i] = byte(i + 1)
	}
	result, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, bytes.NewReader(entropy))
	if err != nil || result.DirectoryPending || len(result.PreparedDirectories) != 2 || len(result.Changed) != 2 || result.Snapshot.Runtime.TLS != before.Runtime.TLS {
		t.Fatal("shared ancestors duplicated or lost", err)
	}
	store, _ := NewPrivateFileEffectJournal(state)
	journal, err := store.Load()
	if err != nil || len(journal.Journal.Directories) != 2 || len(journal.Journal.Effects) != 2 {
		t.Fatal("shared directory duplicated", err)
	}
	_ = state.Close()
	// Refresh only fixture inventory; this represents read-only native directory
	// discovery on rerun, not service/cert/pairing execution.
	catalog := environment.Files.(*discoveryCatalog)
	for _, directory := range result.PreparedDirectories {
		catalog.files[directory] = directory
	}
	approval = approvalForAddition(t, environment, request, clock)
	state, err = OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	rerun, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, bytes.NewReader(nil))
	if err != nil || len(rerun.PreparedDirectories) != 0 || len(rerun.Changed) != 0 || !reflect.DeepEqual(rerun.Snapshot, result.Snapshot) {
		t.Fatal("healthy existing profile recreated", err)
	}
}

func TestAdditionalClientsOversizedDirectoryWorkflowIsRejectedBeforeMkdir(t *testing.T) {
	environment, request, before, clock := missingAdditionDirectoriesFixture(t)
	request.Clients = []Client{ClientCodex}
	directory := environment.Platform.HomeDir
	for i := 0; i < MaxFileEffects; i++ {
		directory = path.Join(directory, "pending")
	}
	request.Codex.OverrideHome, request.Codex.ConfirmedConfigFile = directory, path.Join(directory, "config.toml")
	approval := approvalForAddition(t, environment, request, clock)
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	result, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, bytes.NewReader(nil))
	if err != ErrClientBackupFull || len(result.PreparedDirectories) != 0 {
		t.Fatal("capacity failure dispatched mkdir", err)
	}
	actual, _ := state.Load()
	if !reflect.DeepEqual(actual, before) {
		t.Fatal("capacity failure changed identity")
	}
	if _, err := os.Lstat(path.Join(environment.Platform.HomeDir, "pending")); !os.IsNotExist(err) {
		t.Fatal("capacity preflight changed shared profile")
	}
}

func TestClientDirectoryIntentRefusalAndChangedCommitReceiptAreNeverReplayed(t *testing.T) {
	for _, failure := range []string{"intent-refused", "parent-replaced", "committed-inode-replaced"} {
		t.Run(failure, func(t *testing.T) {
			environment, request, before, clock := missingAdditionDirectoriesFixture(t)
			request.Clients = []Client{ClientCodex}
			if failure == "parent-replaced" {
				anchor := path.Join(environment.Platform.HomeDir, "owned-anchor")
				if err := os.Mkdir(anchor, 0o700); err != nil {
					t.Fatal(err)
				}
				environment.Files.(*discoveryCatalog).files[anchor] = anchor
				request.Codex.OverrideHome, request.Codex.ConfirmedConfigFile = path.Join(anchor, "codex"), path.Join(anchor, "codex/config.toml")
			}
			approval := approvalForAddition(t, environment, request, clock)
			state, err := OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			target := ClientTarget{Client: ClientCodex, Path: approval.preview.Discovery.Clients[0].ConfigPath}
			directory := path.Dir(target.Path)
			files, _ := NewLocalClientFiles(environment.Platform.UserID, []ClientTarget{target})
			if failure != "committed-inode-replaced" {
				_, err := files.prepareClientDirectory(target, directory, clientDirectoryCheckpoints{
					Check: func() error { return nil },
					Intent: func(DirectoryProof) error {
						if failure == "intent-refused" {
							return ErrStateDurability
						}
						anchor := path.Dir(directory)
						if err := os.Rename(anchor, anchor+"-kept"); err != nil {
							t.Fatal(err)
						}
						if err := os.Mkdir(anchor, 0o700); err != nil {
							t.Fatal(err)
						}
						return nil
					},
					Commit: func(DirectoryProof) error { t.Fatal("commit called after refusal/substitution"); return nil },
				})
				if err == nil {
					t.Fatal("refused native mkdir accepted")
				}
				if _, err := os.Lstat(directory); !os.IsNotExist(err) {
					t.Fatal("refused native operation created directory")
				}
				return
			}
			store, _ := NewPrivateFileEffectJournal(state)
			effect, err := applyJournalledClientDirectory(context.Background(), files, store, before.Runtime, target, directory, "effect-v1.0123456789abcdef0123456789abcdef", clock, func() error { return nil })
			if err != nil || effect.After == nil {
				t.Fatal(err)
			}
			if err := os.Rename(directory, directory+"-kept"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(directory, 0o700); err != nil {
				t.Fatal(err)
			}
			classified, decision, err := ReconcileJournalledClientDirectory(files, store, effect.ID, clock())
			if err != nil || decision.Phase != EffectConflict || decision.RetrySafe || !reflect.DeepEqual(classified.Journal.Directories[0].After, effect.After) {
				t.Fatal("same-mode replacement adopted", err)
			}
			if _, err := os.Lstat(directory + "-kept"); err != nil {
				t.Fatal("old owned inode removed", err)
			}
		})
	}
}

func TestClientDirectoryUnknownOutcomeIsNotAdoptedOrReplayed(t *testing.T) {
	environment, request, before, clock := missingAdditionDirectoriesFixture(t)
	request.Clients = []Client{ClientCodex}
	approval := approvalForAddition(t, environment, request, clock)
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	target := ClientTarget{Client: ClientCodex, Path: approval.preview.Discovery.Clients[0].ConfigPath}
	directory := path.Dir(target.Path)
	files, _ := NewLocalClientFiles(environment.Platform.UserID, []ClientTarget{target})
	store, _ := NewPrivateFileEffectJournal(state)
	now := clock()
	id := "effect-v1." + string(bytes.Repeat([]byte{'a'}, 32))
	hash, _ := effectRuntimeDigest(before.Runtime, before.Runtime.Generation)
	var intent FileEffectJournalSnapshot
	_, err = files.prepareClientDirectory(target, directory, clientDirectoryCheckpoints{
		Check: func() error { return nil },
		Intent: func(parent DirectoryProof) error {
			effect := ClientDirectoryEffect{ID: id, Generation: before.Runtime.Generation, RuntimeSHA256: hash, Client: target.Client, ConfigPath: target.Path, Path: directory, Parent: parent, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
			var err error
			intent, err = store.Publish(nil, FileEffectJournal{Version: ModelVersion, InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, Sequence: 1, UpdatedAt: now, Effects: []FileEffect{}, Directories: []ClientDirectoryEffect{effect}})
			return err
		},
		Commit: func(DirectoryProof) error { return errors.New("injected lost receipt") },
	})
	if err != ErrClientDirectoryOutcome {
		t.Fatal("lost commit fabricated success", err)
	}
	_, oldProof, err := files.readClientDirectory(target, directory)
	if err != nil || !oldProof.Exists {
		t.Fatal("created directory lost", err)
	}
	classified, decision, err := ReconcileJournalledClientDirectory(files, store, id, clock())
	if err != nil || decision.Phase != EffectUnknown || decision.RetrySafe || classified.Journal.Directories[0].After != nil || classified.Stamp == intent.Stamp {
		t.Fatal("unknown inode adopted", err)
	}
	if _, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, distinctAdditionRandom()); err == nil {
		t.Fatal("old approval replayed unknown mkdir")
	}
	_, current, err := files.readClientDirectory(target, directory)
	if err != nil || current != oldProof {
		t.Fatal("unknown directory removed or chmodded", err)
	}
	_ = state.Close()
	preview, err := PreviewSetup(context.Background(), environment, request, nil)
	if err == nil || preview.Discovery.PrivateIssue != "reconcile-effects" {
		t.Fatal("new workflow ignored unknown directory", err)
	}
}

func TestClientDirectoryCancelledAfterIntentIsNotAppliedAndFreshApprovalMayRetry(t *testing.T) {
	environment, request, before, clock := missingAdditionDirectoriesFixture(t)
	request.Clients = []Client{ClientCodex}
	approval := approvalForAddition(t, environment, request, clock)
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	target := ClientTarget{Client: ClientCodex, Path: approval.preview.Discovery.Clients[0].ConfigPath}
	files, _ := NewLocalClientFiles(environment.Platform.UserID, []ClientTarget{target})
	store, _ := NewPrivateFileEffectJournal(state)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	id := "effect-v1.abcdef0123456789abcdef0123456789"
	effect, err := applyJournalledClientDirectory(ctx, files, store, before.Runtime, target, path.Dir(target.Path), id, clock, func() error {
		calls++
		if calls == 2 {
			cancel()
			return ErrSetupApproval
		}
		return nil
	})
	if err != ErrSetupApproval || effect.Phase != EffectIntent || effect.After != nil {
		t.Fatal("cancel did not retain intent", err)
	}
	if _, err := os.Lstat(path.Dir(target.Path)); !os.IsNotExist(err) {
		t.Fatal("cancel after journal dispatched mkdir")
	}
	classified, decision, err := ReconcileJournalledClientDirectory(files, store, id, clock())
	if err != nil || decision.Phase != EffectNotApplied || !decision.RetrySafe || classified.Journal.Directories[0].After != nil {
		t.Fatal("cancel classified as applied", err)
	}
	_ = state.Close()
	approval = approvalForAddition(t, environment, request, clock)
	state, err = OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	result, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, distinctAdditionRandom())
	if err != nil || result.DirectoryPending || result.OwnershipPending || len(result.PreparedDirectories) != 1 || len(result.Changed) != 1 {
		t.Fatal("fresh approved intent could not complete", err)
	}
	store, _ = NewPrivateFileEffectJournal(state)
	after, _ := store.Load()
	if len(after.Journal.Directories) != 2 || after.Journal.Directories[0].ID != id || after.Journal.Directories[0].Phase != EffectNotApplied || after.Journal.Directories[1].ID == id || after.Journal.Directories[1].Phase != EffectCommitted {
		t.Fatal("retry repurposed old intent")
	}
}

func TestAdditionalClientsRefusesPrivateStateAndApplicationAsProfiles(t *testing.T) {
	for _, location := range []string{"private", "bundle"} {
		t.Run(location, func(t *testing.T) {
			environment, request, _, clock := missingAdditionDirectoriesFixture(t)
			request.Clients = []Client{ClientCodex}
			root := path.Join(environment.Platform.ConfigDir, "excel-live-mcp")
			if location == "bundle" {
				root = path.Join(environment.Platform.HomeDir, "Applications/Excel MCP.app")
			}
			request.Codex.OverrideHome, request.Codex.ConfirmedConfigFile = root, path.Join(root, "config.toml")
			preview, err := PreviewSetup(context.Background(), environment, request, nil)
			if err != ErrDiscovery || preview.Discovery.ReadyToPlan() || len(preview.Discovery.Clients) != 1 || preview.Discovery.Clients[0].Issue != "client-config-review" {
				t.Fatal("confirmed profile escaped client boundary", err)
			}
			if _, err := ApproveSetupPreview(preview, environment.Platform, clock()); err != ErrSetupApproval {
				t.Fatal("unsafe profile became approval", err)
			}
		})
	}
}
