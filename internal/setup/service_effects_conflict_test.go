//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJournalledServicePreservesChangedNativeTargetsAndRefusesOwnershipByDigest(t *testing.T) {
	for _, mode := range []string{"changed bytes", "same bytes new inode", "permission change", "foreign owner", "foreign generation", "foreign origin"} {
		t.Run(mode, func(t *testing.T) {
			platform, snapshot, files, journal, clock := installedServiceEffectFixture(t)
			launchd := &fakeLaunchd{}
			verifier := &fakeServiceIdentity{value: RelayIdentity{InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation, Origin: snapshot.Runtime.Origin, ProcessID: 777}}
			fault := &faultServiceJournal{ServiceEffectJournalAccess: journal, fail: 2}
			if _, err := StartJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, fault, serviceEffectID("3"), clock); !errors.Is(err, ErrServiceOutcome) {
				t.Fatal(err)
			}
			agent, _ := ManagedLaunchAgent(snapshot.Runtime, platform)
			old, err := files.Read(agent)
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "changed bytes":
				writeFixture(t, agent.Path, []byte("external edit"))
			case "same bytes new inode":
				name := filepath.Join(filepath.Dir(agent.Path), "fixture-replacement.plist")
				writeFixture(t, name, old.Data)
				if err := os.Rename(name, agent.Path); err != nil {
					t.Fatal(err)
				}
			case "permission change":
				if err := os.Chmod(agent.Path, 0o644); err != nil {
					t.Fatal(err)
				}
			case "foreign owner":
				verifier.value.InstallationID = "install-v1." + strings.Repeat("b", 32)
			case "foreign generation":
				verifier.value.Generation++
			case "foreign origin":
				verifier.value.Origin = "https://127.0.0.1:3001"
			}
			bytesBefore, err := os.ReadFile(agent.Path)
			if err != nil {
				t.Fatal(err)
			}
			infoBefore, err := os.Stat(agent.Path)
			if err != nil {
				t.Fatal(err)
			}
			_, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, launchd, verifier, journal, serviceEffectID("3"), clock())
			want := EffectUnknown
			if mode == "changed bytes" || mode == "same bytes new inode" || mode == "permission change" {
				want = EffectConflict
			}
			if err != nil || decision.Phase != want || launchd.bootstraps != 1 {
				t.Fatal(decision, err)
			}
			if _, err := StartJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, journal, serviceEffectID("4"), clock); !errors.Is(err, ErrServiceOutcome) {
				t.Fatal("conflict bypassed", err)
			}
			bytesAfter, _ := os.ReadFile(agent.Path)
			infoAfter, _ := os.Stat(agent.Path)
			if string(bytesBefore) != string(bytesAfter) || !os.SameFile(infoBefore, infoAfter) || infoBefore.Mode() != infoAfter.Mode() {
				t.Fatal("changed target overwritten")
			}
		})
	}
}

func TestJournalledServiceRetainsChangedPreparedFileInsteadOfDeletingIt(t *testing.T) {
	platform, snapshot, files, journal, clock := serviceEffectFixture(t)
	if err := files.PrepareDirectory(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	var retained string
	fault := &faultServiceJournal{ServiceEffectJournalAccess: journal}
	fault.hook = func(next FileEffectJournal) {
		last := next.Services[len(next.Services)-1]
		if last.Prepared == nil {
			return
		}
		retained = filepath.Join(filepath.Dir(last.Agent.Path), last.Prepared.Name)
		name := filepath.Join(filepath.Dir(retained), "fixture-stage-substitution")
		writeFixture(t, name, []byte("preserve-external-staging-edit"))
		if err := os.Rename(name, retained); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, fault, serviceFixtureID, clock); !errors.Is(err, ErrServiceOutcome) {
		t.Fatal("substituted stage published", err)
	}
	_, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, nil, nil, journal, serviceFixtureID, clock())
	if err != nil || decision.Phase != EffectNotApplied {
		t.Fatal(decision, err)
	}
	if err := CleanupReconciledLaunchAgentPreparation(files, journal, serviceFixtureID); !errors.Is(err, ErrClientFileConflict) {
		t.Fatal("foreign stage cleanup", err)
	}
	got, err := os.ReadFile(retained)
	if err != nil || string(got) != "preserve-external-staging-edit" {
		t.Fatal("foreign stage removed", err)
	}
}

func TestJournalledServiceHistoryBudgetStopsBeforeNewExternalEffect(t *testing.T) {
	platform, snapshot, files, journal, clock := serviceEffectFixture(t)
	var previous *FileEffectJournalSnapshot
	for i := 0; i < MaxFileEffects; i++ {
		effect := testServiceEffect(ServiceDirectory)
		effect.Agent, _ = ManagedLaunchAgent(snapshot.Runtime, platform)
		effect.RuntimeSHA256 = snapshot.Installation.RuntimeSHA256
		effect.ID = fmt.Sprintf("effect-v1.%032x", i)
		effect.CreatedAt, effect.UpdatedAt = clock(), clock()
		next := serviceTestJournal(effect)
		if previous != nil {
			next = previous.Journal
			next.Sequence++
			next.UpdatedAt = effect.UpdatedAt
			next.Services = append(append([]ServiceEffect(nil), previous.Journal.Services...), effect)
		}
		published, err := journal.Publish(previous, next)
		if err != nil {
			t.Fatal(err)
		}
		next = published.Journal
		next.Sequence++
		next.UpdatedAt = clock()
		next.Services = append([]ServiceEffect(nil), next.Services...)
		last := &next.Services[len(next.Services)-1]
		last.Phase, last.UpdatedAt = EffectNotApplied, next.UpdatedAt
		published, err = journal.Publish(&published, next)
		if err != nil {
			t.Fatal(err)
		}
		previous = &published
	}
	if _, err := PrepareJournalledLaunchAgentDirectory(context.Background(), snapshot, platform, files, journal, serviceFixtureID, clock); !errors.Is(err, ErrInvalidModel) {
		t.Fatal("history budget ignored", err)
	}
	if proof, err := files.ReadDirectory(); err != nil || proof.Exists {
		t.Fatal("budget checked after mkdir", err)
	}
	loaded, err := journal.Load()
	if err != nil || loaded.Stamp != previous.Stamp || len(loaded.Journal.Services) != MaxFileEffects {
		t.Fatal("history pruned or replaced", err)
	}
	if _, _, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, nil, nil, journal, previous.Journal.Services[0].ID, loaded.Journal.UpdatedAt.Add(time.Second)); !errors.Is(err, ErrStateConflict) {
		t.Fatal("superseded effect reinterpreted", err)
	}
}

func TestPrivateServiceJournalRevalidatesProtectedGenerationDuringTLS(t *testing.T) {
	platform, snapshot, files, journal, clock := installedServiceEffectFixture(t)
	launchd := &fakeLaunchd{}
	verifier := &fakeServiceIdentity{value: RelayIdentity{InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation, Origin: snapshot.Runtime.Origin, ProcessID: 777}}
	var current Snapshot
	verifier.hook = func() {
		if current.Runtime.Generation != 0 {
			return
		}
		state, err := OpenPrivateState(platform, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		defer state.Close()
		runtime, installation := snapshot.Runtime, snapshot.Installation
		runtime.Generation++
		installation.Generation = runtime.Generation
		raw, _ := json.Marshal(runtime)
		installation.RuntimeSHA256 = contentDigest(raw)
		installation.UpdatedAt = clock()
		current, err = state.PublishJournalled(snapshot, runtime, installation, installation.UpdatedAt)
		if err != nil {
			t.Fatal(err)
		}
	}
	publication, err := StartJournalledLaunchAgent(context.Background(), snapshot, platform, files, launchd, verifier, journal, serviceEffectID("3"), clock)
	if !errors.Is(err, ErrServiceOutcome) || !publication.Status.Ready || launchd.bootstraps != 1 {
		t.Fatal("stale generation committed", err)
	}
	if _, err := journal.Load(); !errors.Is(err, ErrStateConflict) {
		t.Fatal("stale pair accepted", err)
	}
	fresh, err := NewPrivateServiceEffectJournal(platform, nil, current)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := fresh.Load()
	if err != nil || loaded.Journal.Services[1].Phase != EffectIntent {
		t.Fatal("old intent lost", err)
	}
	if _, _, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, launchd, verifier, fresh, serviceEffectID("3"), clock()); !errors.Is(err, ErrStateConflict) {
		t.Fatal("new generation reinterpreted old TLS receipt", err)
	}
	if _, err := StartJournalledLaunchAgent(context.Background(), current, platform, files, launchd, verifier, fresh, serviceEffectID("4"), clock); !errors.Is(err, ErrServiceOutcome) || launchd.bootstraps != 1 {
		t.Fatal("stale outcome replayed", err)
	}
}

func TestJournalledServiceCapabilitiesAreBoundBeforeAnyDirectoryEffect(t *testing.T) {
	platform, snapshot, _, journal, clock := serviceEffectFixture(t)
	other, _, otherFiles, _, _ := serviceEffectFixture(t)
	if _, err := PrepareJournalledLaunchAgentDirectory(context.Background(), snapshot, platform, otherFiles, journal, serviceFixtureID, clock); !errors.Is(err, ErrServiceConflict) {
		t.Fatal("foreign directory capability accepted", err)
	}
	if _, err := os.Lstat(filepath.Join(other.HomeDir, "Library/LaunchAgents")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("foreign directory created")
	}
	if _, err := journal.Load(); !errors.Is(err, ErrStateMissing) {
		t.Fatal("wrong capability recorded intent", err)
	}
	wrong := snapshot
	wrong.Runtime.Origin = "https://127.0.0.1:3001"
	wrong.Runtime.Listen = "127.0.0.1:3001"
	raw, _ := json.Marshal(wrong.Runtime)
	wrong.Installation.RuntimeSHA256 = contentDigest(raw)
	if _, err := NewPrivateServiceEffectJournal(platform, nil, wrong); !errors.Is(err, ErrStateConflict) {
		t.Fatal("synthetic snapshot granted native authority", err)
	}
}

func TestPrivateServiceJournalRejectsRedirectedAndStaleTypedIntents(t *testing.T) {
	platform, snapshot, _, journal, _ := serviceEffectFixture(t)
	effect := testServiceEffect(ServiceFile)
	effect.Agent, _ = ManagedLaunchAgent(snapshot.Runtime, platform)
	effect.RuntimeSHA256 = snapshot.Installation.RuntimeSHA256
	for _, mutate := range []func(*ServiceEffect){
		func(e *ServiceEffect) {
			e.Agent.Path = filepath.Join("/private/another/LaunchAgents", e.Agent.Label+".plist")
		},
		func(e *ServiceEffect) { e.Agent.Domain = "gui/99999" },
		func(e *ServiceEffect) {
			e.Agent.Executable = "/Applications/Excel MCP.app/Contents/MacOS/excel-live-mcp"
		},
		func(e *ServiceEffect) { e.RuntimeSHA256 = strings.Repeat("f", 64) },
		func(e *ServiceEffect) { e.Origin = "https://127.0.0.1:3001" },
	} {
		bad := effect
		mutate(&bad)
		if _, err := journal.Publish(nil, serviceTestJournal(bad)); err == nil {
			t.Fatal("redirected intent accepted")
		}
	}
	if _, err := journal.Load(); !errors.Is(err, ErrStateMissing) {
		t.Fatal("invalid intent created protected journal", err)
	}
}

func TestJournalledServiceCancellationDuringCheckpointStopsBeforeExternalMutation(t *testing.T) {
	for _, action := range []ServiceAction{ServiceDirectory, ServiceFile} {
		t.Run(string(action), func(t *testing.T) {
			platform, snapshot, files, journal, clock := serviceEffectFixture(t)
			if action == ServiceFile {
				if err := files.PrepareDirectory(func() error { return nil }); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fault := &faultServiceJournal{ServiceEffectJournalAccess: journal}
			fault.hook = func(next FileEffectJournal) {
				last := next.Services[len(next.Services)-1]
				if action == ServiceDirectory || last.Prepared != nil {
					cancel()
				}
			}
			var err error
			if action == ServiceDirectory {
				_, err = PrepareJournalledLaunchAgentDirectory(ctx, snapshot, platform, files, fault, serviceFixtureID, clock)
			} else {
				_, err = InstallJournalledLaunchAgent(ctx, snapshot, platform, files, fault, serviceFixtureID, clock)
			}
			if err == nil {
				t.Fatal("cancellation ignored")
			}
			if action == ServiceDirectory {
				proof, err := files.ReadDirectory()
				if err != nil || proof.Exists {
					t.Fatal("mkdir after observed cancellation", err)
				}
			} else {
				proof, err := files.Read(files.Agent())
				if err != nil || proof.Proof.Exists {
					t.Fatal("publish after observed cancellation", err)
				}
			}
			_, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, nil, nil, journal, serviceFixtureID, clock())
			if err != nil || decision.Phase != EffectNotApplied {
				t.Fatal("cancellation recovery", decision, err)
			}
		})
	}
}
