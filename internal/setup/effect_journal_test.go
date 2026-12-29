package setup

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func testFileEffect() FileEffect {
	now := time.Now().UTC()
	before := FileProof{Exists: true, Identity: "dev:inode-before", SHA256: strings.Repeat("a", 64), Mode: 0o600, Group: 20, MetadataSHA256: strings.Repeat("c", 64)}
	desired := before
	desired.Identity = ""
	desired.SHA256 = strings.Repeat("b", 64)
	return FileEffect{ID: "effect-v1." + strings.Repeat("1", 32), Generation: 1, Kind: ResourceClient, Client: ClientCodex,
		Path: "/Users/fixture/.codex/config.toml", Before: before, Desired: desired, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
}

func TestEffectReconciliationRequiresIdentityContentAndMetadataWithoutReplay(t *testing.T) {
	effect := testFileEffect()
	for _, fixture := range []struct {
		current FileProof
		phase   EffectPhase
		retry   bool
	}{
		{effect.Before, EffectNotApplied, true},
		{func() FileProof { p := effect.Desired; p.Identity = "dev:inode-new"; return p }(), EffectUnknown, false},
		{func() FileProof { p := effect.Before; p.Identity = "dev:inode-replaced"; return p }(), EffectConflict, false},
		{func() FileProof { p := effect.Before; p.Mode = 0o640; return p }(), EffectConflict, false},
		{func() FileProof { p := effect.Before; p.Group = 21; return p }(), EffectConflict, false},
		{func() FileProof { p := effect.Before; p.MetadataSHA256 = strings.Repeat("d", 64); return p }(), EffectConflict, false},
		{FileProof{}, EffectConflict, false},
	} {
		decision, err := ReconcileFileEffect(effect, fixture.current, effect.UpdatedAt)
		if err != nil || decision.Phase != fixture.phase || decision.RetrySafe != fixture.retry {
			t.Fatal("unsafe reconciliation", decision, err)
		}
	}
	after := effect.Desired
	after.Identity = "dev:inode-owned"
	committed, err := CommitFileEffect(effect, after, effect.UpdatedAt)
	if err != nil || committed.Validate() != nil || committed.After == nil {
		t.Fatal(err)
	}
	decision, err := ReconcileFileEffect(committed, after, effect.UpdatedAt)
	if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe {
		t.Fatal("committed write replays")
	}
	decision, _ = ReconcileFileEffect(committed, effect.Before, effect.UpdatedAt)
	if decision.Phase != EffectConflict || decision.RetrySafe {
		t.Fatal("backup overwrites later edit")
	}
	effect.Desired.Identity = after.Identity
	decision, _ = ReconcileFileEffect(effect, after, effect.UpdatedAt)
	if decision.Phase != EffectCommitted || decision.RetrySafe {
		t.Fatal("prepared durable identity ignored")
	}
	if _, err := CommitFileEffect(effect, effect.Before, effect.UpdatedAt); err == nil {
		t.Fatal("wrong file committed")
	}
	committed.Desired.Identity = "dev:different-prepared-inode"
	if committed.Validate() == nil {
		t.Fatal("committed journal ignored prepared identity")
	}
}

func TestEffectAbsenceCreationRemovalAndInvalidProofs(t *testing.T) {
	effect := testFileEffect()
	effect.Before = FileProof{}
	decision, err := ReconcileFileEffect(effect, FileProof{}, effect.UpdatedAt)
	if err != nil || decision.Phase != EffectNotApplied || !decision.RetrySafe {
		t.Fatal("missing before confused with empty file")
	}
	effect = testFileEffect()
	effect.Kind, effect.Client, effect.Path, effect.Desired = ResourceManifest, "", "/Users/fixture/wef/owned.xml", FileProof{}
	decision, err = ReconcileFileEffect(effect, FileProof{}, effect.UpdatedAt)
	if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe {
		t.Fatal("removed target causes destructive retry")
	}
	for _, change := range []func(*FileEffect){
		func(e *FileEffect) { e.ID = "unknown" }, func(e *FileEffect) { e.Generation = 0 }, func(e *FileEffect) { e.Path = "relative" },
		func(e *FileEffect) { e.Kind = ResourceTrust }, func(e *FileEffect) { e.Kind = ResourceService },
		func(e *FileEffect) { e.Phase = EffectCommitted }, func(e *FileEffect) { e.Before.Identity = "" },
		func(e *FileEffect) { e.Desired = e.Before }, func(e *FileEffect) { e.Desired.Exists = false },
		func(e *FileEffect) { e.Desired.Mode = 0o666 }, func(e *FileEffect) { e.Before.MetadataSHA256 = "" },
		func(e *FileEffect) { e.UpdatedAt = e.CreatedAt.Add(-time.Second) },
	} {
		effect := testFileEffect()
		change(&effect)
		if effect.Validate() == nil {
			t.Fatal("invalid effect accepted")
		}
	}
	effect = testFileEffect()
	if _, err := ReconcileFileEffect(effect, FileProof{Identity: "missing-but-with-identity"}, effect.UpdatedAt); err == nil {
		t.Fatal("malformed absence proof")
	}
}

func TestFileEffectJournalStrictBoundedNonsecretCodec(t *testing.T) {
	effect := testFileEffect()
	journal := FileEffectJournal{Version: ModelVersion, InstallationID: testRuntime().InstallationID, Generation: 1, Sequence: 1, UpdatedAt: effect.UpdatedAt, Effects: []FileEffect{effect}}
	raw, err := json.Marshal(journal)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ReadFileEffectJournal(bytes.NewReader(raw))
	if err != nil || parsed.Validate() != nil || len(parsed.Effects) != 1 {
		t.Fatal(err)
	}
	for _, malformed := range [][]byte{
		bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1),
		bytes.Replace(raw, []byte(`"version":1`), []byte(`"Version":1`), 1),
		bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"secret":"private"`), 1),
		append(append([]byte(nil), raw...), []byte(` {}`)...), bytes.Repeat([]byte{'x'}, MaxDocumentBytes+1),
	} {
		if _, err := ReadFileEffectJournal(bytes.NewReader(malformed)); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal("malformed journal accepted/leaked")
		}
	}
	journal.Effects = append(journal.Effects, effect)
	if journal.Validate() == nil {
		t.Fatal("duplicate effects accepted")
	}
	journal.Effects[1].ID = "effect-v1." + strings.Repeat("2", 32)
	if journal.Validate() == nil {
		t.Fatal("two unresolved effects at same target")
	}
	journal.Effects = journal.Effects[:1]
	journal.Generation = 0
	if journal.Validate() == nil {
		t.Fatal("journal generation missing")
	}
}

func FuzzFileEffectJournalDecode(f *testing.F) {
	effect := testFileEffect()
	raw, _ := json.Marshal(FileEffectJournal{Version: ModelVersion, InstallationID: testRuntime().InstallationID, Generation: 1, Sequence: 1, UpdatedAt: effect.UpdatedAt, Effects: []FileEffect{effect}})
	f.Add(raw)
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"version":1,"version":1}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		journal, err := ReadFileEffectJournal(bytes.NewReader(data))
		if err == nil && journal.Validate() != nil {
			t.Fatal("decoded invalid journal")
		}
	})
}
