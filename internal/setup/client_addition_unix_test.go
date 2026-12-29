//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func additionFixture(t *testing.T) (DiscoveryEnvironment, DiscoveryRequest, *PrivateState, Snapshot, func() time.Time) {
	t.Helper()
	environment, request, catalog := discoveryFixture(t)
	for _, parent := range []string{filepath.Join(environment.Platform.HomeDir, ".codex"), filepath.Join(environment.Platform.ConfigDir, "Claude")} {
		if err := os.Mkdir(parent, 0o700); err != nil {
			t.Fatal(err)
		}
		catalog.directory(parent)
	}
	state, err := OpenPrivateState(environment.Platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	snapshot, err := state.InitializeJournalled(stateRuntime(environment.Platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	// Metadata-only configured-resource fixture. No actual service, TLS/trust or
	// Excel readiness is claimed; this client-only phase cannot operate on them.
	runtime, installation := nextPrivatePair(t, snapshot, testNow())
	agent, _ := ManagedLaunchAgent(runtime, environment.Platform)
	manifest, _ := ManagedManifest(runtime, environment.Platform)
	installation.Resources = []OwnedResource{
		{Kind: ResourceService, Stamp: ResourceStamp{Path: agent.Path, Identity: "fixture:service", SHA256: contentDigest([]byte("service"))}},
		{Kind: ResourceTrust, Stamp: ResourceStamp{Path: runtime.TLS.CA, Identity: "fixture:trust", SHA256: contentDigest([]byte("trust"))}},
		{Kind: ResourceManifest, Stamp: ResourceStamp{Path: manifest.Path, Identity: "fixture:manifest", SHA256: contentDigest([]byte("manifest"))}},
	}
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	snapshot, err = state.PublishJournalled(snapshot, runtime, installation, testNow())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"auth", "recovery", "tls"} {
		if err := os.Mkdir(filepath.Join(runtime.StateDir, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(runtime.StateDir, folder, "retained-fixture"), []byte("unchanged fixture"))
	}
	_ = state.Close()
	now := testNow()
	clock := func() time.Time { now = now.Add(time.Second); return now }
	environment.Clock = clock
	return environment, request, state, snapshot, clock
}

func approvalForAddition(t *testing.T, environment DiscoveryEnvironment, request DiscoveryRequest, clock func() time.Time) *ApprovedSetupPreview {
	t.Helper()
	preview, err := PreviewSetup(context.Background(), environment, request, nil)
	if err != nil {
		t.Fatal(err)
	}
	approval, err := ApproveSetupPreview(preview, environment.Platform, clock())
	if err != nil {
		t.Fatal(err)
	}
	return approval
}

func distinctAdditionRandom() *bytes.Reader {
	data := make([]byte, 256)
	for index := range data {
		data[index] = byte(index + 1)
	}
	return bytes.NewReader(data)
}

func TestAdditionalClientsEverySelectionIsAdditiveAndHealthyRerunWritesNothing(t *testing.T) {
	for mask := 0; mask < 1<<MaxSetupClients; mask++ {
		t.Run(string(rune('0'+mask)), func(t *testing.T) {
			environment, request, _, before, clock := additionFixture(t)
			addGoogleDiscoveryFixture(t, &environment, &request)
			allClients := request.Clients
			request.Clients = []Client{}
			for index, client := range allClients {
				if mask&(1<<index) != 0 {
					request.Clients = append(request.Clients, client)
				}
			}
			approval := approvalForAddition(t, environment, request, clock)
			state, err := OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			result, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, distinctAdditionRandom())
			if err != nil || result.OwnershipPending || !slices.Equal(result.Changed, request.Clients) {
				t.Fatal("selection did not apply", mask, result.Changed, err)
			}
			expectedGeneration := before.Runtime.Generation
			if mask != 0 {
				expectedGeneration++
			}
			if result.Snapshot.Runtime.Generation != expectedGeneration || result.Snapshot.Runtime.TLS != before.Runtime.TLS || result.Snapshot.Runtime.Origin != before.Runtime.Origin || !reflect.DeepEqual(result.Snapshot.Installation.Resources[:3], before.Installation.Resources) || len(result.Snapshot.Installation.Resources) != 3+len(request.Clients) {
				t.Fatal("unrelated resources changed")
			}
			for _, folder := range []string{"auth", "recovery", "tls"} {
				data, err := os.ReadFile(filepath.Join(before.Runtime.StateDir, folder, "retained-fixture"))
				if err != nil || string(data) != "unchanged fixture" {
					t.Fatal("client addition changed private keys/TLS")
				}
			}
			_ = state.Close()
			approval = approvalForAddition(t, environment, request, clock)
			state, _ = OpenPrivateState(environment.Platform, nil, false)
			noop, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, bytes.NewReader(nil))
			if err != nil || len(noop.Changed) != 0 || !reflect.DeepEqual(noop.Snapshot, result.Snapshot) {
				t.Fatal("healthy client rerun rewrote state or read entropy", err)
			}
			_ = state.Close()
			request.Clients = []Client{} // Unchecking is not uninstall.
			approval = approvalForAddition(t, environment, request, clock)
			state, _ = OpenPrivateState(environment.Platform, nil, false)
			unchecked, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, bytes.NewReader(nil))
			if err != nil || !reflect.DeepEqual(unchecked.Snapshot, result.Snapshot) {
				t.Fatal("unchecked selection removed an installed client", err)
			}
			_ = state.Close()
		})
	}
}

func TestAdditionalClientsPreflightsAllTargetsAndRejectsStaleOrMissingApproval(t *testing.T) {
	for _, failure := range []string{"nil", "changed-second-target", "cancelled", "expired"} {
		t.Run(failure, func(t *testing.T) {
			environment, request, _, snapshot, clock := additionFixture(t)
			approval := approvalForAddition(t, environment, request, clock)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch failure {
			case "nil":
				approval = nil
			case "changed-second-target":
				writeFixture(t, filepath.Join(environment.Platform.ConfigDir, "Claude/claude_desktop_config.json"), []byte(`{"user":"preserve"}`))
			case "cancelled":
				cancel()
			case "expired":
				clock = func() time.Time { return testNow().Add(time.Hour) }
			}
			state, err := OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			defer state.Close()
			if _, err := ApplyApprovedAdditionalClients(ctx, state, approval, clock, distinctAdditionRandom()); err == nil {
				t.Fatal("invalid addition accepted")
			}
			actual, _ := state.Load()
			if !reflect.DeepEqual(actual, snapshot) {
				t.Fatal("preflight refusal changed private state")
			}
			if _, err := os.Lstat(filepath.Join(environment.Platform.HomeDir, ".codex/config.toml")); !os.IsNotExist(err) {
				t.Fatal("first target written before all-target preflight")
			}
		})
	}
}

func TestAdditionalClientsRechecksSelectedPolicyAndLeavesUnselectedPolicyUntouched(t *testing.T) {
	for _, selected := range []bool{false, true} {
		environment, request, _, snapshot, clock := additionFixture(t)
		if !selected {
			request.Clients = []Client{ClientCodex}
		}
		approval := approvalForAddition(t, environment, request, clock)
		catalog := environment.Files.(*discoveryCatalog)
		catalog.file("/Library/Application Support/ClaudeCode/managed-mcp.json", []byte(`{"policy":"preserve"}`), 0o600)
		policyBytes, _ := os.ReadFile(catalog.files["/Library/Application Support/ClaudeCode/managed-mcp.json"])
		catalog.reads = nil
		state, err := OpenPrivateState(environment.Platform, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		result, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, distinctAdditionRandom())
		if selected {
			if err != ErrClientRestricted || len(result.Changed) != 0 || result.OwnershipPending {
				t.Fatal("new exclusive policy bypassed", err)
			}
			actual, _ := state.Load()
			if !reflect.DeepEqual(actual, snapshot) {
				t.Fatal("policy failure changed private state")
			}
			if _, err := os.Lstat(filepath.Join(environment.Platform.HomeDir, ".codex/config.toml")); !os.IsNotExist(err) {
				t.Fatal("first config written before policy preflight")
			}
		} else {
			if err != nil || !slices.Equal(result.Changed, []Client{ClientCodex}) {
				t.Fatal("unselected restriction blocked another client", err)
			}
			for _, name := range catalog.reads {
				if strings.Contains(name, "ClaudeCode") || strings.Contains(name, ".claude") {
					t.Fatal("unselected policy/profile inspected")
				}
			}
		}
		after, _ := os.ReadFile(catalog.files["/Library/Application Support/ClaudeCode/managed-mcp.json"])
		if !bytes.Equal(policyBytes, after) {
			t.Fatal("setup rewrote a managed policy")
		}
		_ = state.Close()
	}
}

func TestAdditionalClientsRetainsFirstEffectWhenLaterEntropyFails(t *testing.T) {
	environment, request, _, snapshot, clock := additionFixture(t)
	approval := approvalForAddition(t, environment, request, clock)
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	result, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, bytes.NewReader(bytes.Repeat([]byte{7}, 16)))
	if err != ErrRandom || !result.OwnershipPending || !slices.Equal(result.Changed, []Client{ClientCodex}) || !reflect.DeepEqual(result.Snapshot, snapshot) {
		t.Fatal("partial result hid committed effect or fabricated success", result.Changed, err)
	}
	store, _ := NewPrivateFileEffectJournal(state)
	journal, err := store.Load()
	if err != nil || len(journal.Journal.Effects) != 1 || journal.Journal.Effects[0].Phase != EffectCommitted {
		t.Fatal("partial effect receipt lost", err)
	}
	for _, name := range []string{filepath.Join(environment.Platform.ConfigDir, "Claude/claude_desktop_config.json"), filepath.Join(environment.Platform.HomeDir, ".claude.json")} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			t.Fatal("dependent effect continued after failure")
		}
	}
	files, _ := NewLocalClientFiles(environment.Platform.UserID, []ClientTarget{{Client: ClientCodex, Path: filepath.Join(environment.Platform.HomeDir, ".codex/config.toml")}})
	backups, _ := NewPrivateClientBackups(state)
	// Explicit receipt reconciliation, not another call with the old approval.
	owned, err := PublishCommittedFileResources(context.Background(), state, snapshot, []string{journal.Journal.Effects[0].ID}, ResourceFileEvidence{Clients: files, Backups: backups}, clock())
	if err != nil || len(owned.Installation.Resources) != 4 {
		t.Fatal("exact partial receipt could not publish ownership", err)
	}
	if _, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, distinctAdditionRandom()); err != ErrStateConflict {
		t.Fatal("old approval replayed after recovery", err)
	}
}

func TestAdditionalClientsEveryExistingAndLaterSelectionPreservesDeselectedEntries(t *testing.T) {
	all := []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode}
	selection := func(mask int) []Client {
		clients := []Client{}
		for i, client := range all {
			if mask&(1<<i) != 0 {
				clients = append(clients, client)
			}
		}
		return clients
	}
	for initial := 0; initial < 8; initial++ {
		for later := 0; later < 8; later++ {
			t.Run(string(rune('0'+initial))+"-"+string(rune('0'+later)), func(t *testing.T) {
				environment, request, _, before, clock := additionFixture(t)
				request.Clients = selection(initial)
				approval := approvalForAddition(t, environment, request, clock)
				state, err := OpenPrivateState(environment.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				first, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, distinctAdditionRandom())
				if err != nil {
					t.Fatal(err)
				}
				_ = state.Close()
				request.Clients = selection(later)
				approval = approvalForAddition(t, environment, request, clock)
				state, err = OpenPrivateState(environment.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Close()
				entropy := make([]byte, 64)
				for i := range entropy {
					entropy[i] = byte(129 + i)
				}
				second, err := ApplyApprovedAdditionalClients(context.Background(), state, approval, clock, bytes.NewReader(entropy))
				if err != nil || second.DirectoryPending || second.OwnershipPending || !slices.Equal(second.Changed, selection(later&^initial)) {
					t.Fatal("later selection was not additive", err)
				}
				if len(second.Snapshot.Installation.Resources) != 3+len(selection(initial|later)) || !reflect.DeepEqual(second.Snapshot.Installation.Resources[:3], before.Installation.Resources) || second.Snapshot.Runtime.TLS != before.Runtime.TLS || second.Snapshot.Runtime.Origin != before.Runtime.Origin {
					t.Fatal("later checkbox removed entry or altered prerequisites")
				}
				for _, resource := range first.Snapshot.Installation.Resources {
					if resource.Kind == ResourceClient && !slices.Contains(second.Snapshot.Installation.Resources, resource) {
						t.Fatal("existing client inode/ownership changed")
					}
				}
			})
		}
	}
}
