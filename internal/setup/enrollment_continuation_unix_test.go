//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestEnrollmentContinuationActualExitUsesExactPreparedPublicationThenEarlyManifest(t *testing.T) {
	for _, point := range []string{"intent-after", "prepared-after"} {
		t.Run(point, func(t *testing.T) {
			env, before, boundary, _ := earlyManifestFixture(t, true)
			raw, _ := json.Marshal(env.Platform)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRecordedEnrollmentActualExitHelper$")
			cmd.Env = append(os.Environ(), "EXCEL_MCP_ENROLLMENT_CLASSIFY_HELPER=1", "EXCEL_MCP_ENROLLMENT_CLASSIFY_PLATFORM="+string(raw), "EXCEL_MCP_ENROLLMENT_CLASSIFY_EXIT_POINT="+point, "GORACE=atexit_sleep_ms=0")
			output, err := cmd.CombinedOutput()
			cancel()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 93 {
				t.Fatalf("exact publication exit: %v %s", err, output)
			}
			root := path.Join(before.Runtime.StateDir, "auth/bootstrap")
			originalRaw, err := os.ReadFile(path.Join(root, enrollmentPublicationFile))
			if err != nil {
				t.Fatal(err)
			}
			var original EnrollmentPublication
			if json.Unmarshal(originalRaw, &original) != nil {
				t.Fatal("fixture receipt")
			}
			prior := maintenanceFixtureTree(t, env.Platform.HomeDir)
			request := SetupMaintenanceRequest{Version: ModelVersion, RepairSequence: &SetupResourceRepairSequence{Steps: []SetupResourceRepairRequest{{Operation: "continue-enrollment"}, {Operation: "continue-early-manifest"}}}}
			session, preview, err := beginSetupMaintenance(context.Background(), env, request, "repair", maintenanceBoundary{resource: boundary})
			if err != nil {
				t.Fatal("exact continuation preview", err)
			}
			assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
			next, err := session.ApplyResource(context.Background(), resourceEffectChoice(preview))
			if err != nil || next.ResourcePreview == nil || next.ResourcePreview.Operation != "continue-early-manifest" || len(next.ResourceSequence.Outcomes) != 1 || next.ResourceSequence.Outcomes[0].Outcome != EffectCommitted {
				t.Fatal("exact authority continuation", err)
			}
			data, err := os.ReadFile(path.Join(root, enrollmentFile))
			if err != nil {
				t.Fatal(err)
			}
			want, _ := json.Marshal(original.Document)
			if string(data) != string(want) {
				t.Fatal("continuation changed recorded authority")
			}
			if original.Prepared != nil {
				directory, err := (LocalStateBackend{}).OpenPrivateDirectory(root, env.Platform.UserID, false)
				if err != nil {
					t.Fatal(err)
				}
				proof, err := directory.(CheckpointStateDirectory).ReadProof(enrollmentFile)
				directory.Close()
				if err != nil || proof != original.Prepared.Proof {
					t.Fatal("prepared inode was recreated rather than promoted", err)
				}
			}
			final, err := session.ApplyResource(context.Background(), resourceEffectChoice(next))
			session.Close()
			if err != nil || final.Complete || !final.ResourceSequence.SequenceComplete || len(final.ResourceSequence.Outcomes) != 2 || !final.ResourceOutcome.FileCommitted || !final.ResourceOutcome.InvitationIssued {
				t.Fatal("early public continuation sequence", err)
			}
			if boundary.launchd.(*firstStartLaunchdFixture).bootstraps != 1 {
				t.Fatal("service replayed")
			}
		})
	}
}

func TestEnrollmentContinuationExistingAuthorityPreservesHealthyCredentialAndExactDocument(t *testing.T) {
	env, before, boundary, _ := earlyManifestFixture(t, true)
	store := PrivateEnrollmentStore{Platform: env.Platform, Expected: before.Runtime}
	registry, err := NewEnrollmentRegistry(store, before.Runtime, env.Clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	invite, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := ParseAddinCredential(AddinCredentialPrefix + strings.Repeat("c", 43))
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Redeem(context.Background(), invite, credential); err != nil {
		t.Fatal(err)
	}
	fault := &enrollmentFaultBackend{stage: "intent-after"}
	broken := store
	broken.Backend = fault
	faulted, err := NewEnrollmentRegistry(broken, before.Runtime, env.Clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if issued, err := faulted.Issue(context.Background(), MaxInvitationLifetime); err == nil || issued.Reveal() != "" || !fault.fired {
		t.Fatal("fixture update did not withhold authority", err)
	}
	root := path.Join(before.Runtime.StateDir, "auth/bootstrap")
	raw, err := os.ReadFile(path.Join(root, enrollmentPublicationFile))
	if err != nil {
		t.Fatal(err)
	}
	var original EnrollmentPublication
	if json.Unmarshal(raw, &original) != nil || original.Before == nil || original.Prepared != nil {
		t.Fatal("fixture exact prior-authority receipt")
	}
	protected := maintenanceFixtureTree(t, env.Platform.HomeDir)
	child, preview, sha, err := beginRecordedEnrollmentContinuation(context.Background(), env)
	if err != nil {
		t.Fatal("existing authority preview", err)
	}
	assertMaintenanceFixtureTree(t, env.Platform.HomeDir, protected)
	_, outcome, err := child.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, sha))
	child.Close()
	if err != nil || outcome.Outcome != EffectCommitted || outcome.EffectPending {
		t.Fatal("existing exact authority continuation", err)
	}
	after, err := store.Load(context.Background())
	if err != nil || !reflect.DeepEqual(after.Document, original.Document) {
		t.Fatal("recorded document changed", err)
	}
	if status, err := registry.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
		t.Fatal("healthy identity changed", status, err)
	}
	manifest, mp, msha, err := beginEarlyManifestContinuation(context.Background(), env, boundary)
	if err != nil {
		t.Fatal(err)
	}
	result, err := manifest.Apply(context.Background(), maintenanceChildChoice(mp.PlanID, msha))
	manifest.Close()
	if err != nil || !result.FileCommitted || result.OwnershipPending {
		t.Fatal("fresh manifest after exact update", err)
	}
	fresh, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: env.Platform, Expected: result.Snapshot.Runtime}, result.Snapshot.Runtime, env.Clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	if status, err := fresh.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
		t.Fatal("manifest revoked healthy identity", status, err)
	}
	if result.Snapshot.Runtime.TLS != before.Runtime.TLS || result.Snapshot.Runtime.Origin != before.Runtime.Origin || boundary.launchd.(*firstStartLaunchdFixture).bootstraps != 1 {
		t.Fatal("continuation changed TLS/endpoint or replayed service")
	}
}

func TestEnrollmentContinuationRefusesLostOrUnknownStagingAndStaleApproval(t *testing.T) {
	for _, mode := range []string{"cancel", "expired", "receipt-inode", "unknown-staging", "target-inserted", "lost-staging"} {
		t.Run(mode, func(t *testing.T) {
			point := "intent-after"
			if mode == "lost-staging" {
				point = "prepared-after"
			}
			env := pendingEnrollmentOutcomeFixture(t, point)
			if mode == "lost-staging" {
				prior := maintenanceFixtureTree(t, env.Platform.HomeDir)
				if child, _, _, err := beginRecordedEnrollmentContinuation(context.Background(), env); err == nil || child != nil {
					t.Fatal("missing recorded staging was recreated")
				}
				assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
				return
			}
			now := env.Clock()
			env.Clock = func() time.Time { return now }
			child, p, sha, err := beginRecordedEnrollmentContinuation(context.Background(), env)
			if err != nil {
				t.Fatal(err)
			}
			defer child.Close()
			choice := maintenanceChildChoice(p.PlanID, sha)
			root := path.Join(env.Platform.ConfigDir, "excel-live-mcp/auth/bootstrap")
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "expired":
				now = p.ExpiresAt
			case "receipt-inode":
				repairReplaceFixture(t, path.Join(root, enrollmentPublicationFile))
			case "unknown-staging":
				writeFixture(t, path.Join(root, ".setup-publish-00000000000000000000000000000000"), []byte("unrelated staged bytes"))
			case "target-inserted":
				writeFixture(t, path.Join(root, enrollmentFile), []byte("foreign authority"))
			}
			prior := maintenanceFixtureTree(t, env.Platform.HomeDir)
			cancelled, _, err := child.Apply(context.Background(), choice)
			if mode == "cancel" {
				if err != nil || !cancelled {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("unsafe continuation accepted")
			}
			assertMaintenanceFixtureTree(t, env.Platform.HomeDir, prior)
		})
	}
}

func TestEnrollmentContinuationNativePreparedPromotionPreservesExactFiles(t *testing.T) {
	for _, existing := range []bool{false, true} {
		for _, conflict := range []bool{false, true} {
			name := "absent"
			if existing {
				name = "existing"
			}
			if conflict {
				name += "-changed-at-checkpoint"
			}
			t.Run(name, func(t *testing.T) {
				platform := statePlatform(t)
				root := platform.HomeDir
				directory, err := (LocalStateBackend{}).OpenPrivateDirectory(root, platform.UserID, false)
				if err != nil {
					t.Fatal(err)
				}
				defer directory.Close()
				if err := directory.Lock(true); err != nil {
					t.Fatal(err)
				}
				native := directory.(*localStateDirectory)
				if existing {
					writeFixture(t, path.Join(root, enrollmentFile), []byte("exact prior authority"))
				}
				before, err := native.ReadProof(enrollmentFile)
				if err != nil {
					t.Fatal(err)
				}
				stagedName := ".setup-publish-00000000000000000000000000000000"
				writeFixture(t, path.Join(root, stagedName), []byte("recorded desired document"))
				proof, err := native.ReadProof(stagedName)
				if err != nil {
					t.Fatal(err)
				}
				var foreign FileProof
				err = native.publishPreparedEnrollment(StatePreparedFile{Name: stagedName, Proof: proof}, before, func() error {
					if conflict {
						writeFixture(t, path.Join(root, enrollmentFile), []byte("preserve foreign authority"))
						var err error
						foreign, err = native.ReadProof(enrollmentFile)
						return err
					}
					return nil
				})
				actual, aerr := native.ReadProof(enrollmentFile)
				staged, serr := native.ReadProof(stagedName)
				if conflict {
					if err == nil || aerr != nil || serr != nil || actual != foreign || staged != proof {
						t.Fatal("checkpoint conflict replaced target or staging", err)
					}
				} else if err != nil || aerr != nil || serr != nil || actual != proof || staged.Exists {
					t.Fatal("promotion did not preserve exact recorded inode", err)
				}
			})
		}
	}
}
