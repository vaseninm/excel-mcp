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
	"sync"
	"testing"
	"time"
)

func TestUninstallQuarantinedFileOwnershipCreatesOnlyExactMetadata(t *testing.T) {
	for _, kind := range []ResourceKind{ResourceService, ResourceManifest} {
		t.Run(string(kind), func(t *testing.T) {
			state, before, source, observer, now := ownedFileRecoveryFixture(t, kind, "ownership:before-publication")
			session, preview, digest, err := BeginUninstallQuarantinedFileOwnership(context.Background(), state, observer, func() time.Time { return *now }, distinctAdditionRandom())
			if err != nil || preview.Scope != "committed-quarantine-ownership-only" || preview.Generation != before.Runtime.Generation+1 {
				t.Fatal("fresh metadata preview", err)
			}
			journal := session.native.review.journal
			effect := session.native.review.effect
			result, err := CompleteApprovedUninstallQuarantinedFileOwnership(context.Background(), state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
			if err != nil || !result.Confirmed || !result.PublicationDispatched || result.OwnershipPending {
				t.Fatal("metadata-only completion", result, err)
			}
			after, err := state.Load()
			if err != nil || after.Runtime.Generation != before.Runtime.Generation+1 || after.Runtime.TLS != before.Runtime.TLS ||
				!reflect.DeepEqual(after.Installation.Resources, before.Installation.Resources[1:]) {
				t.Fatal("unrelated metadata changed", err)
			}
			store, _ := NewPrivateFileEffectJournal(state)
			actual, err := store.Load()
			if err != nil || !reflect.DeepEqual(actual, journal) {
				t.Fatal("native journal changed", err)
			}
			retained, err := os.ReadFile(path.Join(quarantineDirectory(effect.Path, effect.ID), quarantineRetainedName))
			if err != nil || !bytes.Equal(retained, source.Data) {
				t.Fatal("retained file changed")
			}
			if _, err := os.Stat(source.Target.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("native move replayed")
			}
			for _, folder := range []string{"auth", "recovery"} {
				raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, folder, "quarantine-retained-key"))
				if err != nil || string(raw) != "opaque "+folder+" fixture key" {
					t.Fatal("keys changed")
				}
			}
			if _, _, _, err := BeginUninstallQuarantinedFileOwnership(context.Background(), state, observer, func() time.Time { return *now }, distinctAdditionRandom()); err == nil {
				t.Fatal("completed ownership removal was offered again")
			}
		})
	}
}

func TestUninstallQuarantinedFileOwnershipInterruptedPairNeedsFreshRecordedScope(t *testing.T) {
	for _, point := range []string{"pair:intent", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:prepared", "pair:installation.json:after", "pair:commit:before", "pair:commit:after"} {
		t.Run(point, func(t *testing.T) {
			state, _, _, observer, now := ownedFileRecoveryFixture(t, ResourceManifest, "ownership:before-publication")
			session, preview, digest, err := BeginUninstallQuarantinedFileOwnership(context.Background(), state, observer, func() time.Time { return *now }, distinctAdditionRandom())
			if err != nil {
				t.Fatal(err)
			}
			session.native.checkpoint = func(stage string) error {
				if stage == point {
					return ErrStateDurability
				}
				return nil
			}
			result, err := CompleteApprovedUninstallQuarantinedFileOwnership(context.Background(), state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
			if err == nil || result.Confirmed || !result.OwnershipPending {
				t.Fatal("interruption incorrectly acknowledged", result, err)
			}
			if _, err := CompleteApprovedUninstallQuarantinedFileOwnership(context.Background(), state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now }); err == nil {
				t.Fatal("failed approval reused")
			}
			fresh, preview, digest := beginOwnedFileRecovery(t, state, observer, now)
			result, err = RecoverApprovedUninstallOwnedFile(context.Background(), state, fresh, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
			if err != nil || !result.Confirmed {
				t.Fatal("fresh recorded continuation failed", result, err)
			}
		})
	}
}

func TestUninstallQuarantinedFileOwnershipRejectsChangedPrerequisitesAndScope(t *testing.T) {
	for _, issue := range []string{"expiry", "cancel", "loaded-job", "retained-edit", "new-source", "journal-replaced", "pair-replaced", "wrong-scope"} {
		t.Run(issue, func(t *testing.T) {
			state, before, source, observer, now := ownedFileRecoveryFixture(t, ResourceManifest, "ownership:before-publication")
			session, preview, digest, err := BeginUninstallQuarantinedFileOwnership(context.Background(), state, observer, func() time.Time { return *now }, distinctAdditionRandom())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch issue {
			case "expiry":
				*now = preview.ExpiresAt
			case "cancel":
				cancel()
			case "loaded-job":
				observer.value = ServiceObservation{Loaded: true, ProcessID: 7}
			case "retained-edit":
				effect := session.native.review.effect
				writeFixture(t, path.Join(quarantineDirectory(effect.Path, effect.ID), quarantineRetainedName), []byte("owner edit"))
			case "new-source":
				writeFixture(t, source.Target.Path, []byte("user file"))
			case "journal-replaced", "pair-replaced":
				target := path.Join(before.Runtime.StateDir, initialPublicationFile)
				if issue == "journal-replaced" {
					target = path.Join(before.Runtime.StateDir, "setup", journalFile)
				}
				raw, _ := os.ReadFile(target)
				if os.Rename(target, target+"-original") != nil {
					t.Fatal("replacement fixture")
				}
				writeFixture(t, target, raw)
			}
			var result UninstallOwnedFileRecoveryResult
			if issue == "wrong-scope" {
				result, err = RecoverApprovedUninstallOwnedFile(ctx, state, &UninstallOwnedFileRecoverySession{native: session.native}, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
			} else {
				result, err = CompleteApprovedUninstallQuarantinedFileOwnership(ctx, state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
			}
			if err == nil || result.Confirmed || result.PublicationDispatched {
				t.Fatal("unproved metadata authority", result, err)
			}
		})
	}
}

func TestUninstallQuarantinedFileOwnershipCopiedSessionExecutesOnce(t *testing.T) {
	state, _, _, observer, now := ownedFileRecoveryFixture(t, ResourceManifest, "ownership:before-publication")
	session, preview, digest, err := BeginUninstallQuarantinedFileOwnership(context.Background(), state, observer, func() time.Time { return *now }, distinctAdditionRandom())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(session)
	if string(raw) != `"quarantined file ownership session [INTERNAL]"` {
		t.Fatal("session leaked")
	}
	copySession := *session
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, current := range []*UninstallQuarantinedFileOwnershipSession{session, &copySession} {
		wg.Add(1)
		go func(current *UninstallQuarantinedFileOwnershipSession) {
			defer wg.Done()
			_, err := CompleteApprovedUninstallQuarantinedFileOwnership(context.Background(), state, current, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
			results <- err
		}(current)
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatal("approval reused", successes)
	}
}
