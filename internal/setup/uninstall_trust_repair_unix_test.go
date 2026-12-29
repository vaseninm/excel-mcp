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
	"strings"
	"testing"
	"time"
)

func committedSSLRemovalFixture(t *testing.T) (Platform, *PrivateState, Snapshot, *macTrustFixture, func() time.Time) {
	t.Helper()
	platform, state, before, _, native, _ := uninstallTrustFixture(t)
	clock := trustRemovalClock(before.Installation.UpdatedAt)
	writer := &sslRemovalWriterFixture{macTrustFixture: native, t: t}
	approval := approveRemovalFixture(t, state, writer, clock)
	result, err := RemoveApprovedSSLTrust(context.Background(), state, approval, clock, distinctAdditionRandom())
	if err != nil || !result.RemovalCommitted || !result.OwnershipPending {
		t.Fatal("fixture removal receipt", err)
	}
	return platform, state, before, native, clock
}

func sslRepairChoice(preview SSLTrustOwnershipRepairPreview, sha string) SetupApplyChoice {
	return SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: sha, ApproveEffects: true}
}

func TestSSLTrustOwnershipRepairForgetsOnlyProvenResourceWithoutNativeWrite(t *testing.T) {
	platform, state, before, native, clock := committedSSLRemovalFixture(t)
	protected := firstPreparationProtectedFiles(t, before)
	record, recordStamp, _ := readSSLTrustRemoval(state)
	store, _ := NewPrivateFileEffectJournal(state)
	journalBefore, _ := store.Load()
	// Fresh metadata consent may be after the old native-removal consent expires.
	clock = trustRemovalClock(record.Consent.ExpiresAt.Add(time.Hour))
	session, preview, sha, err := BeginSSLTrustOwnershipRepair(context.Background(), state, native, clock, distinctAdditionRandom())
	if err != nil || preview.Scope != "committed-ssl-removal-ownership-only" || preview.Fingerprint != record.Consent.Target.Fingerprint || preview.ExpiresAt.Sub(preview.CreatedAt) != 15*time.Minute {
		t.Fatal("metadata-only receipt preview", err)
	}
	raw, _ := json.Marshal(session)
	if bytes.Contains(raw, []byte(preview.Fingerprint)) || !bytes.Contains(raw, []byte("[INTERNAL]")) {
		t.Fatal("metadata session authority escaped")
	}
	result, err := RepairApprovedSSLTrustOwnership(context.Background(), state, session, sslRepairChoice(preview, sha), clock)
	if err != nil || result.OwnershipPending || !result.RemovalCommitted || result.NativeDispatched || result.EffectPending || native.writes != 1 {
		t.Fatal("metadata repair fabricated native work or failed", err)
	}
	after, err := state.Load()
	if err != nil || after.Runtime.Generation != before.Runtime.Generation+1 || after.Runtime.TLS != before.Runtime.TLS || after.Runtime.Listen != before.Runtime.Listen || len(after.Installation.Resources) != len(before.Installation.Resources)-1 {
		t.Fatal("wrong metadata generation or resource changes", err)
	}
	for _, resource := range after.Installation.Resources {
		if resource.Kind == ResourceTrust {
			t.Fatal("removed SSL record still owned")
		}
	}
	retained, stamp, err := readSSLTrustRemoval(state)
	journalAfter, _ := store.Load()
	if err != nil || !reflect.DeepEqual(retained, record) || stamp != recordStamp || !reflect.DeepEqual(journalBefore, journalAfter) {
		t.Fatal("metadata repair changed historical removal/install receipts", err)
	}
	checkPairProtected(t, protected)
	if _, err := RepairApprovedSSLTrustOwnership(context.Background(), state, session, sslRepairChoice(preview, sha), clock); err == nil {
		t.Fatal("metadata session replayed")
	}
	if state.Close() != nil {
		t.Fatal("close fixture state")
	}
	recovery, err := OpenPrivatePublicationRecovery(platform, nil)
	if err != nil {
		t.Fatal("strict recovery rejected bound removal history", err)
	}
	defer recovery.Close()
	if loaded, err := recovery.Load(); err != nil || !reflect.DeepEqual(loaded, after) {
		t.Fatal("recovery adopted a different committed pair", err)
	}
}

func TestSSLTrustOwnershipRepairRefusesUnprovenMissingOrChangedNativeState(t *testing.T) {
	for _, mode := range []string{"no-receipt", "intent-only", "certificate-replaced", "certificate-missing", "SSL-recreated", "foreign-domain", "native-error", "edited-resource", "changed-receipt", "symlink-receipt", "expired-consent", "clock-rewind", "cancelled", "wrong-id", "wrong-digest", "decline"} {
		t.Run(mode, func(t *testing.T) {
			_, state, before, native, clock := committedSSLRemovalFixture(t)
			session, preview, sha, err := BeginSSLTrustOwnershipRepair(context.Background(), state, native, clock, distinctAdditionRandom())
			if err != nil {
				t.Fatal(err)
			}
			choice := sslRepairChoice(preview, sha)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			filename := path.Join(before.Runtime.StateDir, sslTrustRemovalFile)
			switch mode {
			case "no-receipt":
				if os.Rename(filename, filename+".fixture-saved") != nil {
					t.Fatal("fixture receipt rename")
				}
			case "intent-only", "changed-receipt":
				record := session.native.record
				if mode == "intent-only" {
					record.Phase, record.After = EffectIntent, nil
				} else {
					record.ID = serviceEffectID("f")
				}
				raw, _ := json.Marshal(record)
				writeFixture(t, filename, raw)
			case "symlink-receipt":
				if os.Rename(filename, filename+".fixture-saved") != nil || os.Symlink(filename+".fixture-saved", filename) != nil {
					t.Fatal("fixture receipt symlink")
				}
			case "certificate-replaced":
				native.current.Proof.CertificateIdentity = "native:reimport"
			case "certificate-missing":
				native.current.Proof = TrustProof{}
			case "SSL-recreated":
				native.current = macTrustedObservation(session.native.record.Consent.Target)
			case "foreign-domain":
				native.current.ForeignDomainRecord = true
			case "native-error":
				native.observeErr = errors.New("DO-NOT-ECHO")
			case "edited-resource":
				rt, install := nextPrivatePair(t, before, before.Installation.UpdatedAt.Add(time.Minute))
				install.Resources = append([]OwnedResource(nil), install.Resources...)
				install.Resources[0].Stamp.Identity = "native:edited-resource"
				if _, err := state.PublishJournalled(before, rt, install, install.UpdatedAt); err != nil {
					t.Fatal(err)
				}
			case "expired-consent":
				clock = func() time.Time { return preview.ExpiresAt }
			case "clock-rewind":
				clock = func() time.Time { return preview.CreatedAt }
			case "cancelled":
				cancel()
			case "wrong-id":
				choice.PlanID = "install-v1." + strings.Repeat("f", 32)
			case "wrong-digest":
				choice.PreviewSHA256 = strings.Repeat("e", 64)
			case "decline":
				choice.ApproveEffects = false
			}
			stateBefore, _ := state.Load()
			result, err := RepairApprovedSSLTrustOwnership(ctx, state, session, choice, clock)
			if mode == "decline" {
				if err != nil || !result.OwnershipPending {
					t.Fatal("decline changed ownership", err)
				}
			} else if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("unsafe repair accepted or leaked native data")
			}
			stateAfter, _ := state.Load()
			if native.writes != 1 || result.NativeDispatched || !reflect.DeepEqual(stateBefore, stateAfter) {
				t.Fatal("refused repair mutated private pair or SSL")
			}
			if _, err := RepairApprovedSSLTrustOwnership(context.Background(), state, session, sslRepairChoice(preview, sha), trustRemovalClock(preview.CreatedAt)); err == nil {
				t.Fatal("refused consent became reusable")
			}
		})
	}
}

func TestSSLTrustOwnershipPublicationFaultsKeepExactReceiptAndRecoveryKeys(t *testing.T) {
	for _, point := range []string{"pair:intent", "pair:runtime.json:before", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:prepared", "pair:installation.json:after", "pair:commit:before", "pair:commit:after"} {
		t.Run(point, func(t *testing.T) {
			platform, state, before, native, clock := committedSSLRemovalFixture(t)
			protected := firstPreparationProtectedFiles(t, before)
			record, stamp, _ := readSSLTrustRemoval(state)
			session, preview, sha, err := BeginSSLTrustOwnershipRepair(context.Background(), state, native, clock, distinctAdditionRandom())
			if err != nil {
				t.Fatal(err)
			}
			session.native.checkpoint = func(current string) error {
				if current == "ownership:"+point {
					return errors.New("DO-NOT-ECHO")
				}
				return nil
			}
			result, err := RepairApprovedSSLTrustOwnership(context.Background(), state, session, sslRepairChoice(preview, sha), clock)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || !result.OwnershipPending || native.writes != 1 {
				t.Fatal("metadata fault hid pending outcome or replayed SSL")
			}
			retained, afterStamp, err := readSSLTrustRemoval(state)
			if err != nil || !reflect.DeepEqual(retained, record) || afterStamp != stamp {
				t.Fatal("fault lost removal receipt", err)
			}
			checkPairProtected(t, protected)
			if state.Close() != nil {
				t.Fatal("close fixture state")
			}
			recovery, err := OpenPrivatePublicationRecovery(platform, nil)
			if err != nil {
				t.Fatal("bound removal receipt blocked private-pair recovery", err)
			}
			defer recovery.Close()
			_, rtDecision, installDecision, err := recovery.InitialPublicationStatus()
			if err != nil || rtDecision.Phase == EffectConflict || installDecision.Phase == EffectConflict || native.writes != 1 {
				t.Fatal("read-only recovery altered/classified wrong native effect", err)
			}
			session, preview, sha, err = BeginSSLTrustOwnershipRepair(context.Background(), recovery, native, clock, distinctAdditionRandom())
			if err != nil || !session.native.resume {
				t.Fatal("exact ownership continuation unavailable", err)
			}
			result, err = RepairApprovedSSLTrustOwnership(context.Background(), recovery, session, sslRepairChoice(preview, sha), clock)
			if err != nil || result.OwnershipPending || result.NativeDispatched || native.writes != 1 {
				t.Fatal("metadata continuation replayed native removal or failed", err)
			}
			after, err := recovery.Load()
			if err != nil || after.Runtime.Generation != before.Runtime.Generation+1 || len(after.Installation.Resources) != len(before.Installation.Resources)-1 {
				t.Fatal("continuation changed generation/resource scope", err)
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestSSLTrustRemovalRecordRejectsMalformedAndUnboundRecovery(t *testing.T) {
	platform, state, before, _, _ := committedSSLRemovalFixture(t)
	record, _, _ := readSSLTrustRemoval(state)
	for _, mode := range []string{"version", "runtime-digest", "future-install-generation", "changed-before", "changed-resource", "changed-target", "missing-after", "certificate-removed", "record-still-present", "consent-too-long", "no-concurrency-ack", "commit-after-expiry", "intent-with-after", "phase"} {
		t.Run(mode, func(t *testing.T) {
			raw, _ := json.Marshal(record)
			var changed sslTrustRemovalRecord
			if json.Unmarshal(raw, &changed) != nil {
				t.Fatal("fixture clone")
			}
			switch mode {
			case "version":
				changed.Version++
			case "runtime-digest":
				changed.RuntimeSHA = strings.Repeat("f", 64)
			case "future-install-generation":
				changed.Install.Generation = changed.Runtime.Generation + 1
			case "changed-before":
				changed.Before.CertificateIdentity = "native:edited"
			case "changed-resource":
				changed.Resource.Stamp.Identity = "native:edited"
			case "changed-target":
				changed.Consent.Target.Hostname = "example.com"
			case "missing-after":
				changed.After = nil
			case "certificate-removed":
				*changed.After = TrustProof{}
			case "record-still-present":
				*changed.After = changed.Before
			case "consent-too-long":
				changed.Consent.ExpiresAt = changed.Consent.CreatedAt.Add(16 * time.Minute)
			case "no-concurrency-ack":
				changed.Consent.NoConcurrentTrustEdits = false
			case "commit-after-expiry":
				changed.UpdatedAt = changed.Consent.ExpiresAt
			case "intent-with-after":
				changed.Phase = EffectIntent
			case "phase":
				changed.Phase = "unsupported"
			}
			if changed.validate(platform) == nil {
				t.Fatal("invalid removal record accepted")
			}
		})
	}
	filename := path.Join(before.Runtime.StateDir, sslTrustRemovalFile)
	if state.Close() != nil {
		t.Fatal("close fixture state")
	}
	for _, mode := range []string{"unknown-field", "duplicate-key", "wrong-install-receipt", "uncommitted-runtime"} {
		t.Run(mode, func(t *testing.T) {
			changed := record
			raw, _ := json.Marshal(changed)
			switch mode {
			case "unknown-field":
				raw = append([]byte(`{"shell":"DO-NOT-ECHO",`), raw[1:]...)
			case "duplicate-key":
				raw = append([]byte(`{"version":1,`), raw[1:]...)
			case "wrong-install-receipt":
				changed.Install.ID = serviceEffectID("e")
				raw, _ = json.Marshal(changed)
			case "uncommitted-runtime":
				changed.Runtime.Generation++
				model, _ := json.Marshal(changed.Runtime)
				changed.RuntimeSHA = contentDigest(model)
				raw, _ = json.Marshal(changed)
			}
			writeFixture(t, filename, raw)
			recovery, err := OpenPrivatePublicationRecovery(platform, nil)
			if err == nil {
				recovery.Close()
				t.Fatal("recovery adopted malformed/unbound removal receipt")
			}
			if strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("private receipt leaked")
			}
		})
	}
}
