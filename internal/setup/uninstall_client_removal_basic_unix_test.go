//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func removalClock(snapshot Snapshot) func() time.Time {
	now := snapshot.Installation.UpdatedAt.Add(time.Minute)
	return func() time.Time { return now }
}

func removalChoice(preview UninstallClientRemovalPreview, digest string, action string, approve bool) SetupApplyChoice {
	return SetupApplyChoice{Version: ModelVersion, Action: action, PlanID: preview.PlanID, PreviewSHA256: digest, ApproveEffects: approve}
}

func beginClientRemoval(t *testing.T, state *PrivateState, snapshot Snapshot) (*UninstallClientRemovalSession, UninstallClientRemovalPreview, string, func() time.Time) {
	t.Helper()
	clock := removalClock(snapshot)
	session, preview, digest, err := BeginUninstallClientRemoval(context.Background(), state, clock, distinctAdditionRandom())
	if err != nil {
		t.Fatal("begin client removal", err)
	}
	return session, preview, digest, clock
}

func TestUninstallClientRemovalSuccessPreservesUnrelatedSettings(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode, ClientGeminiCLI, ClientAntigravity} {
		t.Run(string(client), func(t *testing.T) {
			state, snapshot, files, store, target, _ := uninstallReviewFixture(t, client)
			if len(snapshot.Installation.Resources) != 1 || snapshot.Installation.Resources[0].Kind != ResourceClient || snapshot.Installation.Resources[0].Client != client {
				t.Fatalf("expected exactly one client receipt in fixture, got %#v", snapshot.Installation.Resources)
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
			before, err := files.Read(target)
			if err != nil {
				t.Fatal(err)
			}
			withUnrelated := changedUnrelatedClientData(t, client, before.Data)
			writeFixture(t, target.Path, withUnrelated)
			priorJournal, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			session, preview, digest, clock := beginClientRemoval(t, state, snapshot)
			if len(preview.Items) != 1 || preview.Scope != "client-entries-only" {
				t.Fatalf("unexpected preview: %#v", preview)
			}
			result, err := ApplyApprovedUninstallClients(context.Background(), state, session,
				removalChoice(preview, digest, "approve-effects", true), clock, distinctAdditionRandom())
			if err != nil || result.Pending || result.OwnershipPending || !reflect.DeepEqual(result.Removed, []Client{client}) {
				t.Fatalf("client removal failed: result=%#v err=%v", result, err)
			}
			after, err := files.Read(target)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(after.Data, []byte(ManagedServerName)) || !bytes.Contains(after.Data, []byte("DO-NOT-DISPLAY")) {
				t.Fatal("removal did not preserve unrelated settings while removing the managed entry")
			}
			loaded, err := state.Load()
			if err != nil {
				t.Fatal(err)
			}
			expectedRuntime := snapshot.Runtime
			expectedRuntime.Generation++
			if !reflect.DeepEqual(loaded.Runtime, expectedRuntime) {
				t.Fatalf("unexpected runtime after client removal: got %#v want %#v", loaded.Runtime, expectedRuntime)
			}
			remaining := make([]OwnedResource, 0, len(snapshot.Installation.Resources))
			for _, resource := range snapshot.Installation.Resources {
				if resource.Kind != ResourceClient {
					remaining = append(remaining, resource)
				}
			}
			if !reflect.DeepEqual(loaded.Installation.Resources, remaining) {
				t.Fatalf("client removal changed unrelated resource receipts: got %#v want %#v", loaded.Installation.Resources, remaining)
			}
			for path, expected := range retained {
				actual, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(actual, expected) {
					t.Fatalf("private retained key changed at %s: %v", path, err)
				}
			}
			journal, err := store.Load()
			if err != nil || reflect.DeepEqual(journal, priorJournal) {
				t.Fatal("successful removal did not record its effect", err)
			}
		})
	}
}

func TestUninstallClientRemovalCancelAndDeclineLeaveStateUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name    string
		action  string
		approve bool
	}{{"cancel", "cancel", false}, {"decline", "approve-effects", false}} {
		t.Run(tc.name, func(t *testing.T) {
			state, snapshot, files, store, target, _ := uninstallReviewFixture(t, ClientClaudeDesktop)
			before, _ := files.Read(target)
			privateBefore, _ := state.Load()
			journalBefore, _ := store.Load()
			session, preview, digest, clock := beginClientRemoval(t, state, snapshot)
			result, err := ApplyApprovedUninstallClients(context.Background(), state, session,
				removalChoice(preview, digest, tc.action, tc.approve), clock, distinctAdditionRandom())
			if err != nil || !result.Cancelled || len(result.Removed) != 0 {
				t.Fatalf("expected a clean decline: result=%#v err=%v", result, err)
			}
			after, _ := files.Read(target)
			privateAfter, _ := state.Load()
			journalAfter, _ := store.Load()
			if !sameClientFile(before, after) || !reflect.DeepEqual(privateBefore, privateAfter) || !reflect.DeepEqual(journalBefore, journalAfter) {
				t.Fatal("cancel/decline changed config, private state, or journal")
			}
		})
	}
}

func TestUninstallClientRemovalRejectsInvalidCorrelationAndConsumesSession(t *testing.T) {
	for _, field := range []string{"plan", "digest"} {
		t.Run(field, func(t *testing.T) {
			state, snapshot, files, store, target, _ := uninstallReviewFixture(t, ClientCodex)
			fileBefore, _ := files.Read(target)
			privateBefore, _ := state.Load()
			journalBefore, _ := store.Load()
			session, preview, digest, clock := beginClientRemoval(t, state, snapshot)
			choice := removalChoice(preview, digest, "approve-effects", true)
			if field == "plan" {
				choice.PlanID += ".tampered"
			} else {
				choice.PreviewSHA256 = strings.Repeat("0", 64)
			}
			if _, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, clock, distinctAdditionRandom()); err == nil {
				t.Fatal("invalid approval correlation was accepted")
			}
			if _, err := ApplyApprovedUninstallClients(context.Background(), state, session, removalChoice(preview, digest, "approve-effects", true), clock, distinctAdditionRandom()); err == nil {
				t.Fatal("failed attempt did not consume session")
			}
			fileAfter, _ := files.Read(target)
			privateAfter, _ := state.Load()
			journalAfter, _ := store.Load()
			if !sameClientFile(fileBefore, fileAfter) || !reflect.DeepEqual(privateBefore, privateAfter) || !reflect.DeepEqual(journalBefore, journalAfter) {
				t.Fatal("invalid correlation changed config, private state, or journal")
			}
		})
	}
	state, snapshot, _, _, _, _ := uninstallReviewFixture(t, ClientClaudeCode)
	session, preview, digest, clock := beginClientRemoval(t, state, snapshot)
	choice := removalChoice(preview, digest, "cancel", false)
	if _, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, clock, distinctAdditionRandom()); err != nil {
		t.Fatal("first session use", err)
	}
	if _, err := ApplyApprovedUninstallClients(context.Background(), state, session, choice, clock, distinctAdditionRandom()); err == nil {
		t.Fatal("session was reusable")
	}
}

func TestUninstallClientRemovalPreviewCopyAndSessionRedaction(t *testing.T) {
	state, snapshot, _, _, _, _ := uninstallReviewFixture(t, ClientCodex)
	session, preview, _, _ := beginClientRemoval(t, state, snapshot)
	if len(preview.Items) == 0 {
		t.Fatal("fixture has no preview item")
	}
	preview.Items[0].State = "tampered"
	if session.native.preview.Items[0].State == "tampered" {
		t.Fatal("public preview Items aliases session state")
	}
	encoded, err := json.Marshal(session)
	if err != nil || string(encoded) != `"uninstall client session [INTERNAL]"` {
		t.Fatalf("unexpected session JSON: %s (%v)", encoded, err)
	}
	text := fmt.Sprintf("%s %#v", session, session)
	if strings.Contains(text, session.native.preview.PlanID) || strings.Contains(text, session.native.digest) || strings.Contains(text, "DO-NOT-DISPLAY") {
		t.Fatal("session formatting disclosed internal correlation or config data")
	}
}
