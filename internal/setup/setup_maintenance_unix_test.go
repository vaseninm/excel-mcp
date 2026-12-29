//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type maintenanceStoppedService struct{ *uninstallFilesServiceFixture }

func (maintenanceStoppedService) Bootout(context.Context, LaunchAgentStatus) error {
	return ErrServiceConflict // An unloaded job must never be stopped again.
}
func (maintenanceStoppedService) Bootstrap(context.Context, LaunchAgent) error {
	return ErrServiceConflict
}

func maintenanceFixture(t *testing.T) (DiscoveryEnvironment, Snapshot, maintenanceBoundary, *time.Time) {
	t.Helper()
	state, before, observer, now := uninstallBothOwnedFilesFixture(t)
	platform := state.platform
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return *now }}}
	boundary := maintenanceBoundary{service: func(Platform, Snapshot) (LaunchdStopAdapter, error) {
		return maintenanceStoppedService{observer}, nil
	}}
	return env, before, boundary, now
}

type maintenanceFixtureNode struct {
	info os.FileInfo
	data []byte
}

// The fixture home is temporary. Retain directory membership and native inode
// identities as well as contents, so an otherwise byte-identical replacement
// or a newly created auth/recovery/receipt file cannot pass a read-only check.
func maintenanceFixtureTree(t *testing.T, root string) map[string]maintenanceFixtureNode {
	t.Helper()
	nodes := map[string]maintenanceFixtureNode{}
	err := filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		node := maintenanceFixtureNode{info: info}
		if info.Mode().IsRegular() {
			node.data, err = os.ReadFile(name)
			if err != nil {
				return err
			}
		} else if !info.IsDir() {
			t.Fatal("unexpected non-regular fixture resource")
		}
		nodes[name] = node
		return nil
	})
	if err != nil {
		t.Fatal("fixture inventory", err)
	}
	return nodes
}

func assertMaintenanceFixtureTree(t *testing.T, root string, before map[string]maintenanceFixtureNode) {
	t.Helper()
	after := maintenanceFixtureTree(t, root)
	if len(before) != len(after) {
		t.Fatal("read-only maintenance changed fixture directory membership")
	}
	for name, node := range before {
		actual, exists := after[name]
		if !exists || !os.SameFile(node.info, actual.info) || node.info.Mode() != actual.info.Mode() || !bytes.Equal(node.data, actual.data) ||
			node.info.Mode().IsRegular() && !node.info.ModTime().Equal(actual.info.ModTime()) {
			t.Fatal("read-only maintenance changed a fixture inode, mode or contents", filepath.Base(name))
		}
	}
}

func TestSetupMaintenancePreviewAndCloseAreReadOnly(t *testing.T) {
	for _, action := range []string{"repair", "uninstall"} {
		t.Run(action, func(t *testing.T) {
			env, _, boundary, _ := maintenanceFixture(t)
			before := maintenanceFixtureTree(t, env.Platform.HomeDir)
			serviceCalls := 0
			service := boundary.service
			boundary.service = func(platform Platform, snapshot Snapshot) (LaunchdStopAdapter, error) {
				serviceCalls++
				return service(platform, snapshot)
			}
			session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, action, boundary)
			if err != nil || preview.Complete || preview.Preview == nil || len(preview.Preview.Items) != 2 || serviceCalls != 0 {
				t.Fatal("maintenance preview executed or concealed effects", err)
			}
			assertMaintenanceFixtureTree(t, env.Platform.HomeDir, before)
			assertMaintenanceResponseWire(t, preview)
			if session.Close() != nil {
				t.Fatal("preview close")
			}
			result, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256), nil)
			assertMaintenanceResponseWire(t, result)
			if err == nil || result.Complete || serviceCalls != 0 {
				t.Fatal("closed preview acquired execution authority")
			}
			assertMaintenanceFixtureTree(t, env.Platform.HomeDir, before)
		})
	}
}

func TestSetupMaintenanceInvalidRequestNeverAcquiresNativeEffects(t *testing.T) {
	env, _, boundary, _ := maintenanceFixture(t)
	before := maintenanceFixtureTree(t, env.Platform.HomeDir)
	serviceCalls := 0
	service := boundary.service
	boundary.service = func(platform Platform, snapshot Snapshot) (LaunchdStopAdapter, error) {
		serviceCalls++
		return service(platform, snapshot)
	}
	for _, issue := range []string{"nil-context", "cancelled-context", "linux", "windows", "unknown-action", "aliased-action", "version", "unknown-policy", "erase-through-repair", "invalid-clock"} {
		t.Run(issue, func(t *testing.T) {
			candidate := env
			request := SetupMaintenanceRequest{Version: ModelVersion}
			action := "repair"
			ctx := context.Background()
			switch issue {
			case "nil-context":
				ctx = nil
			case "cancelled-context":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "linux", "windows":
				candidate.Platform.OS = issue
			case "unknown-action":
				action = "erase"
			case "aliased-action":
				action = "Repair"
			case "version":
				request.Version = ModelVersion + 1
			case "unknown-policy":
				request.RecoveryPolicy = "erase-everything"
			case "erase-through-repair":
				request.RecoveryPolicy = "request-erase"
			case "invalid-clock":
				candidate.Clock = func() time.Time { return time.Time{} }
			}
			session, response, err := beginSetupMaintenance(ctx, candidate, request, action, boundary)
			if err == nil || session != nil || response.Preview != nil || response.Complete || serviceCalls != 0 {
				t.Fatal("invalid maintenance request acquired native effects")
			}
			assertMaintenanceFixtureTree(t, env.Platform.HomeDir, before)
		})
	}
}

func TestSetupMaintenancePublicPreviewCannotBroadenScopeOrExtendConsent(t *testing.T) {
	for _, issue := range []string{"public-copy", "missing-manifest", "expired-parent"} {
		t.Run(issue, func(t *testing.T) {
			env, owned, boundary, now := maintenanceFixture(t)
			if issue == "missing-manifest" {
				for _, resource := range owned.Installation.Resources {
					if resource.Kind == ResourceManifest && os.Rename(resource.Stamp.Path, resource.Stamp.Path+"-retained-fixture") != nil {
						t.Fatal("missing manifest fixture")
					}
				}
			}
			before := maintenanceFixtureTree(t, env.Platform.HomeDir)
			session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "repair", boundary)
			if err != nil || preview.Preview == nil || preview.Preview.Scope != "recorded-uninstall-metadata-only" {
				t.Fatal("metadata-only repair preview", err)
			}
			defer session.Close()
			assertMaintenanceResponseWire(t, preview)
			choice := maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256)
			expires := preview.Preview.ExpiresAt
			preview.Action, preview.Preview.Action = "uninstall", "uninstall"
			preview.Preview.Scope, preview.Preview.RecoveryPolicy = "installation-owned-uninstall", "request-erase"
			preview.Preview.ExpiresAt = expires.Add(365 * 24 * time.Hour)
			preview.Preview.Items[0].Kind = ResourceTrust
			preview.Preview.Items[0].Path = path.Join(env.Platform.HomeDir, "foreign-resource")
			if issue == "expired-parent" {
				*now = expires
			}
			sslCalls, eraseCalls := 0, 0
			result, err := session.ApplyWithRecovery(context.Background(), choice,
				func(context.Context, SSLTrustRemovalPreview, string) (SSLTrustRemovalChoice, error) {
					sslCalls++
					return SSLTrustRemovalChoice{}, ErrTrustConsent
				},
				func(context.Context, RecoveryErasePreview, string) (RecoveryEraseChoice, error) {
					eraseCalls++
					return RecoveryEraseChoice{}, ErrSetupApproval
				})
			assertMaintenanceResponseWire(t, result)
			if sslCalls != 0 || eraseCalls != 0 || result.Action != "repair" || !result.RecoveryRetained {
				t.Fatal("public preview conferred uninstall/trust/erase authority")
			}
			if issue == "expired-parent" {
				if err == nil || result.Complete {
					t.Fatal("public preview refreshed native consent")
				}
			} else if err != nil || !result.Complete || result.Stage != "metadata-reconciled" {
				t.Fatal("metadata-only scope changed", result, err)
			}
			assertMaintenanceFixtureTree(t, env.Platform.HomeDir, before)
		})
	}
}

func TestSetupMaintenanceUninstallOrdersPhasesAndRetainsRecovery(t *testing.T) {
	env, before, boundary, _ := maintenanceFixture(t)
	foreign := path.Join(path.Dir(before.Installation.Resources[0].Stamp.Path), "foreign.xml")
	writeFixture(t, foreign, []byte("unrelated manifest"))
	session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "uninstall", boundary)
	if err != nil || preview.Preview.RecoveryPolicy != "retain" {
		t.Fatal("preview", err)
	}
	result, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256), nil)
	assertMaintenanceResponseWire(t, preview)
	assertMaintenanceResponseWire(t, result)
	if err != nil || !result.Complete || !result.RecoveryRetained || result.Stage != "uninstalled-recovery-retained" {
		t.Fatal("uninstall", result, err)
	}
	want := []string{"bootstrap-closed", "owned-service-unloaded", "owned-files-processed", "client-entries-processed"}
	if !reflect.DeepEqual(result.CompletedSteps, want) {
		t.Fatal("phase order", result.CompletedSteps)
	}
	state, err := OpenPrivateState(env.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	after, err := state.Load()
	if err != nil || len(after.Installation.Resources) != 0 || after.Runtime.TLS != before.Runtime.TLS || after.Runtime.Generation != before.Runtime.Generation+2 {
		t.Fatal("ownership", err)
	}
	for _, folder := range []string{"auth", "recovery"} {
		raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, folder, "quarantine-retained-key"))
		if err != nil || string(raw) != "opaque "+folder+" fixture key" {
			t.Fatal("recovery data changed")
		}
	}
	if raw, err := os.ReadFile(foreign); err != nil || string(raw) != "unrelated manifest" {
		t.Fatal("unrelated manifest changed")
	}
	if _, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256), nil); err == nil {
		t.Fatal("session reused")
	}
}

func TestSetupMaintenanceRefusesStaleExpiredCancelledOrUncorrelatedApproval(t *testing.T) {
	for _, issue := range []string{"cancel", "digest", "expired", "rewind", "journal-replaced", "pair-replaced"} {
		t.Run(issue, func(t *testing.T) {
			env, before, boundary, now := maintenanceFixture(t)
			session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "uninstall", boundary)
			if err != nil {
				t.Fatal(err)
			}
			choice := maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256)
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "digest":
				choice.PreviewSHA256 = contentDigest([]byte("untrusted"))
			case "expired":
				*now = preview.Preview.ExpiresAt
			case "rewind":
				*now = now.Add(-time.Minute)
			default:
				name := path.Join(before.Runtime.StateDir, initialPublicationFile)
				if issue == "journal-replaced" {
					name = path.Join(before.Runtime.StateDir, "setup", journalFile)
				}
				raw, _ := os.ReadFile(name)
				if err := os.Rename(name, name+"-previous"); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, name, raw)
			}
			result, err := session.Apply(context.Background(), choice, nil)
			assertMaintenanceResponseWire(t, result)
			if issue == "cancel" {
				if err != nil || result.Stage != "cancelled" {
					t.Fatal("cancel", err)
				}
			} else if err == nil || result.Complete {
				t.Fatal("unsafe approval accepted", result)
			}
			for _, resource := range before.Installation.Resources {
				if _, err := os.Stat(resource.Stamp.Path); err != nil {
					t.Fatal("refusal changed native files")
				}
			}
		})
	}
}

func TestSetupMaintenanceReportsEditedResourceAndInterruptedPhases(t *testing.T) {
	for _, issue := range []string{"edited-file", "expired-before-files", "expired-before-clients"} {
		t.Run(issue, func(t *testing.T) {
			env, before, boundary, now := maintenanceFixture(t)
			if issue == "edited-file" {
				writeFixture(t, before.Installation.Resources[0].Stamp.Path, []byte("owner edit, preserve"))
			}
			session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "uninstall", boundary)
			if err != nil {
				t.Fatal(err)
			}
			if issue != "edited-file" {
				session.native.(*setupMaintenanceState).boundary.checkpoint = func(stage string) error {
					if issue == "expired-before-files" && stage == "owned-files" || issue == "expired-before-clients" && stage == "client-entries" {
						*now = preview.Preview.ExpiresAt
					}
					return nil
				}
			}
			result, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256), nil)
			assertMaintenanceResponseWire(t, result)
			if err == nil || result.Complete || !result.RecoveryRetained || len(result.CompletedSteps) < 2 {
				t.Fatal("partial result concealed", result, err)
			}
			if issue == "edited-file" {
				if len(result.Retained) != 1 {
					t.Fatal("edited file not reported", result)
				}
				raw, err := os.ReadFile(before.Installation.Resources[0].Stamp.Path)
				if err != nil || string(raw) != "owner edit, preserve" {
					t.Fatal("edited file touched")
				}
			}
		})
	}
}

func TestSetupMaintenanceMissingOwnedTargetRetainsOfficeContainerAndCache(t *testing.T) {
	env, before, boundary, _ := maintenanceFixture(t)
	var missing OwnedResource
	for _, resource := range before.Installation.Resources {
		if resource.Kind == ResourceManifest {
			missing = resource
		}
	}
	if missing.Stamp.Path == "" || os.Rename(missing.Stamp.Path, path.Join(path.Dir(before.Runtime.StateDir), "retained-fixture-manifest")) != nil {
		t.Fatal("missing manifest fixture")
	}
	container := path.Join(env.Platform.HomeDir, "Library/Containers/com.microsoft.Excel")
	foreign := map[string][]byte{
		path.Join(container, "Data/Library/Caches/foreign-cache"):    []byte("Office cache must remain"),
		path.Join(container, "Data/Documents/wef/another-addin.xml"): []byte("unrelated manifest must remain"),
		path.Join(container, "Data/Documents/foreign-workbook.xlsx"): []byte("workbook fixture must remain"),
	}
	for name, raw := range foreign {
		if os.MkdirAll(path.Dir(name), 0o700) != nil {
			t.Fatal("foreign fixture directories")
		}
		writeFixture(t, name, raw)
	}
	session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "uninstall", boundary)
	if err != nil {
		t.Fatal(err)
	}
	result, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256), nil)
	assertMaintenanceResponseWire(t, result)
	if err == nil || result.Complete || !result.RecoveryRetained || result.ErrorCode != "OWNED_RESOURCES_RETAINED" || len(result.Retained) != 1 ||
		result.Retained[0].Kind != ResourceManifest || result.Retained[0].Path != missing.Stamp.Path {
		t.Fatal("missing target concealed or adopted", result, err)
	}
	for name, data := range foreign {
		if raw, err := os.ReadFile(name); err != nil || !bytes.Equal(raw, data) {
			t.Fatal("uninstall changed Office container or cache")
		}
	}
	if _, err := os.Stat(missing.Stamp.Path); !os.IsNotExist(err) {
		t.Fatal("missing manifest recreated")
	}
	state, err := OpenPrivateState(env.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	after, err := state.Load()
	if err != nil || len(after.Installation.Resources) != 1 || !reflect.DeepEqual(after.Installation.Resources[0], missing) {
		t.Fatal("manual absence invented a completed removal", err)
	}
}

func TestSetupMaintenanceBoundaryStrictAndSessionRedacted(t *testing.T) {
	for _, raw := range []string{`{"version":1,"discovery":{},"recovery_policy":"all"}`, `{"version":1,"discovery":{},"argv":["sh"]}`, `{"version":1,"version":1,"discovery":{}}`} {
		if _, err := ReadSetupMaintenanceRequest(bytes.NewBufferString(raw)); err == nil {
			t.Fatal("unsafe boundary accepted")
		}
	}
	env, _, boundary, _ := maintenanceFixture(t)
	session, _, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "repair", boundary)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(session)
	if string(raw) != `"setup maintenance session [INTERNAL]"` || !errors.Is(session.Close(), nil) {
		t.Fatal("private session escaped")
	}
}

func TestSetupMaintenanceSeparateSSLChoiceAndFreshCommittedPairRepair(t *testing.T) {
	for _, issue := range []string{"approve", "decline", "lost-metadata-ack"} {
		t.Run(issue, func(t *testing.T) {
			platform, state, before, _, trust, _ := uninstallTrustFixture(t)
			now := before.Installation.UpdatedAt.Add(time.Minute)
			state, service := closeOutcomeBootstrapFixture(t, state, before, now)
			if state.Close() != nil {
				t.Fatal("release fixture")
			}
			writer := &sslRemovalWriterFixture{macTrustFixture: trust, t: t}
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return now }}}
			boundary := maintenanceBoundary{service: func(Platform, Snapshot) (LaunchdStopAdapter, error) { return maintenanceStoppedService{service}, nil },
				ssl: func(*PrivateState, Snapshot, TrustTarget) (UninstallSSLTrustObserver, error) { return writer, nil }}
			if issue == "lost-metadata-ack" {
				// This case starts from a real committed native receipt, not an
				// inferred absence. The fresh repair must not call the writer.
				state, err := OpenPrivateState(platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				approval := approveRemovalFixture(t, state, writer, env.Clock)
				if _, err := RemoveApprovedSSLTrust(context.Background(), state, approval, env.Clock, nil); err != nil {
					t.Fatal(err)
				}
				state.Close()
			}
			action := "uninstall"
			if issue == "lost-metadata-ack" {
				action = "repair"
			}
			session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, action, boundary)
			if err != nil {
				t.Fatal("maintenance preview", err)
			}
			choices := 0
			result, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256), func(ctx context.Context, ssl SSLTrustRemovalPreview, digest string) (SSLTrustRemovalChoice, error) {
				choices++
				if _, err := readClosedBootstrapProof(platform, before.Runtime); err != nil || service.value.Loaded {
					t.Fatal("SSL choice before bootstrap/service")
				}
				choice := SSLTrustRemovalChoice{Version: ModelVersion, Action: "approve-ssl-removal", PlanID: ssl.PlanID, PreviewSHA256: digest, ApproveRemoval: true, NoConcurrentTrustEdits: true}
				if issue == "decline" {
					choice.Action, choice.ApproveRemoval = "cancel", false
				}
				return choice, nil
			})
			assertMaintenanceResponseWire(t, result)
			if issue == "decline" {
				if err == nil || result.Complete || trust.writes != 0 || choices != 1 {
					t.Fatal("SSL decline ignored", result, err)
				}
			} else if err != nil || !result.Complete || trust.writes != 1 || issue == "approve" && choices != 1 || issue == "lost-metadata-ack" && choices != 0 {
				t.Fatal("SSL maintenance", result, err)
			}
		})
	}
}

func TestSetupMaintenanceFreshProcessCompletesCommittedQuarantineMetadata(t *testing.T) {
	for _, point := range []string{"ownership:before-publication", "pair:installation.json:after"} {
		t.Run(point, func(t *testing.T) {
			state, before, source, service, now := ownedFileRecoveryFixture(t, ResourceManifest, point)
			platform := state.platform
			if state.Close() != nil {
				t.Fatal("release fixture")
			}
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return *now }}}
			boundary := maintenanceBoundary{service: func(Platform, Snapshot) (LaunchdStopAdapter, error) { return maintenanceStoppedService{service}, nil }}
			session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "repair", boundary)
			if err != nil {
				t.Fatal("fresh maintenance preview", err)
			}
			result, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256), nil)
			assertMaintenanceResponseWire(t, result)
			if err != nil || !result.Complete || result.Stage != "metadata-reconciled" {
				t.Fatal("repair", result, err)
			}
			state, err = OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			after, err := state.Load()
			if err != nil || after.Runtime.Generation != before.Runtime.Generation+1 || len(after.Installation.Resources) != len(before.Installation.Resources)-1 {
				t.Fatal("exact ownership missing")
			}
			if _, err := os.Stat(source.Target.Path); !os.IsNotExist(err) {
				t.Fatal("native move replayed")
			}
		})
	}
}

func TestSetupMaintenanceRequestedEraseRequiresSeparateChoice(t *testing.T) {
	for _, issue := range []string{"approve", "decline", "no-approver"} {
		t.Run(issue, func(t *testing.T) {
			state, before, service, now, originals := recoveryEraseFixture(t)
			platform := state.platform
			state.Close()
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return *now }}}
			boundary := maintenanceBoundary{service: func(Platform, Snapshot) (LaunchdStopAdapter, error) { return maintenanceStoppedService{service}, nil }}
			session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion, RecoveryPolicy: "request-erase"}, "uninstall", boundary)
			if err != nil {
				t.Fatal(err)
			}
			var approver SetupRecoveryEraseApprover
			if issue != "no-approver" {
				approver = func(ctx context.Context, preview RecoveryErasePreview, digest string) (RecoveryEraseChoice, error) {
					if preview.Files != 3 {
						t.Fatal("separate inventory missing")
					}
					choice := recoveryEraseChoice(preview, digest)
					if issue == "decline" {
						choice.Action, choice.ApproveErase = "cancel", false
					}
					return choice, nil
				}
			}
			result, err := session.ApplyWithRecovery(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256), nil, approver)
			assertMaintenanceResponseWire(t, result)
			if issue == "no-approver" {
				if err == nil || result.Complete || !result.RecoveryRetained {
					t.Fatal("general consent erased recovery", result, err)
				}
			} else if err != nil || !result.Complete || result.RecoveryRetained != (issue == "decline") {
				t.Fatal("erase policy", result, err)
			}
			data, err := os.ReadFile(path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json"))
			if err != nil || issue == "approve" && len(data) != 0 || issue != "approve" && !bytes.Equal(data, originals["recovery/signing-keyring.json"]) {
				t.Fatal("policy did not match actual recovery")
			}
		})
	}
}

func TestSetupMaintenanceLoadedServiceDrainsOnlyAuthenticatedOwnJob(t *testing.T) {
	for _, issue := range []string{"success", "foreign-tls-pid"} {
		t.Run(issue, func(t *testing.T) {
			platform, before, _, _, fixtureClock, service, identity := runningServiceStopFixture(t)
			now := fixtureClock().Add(time.Minute)
			if err := os.MkdirAll(path.Join(before.Runtime.StateDir, "auth"), 0o700); err != nil {
				t.Fatal(err)
			}
			state, err := OpenPrivateState(platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			state, _ = closeOutcomeBootstrapFixture(t, state, before, now)
			state.Close()
			if issue == "foreign-tls-pid" {
				identity.value.ProcessID++
			}
			env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return now }}}
			boundary := maintenanceBoundary{service: func(Platform, Snapshot) (LaunchdStopAdapter, error) { return service, nil }, verifier: func(Platform) RelayIdentityVerifier { return identity }}
			stages := []string{}
			boundary.checkpoint = func(stage string) error {
				stages = append(stages, stage)
				// The journal deliberately rejects a same-timestamp later writer
				// at a pending quarantine source. Model real fsync-separated stages,
				// rather than freezing stop and quarantine at one artificial instant.
				if stage == "owned-files" {
					now = now.Add(time.Second)
				}
				return nil
			}
			session, preview, err := beginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "uninstall", boundary)
			if err != nil {
				t.Fatal(err)
			}
			result, err := session.Apply(context.Background(), maintenanceChildChoice(preview.PlanID, preview.PreviewSHA256), nil)
			assertMaintenanceResponseWire(t, result)
			if issue == "foreign-tls-pid" {
				if err == nil || result.Complete || service.stops != 0 {
					t.Fatal("foreign process stopped", result, err)
				}
				if _, err := os.Stat(before.Installation.Resources[0].Stamp.Path); err != nil {
					t.Fatal("foreign job's file moved")
				}
			} else if err != nil || !result.Complete || service.stops != 1 || service.bootstraps != 0 {
				t.Fatal("own graceful stop", result, result.OwnedFilesResult, stages, err)
			}
		})
	}
}
