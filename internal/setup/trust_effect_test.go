package setup

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func testTrustEffect() TrustEffect {
	now := testNow()
	target := TrustTarget{InstallationID: testRuntime().InstallationID, Certificate: ResourceStamp{Path: testRuntime().TLS.CA, Identity: "dev:ca-inode", SHA256: strings.Repeat("a", 64)},
		Fingerprint: strings.Repeat("b", 64), UserID: 501, Domain: "user", Purpose: "ssl", Hostname: "127.0.0.1", NotBefore: now.Add(-time.Minute), NotAfter: now.Add(30 * 24 * time.Hour)}
	return TrustEffect{ID: trustModelID, Generation: 1, RuntimeSHA256: strings.Repeat("c", 64), Target: target, Consent: TrustConsent{Target: target, ApprovedAt: now},
		Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
}

const trustModelID = "effect-v1.abcdefabcdefabcdefabcdefabcdefab"

func TestTrustEffectStrictModelsAndLostReceiptClassification(t *testing.T) {
	effect := testTrustEffect()
	if effect.Validate() != nil {
		t.Fatal("valid trust effect rejected")
	}
	for _, mutation := range []func(*TrustEffect){
		func(e *TrustEffect) { e.Target.Domain = "system" },
		func(e *TrustEffect) { e.Target.Purpose = "any" },
		func(e *TrustEffect) { e.Target.Hostname = "localhost" },
		func(e *TrustEffect) { e.Target.Fingerprint = "invalid" },
		func(e *TrustEffect) { e.Target.Certificate.Identity = "" },
		func(e *TrustEffect) { e.Consent.Target.Fingerprint = strings.Repeat("e", 64) },
		func(e *TrustEffect) { e.Consent.ApprovedAt = e.CreatedAt.Add(time.Second) },
		func(e *TrustEffect) { e.Before = TrustProof{CertificatePresent: true} },
		func(e *TrustEffect) { e.Before.NarrowSSL = true },
		func(e *TrustEffect) { e.Phase = EffectCommitted },
		func(e *TrustEffect) { e.Phase = "ready" },
	} {
		bad := effect
		mutation(&bad)
		if bad.Validate() == nil {
			t.Fatal("unsafe trust model accepted")
		}
	}
	trusted := TrustProof{CertificatePresent: true, CertificateIdentity: "native:cert", RecordPresent: true, RecordIdentity: "native:trust", RecordSHA256: strings.Repeat("d", 64), NarrowSSL: true}
	for _, candidate := range []struct {
		proof TrustProof
		phase EffectPhase
	}{
		{TrustProof{}, EffectNotApplied}, {trusted, EffectUnknown},
		{TrustProof{CertificatePresent: true, CertificateIdentity: "native:cert"}, EffectUnknown},
	} {
		decision, err := ReconcileTrustEffect(effect, candidate.proof, effect.UpdatedAt)
		if err != nil || decision.Phase != candidate.phase || decision.RetrySafe {
			t.Fatal(decision, err)
		}
	}
	effect.After, effect.Phase = &trusted, EffectCommitted
	decision, err := ReconcileTrustEffect(effect, trusted, effect.UpdatedAt.Add(40*24*time.Hour))
	if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe {
		t.Fatal("historical expiry destroyed receipt", decision, err)
	}
	changed := trusted
	changed.RecordIdentity = "native:replacement"
	decision, err = ReconcileTrustEffect(effect, changed, effect.UpdatedAt)
	if err != nil || decision.Phase != EffectConflict || decision.RetrySafe {
		t.Fatal(decision, err)
	}
}

func TestTrustJournalStrictDecodeCombinedCapacityAndSingleBoundary(t *testing.T) {
	effect := testTrustEffect()
	journal := FileEffectJournal{Version: ModelVersion, InstallationID: effect.Target.InstallationID, Generation: effect.Generation, Sequence: 1,
		UpdatedAt: effect.UpdatedAt, Effects: []FileEffect{}, Trusts: []TrustEffect{effect}}
	raw, _ := json.Marshal(journal)
	if _, err := ReadFileEffectJournal(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		strings.Replace(string(raw), `"trust_effects":`, `"unknown_effects":`, 1),
		strings.Replace(string(raw), `"domain":"user"`, `"domain":"system"`, 1),
		strings.Replace(string(raw), `"domain":"user"`, `"domain":"user","domain":"user"`, 1),
		string(raw) + `{}`, strings.Repeat(" ", MaxDocumentBytes+1),
	} {
		if _, err := ReadFileEffectJournal(strings.NewReader(input)); err == nil {
			t.Fatal("invalid trust journal accepted")
		}
	}
	duplicate := journal
	duplicate.Effects = []FileEffect{testFileEffect()}
	duplicate.Effects[0].ID = effect.ID
	if duplicate.Validate() == nil {
		t.Fatal("duplicate cross-kind identity accepted")
	}
	before := journal
	next := before
	next.Sequence++
	next.UpdatedAt = next.UpdatedAt.Add(time.Second)
	next.Trusts = append([]TrustEffect(nil), before.Trusts...)
	next.Trusts[0].Phase, next.Trusts[0].UpdatedAt = EffectNotApplied, next.UpdatedAt
	if !validJournalAdvance(before, next) {
		t.Fatal("valid reconciliation rejected")
	}
	file := testFileEffect()
	file.CreatedAt, file.UpdatedAt = next.UpdatedAt, next.UpdatedAt
	next.Effects = []FileEffect{file}
	if validJournalAdvance(before, next) {
		t.Fatal("combined file and trust checkpoint accepted")
	}
	full := journal
	full.Trusts[0].Phase = EffectNotApplied
	for i := 0; i < MaxFileEffects; i++ {
		file := testFileEffect()
		file.ID = "effect-v1." + strings.Repeat("0", 30) + string("0123456789abcdef"[i/16]) + string("0123456789abcdef"[i%16])
		file.Path = "/Users/fixture/client-" + string(rune('A'+i)) + "/config.toml"
		full.Effects = append(full.Effects, file)
	}
	if full.Validate() == nil {
		t.Fatal("trust excluded from shared capacity")
	}
}

func FuzzTrustEffectJournalDecode(f *testing.F) {
	effect := testTrustEffect()
	raw, _ := json.Marshal(FileEffectJournal{Version: ModelVersion, InstallationID: effect.Target.InstallationID, Generation: 1, Sequence: 1,
		UpdatedAt: effect.UpdatedAt, Effects: []FileEffect{}, Trusts: []TrustEffect{effect}})
	f.Add(raw)
	f.Add([]byte(`{"trust_effects":[{"purpose":"all"}]}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		journal, err := ReadFileEffectJournal(bytes.NewReader(data))
		if err == nil && journal.Validate() != nil {
			t.Fatal("decoder accepted invalid trust journal")
		}
	})
}
