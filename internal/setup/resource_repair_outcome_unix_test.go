//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"testing"
	"time"
)

func TestResourceRepairOutcomeExactPreparedProofAllowsFreshOwnershipWithoutReplay(t *testing.T) {
	for _, kind := range []ResourceKind{ResourceManifest, ResourceClient, ResourceService} {
		t.Run(string(kind), func(t *testing.T) {
			ctx := context.Background()
			var state *PrivateState
			var environment DiscoveryEnvironment
			var now *time.Time
			var effectID, target string
			var service *uninstallFilesServiceFixture
			switch kind {
			case ResourceManifest:
				var files *LocalManifestFiles
				environment, _, files, _, now = missingManifestRepairFixture(t)
				session, preview, digest := beginMissingManifest(t, environment)
				session.native.checkpoint = func(point string) error {
					if point == "native-published" {
						return errors.New("fixture stop")
					}
					return nil
				}
				if _, err := session.Apply(ctx, maintenanceChildChoice(preview.PlanID, digest)); err == nil {
					t.Fatal("fixture did not interrupt")
				}
				effectID, target = session.native.effectID, files.Target().Path
				var err error
				state, err = OpenPrivateState(environment.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
			case ResourceClient:
				var clientTarget ClientTarget
				state, _, _, clientTarget, now, _ = missingClientRepairFixture(t, ClientCodex, false)
				session, preview, digest := beginMissingClient(t, state, ClientCodex, now)
				session.native.checkpoint = func(point string) error {
					if point == "after-file-publish" {
						return errors.New("fixture stop")
					}
					return nil
				}
				if _, err := RepairApprovedMissingClient(ctx, state, session, maintenanceChildChoice(preview.PlanID, digest)); err == nil {
					t.Fatal("fixture did not interrupt")
				}
				effectID, target = session.native.effectID, clientTarget.Path
			case ResourceService:
				var files *LocalLaunchAgentFiles
				state, _, files, service, now, _ = missingAgentRepairFixture(t)
				session, preview, digest := beginMissingAgent(t, state, service, now)
				session.native.checkpoint = func(point string) error {
					if point == "native-published" {
						return errors.New("fixture stop")
					}
					return nil
				}
				if _, err := RepairApprovedMissingLaunchAgent(ctx, state, session, maintenanceChildChoice(preview.PlanID, digest)); err == nil {
					t.Fatal("fixture did not interrupt")
				}
				effectID, target = session.native.effectID, files.Agent().Path
			}
			defer state.Close()
			clock := func() time.Time { return *now }
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			session, preview, digest, err := BeginResourceRepairOutcome(ctx, state, effectID, clock, nil)
			if err != nil || preview.Outcome != EffectCommitted || preview.Scope != "resource-repair-outcome-classification-only" {
				t.Fatal("exact prepared outcome not recognized", err)
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			result, err := ClassifyApprovedResourceRepairOutcome(ctx, state, session, maintenanceChildChoice(preview.PlanID, digest))
			if err != nil || result.JournalPending || result.Outcome != EffectCommitted {
				t.Fatal("outcome not persisted", err)
			}
			after := maintenanceFixtureTree(t, state.platform.HomeDir)
			if len(after) != len(prior) {
				t.Fatal("classification created native data")
			}
			for name, node := range prior {
				if name == path.Join(session.native.before.Runtime.StateDir, "setup", journalFile) {
					continue
				}
				actual := after[name]
				if !os.SameFile(node.info, actual.info) || node.info.Mode() != actual.info.Mode() || !bytes.Equal(node.data, actual.data) {
					t.Fatal("classification replayed native effect", path.Base(name))
				}
			}
			if !os.SameFile(prior[target].info, after[target].info) {
				t.Fatal("target inode rewritten")
			}
			switch kind {
			case ResourceManifest:
				if state.Close() != nil {
					t.Fatal("release manifest classifier")
				}
				fresh, public, hash, err := BeginMissingManifestOwnership(ctx, environment)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := fresh.Apply(ctx, maintenanceChildChoice(public.PlanID, hash)); err != nil {
					t.Fatal("manifest ownership continuation", err)
				}
			case ResourceClient:
				fresh, public, hash, err := BeginMissingClientOwnership(ctx, state, ClientCodex, nil, clock, nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := CompleteApprovedMissingClientOwnership(ctx, state, fresh, maintenanceChildChoice(public.PlanID, hash)); err != nil {
					t.Fatal("client ownership continuation", err)
				}
			case ResourceService:
				fresh, public, hash, err := BeginMissingLaunchAgentOwnership(ctx, state, service, clock, nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := CompleteApprovedMissingLaunchAgentOwnership(ctx, state, fresh, maintenanceChildChoice(public.PlanID, hash)); err != nil {
					t.Fatal("plist ownership continuation", err)
				}
			}
		})
	}
}

func TestResourceRepairOutcomeNotAppliedConflictAndCancellationNeverWriteTargets(t *testing.T) {
	for _, issue := range []string{"not-applied", "foreign-identical-bytes", "cancel", "stale", "expiry", "digest"} {
		t.Run(issue, func(t *testing.T) {
			state, _, files, target, now, _ := missingClientRepairFixture(t, ClientCodex, false)
			repair, public, hash := beginMissingClient(t, state, ClientCodex, now)
			stage := "before-file-publish"
			if issue == "foreign-identical-bytes" {
				stage = "after-file-publish"
			}
			repair.native.checkpoint = func(point string) error {
				if point == stage {
					return errors.New("fixture stop")
				}
				return nil
			}
			if _, err := RepairApprovedMissingClient(context.Background(), state, repair, maintenanceChildChoice(public.PlanID, hash)); err == nil {
				t.Fatal("fixture did not stop")
			}
			if issue == "foreign-identical-bytes" {
				file, err := files.Read(target)
				if err != nil || os.Rename(target.Path, target.Path+"-retained-fixture") != nil {
					t.Fatal("fixture substitution", err)
				}
				writeFixture(t, target.Path, file.Data)
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			session, preview, digest, err := BeginResourceRepairOutcome(context.Background(), state, repair.native.effectID, func() time.Time { return *now }, nil)
			want := EffectNotApplied
			if issue == "foreign-identical-bytes" {
				want = EffectConflict
			}
			if err != nil || preview.Outcome != want {
				t.Fatal("incorrect outcome preview", preview.Outcome, err)
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			choice := maintenanceChildChoice(preview.PlanID, digest)
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "expiry":
				*now = preview.ExpiresAt
			case "digest":
				choice.PreviewSHA256 = contentDigest([]byte("untrusted"))
			case "stale":
				writeFixture(t, target.Path, []byte("preserve_concurrent_edit = true\n"))
				prior = maintenanceFixtureTree(t, state.platform.HomeDir)
			}
			result, err := ClassifyApprovedResourceRepairOutcome(context.Background(), state, session, choice)
			if issue == "cancel" || issue == "stale" || issue == "expiry" || issue == "digest" {
				if issue == "cancel" {
					if err != nil || !result.Cancelled {
						t.Fatal("not cancelled", err)
					}
				} else if err == nil {
					t.Fatal("stale classification accepted")
				}
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			} else {
				if err != nil || result.Outcome != want || result.JournalPending {
					t.Fatal("classification failed", err)
				}
				after := maintenanceFixtureTree(t, state.platform.HomeDir)
				if !os.SameFile(prior[target.Path].info, after[target.Path].info) || !bytes.Equal(prior[target.Path].data, after[target.Path].data) {
					t.Fatal("classification wrote target")
				}
				if fresh, _, _, err := BeginMissingClientOwnership(context.Background(), state, ClientCodex, nil, func() time.Time { return *now }, nil); err == nil || fresh != nil {
					t.Fatal("noncommitted outcome granted ownership")
				}
				if issue == "not-applied" {
					fresh, public, hash := beginMissingClient(t, state, ClientCodex, now)
					if _, err := RepairApprovedMissingClient(context.Background(), state, fresh, maintenanceChildChoice(public.PlanID, hash)); err != nil {
						t.Fatal("fresh explicit repair refused after not-applied", err)
					}
				}
			}
			if _, err := ClassifyApprovedResourceRepairOutcome(context.Background(), state, session, choice); err == nil {
				t.Fatal("classification capability replayed")
			}
		})
	}
}
