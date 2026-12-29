//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

func recordedOwnershipFixture(t *testing.T, role string) (*PrivateState, Snapshot, string, *time.Time) {
	t.Helper()
	state, before, id, now := recordedFileOutcomeFixture(t, role, true)
	clock := func() time.Time { return *now }
	session, preview, digest, err := BeginRecordedFileOutcome(context.Background(), state, id, clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ClassifyApprovedResourceRepairOutcome(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest)); err != nil {
		t.Fatal(err)
	}
	_, ledgerErr := readManifestEnrollment(state)
	if role == "service" {
		for _, folder := range []string{"auth", "recovery"} {
			if os.Mkdir(path.Join(before.Runtime.StateDir, folder), 0o700) != nil {
				t.Fatal("prepare fixture keys")
			}
			writeFixture(t, path.Join(before.Runtime.StateDir, folder, "retained-key"), []byte("opaque fixture authority; never regenerated"))
		}
	}
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("release recorded ownership fixture")
	}
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: before.Runtime}, before.Runtime, clock, nil)
	if err != nil {
		t.Fatal("existing bootstrap fixture", err)
	}
	if ledgerErr != nil {
		if err := registry.Initialize(context.Background()); err != nil {
			t.Fatal("initialize only missing fixture bootstrap", err)
		}
	}
	// The ownership scope does not claim that a retained manifest's temporary
	// invitation is still usable; only its exact committed publication is proven.
	if _, err := registry.Issue(context.Background(), MaxInvitationLifetime); err != nil {
		t.Fatal(err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	return state, before, id, now
}

func TestRecordedFileOwnershipFinishesOriginalMetadataWithoutExternalReplay(t *testing.T) {
	for _, role := range []string{string(ClientCodex), string(ClientClaudeDesktop), string(ClientClaudeCode), "manifest", "service"} {
		for _, cancel := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/cancel=%t", role, cancel), func(t *testing.T) {
				state, before, id, now := recordedOwnershipFixture(t, role)
				prior := maintenanceFixtureTree(t, state.platform.HomeDir)
				clock := func() time.Time { return *now }
				session, preview, digest, err := BeginRecordedFileOwnership(context.Background(), state, id, nil, clock, nil)
				if err != nil || preview.Scope != "committed-recorded-file-ownership-only" {
					t.Fatal("ownership preview", err)
				}
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
				preview.Path, preview.ExpiresAt, preview.Kind = "/foreign/config.toml", preview.ExpiresAt.Add(time.Hour), ResourceTrust
				choice := maintenanceChildChoice(preview.PlanID, digest)
				if cancel {
					choice.Action, choice.ApproveEffects = "cancel", false
				}
				result, err := CompleteApprovedRecordedFileOwnership(context.Background(), state, session, choice)
				if err != nil {
					t.Fatal("ownership completion", err)
				}
				if cancel {
					if !result.Cancelled {
						t.Fatal("cancel failed")
					}
					assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
				} else {
					if !result.FileCommitted || result.OwnershipPending || result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 ||
						result.Snapshot.Runtime.Origin != before.Runtime.Origin || result.Snapshot.Runtime.TLS != before.Runtime.TLS || len(result.Snapshot.Installation.Resources) != 1 {
						t.Fatal("ownership result differs", result.FileCommitted, result.OwnershipPending)
					}
					after := maintenanceFixtureTree(t, state.platform.HomeDir)
					if len(after) != len(prior) {
						t.Fatal("metadata scope added/deleted external/private files")
					}
					for name, node := range prior {
						if name == path.Join(before.Runtime.StateDir, runtimeFile) || name == path.Join(before.Runtime.StateDir, installationFile) || name == path.Join(before.Runtime.StateDir, initialPublicationFile) {
							continue
						}
						actual := after[name]
						if !os.SameFile(node.info, actual.info) || node.info.Mode() != actual.info.Mode() || !bytes.Equal(node.data, actual.data) {
							t.Fatal("ownership replayed a file/backup/invitation/key effect", path.Base(name))
						}
					}
					// A fresh no-op verifies exact ownership but does not publish again.
					fresh, public, hash, err := BeginRecordedFileOwnership(context.Background(), state, id, nil, clock, nil)
					if err != nil {
						t.Fatal("fresh ownership verification", err)
					}
					prior = maintenanceFixtureTree(t, state.platform.HomeDir)
					if result, err := CompleteApprovedRecordedFileOwnership(context.Background(), state, fresh, maintenanceChildChoice(public.PlanID, hash)); err != nil || result.OwnershipPending {
						t.Fatal("ownership no-op", err)
					}
					assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
				}
				if _, err := CompleteApprovedRecordedFileOwnership(context.Background(), state, session, choice); err == nil {
					t.Fatal("ownership consent replayed")
				}
			})
		}
	}
}

func TestRecordedFileOwnershipRefusesMissingBootstrapUncommittedOrRemovalReceipts(t *testing.T) {
	for _, role := range []string{string(ClientCodex), "manifest", "service"} {
		t.Run("uncommitted/"+role, func(t *testing.T) {
			state, _, id, now := recordedFileOutcomeFixture(t, role, true)
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			if session, _, _, err := BeginRecordedFileOwnership(context.Background(), state, id, nil, func() time.Time { return *now }, nil); err == nil || session != nil {
				t.Fatal("uncommitted effect adopted")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
	state, _, id, now := recordedFileOutcomeFixture(t, string(ClientCodex), true)
	session, preview, digest, err := BeginRecordedFileOutcome(context.Background(), state, id, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ClassifyApprovedResourceRepairOutcome(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest)); err != nil {
		t.Fatal(err)
	}
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	if _, _, _, err := BeginRecordedFileOwnership(context.Background(), state, id, nil, func() time.Time { return *now }, nil); err == nil {
		t.Fatal("missing bootstrap initialized/adopted")
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)

	removal, before, _, store, _, receipt := makePendingUninstallClientRemoval(t, ClientClaudeCode)
	clock := repairClock(before)
	prior = maintenanceFixtureTree(t, removal.platform.HomeDir)
	if _, _, _, err := BeginRecordedFileOwnership(context.Background(), removal, receipt.ID, nil, clock, nil); err == nil {
		t.Fatal("removal became installation ownership")
	}
	if journal, err := store.Load(); err != nil || journal.Journal.Effects[1].Phase != EffectCommitted {
		t.Fatal("removal proof changed", err)
	}
	assertMaintenanceFixtureTree(t, removal.platform.HomeDir, prior)
}

func TestRecordedFileOwnershipRechecksEvidenceDuringPrivatePublication(t *testing.T) {
	for _, issue := range []string{"expired", "cancelled", "target", "backup-record", "backup-before", "pair-checkpoint"} {
		t.Run(issue, func(t *testing.T) {
			state, before, id, now := recordedOwnershipFixture(t, string(ClientClaudeDesktop))
			session, preview, digest, err := BeginRecordedFileOwnership(context.Background(), state, id, nil, func() time.Time { return *now }, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			mutated := false
			session.native.checkpoint = func(point string) error {
				if point != "before-publication" || mutated {
					return nil
				}
				mutated = true
				switch issue {
				case "expired":
					*now = preview.ExpiresAt
				case "cancelled":
					cancel()
				case "pair-checkpoint":
					return errors.New("DO-NOT-ECHO fixture secret")
				default:
					name := preview.Path
					if issue == "backup-record" {
						name = session.native.backup.record.Target.Path
					}
					if issue == "backup-before" {
						name = session.native.backup.data.Target.Path
					}
					raw, err := os.ReadFile(name)
					if err != nil || os.Rename(name, path.Join(state.platform.HomeDir, "retained-native-fixture")) != nil {
						t.Fatal("retain native proof fixture", err)
					}
					writeFixture(t, name, raw)
				}
				return nil
			}
			result, err := CompleteApprovedRecordedFileOwnership(ctx, state, session, maintenanceChildChoice(preview.PlanID, digest))
			if err == nil || !result.FileCommitted || !result.OwnershipPending || !mutated {
				t.Fatal("changed private publication evidence accepted", err)
			}
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, before) {
				t.Fatal("failed guarded publication changed ownership", err)
			}
		})
	}
}
