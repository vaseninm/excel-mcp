//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func makePendingUninstallClientRemoval(t *testing.T, client Client) (*PrivateState, Snapshot, *LocalClientFiles, *PrivateFileEffectJournal, ClientTarget, FileEffect) {
	t.Helper()
	state, snapshot, files, store, target, _ := uninstallReviewFixture(t, client)
	session, preview, digest, clock := beginClientRemoval(t, state, snapshot)
	session.native.checkpoint = func(point string) error {
		if point == "before-ownership" {
			return errors.New("fixture ownership checkpoint failure")
		}
		return nil
	}
	result, err := ApplyApprovedUninstallClients(context.Background(), state, session,
		removalChoice(preview, digest, "approve-effects", true), clock, distinctAdditionRandom())
	if err == nil || !reflect.DeepEqual(result.Removed, []Client{client}) || result.Pending || !result.OwnershipPending {
		t.Fatalf("fixture did not leave ownership-only work: result=%#v err=%v", result, err)
	}
	actual, err := files.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	_, present, err := discoveryEntry(client, actual.Data)
	if err != nil || present {
		t.Fatalf("managed entry was not removed before ownership checkpoint: present=%t err=%v", present, err)
	}
	loaded, err := state.Load()
	if err != nil || !reflect.DeepEqual(loaded, snapshot) {
		t.Fatalf("failed ownership publication changed private ownership metadata: %v", err)
	}
	journal, err := store.Load()
	if err != nil || len(journal.Journal.Effects) != 2 || journal.Journal.Effects[1].Phase != EffectCommitted {
		t.Fatal("fixture removal receipt unavailable", err)
	}
	return state, snapshot, files, store, target, journal.Journal.Effects[1]
}

func repairClock(snapshot Snapshot) func() time.Time {
	now := snapshot.Installation.UpdatedAt.Add(time.Minute)
	return func() time.Time { return now }
}

func beginClientOwnershipRepair(t *testing.T, state *PrivateState, snapshot Snapshot) (*UninstallClientRemovalSession, UninstallClientRemovalPreview, string, func() time.Time) {
	t.Helper()
	clock := repairClock(snapshot)
	session, preview, digest, err := BeginUninstallClientOwnershipRepair(context.Background(), state, clock, distinctAdditionRandom())
	if err != nil {
		t.Fatal("begin client ownership repair", err)
	}
	if preview.Scope != "client-removal-receipts-only" {
		t.Fatalf("unexpected repair scope %q", preview.Scope)
	}
	return session, preview, digest, clock
}

func TestUninstallClientOwnershipRepairConfirmsPendingRemovalWithoutReplay(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		t.Run(string(client), func(t *testing.T) {
			state, snapshot, files, store, target, receipt := makePendingUninstallClientRemoval(t, client)
			if len(snapshot.Installation.Resources) != 1 || snapshot.Installation.Resources[0] != (OwnedResource{Kind: ResourceClient, Client: client, Stamp: snapshot.Installation.Resources[0].Stamp}) {
				t.Fatalf("expected exactly one client ownership receipt, got %#v", snapshot.Installation.Resources)
			}
			beforeTarget, err := files.Read(target)
			if err != nil {
				t.Fatal(err)
			}
			journalBefore, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			retained := map[string][]byte{}
			for _, folder := range []string{"auth", "recovery"} {
				path := filepath.Join(snapshot.Runtime.StateDir, folder, "retained-key")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				retained[path] = data
			}
			repairSnapshot, err := state.Load()
			if err != nil {
				t.Fatal(err)
			}
			session, preview, digest, clock := beginClientOwnershipRepair(t, state, repairSnapshot)
			result, err := RepairApprovedUninstallClientOwnership(context.Background(), state, session,
				removalChoice(preview, digest, "approve-effects", true), clock)
			if err != nil || result.OwnershipPending || !reflect.DeepEqual(result.Confirmed, []Client{client}) {
				t.Fatalf("ownership repair failed: result=%#v err=%v", result, err)
			}
			afterTarget, err := files.Read(target)
			if err != nil || !sameClientFile(beforeTarget, afterTarget) {
				t.Fatalf("ownership repair changed client config: %v", err)
			}
			journalAfter, err := store.Load()
			if err != nil || !reflect.DeepEqual(journalBefore, journalAfter) {
				t.Fatalf("ownership repair replayed or changed the effect journal: %v", err)
			}
			loaded, err := state.Load()
			if err != nil {
				t.Fatal(err)
			}
			expectedRuntime := repairSnapshot.Runtime
			expectedRuntime.Generation++
			if !reflect.DeepEqual(loaded.Runtime, expectedRuntime) || len(loaded.Installation.Resources) != 0 {
				t.Fatalf("ownership repair did not only advance generation and remove client receipt: runtime=%#v resources=%#v", loaded.Runtime, loaded.Installation.Resources)
			}
			if receipt.Phase != EffectCommitted {
				t.Fatal("fixture removal receipt was not committed")
			}
			for path, expected := range retained {
				actual, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(actual, expected) {
					t.Fatalf("ownership repair changed retained private key at %s: %v", path, err)
				}
			}
		})
	}
}

func TestUninstallClientOwnershipRepairCancelDeclineAndInvalidCorrelationDoNotWrite(t *testing.T) {
	for _, tc := range []struct {
		name    string
		action  string
		approve bool
		invalid string
	}{{name: "cancel", action: "cancel"}, {name: "decline", action: "approve-effects"}, {name: "invalid-plan", action: "approve-effects", approve: true, invalid: "plan"}, {name: "invalid-digest", action: "approve-effects", approve: true, invalid: "digest"}} {
		t.Run(tc.name, func(t *testing.T) {
			state, _, files, store, target, _ := makePendingUninstallClientRemoval(t, ClientClaudeDesktop)
			beforeTarget, _ := files.Read(target)
			privateBefore, _ := state.Load()
			journalBefore, _ := store.Load()
			session, preview, digest, clock := beginClientOwnershipRepair(t, state, privateBefore)
			choice := removalChoice(preview, digest, tc.action, tc.approve)
			switch tc.invalid {
			case "plan":
				choice.PlanID += ".tampered"
			case "digest":
				choice.PreviewSHA256 = strings.Repeat("0", 64)
			}
			result, err := RepairApprovedUninstallClientOwnership(context.Background(), state, session, choice, clock)
			if tc.invalid == "" && err != nil {
				t.Fatal(err)
			}
			if tc.invalid != "" && err == nil {
				t.Fatal("invalid approval correlation was accepted")
			}
			if tc.invalid == "" && (!result.Cancelled || len(result.Confirmed) != 0) {
				t.Fatalf("expected cancellation without confirmation: %#v", result)
			}
			afterTarget, _ := files.Read(target)
			privateAfter, _ := state.Load()
			journalAfter, _ := store.Load()
			if !sameClientFile(beforeTarget, afterTarget) || !reflect.DeepEqual(privateBefore, privateAfter) || !reflect.DeepEqual(journalBefore, journalAfter) {
				t.Fatal("cancel, decline, or invalid correlation changed config, private state, or journal")
			}
		})
	}
}
