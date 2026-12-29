//go:build darwin || linux

package setup

import (
	"context"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

func TestOwnedFileQuarantineClientWriterRetainsNativeHistory(t *testing.T) {
	state, snapshot, _, effect, clock := completedQuarantineFixture(t, ResourceService)
	if os.Mkdir(path.Join(state.platform.HomeDir, ".codex"), 0o700) != nil {
		t.Fatal("fixture client directory")
	}
	target := ClientTarget{Client: ClientCodex, Path: path.Join(state.platform.HomeDir, ".codex/config.toml")}
	files, err := NewLocalClientFiles(state.platform.UserID, []ClientTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := files.Read(target)
	edit, err := EditCodex(before.Data, snapshot.Runtime, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	store, _ := NewPrivateFileEffectJournal(state)
	backups, _ := NewPrivateClientBackups(state)
	result, err := ApplyJournalledClientEdit(files, backups, store, snapshot.Runtime, before, edit, serviceEffectID("9"), clock)
	if err != nil || result.Journal == nil || !reflect.DeepEqual(result.Journal.Journal.Quarantines, []OwnedFileQuarantineEffect{effect}) {
		t.Fatal("client writer lost quarantine history", err)
	}
}

func TestOwnedFileQuarantineServiceWriterRetainsManifestHistory(t *testing.T) {
	state, snapshot, _, effect, clock := completedQuarantineFixture(t, ResourceManifest)
	platform := state.platform
	files, err := NewLocalLaunchAgentFiles(snapshot.Runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	journal, err := NewPrivateServiceEffectJournal(platform, nil, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	directory, err := PrepareJournalledLaunchAgentDirectory(context.Background(), snapshot, platform, files, journal, serviceEffectID("8"), clock)
	if err != nil || directory.Journal == nil || !reflect.DeepEqual(directory.Journal.Journal.Quarantines, []OwnedFileQuarantineEffect{effect}) {
		t.Fatal("service directory writer lost quarantine history", err)
	}
	installed, err := InstallJournalledLaunchAgent(context.Background(), snapshot, platform, files, journal, serviceEffectID("9"), clock)
	if err != nil || installed.Journal == nil || !reflect.DeepEqual(installed.Journal.Journal.Quarantines, []OwnedFileQuarantineEffect{effect}) {
		t.Fatal("service file writer lost quarantine history", err)
	}
}

func TestOwnedFileQuarantineManifestWriterRetainsRemovalHistoryAfterExplicitFixtureReinstall(t *testing.T) {
	state, snapshot, files, invitation := manifestEffectFixture(t)
	checkpoints, _ := NewJournalledManifestCheckpoints(state, files.Target(), manifestEffectFixtureID, testNow)
	installed, err := files.Install(context.Background(), snapshot, invitation, testNow, checkpoints)
	if err != nil {
		t.Fatal(err)
	}
	snapshot = ownJournalledManifestFixture(t, state, snapshot, installed)
	now := snapshot.Installation.UpdatedAt.Add(time.Minute)
	clock := func() time.Time { now = now.Add(time.Second); return now }
	quarantined, err := quarantineOwnedFile(context.Background(), state, ResourceManifest, quarantineFixtureID, clock, func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := finishOwnedFileQuarantineOwnership(context.Background(), state, quarantined.effect.ID, clock, func() error { return nil }, nil); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = state.Load()
	checkpoints, err = NewJournalledManifestCheckpoints(state, files.Target(), serviceEffectID("9"), clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Install(context.Background(), snapshot, invitation, clock, checkpoints); err != nil {
		t.Fatal("explicit fixture reinstall", err)
	}
	store, _ := NewPrivateFileEffectJournal(state)
	loaded, err := store.Load()
	if err != nil || len(loaded.Journal.Effects) != 2 || !reflect.DeepEqual(loaded.Journal.Quarantines, []OwnedFileQuarantineEffect{quarantined.effect}) {
		t.Fatal("manifest writer discarded historical removal evidence", err)
	}
}
