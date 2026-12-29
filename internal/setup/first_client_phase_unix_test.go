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
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func firstClientFixture(t *testing.T, selected []Client, directories, existing bool) (*ApprovedFirstSSLTrust, firstClientBoundary, *macTrustFixture, map[string][]byte) {
	t.Helper()
	approval, lease, protected := firstServiceStartDiscoveryFixture(t, func(environment *DiscoveryEnvironment, request *DiscoveryRequest, catalog *discoveryCatalog) {
		request.Clients = slices.Clone(selected)
		request.GeminiExecutable = path.Join(environment.Platform.HomeDir, ".local/bin/gemini")
		catalog.file(request.GeminiExecutable, []byte("fixture-only"), 0o700)
		catalog.app("/Applications/Antigravity.app", "")
		// Real native anchors exist BEFORE the approved preview. No actual user
		// directory or application is inspected or changed by this fixture.
		if err := os.Mkdir(path.Join(environment.Platform.HomeDir, "Library"), 0o700); err != nil {
			t.Fatal(err)
		}
		if directories || existing {
			for _, name := range []string{path.Join(environment.Platform.HomeDir, ".codex"), path.Join(environment.Platform.ConfigDir, "Claude")} {
				if err := os.Mkdir(name, 0o700); err != nil {
					t.Fatal(err)
				}
				catalog.files[name] = name
			}
			for _, name := range []string{path.Join(environment.Platform.HomeDir, ".gemini"), path.Join(environment.Platform.HomeDir, ".gemini/config")} {
				if err := os.MkdirAll(name, 0o700); err != nil {
					t.Fatal(err)
				}
				catalog.files[name] = name
			}
		}
		if existing {
			for client, name := range firstClientPaths(environment.Platform) {
				data := []byte("{\"keep\":\"DO-NOT-ECHO\",\"mcpServers\":{\"other\":{\"command\":\"other\",\"args\":[]}}}")
				if client == ClientCodex {
					data = []byte("# preserve fixture comment\nmodel = 'keep'\nopaque = 'DO-NOT-ECHO'\n")
				}
				writeFixture(t, name, data)
				catalog.files[name] = name
			}
		}
	})
	var requests atomic.Int32
	launchd := &firstStartLaunchdFixture{start: firstStartLocalRelay(t, approval, &requests)}
	native := &macTrustFixture{current: macTrustedObservation(approval.state.prepared.TrustTarget)}
	service := firstStartFixtureBoundary(approval, launchd, native)
	start, err := startApprovedFirstLaunchAgent(context.Background(), approval, lease, service)
	firstDiagnosticTrace(approval).serviceResult(start, err)
	if err != nil {
		t.Fatal(err)
	}
	files, err := NewLocalManifestFiles(approval.state.serviceStart.Snapshot.Runtime, approval.state.environment.Platform)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path.Dir(path.Dir(files.Target().Path)), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareApprovedFirstManifest(context.Background(), approval, firstManifestBoundary{service: service}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{files.Target().Path, path.Join(approval.state.manifest.Snapshot.Runtime.StateDir, "auth/bootstrap", enrollmentFile)} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		protected[name] = data
	}
	return approval, firstClientBoundary{service: service, checkpoint: firstDiagnosticTrace(approval).checkpoint}, native, protected
}

func firstClientPaths(platform Platform) map[Client]string {
	return map[Client]string{
		ClientCodex:         path.Join(platform.HomeDir, ".codex/config.toml"),
		ClientClaudeDesktop: path.Join(platform.ConfigDir, "Claude/claude_desktop_config.json"),
		ClientClaudeCode:    path.Join(platform.HomeDir, ".claude.json"),
		ClientGeminiCLI:     path.Join(platform.HomeDir, ".gemini/settings.json"),
		ClientAntigravity:   path.Join(platform.HomeDir, ".gemini/config/mcp_config.json"),
	}
}

func firstClientJournal(t *testing.T, approval *ApprovedFirstSSLTrust) (Snapshot, FileEffectJournalSnapshot) {
	t.Helper()
	state, err := OpenPrivateState(approval.state.environment.Platform, nil, false)
	if err != nil {
		t.Fatal("first client phase leaked installation lock", err)
	}
	defer state.Close()
	current, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	store, _ := NewPrivateFileEffectJournal(state)
	journal, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	return current, journal
}

func TestFirstClientsEverySelectionUsesOriginalApprovalWithoutRekeyOrPair(t *testing.T) {
	all := []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode, ClientGeminiCLI, ClientAntigravity}
	for mask := 0; mask < 1<<len(all); mask++ {
		t.Run(string(rune('0'+mask)), func(t *testing.T) {
			var selected []Client
			for index, client := range all {
				if mask&(1<<index) != 0 {
					selected = append(selected, client)
				}
			}
			approval, boundary, native, protected := firstClientFixture(t, selected, true, true)
			before, journalBefore := firstClientJournal(t, approval)
			originalPlan, _ := json.Marshal(approval.state.parent.preview.Plan)
			result, err := prepareApprovedFirstClients(context.Background(), approval, boundary)
			if err != nil || !result.Configured || result.OwnershipPending || result.DirectoryPending || !slices.Equal(result.Changed, selected) {
				t.Fatal("first client configuration incomplete", err)
			}
			wantGeneration := before.Runtime.Generation
			if len(selected) != 0 {
				wantGeneration++
			}
			current, after := firstClientJournal(t, approval)
			if !reflect.DeepEqual(current, result.Snapshot) || current.Runtime.Generation != wantGeneration || current.Runtime.TLS != before.Runtime.TLS || current.Runtime.Origin != before.Runtime.Origin || !reflect.DeepEqual(current.Installation.Resources[:len(before.Installation.Resources)], before.Installation.Resources) || len(current.Installation.Resources) != len(before.Installation.Resources)+len(selected) {
				t.Fatal("first clients changed prerequisite scope")
			}
			if !reflect.DeepEqual(after.Journal.Services, journalBefore.Journal.Services) || !reflect.DeepEqual(after.Journal.Trusts, journalBefore.Journal.Trusts) || len(after.Journal.Effects) != len(journalBefore.Journal.Effects)+len(selected) || native.writes != 0 {
				t.Fatal("first clients replayed a prerequisite effect")
			}
			newPlan, _ := json.Marshal(approval.state.parent.preview.Plan)
			if !bytes.Equal(originalPlan, newPlan) || approval.state.clients == nil || !reflect.DeepEqual(*approval.state.clients, result) {
				t.Fatal("first approval rebased or continuation lost")
			}
			for _, client := range approval.state.parent.preview.Discovery.Clients {
				data, err := os.ReadFile(client.ConfigPath)
				if err != nil || !bytes.Equal(data, approval.state.parent.preview.edits[client.Client].After) || !bytes.Contains(data, []byte("DO-NOT-ECHO")) {
					t.Fatal("selected profile lost approved bytes", err)
				}
			}
			for client, name := range firstClientPaths(approval.state.environment.Platform) {
				if slices.Contains(selected, client) {
					continue
				}
				data, err := os.ReadFile(name)
				if err != nil || bytes.Contains(data, []byte(ManagedServerName)) {
					t.Fatal("unselected profile was configured", err)
				}
			}
			public, _ := json.Marshal(result)
			if bytes.Contains(public, []byte("DO-NOT-ECHO")) || bytes.Contains(public, []byte(InvitationPrefix)) {
				t.Fatal("private data escaped result")
			}
			copy := *approval
			if _, err := prepareApprovedFirstClients(context.Background(), &copy, boundary); err == nil {
				t.Fatal("copied first client capability replayed")
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstClientsPrepareOnlyApprovedMissingProfileDirectories(t *testing.T) {
	approval, boundary, _, protected := firstClientFixture(t, []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode}, false, false)
	result, err := prepareApprovedFirstClients(context.Background(), approval, boundary)
	if err != nil || !result.Configured || len(result.PreparedDirectories) != 2 || result.DirectoryPending || result.OwnershipPending {
		t.Fatal("first profile directory phase incomplete", err)
	}
	_, journal := firstClientJournal(t, approval)
	if len(journal.Journal.Directories) != 2 {
		t.Fatal("first directory receipts not retained")
	}
	checkPairProtected(t, protected)
}

func TestFirstClientsRefuseChangedPrerequisitesBeforeAnyClientEffect(t *testing.T) {
	for _, mode := range []string{"not-prepared", "expired", "cancelled", "changed-profile", "new-policy", "stopped-service", "foreign-pid", "edited-plist", "edited-manifest", "corrupt-enrollment", "changed-trust", "entropy-failure"} {
		t.Run(mode, func(t *testing.T) {
			approval, boundary, native, protected := firstClientFixture(t, []Client{ClientCodex, ClientClaudeCode}, true, false)
			before, journalBefore := firstClientJournal(t, approval)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "not-prepared":
				approval.state.manifest = nil
			case "expired":
				approval.state.environment.Clock = func() time.Time { return approval.state.parent.preview.Plan.ExpiresAt }
			case "cancelled":
				cancel()
			case "changed-profile":
				writeFixture(t, approval.state.parent.preview.Discovery.Clients[0].ConfigPath, []byte("model='user-change'\n"))
			case "new-policy":
				approval.state.environment.Files.(*discoveryCatalog).file("/Library/Application Support/ClaudeCode/managed-mcp.json", []byte("{\"exclusive\":true}"), 0o600)
			case "stopped-service", "foreign-pid":
				launchd, _ := boundary.service.launchd(approval.state.environment.Platform, before)
				launchd.(*firstStartLaunchdFixture).status = ServiceObservation{}
				if mode == "foreign-pid" {
					launchd.(*firstStartLaunchdFixture).status = ServiceObservation{Loaded: true, ProcessID: os.Getpid() + 1}
				}
			case "edited-plist":
				writeFixture(t, approval.state.serviceStart.Status.Agent.Path, []byte("edited fixture plist"))
			case "edited-manifest":
				files, _ := NewLocalManifestFiles(before.Runtime, approval.state.environment.Platform)
				writeFixture(t, files.Target().Path, []byte("edited fixture manifest"))
				delete(protected, files.Target().Path)
			case "corrupt-enrollment":
				name := path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile)
				writeFixture(t, name, []byte("bad fixture ledger"))
				delete(protected, name)
			case "changed-trust":
				native.current.SystemSSLVerified = false
			case "entropy-failure":
				approval.state.environment.Random = bytes.NewReader(nil)
			}
			result, err := prepareApprovedFirstClients(ctx, approval, boundary)
			if err == nil || result.Configured || len(result.Changed) != 0 || result.OwnershipPending || approval.state.clients != nil {
				t.Fatal("invalid first client prerequisites dispatched", err)
			}
			current, journalAfter := firstClientJournal(t, approval)
			if !reflect.DeepEqual(current, before) || !reflect.DeepEqual(journalAfter, journalBefore) {
				t.Fatal("rejected first preflight changed private receipts")
			}
			for _, client := range approval.state.parent.preview.Discovery.Clients {
				if mode == "changed-profile" && client.Client == ClientCodex {
					continue
				}
				if _, err := os.Lstat(client.ConfigPath); !os.IsNotExist(err) {
					t.Fatal("dependent selected client configured")
				}
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstClientsInterruptedFileCheckpointsKeepKnownProgressWithoutReplay(t *testing.T) {
	for _, stage := range []string{"before-journal-intent", "after-journal-intent", "after-journal-backup", "after-journal-prepared", "before-file-publish", "after-file-publish", "before-journal-commit", "after-journal-commit"} {
		for _, invalidation := range []string{"cancelled", "expired", "changed-trust"} {
			t.Run(stage+"/"+invalidation, func(t *testing.T) {
				approval, boundary, native, protected := firstClientFixture(t, []Client{ClientCodex, ClientClaudeDesktop}, true, false)
				before, journalBefore := firstClientJournal(t, approval)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				baseClock := approval.state.environment.Clock
				override := time.Time{}
				approval.state.environment.Clock = func() time.Time {
					if !override.IsZero() {
						return override
					}
					return baseClock()
				}
				seen := false
				boundary.checkpoint = func(actual string) error {
					if actual == stage && !seen {
						seen = true
						switch invalidation {
						case "cancelled":
							cancel()
						case "expired":
							override = approval.state.parent.preview.Plan.ExpiresAt
						case "changed-trust":
							native.current.SystemSSLVerified = false
						}
					}
					return nil
				}
				result, err := prepareApprovedFirstClients(ctx, approval, boundary)
				if !seen || err == nil || result.Configured || approval.state.clients != nil {
					t.Fatal("first checkpoint did not stop", err)
				}
				written := stage == "after-file-publish" || stage == "before-journal-commit" || stage == "after-journal-commit"
				if (len(result.Changed) == 1) != written || result.OwnershipPending != written || result.DirectoryPending || len(result.PreparedDirectories) != 0 {
					t.Fatal("known first file progress lost/invented")
				}
				current, journal := firstClientJournal(t, approval)
				added := 1
				if stage == "before-journal-intent" {
					added = 0
				}
				if !reflect.DeepEqual(current, before) || len(journal.Journal.Effects) != len(journalBefore.Journal.Effects)+added {
					t.Fatal("partial first receipts lost/invented")
				}
				for index, client := range approval.state.parent.preview.Discovery.Clients {
					_, err := os.Lstat(client.ConfigPath)
					if (err == nil) != (written && index == 0) {
						t.Fatal("unexpected first client effects", err)
					}
				}
				if _, err := prepareApprovedFirstClients(context.Background(), approval, boundary); !errors.Is(err, ErrSetupApproval) {
					t.Fatal("failed first continuation replayed", err)
				}
				checkPairProtected(t, protected)
			})
		}
	}
}

func TestFirstClientsApprovalInvalidatedDuringEffectEntropyWritesNothing(t *testing.T) {
	for _, mode := range []string{"cancelled", "expired", "clock-rewind"} {
		t.Run(mode, func(t *testing.T) {
			approval, boundary, _, protected := firstClientFixture(t, []Client{ClientCodex}, true, false)
			before, journalBefore := firstClientJournal(t, approval)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			baseClock := approval.state.environment.Clock
			override := time.Time{}
			approval.state.environment.Clock = func() time.Time {
				if !override.IsZero() {
					return override
				}
				return baseClock()
			}
			approval.state.environment.Random = &additionEntropyReader{source: distinctAdditionRandom(), after: func() {
				switch mode {
				case "cancelled":
					cancel()
				case "expired":
					override = approval.state.parent.preview.Plan.ExpiresAt
				case "clock-rewind":
					override = before.Installation.UpdatedAt.Add(-time.Second)
				}
			}}
			result, err := prepareApprovedFirstClients(ctx, approval, boundary)
			if err == nil || result.Configured || len(result.Changed) != 0 || result.OwnershipPending {
				t.Fatal("entropy invalidation dispatched a target", err)
			}
			current, journal := firstClientJournal(t, approval)
			if !reflect.DeepEqual(current, before) || !reflect.DeepEqual(journal, journalBefore) {
				t.Fatal("entropy invalidation changed receipts")
			}
			if _, err := os.Lstat(approval.state.parent.preview.Discovery.Clients[0].ConfigPath); !os.IsNotExist(err) {
				t.Fatal("entropy invalidation configured client")
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstClientsLocalNativeTrustUsesHeldLockWithoutApplyOrPrivateKeys(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("local native trust is intentionally Mac-only")
	}
	approval, boundary, fixture, protected := firstClientFixture(t, []Client{ClientCodex}, true, false)
	helper := path.Join(approval.state.manifest.Snapshot.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName)
	if err := os.MkdirAll(path.Dir(helper), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, helper, []byte("native helper fixture never executed"))
	if err := os.Chmod(helper, 0o700); err != nil {
		t.Fatal(err)
	}
	calls := 0
	boundary.service.trust = func(platform Platform, snapshot Snapshot, target TrustTarget, consent TrustConsent, clock func() time.Time) (TrustEffectAdapter, error) {
		native, err := NewLocalMacSSLTrustNative(platform, snapshot, target)
		if err != nil {
			return nil, err
		}
		native.run = func(_ context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
			calls++
			var request macTrustRequest
			if json.Unmarshal(raw, &request) != nil || executable != helper || applying || request.Action != "observe" || request.Target != target || request.Before != nil || request.Consent != nil || len(request.CA) == 0 || len(request.Leaf) == 0 || strings.Contains(string(raw), "PRIVATE KEY") {
				t.Fatal("first client guard dispatched trust write or private key")
			}
			observation := cloneMacObservation(fixture.current)
			return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &observation})
		}
		return NewMacSSLTrustAdapter(platform, target, consent, clock, native)
	}
	result, err := prepareApprovedFirstClients(context.Background(), approval, boundary)
	firstDiagnosticTrace(approval).clientResult(result, err)
	if err != nil || !result.Configured || calls < 3 || fixture.writes != 0 {
		t.Fatal("local native observation failed or escaped its scope", err)
	}
	checkPairProtected(t, protected)
}

func TestFirstClientsPreserveAlreadyRedeemedEnrollment(t *testing.T) {
	approval, boundary, _, protected := firstClientFixture(t, []Client{ClientCodex}, true, false)
	before := approval.state.manifest.Snapshot
	environment := approval.state.environment
	files, _ := NewLocalManifestFiles(before.Runtime, environment.Platform)
	file, err := files.Read(files.Target())
	if err != nil {
		t.Fatal(err)
	}
	_, invitation, err := ownedManifestFile(before, files.Target(), file)
	if err != nil {
		t.Fatal(err)
	}
	store := PrivateEnrollmentStore{Platform: environment.Platform, Expected: before.Runtime}
	registry, err := NewEnrollmentRegistry(store, before.Runtime, environment.Clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := ParseAddinCredential(enrollmentToken(AddinCredentialPrefix, 11))
	if err != nil || registry.Redeem(context.Background(), invitation, credential) != nil {
		t.Fatal("isolated early enrollment failed", err)
	}
	name := path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile)
	protected[name], err = os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	result, err := prepareApprovedFirstClients(context.Background(), approval, boundary)
	if err != nil || !result.Configured {
		t.Fatal("valid early enrollment blocked first clients", err)
	}
	checkPairProtected(t, protected)
}

func TestFirstClientsPreparedWriteRefusesChangedServiceManifestOrEnrollment(t *testing.T) {
	for _, mode := range []string{"service", "manifest", "enrollment"} {
		t.Run(mode, func(t *testing.T) {
			approval, boundary, _, protected := firstClientFixture(t, []Client{ClientCodex}, true, false)
			before, journalBefore := firstClientJournal(t, approval)
			boundary.checkpoint = func(point string) error {
				if point != "after-journal-prepared" {
					return nil
				}
				switch mode {
				case "service":
					launchd, _ := boundary.service.launchd(approval.state.environment.Platform, before)
					launchd.(*firstStartLaunchdFixture).status = ServiceObservation{}
				case "manifest":
					files, _ := NewLocalManifestFiles(before.Runtime, approval.state.environment.Platform)
					writeFixture(t, files.Target().Path, []byte("retained external fixture edit"))
					delete(protected, files.Target().Path)
				case "enrollment":
					name := path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile)
					writeFixture(t, name, []byte("retained corrupt fixture ledger"))
					delete(protected, name)
				}
				return nil
			}
			result, err := prepareApprovedFirstClients(context.Background(), approval, boundary)
			if err == nil || result.Configured || len(result.Changed) != 0 || result.OwnershipPending {
				t.Fatal("changed prerequisite published staged config", err)
			}
			current, journal := firstClientJournal(t, approval)
			if !reflect.DeepEqual(current, before) || len(journal.Journal.Effects) != len(journalBefore.Journal.Effects)+1 || journal.Journal.Effects[len(journal.Journal.Effects)-1].Prepared == nil {
				t.Fatal("prepared receipt lost or ownership invented")
			}
			if _, err := os.Lstat(approval.state.parent.preview.Discovery.Clients[0].ConfigPath); !os.IsNotExist(err) {
				t.Fatal("dependent config published after prerequisite changed")
			}
			checkPairProtected(t, protected)
		})
	}
}
