//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"testing"
	"time"
)

func TestMissingClientFreshOwnershipUsesExactReceiptWithoutFileOrBackupReplay(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		for _, issue := range []string{"approve", "cancel", "edited", "uncommitted"} {
			t.Run(fmt.Sprintf("%s/%s", client, issue), func(t *testing.T) {
				state, before, files, target, now, _ := missingClientRepairFixture(t, client, false)
				session, preview, digest := beginMissingClient(t, state, client, now)
				stage := "ownership:before-publication"
				if issue == "uncommitted" {
					stage = "before-journal-commit"
				}
				session.native.checkpoint = func(point string) error {
					if point == stage {
						return errors.New("fixture stop")
					}
					return nil
				}
				_, err := RepairApprovedMissingClient(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
				if err == nil {
					t.Fatal("fixture publication did not stop")
				}
				platform := state.platform
				if state.Close() != nil {
					t.Fatal("release fixture")
				}
				state, err = OpenPrivateState(platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Close()
				if issue == "edited" {
					writeFixture(t, target.Path, []byte("preserve manual edit"))
				}
				prior := maintenanceFixtureTree(t, platform.HomeDir)
				fresh, public, hash, err := BeginMissingClientOwnership(context.Background(), state, client, nil, func() time.Time { return *now }, nil)
				if issue == "edited" || issue == "uncommitted" {
					if err == nil || fresh != nil {
						t.Fatal("unproven native file adopted")
					}
					assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
					return
				}
				if err != nil || public.Scope != "committed-repaired-client-ownership-only" {
					t.Fatal("fresh ownership preview", err)
				}
				assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
				choice := maintenanceChildChoice(public.PlanID, hash)
				if issue == "cancel" {
					choice.Action, choice.ApproveEffects = "cancel", false
				}
				result, err := CompleteApprovedMissingClientOwnership(context.Background(), state, fresh, choice)
				if err != nil {
					t.Fatal("fresh ownership continuation", err)
				}
				if issue == "cancel" {
					if !result.Cancelled {
						t.Fatal("not cancelled")
					}
					assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
					return
				}
				if !result.FileCommitted || result.FilePending || result.OwnershipPending || result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 {
					t.Fatal("ownership result untruthful")
				}
				actual, err := files.Read(target)
				if err != nil || result.Snapshot.Installation.Resources[0].Stamp != (ResourceStamp{Path: target.Path, Identity: actual.Stamp.Identity, SHA256: actual.Stamp.SHA256}) {
					t.Fatal("ownership differs", err)
				}
				after := maintenanceFixtureTree(t, platform.HomeDir)
				if len(after) != len(prior) {
					t.Fatal("metadata repair created a native file or another backup")
				}
				for name, node := range prior {
					if name == path.Join(before.Runtime.StateDir, runtimeFile) || name == path.Join(before.Runtime.StateDir, installationFile) || name == path.Join(before.Runtime.StateDir, initialPublicationFile) {
						continue
					}
					current := after[name]
					if !os.SameFile(node.info, current.info) || node.info.Mode() != current.info.Mode() || !bytes.Equal(node.data, current.data) {
						t.Fatal("metadata repair replayed or changed native resource", path.Base(name))
					}
				}
				if _, err := CompleteApprovedMissingClientOwnership(context.Background(), state, fresh, choice); err == nil {
					t.Fatal("ownership capability replayed")
				}
			})
		}
	}
}

func TestMissingClientRepairPrivatePairRechecksCommittedBackupNativeIdentity(t *testing.T) {
	for _, filename := range []string{"record.json", "before.conf"} {
		t.Run(filename, func(t *testing.T) {
			state, _, _, _, now, _ := missingClientRepairFixture(t, ClientCodex, false)
			session, preview, digest := beginMissingClient(t, state, ClientCodex, now)
			mutated := false
			session.native.checkpoint = func(point string) error {
				if point == "ownership:before-publication" && !mutated {
					backup := session.native.committedBackup
					if backup == nil {
						t.Fatal("committed backup proof not retained")
					}
					name := path.Join(path.Dir(backup.record.Target.Path), filename)
					raw, err := os.ReadFile(name)
					if err != nil || os.Rename(name, path.Join(state.platform.HomeDir, "retained-pair-backup-fixture")) != nil {
						t.Fatal("fixture backup substitution", err)
					}
					writeFixture(t, name, raw)
					mutated = true
				}
				return nil
			}
			result, err := RepairApprovedMissingClient(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest))
			if err == nil || !mutated || !result.FileCommitted || !result.OwnershipPending {
				t.Fatal("identical substituted backup accepted", err)
			}
			current, err := state.Load()
			if err != nil || current.Runtime.Generation != session.native.before.Runtime.Generation {
				t.Fatal("private ownership published after substitution", err)
			}
		})
	}
}
