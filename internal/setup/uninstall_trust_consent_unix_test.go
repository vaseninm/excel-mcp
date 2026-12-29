//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func trustRemovalClock(at time.Time) func() time.Time {
	return func() time.Time { at = at.Add(time.Second); return at }
}

func trustRemovalChoice(preview SSLTrustRemovalPreview, sha string) SSLTrustRemovalChoice {
	return SSLTrustRemovalChoice{Version: ModelVersion, Action: "approve-ssl-removal", PlanID: preview.PlanID, PreviewSHA256: sha, ApproveRemoval: true, NoConcurrentTrustEdits: true}
}

func TestSSLTrustRemovalConsentExactBoundedApprovalHasNoEffects(t *testing.T) {
	_, state, before, store, native, target := uninstallTrustFixture(t)
	clock := trustRemovalClock(target.NotAfter.Add(time.Hour))
	native.current.SystemSSLVerified = false
	journalBefore, _ := store.Load()
	session, preview, sha, err := BeginSSLTrustRemovalConsent(context.Background(), state, native, clock, distinctAdditionRandom())
	if err != nil || preview.Domain != "user" || preview.Purpose != "ssl" || preview.Hostname != "127.0.0.1" || preview.Fingerprint != target.Fingerprint || preview.RecordSHA256 != native.current.Proof.RecordSHA256 || preview.Scope != "remove-owned-user-ssl-record-only" || preview.ExpiresAt.Sub(preview.CreatedAt) != 15*time.Minute || !preview.CreatedAt.After(preview.CANotAfter) || !preview.NoAtomicTrustCAS {
		t.Fatal("exact expired-record removal preview missing or broadened", err)
	}
	approved, err := ApproveSSLTrustRemoval(context.Background(), state, session, trustRemovalChoice(preview, sha), clock)
	if err != nil || approved == nil || approved.review.proof != native.current.Proof || approved.expiresAt != preview.ExpiresAt || approved.createdAt != preview.CreatedAt || approved.approvedAt.Before(preview.CreatedAt) || !approved.noConcurrentTrustEdits || native.writes != 0 {
		t.Fatal("exact separate consent failed or became native write", err)
	}
	for _, private := range []any{session, approved} {
		raw, _ := json.Marshal(private)
		if !strings.Contains(string(raw), "[INTERNAL]") || strings.Contains(string(raw), preview.Fingerprint) || strings.Contains(fmt.Sprintf("%#v", private), preview.RecordSHA256) {
			t.Fatal("private authority leaked or serialized an executable plan")
		}
	}
	if _, err := ApproveSSLTrustRemoval(context.Background(), state, session, trustRemovalChoice(preview, sha), clock); !errors.Is(err, ErrTrustConsent) {
		t.Fatal("consent owner session reused", err)
	}
	loaded, _ := state.Load()
	journalAfter, _ := store.Load()
	if !reflect.DeepEqual(loaded, before) || !reflect.DeepEqual(journalAfter, journalBefore) || native.writes != 0 {
		t.Fatal("approval alone changed trust/private state/receipts")
	}
}

func TestSSLTrustRemovalConsentDeclineCorrelationExpiryAndFreshProof(t *testing.T) {
	for _, mode := range []string{"decline", "cancel", "generic-effects", "no-concurrency-ack", "wrong-id", "wrong-digest", "public-preview-mutated", "expired", "clock-rewind", "context-cancelled", "changed-record", "native-unavailable", "expired-during-observation", "changed-generation"} {
		t.Run(mode, func(t *testing.T) {
			_, state, before, store, native, _ := uninstallTrustFixture(t)
			clock := trustRemovalClock(before.Installation.UpdatedAt)
			session, preview, sha, err := BeginSSLTrustRemovalConsent(context.Background(), state, native, clock, distinctAdditionRandom())
			if err != nil {
				t.Fatal(err)
			}
			choice := trustRemovalChoice(preview, sha)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			declined := mode == "decline" || mode == "cancel"
			expired := false
			baseClock := clock
			clock = func() time.Time {
				if expired {
					return preview.ExpiresAt
				}
				return baseClock()
			}
			switch mode {
			case "decline":
				choice.ApproveRemoval = false
			case "cancel":
				choice.Action, choice.ApproveRemoval = "cancel", false
			case "generic-effects":
				choice.Action = "approve-effects"
			case "no-concurrency-ack":
				choice.NoConcurrentTrustEdits = false
			case "wrong-id":
				choice.PlanID = "install-v1." + strings.Repeat("c", 32)
			case "wrong-digest":
				choice.PreviewSHA256 = strings.Repeat("b", 64)
			case "public-preview-mutated":
				preview.Domain, preview.Fingerprint = "system", strings.Repeat("f", 64)
				raw, _ := json.Marshal(preview)
				choice.PreviewSHA256 = contentDigest(raw)
			case "expired":
				expired = true
			case "clock-rewind":
				clock = func() time.Time { return preview.CreatedAt }
			case "context-cancelled":
				cancel()
			case "changed-record":
				native.current.Proof.RecordIdentity = "native:changed-record"
			case "native-unavailable":
				native.observeErr = errors.New("sensitive OS error")
			case "expired-during-observation":
				native.observeHook = func() { expired = true }
			case "changed-generation":
				rt, installation := nextPrivatePair(t, before, before.Installation.UpdatedAt.Add(time.Minute))
				if _, err := state.PublishJournalled(before, rt, installation, installation.UpdatedAt); err != nil {
					t.Fatal(err)
				}
			}
			beforeAttempt, _ := state.Load()
			journalBefore, _ := store.Load()
			approved, err := ApproveSSLTrustRemoval(ctx, state, session, choice, clock)
			if approved != nil || declined && err != nil || !declined && err == nil || err != nil && strings.Contains(err.Error(), "sensitive") || native.writes != 0 {
				t.Fatal("decline/fault granted broad, stale or uncorrelated consent", err)
			}
			loaded, _ := state.Load()
			journalAfter, _ := store.Load()
			if !reflect.DeepEqual(loaded, beforeAttempt) || !reflect.DeepEqual(journalAfter, journalBefore) {
				t.Fatal("refused approval changed installation/receipt")
			}
			if _, err := ApproveSSLTrustRemoval(context.Background(), state, session, trustRemovalChoice(session.native.preview, sha), baseClock); !errors.Is(err, ErrTrustConsent) {
				t.Fatal("refused owner session became reusable", err)
			}
		})
	}
}

func TestSSLTrustRemovalConsentPreviewEntropyDoesNotRefreshLifetimeOrChangedProof(t *testing.T) {
	for _, mode := range []string{"slow", "cancel", "clock-rewind", "changed-record", "no-entropy"} {
		t.Run(mode, func(t *testing.T) {
			_, state, before, store, native, _ := uninstallTrustFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			now := before.Installation.UpdatedAt.Add(time.Minute)
			created := now
			clock := func() time.Time { return now }
			reader := &additionEntropyReader{source: distinctAdditionRandom(), after: func() {
				switch mode {
				case "slow":
					now = created.Add(15 * time.Minute)
				case "cancel":
					cancel()
				case "clock-rewind":
					now = created.Add(-time.Second)
				case "changed-record":
					native.current.Proof.RecordSHA256 = strings.Repeat("e", 64)
				}
			}}
			if mode == "no-entropy" {
				reader.source = bytes.NewReader(nil)
			}
			journalBefore, _ := store.Load()
			session, _, _, err := BeginSSLTrustRemovalConsent(ctx, state, native, clock, reader)
			if session != nil || err == nil || native.writes != 0 {
				t.Fatal("slow/cancelled/changed discovery refreshed consent", err)
			}
			loaded, _ := state.Load()
			journalAfter, _ := store.Load()
			if !reflect.DeepEqual(loaded, before) || !reflect.DeepEqual(journalAfter, journalBefore) {
				t.Fatal("failed preview performed effect")
			}
		})
	}
}

func TestSSLTrustRemovalConsentValueCopiesApproveAtMostOnce(t *testing.T) {
	_, state, before, _, native, _ := uninstallTrustFixture(t)
	clock := trustRemovalClock(before.Installation.UpdatedAt)
	session, preview, sha, err := BeginSSLTrustRemovalConsent(context.Background(), state, native, clock, distinctAdditionRandom())
	if err != nil {
		t.Fatal(err)
	}
	copy := *session
	var group sync.WaitGroup
	results := make(chan bool, 2)
	for _, current := range []*SSLTrustRemovalSession{session, &copy} {
		group.Add(1)
		go func(current *SSLTrustRemovalSession) {
			defer group.Done()
			approved, err := ApproveSSLTrustRemoval(context.Background(), state, current, trustRemovalChoice(preview, sha), clock)
			results <- err == nil && approved != nil
		}(current)
	}
	group.Wait()
	close(results)
	accepted := 0
	for ok := range results {
		if ok {
			accepted++
		}
	}
	if accepted != 1 || native.writes != 0 {
		t.Fatal("copied session approved multiple times or dispatched an effect")
	}
}
