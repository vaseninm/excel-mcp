package setup

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testOwnedFileQuarantineJournal() FileEffectJournal {
	install := testServiceEffect(ServiceFile)
	proof := *testServiceEffect(ServiceStart).BeforeFile
	install.Prepared = &ClientPreparedFile{Name: ".excel-mcp-client-" + strings.Repeat("b", 32), Proof: proof}
	install.AfterFile, install.Phase = &proof, EffectCommitted
	created := install.UpdatedAt.Add(time.Second)
	effect := OwnedFileQuarantineEffect{ID: "effect-v1." + strings.Repeat("f", 32), Generation: install.Generation,
		RuntimeSHA256: install.RuntimeSHA256, Kind: ResourceService, Path: install.Agent.Path, Before: proof,
		Parent: DirectoryProof{Exists: true, Identity: "dev:parent", Mode: 0o700, Group: 20, MetadataSHA256: contentDigest(nil)},
		Phase:  EffectIntent, CreatedAt: created, UpdatedAt: created}
	journal := serviceTestJournal(install)
	journal.Sequence, journal.UpdatedAt, journal.Quarantines = 2, created, []OwnedFileQuarantineEffect{effect}
	return journal
}

func copyQuarantineTestJournal(t *testing.T, journal FileEffectJournal) FileEffectJournal {
	t.Helper()
	raw, err := json.Marshal(journal)
	if err != nil {
		t.Fatal(err)
	}
	var result FileEffectJournal
	if json.Unmarshal(raw, &result) != nil {
		t.Fatal("fixture journal copy")
	}
	return result
}

func TestOwnedFileQuarantineModelStrictCodecAndBoundedHistory(t *testing.T) {
	journal := testOwnedFileQuarantineJournal()
	raw, err := json.Marshal(journal)
	if err != nil || journal.Validate() != nil {
		t.Fatal("valid intent rejected", err)
	}
	parsed, err := ReadFileEffectJournal(bytes.NewReader(raw))
	if err != nil || !reflect.DeepEqual(parsed, journal) {
		t.Fatal("strict quarantine round trip", err)
	}
	for _, malformed := range [][]byte{
		bytes.Replace(raw, []byte(`"owned_file_quarantines":`), []byte(`"Owned_file_quarantines":`), 1),
		bytes.Replace(raw, []byte(`"owned_file_quarantines":`), []byte(`"owned_file_quarantines":[],"owned_file_quarantines":`), 1),
		bytes.Replace(raw, []byte(`"parent":{`), []byte(`"parent":{"secret":"DO-NOT-ECHO",`), 1),
		bytes.Replace(raw, []byte(`"kind":"launch-agent"`), []byte(`"kind":"launch-agent","kind":"launch-agent"`), 1),
		append(append([]byte(nil), raw...), []byte(` {}`)...),
	} {
		if bytes.Equal(raw, malformed) {
			t.Fatal("malformed codec fixture did not change the document")
		}
		if _, err := ReadFileEffectJournal(bytes.NewReader(malformed)); err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
			t.Fatal("unsafe quarantine codec", err)
		}
	}
	for _, mutate := range []func(*FileEffectJournal){
		func(j *FileEffectJournal) { j.Quarantines[0].ID = j.Services[0].ID },
		func(j *FileEffectJournal) { j.Quarantines[0].Kind = ResourceClient },
		func(j *FileEffectJournal) { j.Quarantines[0].Path = "relative" },
		func(j *FileEffectJournal) { j.Quarantines[0].Generation++ },
		func(j *FileEffectJournal) { j.Quarantines[0].RuntimeSHA256 = "private-key" },
		func(j *FileEffectJournal) { j.Quarantines[0].Before.Identity = "" },
		func(j *FileEffectJournal) { j.Quarantines[0].Before.Mode = 0o640 },
		func(j *FileEffectJournal) { j.Quarantines[0].Before.MetadataSHA256 = contentDigest([]byte("other")) },
		func(j *FileEffectJournal) { j.Quarantines[0].Parent.Exists = false },
		func(j *FileEffectJournal) { j.Quarantines[0].Parent.Mode = 0o500 },
		func(j *FileEffectJournal) { j.Quarantines[0].Parent.Identity = j.Quarantines[0].Before.Identity },
		func(j *FileEffectJournal) { j.Quarantines[0].Prepared = &j.Quarantines[0].Parent },
		func(j *FileEffectJournal) {
			j.Quarantines[0].Prepared = &DirectoryProof{Exists: true, Identity: j.Quarantines[0].Before.Identity, Mode: 0o700, MetadataSHA256: contentDigest(nil)}
		},
		func(j *FileEffectJournal) { j.Quarantines[0].After = &j.Quarantines[0].Before },
		func(j *FileEffectJournal) { j.Quarantines[0].Phase = EffectCommitted },
		func(j *FileEffectJournal) { j.Quarantines[0].Phase = "unsupported" },
		func(j *FileEffectJournal) { j.Quarantines[0].UpdatedAt = j.Quarantines[0].CreatedAt.Add(-time.Second) },
		func(j *FileEffectJournal) { j.Services[0].Prepared = nil },
		func(j *FileEffectJournal) {
			j.Services[0].UpdatedAt = j.Quarantines[0].CreatedAt.Add(time.Second)
			j.UpdatedAt = j.Services[0].UpdatedAt
		},
		func(j *FileEffectJournal) { j.Services = nil },
		func(j *FileEffectJournal) {
			j.Quarantines = append(j.Quarantines, j.Quarantines[0])
			j.Quarantines[1].ID = "effect-v1." + strings.Repeat("c", 32)
		},
		func(j *FileEffectJournal) {
			later := testServiceEffect(ServiceStop)
			later.ID, later.CreatedAt, later.UpdatedAt = "effect-v1."+strings.Repeat("d", 32), j.UpdatedAt, j.UpdatedAt
			j.Services = append(j.Services, later)
		},
	} {
		bad := copyQuarantineTestJournal(t, journal)
		mutate(&bad)
		if bad.Validate() == nil {
			t.Fatal("invalid proof/history accepted")
		}
	}
	for index := 0; index < MaxFileEffects-2; index++ {
		effect := testFileEffect()
		effect.ID = fmt.Sprintf("effect-v1.%032x", index+1)
		effect.Path = fmt.Sprintf("/Users/fixture/profile-%d/config.toml", index)
		effect.CreatedAt, effect.UpdatedAt = journal.UpdatedAt, journal.UpdatedAt
		journal.Effects = append(journal.Effects, effect)
	}
	if journal.Validate() != nil || journal.effectCount() != MaxFileEffects {
		t.Fatal("quarantine was not counted in shared capacity")
	}
	extra := testFileEffect()
	extra.ID, extra.Path = "effect-v1."+strings.Repeat("a", 32), "/Users/fixture/extra/config.toml"
	extra.CreatedAt, extra.UpdatedAt = journal.UpdatedAt, journal.UpdatedAt
	journal.Effects = append(journal.Effects, extra)
	if journal.Validate() == nil {
		t.Fatal("shared capacity exceeded")
	}
}

func TestOwnedFileQuarantineAdvancePreservesReceiptsAndRuntimeBinding(t *testing.T) {
	intent := testOwnedFileQuarantineJournal()
	base := copyQuarantineTestJournal(t, intent)
	base.Quarantines, base.Sequence, base.UpdatedAt = nil, 1, intent.Services[0].UpdatedAt
	if !validJournalAdvance(base, intent) {
		t.Fatal("fresh typed intent rejected")
	}
	prepared := copyQuarantineTestJournal(t, intent)
	prepared.Sequence++
	prepared.UpdatedAt = prepared.UpdatedAt.Add(time.Second)
	prepared.Quarantines[0].Prepared = &DirectoryProof{Exists: true, Identity: "dev:quarantine", Mode: 0o700, Group: 20, MetadataSHA256: contentDigest(nil)}
	prepared.Quarantines[0].UpdatedAt = prepared.UpdatedAt
	committed := copyQuarantineTestJournal(t, prepared)
	committed.Sequence++
	committed.UpdatedAt = committed.UpdatedAt.Add(time.Second)
	committed.Quarantines[0].After, committed.Quarantines[0].Phase = &committed.Quarantines[0].Before, EffectCommitted
	committed.Quarantines[0].UpdatedAt = committed.UpdatedAt
	if !validJournalAdvance(intent, prepared) || !validJournalAdvance(prepared, committed) || validJournalAdvance(intent, committed) {
		t.Fatal("intent/prepared/commit boundaries collapsed")
	}
	for _, mutate := range []func(*FileEffectJournal){
		func(j *FileEffectJournal) { j.Quarantines = nil },
		func(j *FileEffectJournal) { j.Quarantines[0].Prepared.Identity = "dev:replacement" },
		func(j *FileEffectJournal) { j.Quarantines[0].After = nil; j.Quarantines[0].Phase = EffectIntent },
		func(j *FileEffectJournal) { j.Quarantines[0].RuntimeSHA256 = strings.Repeat("a", 64) },
		func(j *FileEffectJournal) { j.Quarantines[0].Parent.Group++ },
		func(j *FileEffectJournal) { j.Quarantines[0].CreatedAt = j.Quarantines[0].CreatedAt.Add(-time.Second) },
		func(j *FileEffectJournal) { j.Services[0].AfterFile.Identity = "dev:changed-install" },
	} {
		next := copyQuarantineTestJournal(t, committed)
		next.Sequence++
		next.UpdatedAt = next.UpdatedAt.Add(time.Second)
		mutate(&next)
		if validJournalAdvance(committed, next) {
			t.Fatal("receipt pruned or immutable evidence rewritten")
		}
	}
	unknown := copyQuarantineTestJournal(t, prepared)
	unknown.Quarantines[0].Phase = EffectUnknown
	if validOwnedFileQuarantineAdvance(unknown.Quarantines[0], committed.Quarantines[0]) ||
		validOwnedFileQuarantineAdvance(unknown.Quarantines[0], prepared.Quarantines[0]) {
		t.Fatal("uncertain move gained native replay/commit authority")
	}
	if !ownedFileQuarantinesBound(committed, testRuntime(), testPlatform(), nil) {
		t.Fatal("exact runtime proof rejected")
	}
	bad := copyQuarantineTestJournal(t, committed)
	bad.Quarantines[0].RuntimeSHA256 = strings.Repeat("a", 64)
	if ownedFileQuarantinesBound(bad, testRuntime(), testPlatform(), nil) {
		t.Fatal("foreign runtime proof accepted")
	}
	bad = copyQuarantineTestJournal(t, committed)
	bad.Quarantines[0].Path = "/Users/fixture/foreign.plist"
	if ownedFileQuarantinesBound(bad, testRuntime(), testPlatform(), nil) {
		t.Fatal("JSON selected a foreign target")
	}
}

func TestOwnedFileQuarantinePendingManifestCannotBeBypassedByAnotherTypedFileWriter(t *testing.T) {
	journal := testOwnedFileQuarantineJournal()
	target, err := ManagedManifest(testRuntime(), testPlatform())
	if err != nil {
		t.Fatal(err)
	}
	proof := journal.Quarantines[0].Before
	desired := proof
	desired.Identity = ""
	install := FileEffect{ID: "effect-v1." + strings.Repeat("e", 32), Generation: 1, Kind: ResourceManifest,
		Path: target.Path, Desired: desired, Prepared: &ClientPreparedFile{Name: ".excel-mcp-client-" + strings.Repeat("b", 32), Proof: proof},
		After: &proof, Phase: EffectCommitted, CreatedAt: testNow(), UpdatedAt: testNow()}
	journal.Services, journal.Effects = nil, []FileEffect{install}
	journal.Quarantines[0].Kind, journal.Quarantines[0].Path = ResourceManifest, target.Path
	if journal.Validate() != nil {
		t.Fatal("manifest quarantine fixture")
	}
	later := install
	later.ID, later.Before, later.Prepared, later.After, later.Phase = "effect-v1."+strings.Repeat("d", 32), proof, nil, nil, EffectIntent
	later.Desired.SHA256 = contentDigest([]byte("replacement manifest"))
	later.CreatedAt, later.UpdatedAt = journal.UpdatedAt.Add(time.Second), journal.UpdatedAt.Add(time.Second)
	journal.UpdatedAt, journal.Effects = later.UpdatedAt, append(journal.Effects, later)
	if later.Validate() != nil || journal.Validate() == nil {
		t.Fatal("same-source writer bypassed pending native move")
	}
}

func TestOwnedFileQuarantineNotAppliedClassificationIsTerminalAndImmutable(t *testing.T) {
	before := testOwnedFileQuarantineJournal()
	notApplied := copyQuarantineTestJournal(t, before)
	notApplied.Sequence++
	notApplied.UpdatedAt = notApplied.UpdatedAt.Add(time.Second)
	notApplied.Quarantines[0].Phase = EffectNotApplied
	notApplied.Quarantines[0].UpdatedAt = notApplied.UpdatedAt
	raw, _ := json.Marshal(notApplied)
	parsed, err := ReadFileEffectJournal(bytes.NewReader(raw))
	if err != nil || !reflect.DeepEqual(parsed, notApplied) || pendingOwnedFileQuarantine(notApplied.Quarantines[0]) || !validJournalAdvance(before, notApplied) {
		t.Fatal("proven not-applied classification rejected", err)
	}
	if !validOwnedFileQuarantineAdvance(notApplied.Quarantines[0], notApplied.Quarantines[0]) {
		t.Fatal("unchanged terminal receipt rejected")
	}
	for _, phase := range []EffectPhase{EffectIntent, EffectUnknown, EffectConflict, EffectCommitted} {
		next := notApplied.Quarantines[0]
		next.Phase, next.UpdatedAt = phase, next.UpdatedAt.Add(time.Second)
		if phase == EffectCommitted {
			next.Prepared = &DirectoryProof{Exists: true, Identity: "dev:quarantine", Mode: 0o700, Group: 20, MetadataSHA256: contentDigest(nil)}
			next.After = &next.Before
		}
		if validOwnedFileQuarantineAdvance(notApplied.Quarantines[0], next) {
			t.Fatal("terminal not-applied receipt reopened")
		}
	}
	next := notApplied.Quarantines[0]
	next.UpdatedAt = next.UpdatedAt.Add(time.Second)
	if validOwnedFileQuarantineAdvance(notApplied.Quarantines[0], next) {
		t.Fatal("terminal not-applied receipt rewritten")
	}
}

func FuzzOwnedFileQuarantineJournalDecode(f *testing.F) {
	journal := testOwnedFileQuarantineJournal()
	raw, _ := json.Marshal(journal)
	f.Add(raw)
	journal.Quarantines[0].Prepared = &DirectoryProof{Exists: true, Identity: "dev:quarantine", Mode: 0o700, Group: 20, MetadataSHA256: contentDigest(nil)}
	journal.Quarantines[0].After, journal.Quarantines[0].Phase = &journal.Quarantines[0].Before, EffectCommitted
	raw, _ = json.Marshal(journal)
	f.Add(raw)
	f.Add([]byte(`{"owned_file_quarantines":[],"owned_file_quarantines":[]}`))
	f.Add([]byte(`{}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		parsed, err := ReadFileEffectJournal(bytes.NewReader(data))
		if err != nil {
			return
		}
		if parsed.Validate() != nil || parsed.effectCount() > MaxFileEffects {
			t.Fatal("decoder accepted invalid/unbounded native history")
		}
		for _, effect := range parsed.Quarantines {
			if effect.Validate() != nil || !ownedFileQuarantineInstallReceipt(parsed, effect) {
				t.Fatal("decoder accepted an unproven native quarantine")
			}
		}
	})
}
