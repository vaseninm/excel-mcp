//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

func completedQuarantineFixture(t *testing.T, kind ResourceKind) (*PrivateState, Snapshot, ClientFileSnapshot, OwnedFileQuarantineEffect, func() time.Time) {
	t.Helper()
	state, before, source, clock := ownedQuarantineFixture(t, kind)
	result, err := quarantineOwnedFile(context.Background(), state, kind, quarantineFixtureID, clock, func() error { return nil })
	if err != nil || !result.committed {
		t.Fatal("complete native quarantine fixture", err)
	}
	return state, before, source, result.effect, clock
}

func TestOwnedFileQuarantineOwnershipForgetsOnlyExactResourceWithoutReplay(t *testing.T) {
	for _, kind := range []ResourceKind{ResourceService, ResourceManifest} {
		t.Run(string(kind), func(t *testing.T) {
			state, _, source, effect, clock := completedQuarantineFixture(t, kind)
			before, _ := state.Load()
			foreign := path.Join(state.platform.HomeDir, ".claude.json")
			writeFixture(t, foreign, []byte(`{"unrelated":true}`))
			files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{{Path: foreign}: true}}
			foreignFile, err := files.Read(ClientTarget{Path: foreign})
			if err != nil {
				t.Fatal(err)
			}
			foreignResource := OwnedResource{Kind: ResourceClient, Client: ClientClaudeCode,
				Stamp: ResourceStamp{Path: foreign, Identity: foreignFile.Stamp.Identity, SHA256: foreignFile.Stamp.SHA256}}
			runtime, installation := before.Runtime, before.Installation
			runtime.Generation++
			installation.Generation = runtime.Generation
			installation.Resources = append(append([]OwnedResource(nil), installation.Resources...), foreignResource)
			raw, _ := json.Marshal(runtime)
			installation.RuntimeSHA256 = contentDigest(raw)
			now := effect.UpdatedAt.Add(time.Minute)
			before, err = state.PublishJournalled(before, runtime, installation, now)
			if err != nil {
				t.Fatal("fixture unrelated ownership", err)
			}
			clock = func() time.Time { now = now.Add(time.Second); return now }
			store, _ := NewPrivateFileEffectJournal(state)
			journalBefore, _ := store.Load()
			result, err := finishOwnedFileQuarantineOwnership(context.Background(), state, effect.ID, clock, func() error { return nil }, nil)
			if err != nil || !result.publicationDispatched || !result.committed {
				t.Fatal("metadata-only completion", err)
			}
			after, err := state.Load()
			expectedRuntime := before.Runtime
			expectedRuntime.Generation++
			if err != nil || after.Runtime != expectedRuntime || !reflect.DeepEqual(after.Installation.Resources, []OwnedResource{foreignResource}) {
				t.Fatal("metadata phase changed unrelated ownership/runtime", err)
			}
			journalAfter, err := store.Load()
			if err != nil || !reflect.DeepEqual(journalBefore, journalAfter) {
				t.Fatal("metadata phase rewrote native receipts", err)
			}
			access := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{source.Target: true}}
			decision, err := observeOwnedFileQuarantine(access, effect)
			if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe {
				t.Fatal("metadata phase changed quarantined file", err)
			}
			foreignAfter, err := files.Read(ClientTarget{Path: foreign})
			if err != nil || !sameClientFile(foreignFile, foreignAfter) {
				t.Fatal("metadata phase changed unrelated client file", err)
			}
			for _, folder := range []string{"auth", "recovery"} {
				if raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, folder, "quarantine-retained-key")); err != nil || string(raw) != "opaque "+folder+" fixture key" {
					t.Fatal("metadata phase changed protected key")
				}
			}
			if _, err := finishOwnedFileQuarantineOwnership(context.Background(), state, effect.ID, clock, func() error { return nil }, nil); err == nil {
				t.Fatal("forgotten ownership was republished")
			}
		})
	}
}

func TestOwnedFileQuarantineOwnershipRejectsUncommittedChangedAndCancelledEvidence(t *testing.T) {
	for _, mode := range []string{"no-receipt", "native-unknown", "changed-retained", "new-source", "replaced-directory", "declined", "cancelled", "unknown-id", "rewound-clock"} {
		t.Run(mode, func(t *testing.T) {
			state, before, source, clock := ownedQuarantineFixture(t, ResourceManifest)
			var effect OwnedFileQuarantineEffect
			if mode != "no-receipt" {
				var hook func(string) error
				if mode == "native-unknown" {
					hook = func(point string) error {
						if point == "native-move-returned" {
							return ErrStateDurability
						}
						return nil
					}
				}
				result, err := quarantineOwnedFileWithHooks(context.Background(), state, ResourceManifest, quarantineFixtureID, clock, func() error { return nil }, nil, hook)
				if (err != nil) != (mode == "native-unknown") {
					t.Fatal("native fixture checkpoint", err)
				}
				effect = result.effect
			}
			directory := quarantineDirectory(source.Target.Path, quarantineFixtureID)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			id, guard := quarantineFixtureID, func() error { return nil }
			switch mode {
			case "changed-retained":
				writeFixture(t, path.Join(directory, quarantineRetainedName), []byte("later edit"))
			case "new-source":
				writeFixture(t, source.Target.Path, []byte("new unrelated source"))
			case "replaced-directory":
				if os.Rename(directory, directory+".kept") != nil || os.Mkdir(directory, 0o700) != nil {
					t.Fatal("fixture directory replacement")
				}
			case "declined":
				guard = func() error { return errors.New("DO-NOT-ECHO") }
			case "cancelled":
				cancel()
			case "unknown-id":
				id = "effect-v1." + strings.Repeat("a", 32)
			case "rewound-clock":
				clock = func() time.Time { return effect.UpdatedAt.Add(-time.Second) }
			}
			store, _ := NewPrivateFileEffectJournal(state)
			journalBefore, _ := store.Load()
			result, err := finishOwnedFileQuarantineOwnership(ctx, state, id, clock, guard, nil)
			if err == nil || result.publicationDispatched || result.committed || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("unproved metadata update dispatched", err)
			}
			after, loadErr := state.Load()
			journalAfter, journalErr := store.Load()
			if loadErr != nil || journalErr != nil || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(journalBefore, journalAfter) {
				t.Fatal("metadata preflight changed protected state")
			}
		})
	}
}

func TestOwnedFileQuarantineOwnershipCheckpointFailuresKeepNativeReceiptAndPartialPair(t *testing.T) {
	for _, point := range []string{"ownership:before-publication", "pair:intent", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:prepared", "pair:installation.json:after", "pair:commit:before", "pair:commit:after", "ownership:committed"} {
		t.Run(point, func(t *testing.T) {
			state, before, source, effect, clock := completedQuarantineFixture(t, ResourceManifest)
			store, _ := NewPrivateFileEffectJournal(state)
			journalBefore, _ := store.Load()
			injected := false
			result, err := finishOwnedFileQuarantineOwnership(context.Background(), state, effect.ID, clock, func() error { return nil }, func(stage string) error {
				if stage == point {
					injected = true
					return errors.New("DO-NOT-ECHO")
				}
				return nil
			})
			if !injected || err == nil || result.committed || strings.Contains(err.Error(), "DO-NOT-ECHO") || result.publicationDispatched != (point != "ownership:before-publication") {
				t.Fatal("failed checkpoint claimed success or leaked details", err)
			}
			state.mu.Lock()
			pair, _, pairErr := readInitialPublication(state.directory, state.platform)
			journalErr := quarantineOwnershipJournalUnchangedLocked(state, journalBefore)
			state.mu.Unlock()
			if pairErr != nil || journalErr != nil || (pair.Phase == EffectCommitted) != (point == "ownership:before-publication" || point == "pair:commit:after" || point == "ownership:committed") {
				t.Fatal("partial pair lost durable before/commit evidence", pairErr, journalErr)
			}
			if result.publicationDispatched && (pair.Before == nil || pair.Before.Runtime != before.Runtime || !reflect.DeepEqual(pair.Before.Installation, before.Installation)) {
				t.Fatal("partial pair lost original ownership before-image")
			}
			access := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{source.Target: true}}
			decision, err := observeOwnedFileQuarantine(access, effect)
			if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe {
				t.Fatal("metadata failure moved/restored native file", err)
			}
		})
	}
}

func TestOwnedFileQuarantineOwnershipRevalidatesConsentAndNativeProofAtPrivatePairCheckpoints(t *testing.T) {
	for _, mode := range []string{"expired", "cancelled", "changed-retained", "new-source", "journal-replaced"} {
		t.Run(mode, func(t *testing.T) {
			state, before, source, effect, _ := completedQuarantineFixture(t, ResourceManifest)
			store, _ := NewPrivateFileEffectJournal(state)
			journal, _ := store.Load()
			now := effect.UpdatedAt.Add(time.Minute)
			deadline := effect.CreatedAt.Add(15 * time.Minute)
			clock := func() time.Time { return now }
			guard := func() error {
				if !now.Before(deadline) {
					return ErrSetupApproval
				}
				return nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			injected := false
			result, err := finishOwnedFileQuarantineOwnership(ctx, state, effect.ID, clock, guard, func(point string) error {
				if point != "pair:runtime.json:prepared" {
					return nil
				}
				injected = true
				switch mode {
				case "expired":
					now = deadline
				case "cancelled":
					cancel()
				case "changed-retained":
					writeFixture(t, path.Join(quarantineDirectory(source.Target.Path, effect.ID), quarantineRetainedName), []byte("later quarantine edit"))
				case "new-source":
					writeFixture(t, source.Target.Path, []byte("new source remains"))
				case "journal-replaced":
					name := path.Join(before.Runtime.StateDir, "setup", journalFile)
					raw, err := os.ReadFile(name)
					if err != nil || os.Rename(name, name+".kept") != nil {
						t.Fatal("fixture journal replacement")
					}
					writeFixture(t, name, raw)
				}
				return nil
			})
			if !injected || err == nil || result.committed || !result.publicationDispatched {
				t.Fatal("private-pair checkpoint bypassed fresh proof/consent", err)
			}
			state.mu.Lock()
			pair, _, pairErr := readInitialPublication(state.directory, state.platform)
			journalErr := quarantineOwnershipJournalUnchangedLocked(state, journal)
			state.mu.Unlock()
			if pairErr != nil || pair.Phase != EffectIntent || pair.Before == nil || !reflect.DeepEqual(pair.Before.Installation, before.Installation) || (journalErr != nil) != (mode == "journal-replaced") {
				t.Fatal("failed fresh proof did not retain before pair/history", pairErr, journalErr)
			}
			if _, err := state.Load(); err == nil {
				t.Fatal("partial private pair was silently promoted to healthy state")
			}
			if mode == "new-source" {
				if raw, err := os.ReadFile(source.Target.Path); err != nil || string(raw) != "new source remains" {
					t.Fatal("metadata phase cleaned a replacement source")
				}
			}
		})
	}
}
