//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestAdditionalClientsConsentCheckpointsRetainExactPartialEffects(t *testing.T) {
	points := []string{"before-journal-intent", "after-journal-intent", "before-journal-backup", "after-journal-backup",
		"before-journal-prepared", "after-journal-prepared", "before-file-publish", "after-file-publish", "before-journal-commit", "after-journal-commit"}
	for _, point := range points {
		for _, mode := range []string{"expired", "cancelled"} {
			t.Run(point+"/"+mode, func(t *testing.T) {
				environment, request, _, before, baseClock := additionFixture(t)
				approval := approvalForAddition(t, environment, request, baseClock)
				state, err := OpenPrivateState(environment.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Close()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				expired, reached := false, false
				clock := func() time.Time {
					if expired {
						return approval.preview.Plan.ExpiresAt
					}
					return baseClock()
				}
				result, err := applyApprovedAdditionalClients(ctx, state, approval, clock, distinctAdditionRandom(), func(actual string) error {
					if actual == point {
						reached = true
						if mode == "expired" {
							expired = true
						} else {
							cancel()
						}
					}
					return nil
				})
				written := point == "after-file-publish" || point == "before-journal-commit" || point == "after-journal-commit"
				if !reached || !errors.Is(err, ErrSetupApproval) || result.OwnershipPending != written || result.DirectoryPending || !reflect.DeepEqual(result.Snapshot, before) {
					t.Fatal("consent boundary lost or misreported partial outcome", reached, err)
				}
				wanted := []Client(nil)
				if written {
					wanted = []Client{ClientCodex}
				}
				if !slices.Equal(result.Changed, wanted) {
					t.Fatal("changed client evidence did not match native publication")
				}
				for _, client := range approval.preview.Discovery.Clients {
					data, readErr := os.ReadFile(client.ConfigPath)
					if client.Client == ClientCodex && written {
						if readErr != nil || !bytes.Equal(data, approval.preview.edits[client.Client].After) {
							t.Fatal("known published target lost", readErr)
						}
					} else if !os.IsNotExist(readErr) {
						t.Fatal("unapproved or dependent target published", client.Client, readErr)
					}
				}
				store, _ := NewPrivateFileEffectJournal(state)
				journal, journalErr := store.Load()
				if point == "before-journal-intent" {
					if !errors.Is(journalErr, ErrStateMissing) {
						t.Fatal("intent written after invalidation", journalErr)
					}
				} else {
					if journalErr != nil || len(journal.Journal.Effects) != 1 {
						t.Fatal("exact first intent was not retained", journalErr)
					}
					phase := EffectIntent
					if point == "after-journal-commit" {
						phase = EffectCommitted
					}
					if journal.Journal.Effects[0].Phase != phase {
						t.Fatal("failed boundary fabricated or lost a commit")
					}
				}
				loaded, err := state.Load()
				if err != nil || !reflect.DeepEqual(loaded, before) {
					t.Fatal("consent failure published private ownership", err)
				}
				for _, folder := range []string{"auth", "recovery", "tls"} {
					data, err := os.ReadFile(filepath.Join(before.Runtime.StateDir, folder, "retained-fixture"))
					if err != nil || string(data) != "unchanged fixture" {
						t.Fatal("addition changed retained authentication/recovery/TLS", err)
					}
				}
				if _, err := ApplyApprovedAdditionalClients(ctx, state, approval, clock, bytes.NewReader(nil)); !errors.Is(err, ErrSetupApproval) {
					t.Fatal("invalidated approval could continue or replay", err)
				}
				afterRetry, retryErr := store.Load()
				if !reflect.DeepEqual(afterRetry, journal) || !errors.Is(retryErr, journalErr) {
					t.Fatal("refused retry changed retained receipt", retryErr)
				}
			})
		}
	}
}

func TestAdditionalClientsExpiredOrCancelledPreparedWritePreservesExistingConfigs(t *testing.T) {
	for _, client := range []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode} {
		for _, mode := range []string{"expired", "cancelled"} {
			t.Run(string(client)+"/"+mode, func(t *testing.T) {
				environment, request, _, before, baseClock := additionFixture(t)
				request.Clients = []Client{client}
				targets := map[Client]string{
					ClientCodex:         filepath.Join(environment.Platform.HomeDir, ".codex/config.toml"),
					ClientClaudeDesktop: filepath.Join(environment.Platform.ConfigDir, "Claude/claude_desktop_config.json"),
					ClientClaudeCode:    filepath.Join(environment.Platform.HomeDir, ".claude.json"),
				}
				original := []byte(`{"unrelated":"retained","mcpServers":{"other":{"command":"keep"}}}`)
				if client == ClientCodex {
					original = []byte("# retained comment\n[mcp_servers.other]\ncommand = \"keep\"\n")
				}
				writeFixture(t, targets[client], original)
				approval := approvalForAddition(t, environment, request, baseClock)
				state, err := OpenPrivateState(environment.Platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer state.Close()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				expired, reached := false, false
				clock := func() time.Time {
					if expired {
						return approval.preview.Plan.ExpiresAt
					}
					return baseClock()
				}
				result, err := applyApprovedAdditionalClients(ctx, state, approval, clock, distinctAdditionRandom(), func(point string) error {
					if point == "after-journal-prepared" {
						reached = true
						if mode == "expired" {
							expired = true
						} else {
							cancel()
						}
					}
					return nil
				})
				if !reached || !errors.Is(err, ErrSetupApproval) || len(result.Changed) != 0 || result.OwnershipPending {
					t.Fatal("prepared write ignored invalidated consent", reached, err)
				}
				files, _ := NewLocalClientFiles(environment.Platform.UserID, []ClientTarget{{Client: client, Path: targets[client]}})
				actual, err := files.Read(approval.preview.Discovery.Clients[0].file.Target)
				if err != nil || !sameClientFile(actual, approval.preview.Discovery.Clients[0].file) || !bytes.Equal(actual.Data, original) {
					t.Fatal("refused prepared write changed original native file", err)
				}
				store, _ := NewPrivateFileEffectJournal(state)
				journal, err := store.Load()
				if err != nil || len(journal.Journal.Effects) != 1 || journal.Journal.Effects[0].Phase != EffectIntent || journal.Journal.Effects[0].Prepared == nil || journal.Journal.Effects[0].Backup == nil {
					t.Fatal("prepared intent/provenance not retained", err)
				}
				backups, _ := NewPrivateClientBackups(state)
				if err := backups.Verify(*journal.Journal.Effects[0].Backup, journal.Journal.Effects[0].Before); err != nil {
					t.Fatal("existing-file backup was not verifiable", err)
				}
				loaded, err := state.Load()
				if err != nil || !reflect.DeepEqual(loaded, before) {
					t.Fatal("refusal changed private ownership", err)
				}
			})
		}
	}
}

func TestAdditionalClientsRejectsConsentClockRewindAtPreparedCheckpoint(t *testing.T) {
	environment, request, _, before, baseClock := additionFixture(t)
	request.Clients = []Client{ClientCodex}
	approval := approvalForAddition(t, environment, request, baseClock)
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	rewind, reached := false, false
	clock := func() time.Time {
		if rewind {
			return approval.approvedAt
		}
		return baseClock()
	}
	result, err := applyApprovedAdditionalClients(context.Background(), state, approval, clock, distinctAdditionRandom(), func(point string) error {
		if point == "after-journal-prepared" {
			rewind, reached = true, true
		}
		return nil
	})
	if !reached || !errors.Is(err, ErrSetupApproval) || len(result.Changed) != 0 || result.OwnershipPending {
		t.Fatal("rewound clock revived consent", err)
	}
	if _, err := os.Lstat(approval.preview.Discovery.Clients[0].ConfigPath); !os.IsNotExist(err) {
		t.Fatal("clock rewind allowed config publication", err)
	}
	loaded, err := state.Load()
	if err != nil || !reflect.DeepEqual(loaded, before) {
		t.Fatal("clock rewind changed ownership", err)
	}
}
