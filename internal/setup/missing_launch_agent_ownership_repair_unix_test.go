//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

func TestMissingLaunchAgentFreshOwnershipRepairUsesReceiptWithoutNativeReplay(t *testing.T) {
	for _, issue := range []string{"approve", "cancel", "changed-after", "uncommitted-native"} {
		t.Run(issue, func(t *testing.T) {
			state, before, files, service, now, _ := missingAgentRepairFixture(t)
			session, preview, digest := beginMissingAgent(t, state, service, now)
			point := "file-committed"
			if issue == "uncommitted-native" {
				point = "native-published"
			}
			session.native.checkpoint = func(stage string) error {
				if stage == point {
					return ErrStateDurability
				}
				return nil
			}
			result, err := RepairApprovedMissingLaunchAgent(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
			if err == nil || result.FileCommitted != (issue != "uncommitted-native") {
				t.Fatal("fixture did not retain exact receipt", err)
			}
			platform := state.platform
			if state.Close() != nil {
				t.Fatal("release interrupted fixture")
			}
			state, err = OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			if issue == "changed-after" {
				writeFixture(t, files.Agent().Path, []byte("preserve a concurrent edit"))
			}
			prior := maintenanceFixtureTree(t, platform.HomeDir)
			ownership, public, hash, err := BeginMissingLaunchAgentOwnership(context.Background(), state, service, func() time.Time { return *now }, nil)
			if issue == "changed-after" || issue == "uncommitted-native" {
				if err == nil || ownership != nil {
					t.Fatal("absence/digest without committed exact proof accepted")
				}
				assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
				return
			}
			if err != nil || public.Scope != "committed-repaired-plist-ownership-only" {
				t.Fatal("fresh metadata scope", err)
			}
			defer ownership.Close()
			assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
			choice := maintenanceChildChoice(public.PlanID, hash)
			if issue == "cancel" {
				choice.Action, choice.ApproveEffects = "cancel", false
			}
			result, err = CompleteApprovedMissingLaunchAgentOwnership(context.Background(), state, ownership, choice)
			if err != nil || result.Cancelled != (issue == "cancel") || issue == "approve" && (!result.FileCommitted || result.OwnershipPending) {
				t.Fatal("fresh ownership", err)
			}
			if issue == "cancel" {
				assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
				return
			}
			current, _ := files.Read(files.Agent())
			info, _ := os.Lstat(files.Agent().Path)
			if !os.SameFile(prior[files.Agent().Path].info, info) || ownedAgentFile(result.Snapshot, files.Agent(), current) != nil || result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 {
				t.Fatal("metadata continuation replayed the native file write")
			}
			store, _ := NewPrivateFileEffectJournal(state)
			journal, _ := store.Load()
			if prior[path.Join(before.Runtime.StateDir, "setup", journalFile)].info == nil || len(journal.Journal.Services) != 2 || !reflect.DeepEqual(journal, session.native.journal) {
				t.Fatal("ownership-only phase wrote another external receipt")
			}
			if _, err := CompleteApprovedMissingLaunchAgentOwnership(context.Background(), state, ownership, choice); err == nil {
				t.Fatal("fresh ownership capability reused")
			}
		})
	}
}

func TestResourceRepairSourceMustMatchNativePairAndCannotBeDropped(t *testing.T) {
	state, _, _, service, now, _ := missingAgentRepairFixture(t)
	session, _, _ := beginMissingAgent(t, state, service, now)
	defer session.Close()
	store, _ := NewPrivateFileEffectJournal(state)
	prior, _ := store.Load()
	effect := session.native.intent(*now)
	source := *effect.Repair
	source.Before.RuntimeProof.Identity = "foreign:identical-runtime-bytes"
	effect.Repair = &source
	if effect.Validate() != nil {
		t.Fatal("fixture should pass structural validation to test native binding")
	}
	next := prior.Journal
	next.Generation = session.native.before.Runtime.Generation
	next.Sequence++
	next.UpdatedAt = *now
	next.Services = append(append([]ServiceEffect(nil), next.Services...), effect)
	if _, err := store.Publish(&prior, next); !errors.Is(err, ErrResourceReceipt) {
		t.Fatal("structural proof adopted a foreign native pair", err)
	}
	actual, _ := store.Load()
	if !reflect.DeepEqual(actual, prior) {
		t.Fatal("rejected source mutated the journal")
	}
	effect = session.native.intent(*now)
	next.Services[len(next.Services)-1] = effect
	raw, _ := json.Marshal(next)
	if _, err := ReadFileEffectJournal(bytes.NewReader(raw)); err != nil {
		t.Fatal("strict repair source codec", err)
	}
	for _, mutate := range []func(*ServiceEffect){
		func(e *ServiceEffect) { e.Repair = nil },
		func(e *ServiceEffect) {
			s := *e.Repair
			s.Before.RuntimeProof.Identity = "foreign:proof"
			e.Repair = &s
		},
	} {
		changed := effect
		mutate(&changed)
		if validServiceAdvance(effect, changed) {
			t.Fatal("repair source dropped or changed during a native checkpoint")
		}
	}
}
