//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestUninstallClientOwnershipRepairChangedInputsCannotForgetOwnership(t *testing.T) {
	for _, mode := range []string{"expiry", "backward-clock", "cancel", "unrelated-edit", "foreign-inode", "missing-target", "symlink-target", "corrupt-source-backup", "corrupt-removal-backup", "changed-generation"} {
		t.Run(mode, func(t *testing.T) {
			state, snapshot, files, store, target, receipt := makePendingUninstallClientRemoval(t, ClientCodex)
			now := snapshot.Installation.UpdatedAt.Add(time.Minute)
			clock := func() time.Time { return now }
			session, preview, digest, err := BeginUninstallClientOwnershipRepair(context.Background(), state, clock, distinctAdditionRandom())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			current, _ := files.Read(target)
			head, _ := store.Load()
			switch mode {
			case "expiry":
				now = preview.ExpiresAt
			case "backward-clock":
				now = preview.CreatedAt.Add(-time.Second)
			case "cancel":
				cancel()
			case "unrelated-edit":
				writeFixture(t, target.Path, changedUnrelatedClientData(t, ClientCodex, current.Data))
			case "foreign-inode":
				if os.Rename(target.Path, target.Path+".saved") != nil {
					t.Fatal("fixture rename")
				}
				writeFixture(t, target.Path, current.Data)
			case "missing-target":
				if os.Remove(target.Path) != nil {
					t.Fatal("fixture removal")
				}
			case "symlink-target":
				if os.Rename(target.Path, target.Path+".saved") != nil || os.Symlink(target.Path+".saved", target.Path) != nil {
					t.Fatal("fixture symlink")
				}
			case "corrupt-source-backup", "corrupt-removal-backup":
				backup := receipt.Backup
				if mode == "corrupt-source-backup" {
					backup = head.Journal.Effects[0].Backup
				}
				writeFixture(t, filepath.Join(snapshot.Runtime.StateDir, "backups/clients", backup.ID, "before.conf"), []byte("changed private fixture"))
			case "changed-generation":
				runtime, installation := nextPrivatePair(t, snapshot, now)
				if _, err := state.PublishJournalled(snapshot, runtime, installation, now); err != nil {
					t.Fatal(err)
				}
			}
			privateBefore, _ := state.Load()
			fileBefore, fileErr := files.Read(target)
			journalBefore, _ := store.Load()
			result, err := RepairApprovedUninstallClientOwnership(ctx, state, session, removalChoice(preview, digest, "approve-effects", true), clock)
			if err == nil || len(result.Confirmed) != 0 || result.OwnershipPending {
				t.Fatal("changed input gained metadata authority", result, err)
			}
			loaded, _ := state.Load()
			journal, _ := store.Load()
			actual, actualErr := files.Read(target)
			if !reflect.DeepEqual(loaded, privateBefore) || !reflect.DeepEqual(journal, journalBefore) || (fileErr == nil && (actualErr != nil || !sameClientFile(actual, fileBefore))) {
				t.Fatal("refusal changed state")
			}
			if _, err := RepairApprovedUninstallClientOwnership(context.Background(), state, session, removalChoice(preview, digest, "approve-effects", true), clock); err == nil {
				t.Fatal("failed repair session reused")
			}
		})
	}
}

func TestUninstallClientOwnershipRepairDoesNotInventReceiptForManualAbsence(t *testing.T) {
	for _, mode := range []string{"manual-entry-removal", "missing-file", "pending-external-effect"} {
		t.Run(mode, func(t *testing.T) {
			state, snapshot, files, store, target, session, choice, now := removalGuardFixture(t)
			switch mode {
			case "manual-entry-removal":
				writeFixture(t, target.Path, []byte("model = 'keep'\n"))
			case "missing-file":
				if os.Remove(target.Path) != nil {
					t.Fatal("fixture removal")
				}
			case "pending-external-effect":
				session.native.checkpoint = func(stage string) error {
					if stage == "after-file-publish" {
						return errors.New("lost receipt")
					}
					return nil
				}
				result, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, func() time.Time { return *now }, distinctAdditionRandom())
				if err == nil || !result.Pending {
					t.Fatal("pending fixture failed")
				}
			}
			head, _ := store.Load()
			before, _ := files.Read(target)
			repair, preview, digest, err := BeginUninstallClientOwnershipRepair(context.Background(), state, func() time.Time { return *now }, distinctAdditionRandom())
			if mode == "pending-external-effect" {
				if err == nil || repair != nil {
					t.Fatal("unknown external outcome became repair authority")
				}
			} else {
				if err != nil || len(preview.Items) != 1 || preview.Items[0].State != "review-required" {
					t.Fatal("manual absence hidden", err)
				}
				result, err := RepairApprovedUninstallClientOwnership(context.Background(), state, repair, removalChoice(preview, digest, "approve-effects", true), func() time.Time { return *now })
				if err != nil || len(result.Confirmed) != 0 || len(result.Retained) != 1 || result.OwnershipPending {
					t.Fatal("manual absence adopted", result, err)
				}
			}
			loaded, _ := state.Load()
			journal, _ := store.Load()
			actual, _ := files.Read(target)
			if !reflect.DeepEqual(loaded, snapshot) || !reflect.DeepEqual(journal, head) || !sameClientFile(actual, before) {
				t.Fatal("unproven removal changed metadata or config")
			}
		})
	}
}

func TestUninstallClientOwnershipRepairAndRemovalScopesCannotBeExchanged(t *testing.T) {
	for _, direction := range []string{"repair-as-removal", "removal-as-repair"} {
		t.Run(direction, func(t *testing.T) {
			state, snapshot, files, store, target, _ := makePendingUninstallClientRemoval(t, ClientCodex)
			clock := repairClock(snapshot)
			var session *UninstallClientRemovalSession
			var preview UninstallClientRemovalPreview
			var digest string
			var err error
			if direction == "repair-as-removal" {
				session, preview, digest, err = BeginUninstallClientOwnershipRepair(context.Background(), state, clock, distinctAdditionRandom())
			} else {
				session, preview, digest, err = BeginUninstallClientRemoval(context.Background(), state, clock, distinctAdditionRandom())
			}
			if err != nil {
				t.Fatal(err)
			}
			before, _ := files.Read(target)
			head, _ := store.Load()
			choice := removalChoice(preview, digest, "approve-effects", true)
			if direction == "repair-as-removal" {
				_, err = ApplyApprovedUninstallClients(context.Background(), state, session, choice, clock, distinctAdditionRandom())
			} else {
				_, err = RepairApprovedUninstallClientOwnership(context.Background(), state, session, choice, clock)
			}
			if err == nil {
				t.Fatal("wrong effect scope accepted")
			}
			loaded, _ := state.Load()
			journal, _ := store.Load()
			actual, _ := files.Read(target)
			if !reflect.DeepEqual(loaded, snapshot) || !reflect.DeepEqual(journal, head) || !sameClientFile(actual, before) {
				t.Fatal("wrong scope changed state")
			}
		})
	}
}

func TestUninstallClientOwnershipRepairPreviewCannotRefreshTTL(t *testing.T) {
	state, snapshot, files, store, target, _ := makePendingUninstallClientRemoval(t, ClientCodex)
	now := snapshot.Installation.UpdatedAt.Add(time.Minute)
	before, _ := files.Read(target)
	head, _ := store.Load()
	reader := pairRandomReader(func(data []byte) (int, error) {
		now = now.Add(15 * time.Minute)
		return distinctAdditionRandom().Read(data)
	})
	session, _, _, err := BeginUninstallClientOwnershipRepair(context.Background(), state, func() time.Time { return now }, reader)
	if err == nil || session != nil {
		t.Fatal("slow entropy refreshed repair lifetime")
	}
	actual, _ := files.Read(target)
	journal, _ := store.Load()
	loaded, _ := state.Load()
	if !sameClientFile(actual, before) || !reflect.DeepEqual(journal, head) || !reflect.DeepEqual(loaded, snapshot) {
		t.Fatal("expired preview changed state")
	}
}

func TestUninstallClientOwnershipRepairPrivatePairInterruptionRetainsExternalReceipts(t *testing.T) {
	for _, point := range []string{"pair:intent", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:after", "pair:commit:after"} {
		t.Run(point, func(t *testing.T) {
			state, snapshot, files, store, target, _ := makePendingUninstallClientRemoval(t, ClientClaudeDesktop)
			now := snapshot.Installation.UpdatedAt.Add(time.Minute)
			clock := func() time.Time { return now }
			before, _ := files.Read(target)
			head, _ := store.Load()
			session, preview, digest, err := BeginUninstallClientOwnershipRepair(context.Background(), state, clock, distinctAdditionRandom())
			if err != nil {
				t.Fatal(err)
			}
			session.native.checkpoint = func(stage string) error {
				if stage == "ownership:"+point {
					now = preview.ExpiresAt
				}
				return nil
			}
			result, err := RepairApprovedUninstallClientOwnership(context.Background(), state, session, removalChoice(preview, digest, "approve-effects", true), clock)
			if err == nil || !result.OwnershipPending || len(result.Confirmed) != 0 {
				t.Fatal("unknown private result reported as confirmed", result, err)
			}
			actual, _ := files.Read(target)
			if !sameClientFile(actual, before) {
				t.Fatal("metadata repair wrote external config")
			}
			_ = state.Close()
			recovery, err := OpenPrivatePublicationRecovery(state.platform, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer recovery.Close()
			loaded, err := recovery.ResumePrivatePublication(now)
			if err != nil || loaded.Runtime.Generation != snapshot.Runtime.Generation+1 || len(loaded.Installation.Resources) != 0 {
				t.Fatal("exact private recovery failed", err)
			}
			currentStore, err := NewPrivateFileEffectJournal(recovery)
			if err != nil {
				t.Fatal(err)
			}
			journal, err := currentStore.Load()
			if err != nil || !reflect.DeepEqual(journal, head) {
				t.Fatal("external receipt replayed or changed", err)
			}
		})
	}
}

func TestUninstallClientOwnershipRepairConcurrentChoicesConfirmOnce(t *testing.T) {
	state, snapshot, files, store, target, _ := makePendingUninstallClientRemoval(t, ClientCodex)
	clock := repairClock(snapshot)
	session, preview, digest, err := BeginUninstallClientOwnershipRepair(context.Background(), state, clock, distinctAdditionRandom())
	if err != nil {
		t.Fatal(err)
	}
	copySession := *session
	before, _ := files.Read(target)
	head, _ := store.Load()
	var wait sync.WaitGroup
	outcomes := make(chan error, 2)
	for _, current := range []*UninstallClientRemovalSession{session, &copySession} {
		wait.Add(1)
		go func(current *UninstallClientRemovalSession) {
			defer wait.Done()
			_, err := RepairApprovedUninstallClientOwnership(context.Background(), state, current, removalChoice(preview, digest, "approve-effects", true), clock)
			outcomes <- err
		}(current)
	}
	wait.Wait()
	close(outcomes)
	successes := 0
	for err := range outcomes {
		if err == nil {
			successes++
		}
	}
	actual, _ := files.Read(target)
	journal, err := store.Load()
	if successes != 1 || !sameClientFile(actual, before) || err != nil || !reflect.DeepEqual(journal, head) {
		t.Fatal("repair consumed more than once", successes, err)
	}
	if !bytes.Equal(actual.Data, before.Data) {
		t.Fatal("repair bytes changed")
	}
}

func TestUninstallClientOwnershipRepairAfterExplicitLostReceiptClassificationDoesNotReplay(t *testing.T) {
	state, snapshot, files, store, target, session, choice, now := removalGuardFixture(t)
	clock := func() time.Time { return *now }
	session.native.checkpoint = func(stage string) error {
		if stage == "after-file-publish" {
			return errors.New("lost commit acknowledgement")
		}
		return nil
	}
	result, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, clock, distinctAdditionRandom())
	if err == nil || !result.Pending || !result.OwnershipPending {
		t.Fatal("lost receipt fixture failed", result, err)
	}
	before, _ := files.Read(target)
	head, _ := store.Load()
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		t.Fatal(err)
	}
	classified, decision, err := ReconcileJournalledClientEffect(files, backups, store, head.Journal.Effects[1].ID, *now)
	if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe {
		t.Fatal("exact external classification failed", decision, err)
	}
	repair, preview, digest, err := BeginUninstallClientOwnershipRepair(context.Background(), state, clock, distinctAdditionRandom())
	if err != nil {
		t.Fatal(err)
	}
	repaired, err := RepairApprovedUninstallClientOwnership(context.Background(), state, repair, removalChoice(preview, digest, "approve-effects", true), clock)
	if err != nil || repaired.OwnershipPending || !reflect.DeepEqual(repaired.Confirmed, []Client{ClientCodex}) {
		t.Fatal("classified receipt could not be confirmed", repaired, err)
	}
	after, _ := files.Read(target)
	journal, _ := store.Load()
	loaded, _ := state.Load()
	if !sameClientFile(after, before) || !reflect.DeepEqual(journal, classified) || loaded.Runtime.Generation != snapshot.Runtime.Generation+1 || len(loaded.Installation.Resources) != 0 {
		t.Fatal("classification/repair replayed external effect")
	}
}

func TestUninstallClientRemovalNotAppliedNeedsFreshApprovedSession(t *testing.T) {
	state, _, files, store, target, session, choice, now := removalGuardFixture(t)
	clock := func() time.Time { return *now }
	before, _ := files.Read(target)
	session.native.checkpoint = func(stage string) error {
		if stage == "before-file-publish" {
			return errors.New("before target publication")
		}
		return nil
	}
	result, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, clock, distinctAdditionRandom())
	if err == nil || !result.Pending || len(result.Removed) != 0 {
		t.Fatal("not-applied fixture failed", result, err)
	}
	head, _ := store.Load()
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		t.Fatal(err)
	}
	classified, decision, err := ReconcileJournalledClientEffect(files, backups, store, head.Journal.Effects[1].ID, *now)
	if err != nil || decision.Phase != EffectNotApplied {
		t.Fatal("before proof classification failed", decision, err)
	}
	actual, _ := files.Read(target)
	if !sameClientFile(actual, before) || classified.Journal.Effects[1].Phase != EffectNotApplied {
		t.Fatal("classification wrote config")
	}
	if _, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, clock, removalDistinctRandom()); err == nil {
		t.Fatal("classification revived consumed approval")
	}
	fresh, preview, digest, err := BeginUninstallClientRemoval(context.Background(), state, clock, removalDistinctRandom())
	if err != nil {
		t.Fatal(err)
	}
	removed, err := ApplyApprovedUninstallClients(context.Background(), state, fresh, removalChoice(preview, digest, "approve-effects", true), clock, removalDistinctRandom())
	if err != nil || removed.Pending || removed.OwnershipPending || !reflect.DeepEqual(removed.Removed, []Client{ClientCodex}) {
		t.Fatal("fresh approved removal failed", removed, err)
	}
	journal, _ := store.Load()
	if len(journal.Journal.Effects) != 3 || journal.Journal.Effects[1].Phase != EffectNotApplied || journal.Journal.Effects[2].Phase != EffectCommitted || journal.Journal.Effects[1].ID == journal.Journal.Effects[2].ID {
		t.Fatal("old intent was repurposed")
	}
}
