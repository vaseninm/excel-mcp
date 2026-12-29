//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

type missingResourceDirectoryFixture struct {
	state   *PrivateState
	before  Snapshot
	client  Client
	agent   *LocalLaunchAgentFiles
	service *uninstallFilesServiceFixture
	target  ClientTarget
	now     *time.Time
}

func missingRecordedDirectoryFixture(t *testing.T, client Client) missingResourceDirectoryFixture {
	t.Helper()
	if client == "" {
		state, before, files, service, now, _ := missingAgentRepairFixture(t)
		folder := path.Dir(files.Agent().Path)
		if os.Rename(folder, folder+"-retained-fixture") != nil {
			t.Fatal("retain LaunchAgents fixture")
		}
		return missingResourceDirectoryFixture{state: state, before: before, agent: files, service: service, now: now}
	}
	platform, state, initial, _, backups, store, oldFile, _, clock := resourceClientFixture(t, client)
	root := path.Join(platform.HomeDir, "recorded-profile")
	if os.MkdirAll(path.Join(root, "nested"), 0o700) != nil {
		t.Fatal("prepare confirmed fixture profile")
	}
	target := ClientTarget{Client: client, Path: path.Join(root, "nested", path.Base(oldFile.Target.Path))}
	writeFixture(t, target.Path, oldFile.Data)
	files, err := NewLocalClientFiles(platform.UserID, []ClientTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	file, err := files.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	edit, err := uninstallClientEdit(file.Data, initial.Runtime, platform, target, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyJournalledClientEdit(files, backups, store, initial.Runtime, file, edit, clientEffectFixtureID, clock); err != nil {
		t.Fatal(err)
	}
	before, err := PublishCommittedFileResources(context.Background(), state, initial, []string{clientEffectFixtureID}, ResourceFileEvidence{Clients: files, Backups: backups}, clock())
	if err != nil || state.Close() != nil {
		t.Fatal("record fixture ownership", err)
	}
	now := before.Installation.UpdatedAt.Add(time.Minute)
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: before.Runtime}, before.Runtime, func() time.Time { return now }, nil)
	if err != nil || registry.Initialize(context.Background()) != nil {
		t.Fatal("initialize directory fixture ledger", err)
	}
	if _, err := registry.Issue(context.Background(), MaxInvitationLifetime); err != nil {
		t.Fatal(err)
	}
	if os.Rename(root, root+"-retained-fixture") != nil {
		t.Fatal("retain confirmed client fixture profile")
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	return missingResourceDirectoryFixture{state: state, before: before, client: client, target: target, now: &now}
}

func (fixture missingResourceDirectoryFixture) begin(t *testing.T) (*MissingResourceDirectorySession, MissingResourceDirectoryPreview, string) {
	t.Helper()
	var session *MissingResourceDirectorySession
	var preview MissingResourceDirectoryPreview
	var digest string
	var err error
	clock := func() time.Time { return *fixture.now }
	if fixture.client == "" {
		session, preview, digest, err = BeginMissingLaunchAgentDirectory(context.Background(), fixture.state, fixture.service, clock, nil)
	} else {
		session, preview, digest, err = BeginMissingClientDirectory(context.Background(), fixture.state, fixture.client, nil, clock, nil)
	}
	if err != nil {
		t.Fatal("directory preview", err)
	}
	return session, preview, digest
}

func TestMissingResourceDirectoryRestoresOnlyOneExactComponentWithSeparateFileConsent(t *testing.T) {
	for _, client := range []Client{"", ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		t.Run(fmt.Sprintf("kind=%s", client), func(t *testing.T) {
			fixture := missingRecordedDirectoryFixture(t, client)
			state := fixture.state
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			session, preview, digest := fixture.begin(t)
			exactPath := preview.Path
			if preview.Scope != "missing-owned-resource-parent-directory-only" || preview.Client != client || preview.ExpiresAt != preview.CreatedAt.Add(15*time.Minute) {
				t.Fatal("wrong directory scope")
			}
			raw, _ := json.Marshal(session)
			if string(raw) != `"missing resource directory session [INTERNAL]"` {
				t.Fatal("serialized native capability")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			preview.Path, preview.ResourcePath, preview.ExpiresAt = path.Join(state.platform.HomeDir, "untrusted"), "/foreign/config.toml", preview.ExpiresAt.Add(time.Hour)
			choice := maintenanceChildChoice(preview.PlanID, digest)
			result, err := RepairApprovedMissingResourceDirectory(context.Background(), state, session, choice)
			if err != nil || !result.DirectoryCommitted || result.DirectoryPending {
				t.Fatal("directory repair", err)
			}
			info, err := os.Lstat(exactPath)
			if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
				t.Fatal("exact directory absent/unsafe", err)
			}
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, fixture.before) {
				t.Fatal("directory repair forgot/replaced resource ownership", err)
			}
			after := maintenanceFixtureTree(t, state.platform.HomeDir)
			if len(after) != len(prior)+1 {
				t.Fatal("created more than one directory")
			}
			for name, node := range prior {
				if name == path.Join(fixture.before.Runtime.StateDir, "setup", journalFile) {
					continue
				}
				actual := after[name]
				if !os.SameFile(node.info, actual.info) || node.info.Mode() != actual.info.Mode() || !bytes.Equal(node.data, actual.data) {
					t.Fatal("directory repair changed keys/invitation/backup/unrelated config", path.Base(name))
				}
			}
			if _, err := RepairApprovedMissingResourceDirectory(context.Background(), state, session, choice); err == nil {
				t.Fatal("directory consent replayed")
			}
			if client != "" {
				if _, err := os.Lstat(path.Dir(fixture.target.Path)); !os.IsNotExist(err) {
					t.Fatal("nested profile created recursively")
				}
				// A distinct preview/consent creates the next exact component.
				second, public, hash := fixture.begin(t)
				if public.Path != path.Dir(fixture.target.Path) {
					t.Fatal("next component scope differs")
				}
				if _, err := RepairApprovedMissingResourceDirectory(context.Background(), state, second, maintenanceChildChoice(public.PlanID, hash)); err != nil {
					t.Fatal("next fresh directory consent", err)
				}
				fresh, publicFile, hash := beginMissingClient(t, state, client, fixture.now)
				result, err := RepairApprovedMissingClient(context.Background(), state, fresh, maintenanceChildChoice(publicFile.PlanID, hash))
				if err != nil || !result.FileCommitted || result.OwnershipPending {
					t.Fatal("separate client file repair", err)
				}
			} else {
				fresh, publicFile, hash := beginMissingAgent(t, state, fixture.service, fixture.now)
				result, err := RepairApprovedMissingLaunchAgent(context.Background(), state, fresh, maintenanceChildChoice(publicFile.PlanID, hash))
				if err != nil || !result.FileCommitted || result.OwnershipPending {
					t.Fatal("separate plist repair", err)
				}
			}
		})
	}
}

func TestMissingResourceDirectoryChangedOrExpiredScopeRefusesAllEffects(t *testing.T) {
	for _, client := range []Client{"", ClientClaudeCode} {
		for _, issue := range []string{"cancel", "expiry", "rewind", "digest", "context", "created-directory", "parent-mode", "changed-parent", "generation", "journal", "closed-bootstrap", "loaded-service"} {
			if client != "" && issue == "loaded-service" {
				continue
			}
			t.Run(fmt.Sprintf("%s/%s", client, issue), func(t *testing.T) {
				fixture := missingRecordedDirectoryFixture(t, client)
				session, preview, digest := fixture.begin(t)
				choice, ctx := maintenanceChildChoice(preview.PlanID, digest), context.Background()
				switch issue {
				case "cancel":
					choice.Action, choice.ApproveEffects = "cancel", false
				case "expiry":
					*fixture.now = preview.ExpiresAt
				case "rewind":
					*fixture.now = fixture.now.Add(-time.Second)
				case "digest":
					choice.PreviewSHA256 = contentDigest([]byte("foreign"))
				case "context":
					c, cancel := context.WithCancel(ctx)
					cancel()
					ctx = c
				case "created-directory":
					if os.Mkdir(preview.Path, 0o700) != nil {
						t.Fatal("foreign mkdir fixture")
					}
				case "parent-mode":
					if os.Chmod(path.Dir(preview.Path), 0o500) != nil {
						t.Fatal("parent chmod fixture")
					}
					t.Cleanup(func() { _ = os.Chmod(path.Dir(preview.Path), 0o700) })
				case "changed-parent":
					if client != "" {
						// Home also contains the locked state; replacing it makes that
						// handle stale and must not open an unrelated replacement.
						if os.Rename(path.Dir(preview.Path), path.Dir(preview.Path)+"-retained-fixture") != nil || os.Mkdir(path.Dir(preview.Path), 0o700) != nil {
							t.Fatal("home replacement fixture")
						}
					} else if os.Rename(path.Dir(preview.Path), path.Dir(preview.Path)+"-retained-fixture") != nil || os.Mkdir(path.Dir(preview.Path), 0o700) != nil {
						t.Fatal("Library replacement fixture")
					}
				case "generation":
					runtime, installation := nextPrivatePair(t, fixture.before, *fixture.now)
					if _, err := fixture.state.PublishJournalled(fixture.before, runtime, installation, *fixture.now); err != nil {
						t.Fatal(err)
					}
				case "journal":
					repairReplaceFixture(t, path.Join(fixture.before.Runtime.StateDir, "setup", journalFile))
				case "closed-bootstrap":
					if fixture.state.Close() != nil {
						t.Fatal("release fixture")
					}
					registry, _ := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: fixture.state.platform, Expected: fixture.before.Runtime}, fixture.before.Runtime,
						func() time.Time { return *fixture.now }, nil)
					if registry.CloseBootstrap(ctx) != nil {
						t.Fatal("close fixture ledger")
					}
				case "loaded-service":
					fixture.service.value = ServiceObservation{Loaded: true, ProcessID: 99}
				}
				prior := maintenanceFixtureTree(t, fixture.state.platform.HomeDir)
				result, err := RepairApprovedMissingResourceDirectory(ctx, fixture.state, session, choice)
				if issue == "cancel" {
					if err != nil || !result.Cancelled {
						t.Fatal("cancel failed", err)
					}
				} else if err == nil || result.DirectoryPending || result.DirectoryCommitted {
					t.Fatal("changed scope dispatched mkdir", err)
				}
				assertMaintenanceFixtureTree(t, fixture.state.platform.HomeDir, prior)
			})
		}
	}
}

func TestMissingResourceDirectoryInterruptionRetainsEvidenceWithoutAdoption(t *testing.T) {
	for _, client := range []Client{"", ClientCodex} {
		for _, point := range []string{"before-intent", "intent", "before-mkdir", "native-created", "committed", "expired-before-mkdir", "cancelled-before-mkdir"} {
			t.Run(fmt.Sprintf("%s/%s", client, point), func(t *testing.T) {
				fixture := missingRecordedDirectoryFixture(t, client)
				session, preview, digest := fixture.begin(t)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				session.native.checkpoint = func(stage string) error {
					if stage == "before-mkdir" && point == "expired-before-mkdir" {
						*fixture.now = preview.ExpiresAt
					}
					if stage == "before-mkdir" && point == "cancelled-before-mkdir" {
						cancel()
					}
					if stage == point {
						return errors.New("DO-NOT-ECHO fixture secret")
					}
					return nil
				}
				choice := maintenanceChildChoice(preview.PlanID, digest)
				result, err := RepairApprovedMissingResourceDirectory(ctx, fixture.state, session, choice)
				if err == nil || result.DirectoryCommitted != (point == "committed") || result.DirectoryPending != (point != "before-intent" && point != "committed") {
					t.Fatal("durable outcome differs", result, err)
				}
				_, err = os.Lstat(preview.Path)
				if (err == nil) != (point == "native-created" || point == "committed") {
					t.Fatal("native mkdir outcome differs", err)
				}
				prior := maintenanceFixtureTree(t, fixture.state.platform.HomeDir)
				if _, err := RepairApprovedMissingResourceDirectory(context.Background(), fixture.state, session, choice); err == nil {
					t.Fatal("old consent replayed")
				}
				assertMaintenanceFixtureTree(t, fixture.state.platform.HomeDir, prior)
				if point == "native-created" {
					store, _ := NewPrivateFileEffectJournal(fixture.state)
					if client == "" {
						if fixture.state.Close() != nil {
							t.Fatal("release native directory fixture")
						}
						serviceStore, err := NewPrivateServiceEffectJournal(fixture.state.platform, nil, fixture.before)
						if err != nil {
							t.Fatal(err)
						}
						loaded, decision, err := ReconcileJournalledServiceEffect(context.Background(), fixture.state.platform, fixture.agent, nil, nil, serviceStore, session.native.effectID, *fixture.now)
						if err != nil || decision.Phase != EffectUnknown || loaded.Journal.Services[len(loaded.Journal.Services)-1].AfterDirectory != nil {
							t.Fatal("unproved mkdir adopted", err)
						}
					} else {
						files, _ := NewLocalClientFiles(fixture.state.platform.UserID, []ClientTarget{fixture.target})
						loaded, decision, err := ReconcileJournalledClientDirectory(files, store, session.native.effectID, *fixture.now)
						if err != nil || decision.Phase != EffectUnknown || loaded.Journal.Directories[len(loaded.Journal.Directories)-1].After != nil {
							t.Fatal("unproved mkdir adopted", err)
						}
					}
				}
			})
		}
	}
}

func TestMissingResourceDirectoryNeverCreatesLibraryOrAcceptsSymlink(t *testing.T) {
	fixture := missingRecordedDirectoryFixture(t, "")
	library := path.Dir(path.Dir(fixture.agent.Agent().Path))
	if os.Rename(library, library+"-retained-fixture") != nil {
		t.Fatal("retain Library fixture")
	}
	prior := maintenanceFixtureTree(t, fixture.state.platform.HomeDir)
	if _, _, _, err := BeginMissingLaunchAgentDirectory(context.Background(), fixture.state, fixture.service, func() time.Time { return *fixture.now }, nil); err == nil {
		t.Fatal("Library creation authorized")
	}
	assertMaintenanceFixtureTree(t, fixture.state.platform.HomeDir, prior)
	for _, client := range []Client{"", ClientClaudeDesktop} {
		t.Run(string(client), func(t *testing.T) {
			fixture := missingRecordedDirectoryFixture(t, client)
			session, preview, digest := fixture.begin(t)
			prior := maintenanceFixtureTree(t, fixture.state.platform.HomeDir)
			if os.Symlink(path.Dir(preview.Path), preview.Path) != nil {
				t.Fatal("fixture symlink")
			}
			if result, err := RepairApprovedMissingResourceDirectory(context.Background(), fixture.state, session, maintenanceChildChoice(preview.PlanID, digest)); err == nil || result.DirectoryPending {
				t.Fatal("symlink accepted", err)
			}
			link, err := os.Readlink(preview.Path)
			if err != nil || link != path.Dir(preview.Path) {
				t.Fatal("symlink changed")
			}
			if os.Remove(preview.Path) != nil {
				t.Fatal("remove only test-created symlink")
			}
			assertMaintenanceFixtureTree(t, fixture.state.platform.HomeDir, prior)
		})
	}
}

func TestMissingResourceDirectoryPreflightEntropyCapacityAndProvenance(t *testing.T) {
	for _, client := range []Client{"", ClientCodex} {
		for _, issue := range []string{"entropy", "slow-entropy", "id-collision", "journal-capacity", "missing-backup"} {
			if client == "" && issue == "missing-backup" {
				continue
			}
			t.Run(fmt.Sprintf("%s/%s", client, issue), func(t *testing.T) {
				fixture := missingRecordedDirectoryFixture(t, client)
				clock := func() time.Time { return *fixture.now }
				random := &repairFixtureEntropy{reader: bytes.NewReader(bytes.Repeat([]byte{0x31}, 128))}
				switch issue {
				case "entropy":
					random.fail = true
				case "slow-entropy":
					random.after = func() { *fixture.now = fixture.now.Add(15 * time.Minute) }
				case "missing-backup":
					store, _ := NewPrivateFileEffectJournal(fixture.state)
					journal, err := store.Load()
					if err != nil {
						t.Fatal(err)
					}
					backup := path.Join(fixture.before.Runtime.StateDir, "backups/clients", journal.Journal.Effects[0].Backup.ID)
					if os.Rename(backup, path.Join(fixture.state.platform.HomeDir, "retained-backup-fixture")) != nil {
						t.Fatal("retain backup fixture")
					}
				case "journal-capacity", "id-collision":
					store, _ := NewPrivateFileEffectJournal(fixture.state)
					journal, err := store.Load()
					if err != nil {
						t.Fatal(err)
					}
					count := MaxFileEffects - 1
					if issue == "id-collision" {
						count = journal.Journal.effectCount() + 1
					}
					agent, err := ManagedLaunchAgent(fixture.before.Runtime, fixture.state.platform)
					if err != nil {
						t.Fatal(err)
					}
					for journal.Journal.effectCount() < count {
						index := journal.Journal.effectCount() + 10
						id := fmt.Sprintf("effect-v1.%032x", index)
						if issue == "id-collision" {
							id = "effect-v1." + fmt.Sprintf("%x", bytes.Repeat([]byte{0x31}, 16))
						}
						missing := DirectoryProof{}
						journal.Journal.Services = append(journal.Journal.Services, ServiceEffect{ID: id, Generation: fixture.before.Runtime.Generation,
							RuntimeSHA256: fixture.before.Installation.RuntimeSHA256, Origin: fixture.before.Runtime.Origin, Agent: agent, Action: ServiceDirectory,
							BeforeDirectory: &missing, Phase: EffectNotApplied, CreatedAt: *fixture.now, UpdatedAt: *fixture.now})
					}
					journal.Journal.Generation, journal.Journal.Sequence, journal.Journal.UpdatedAt = fixture.before.Runtime.Generation, journal.Journal.Sequence+1, *fixture.now
					if journal.Journal.Validate() != nil {
						t.Fatal("invalid bounded journal fixture")
					}
					raw, _ := json.Marshal(journal.Journal)
					writeFixture(t, path.Join(fixture.before.Runtime.StateDir, "setup", journalFile), raw)
				}
				prior := maintenanceFixtureTree(t, fixture.state.platform.HomeDir)
				var err error
				if client == "" {
					_, _, _, err = BeginMissingLaunchAgentDirectory(context.Background(), fixture.state, fixture.service, clock, random)
				} else {
					_, _, _, err = BeginMissingClientDirectory(context.Background(), fixture.state, client, nil, clock, random)
				}
				if err == nil {
					t.Fatal("preflight accepted incomplete/colliding scope")
				}
				assertMaintenanceFixtureTree(t, fixture.state.platform.HomeDir, prior)
			})
		}
	}
}

func TestMissingResourceDirectoryFreshGuardRejectsIdenticalPairOrBackupReplacement(t *testing.T) {
	for _, issue := range []string{"pair", "backup"} {
		t.Run(issue, func(t *testing.T) {
			fixture := missingRecordedDirectoryFixture(t, ClientClaudeCode)
			session, preview, digest := fixture.begin(t)
			name := path.Join(fixture.before.Runtime.StateDir, initialPublicationFile)
			if issue == "backup" {
				store, _ := NewPrivateFileEffectJournal(fixture.state)
				journal, err := store.Load()
				if err != nil {
					t.Fatal(err)
				}
				name = path.Join(fixture.before.Runtime.StateDir, "backups/clients", journal.Journal.Effects[0].Backup.ID, "record.json")
			}
			raw, err := os.ReadFile(name)
			if err != nil || os.Rename(name, path.Join(fixture.state.platform.HomeDir, "retained-record-fixture")) != nil {
				t.Fatal("retain exact record fixture", err)
			}
			writeFixture(t, name, raw)
			prior := maintenanceFixtureTree(t, fixture.state.platform.HomeDir)
			if result, err := RepairApprovedMissingResourceDirectory(context.Background(), fixture.state, session, maintenanceChildChoice(preview.PlanID, digest)); err == nil || result.DirectoryPending {
				t.Fatal("identical replacement accepted", err)
			}
			assertMaintenanceFixtureTree(t, fixture.state.platform.HomeDir, prior)
		})
	}
}
