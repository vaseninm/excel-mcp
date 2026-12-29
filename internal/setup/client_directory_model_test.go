package setup

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func directoryEffectModelFixture() ClientDirectoryEffect {
	now := testNow()
	return ClientDirectoryEffect{ID: "effect-v1.0123456789abcdef0123456789abcdef", Generation: 1, RuntimeSHA256: strings.Repeat("a", 64), Client: ClientCodex, ConfigPath: "/Users/fixture/.codex/config.toml", Path: "/Users/fixture/.codex", Parent: DirectoryProof{Exists: true, Identity: "1:2", Mode: 0o700, MetadataSHA256: strings.Repeat("b", 64)}, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
}

func TestClientDirectoryModelRejectsUnknownFieldsAndUnsafeEvidence(t *testing.T) {
	for _, failure := range []string{"root", "not-ancestor", "relative", "foreign-client", "bad-config-name", "missing-parent", "readonly-parent", "bad-runtime-hash", "future-receipt", "unknown-phase", "commit-without-receipt", "receipt-on-intent", "unsafe-mode", "time-backwards"} {
		t.Run(failure, func(t *testing.T) {
			effect := directoryEffectModelFixture()
			switch failure {
			case "root":
				effect.Path = "/"
			case "not-ancestor":
				effect.Path = "/Users/fixture/other"
			case "relative":
				effect.Path = ".codex"
			case "foreign-client":
				effect.Client = ClientClaudeDesktop
			case "bad-config-name":
				effect.ConfigPath = "/Users/fixture/.codex/key.pem"
			case "missing-parent":
				effect.Parent = DirectoryProof{}
			case "readonly-parent":
				effect.Parent.Mode = 0o500
			case "bad-runtime-hash":
				effect.RuntimeSHA256 = "external-command"
			case "future-receipt":
				effect.UpdatedAt = effect.CreatedAt.Add(-time.Second)
			case "unknown-phase":
				effect.Phase = "execute"
			case "commit-without-receipt":
				effect.Phase = EffectCommitted
			case "receipt-on-intent":
				after := effect.Parent
				effect.After = &after
			case "unsafe-mode":
				effect.Parent.Mode = 0o777
			case "time-backwards":
				effect.CreatedAt = effect.UpdatedAt.Add(time.Second)
			}
			if effect.Validate() == nil {
				t.Fatal("unsafe directory effect validated")
			}
		})
	}
	effect := directoryEffectModelFixture()
	journal := FileEffectJournal{Version: ModelVersion, InstallationID: "install-v1.0123456789abcdef0123456789abcdef", Generation: 1, Sequence: 1, UpdatedAt: effect.CreatedAt, Effects: []FileEffect{}, Directories: []ClientDirectoryEffect{effect}}
	raw, _ := json.Marshal(journal)
	if _, err := ReadFileEffectJournal(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	tampered := bytes.Replace(raw, []byte(`"client_directory_effects":[{`), []byte(`"client_directory_effects":[{"execute":"bad",`), 1)
	if _, err := ReadFileEffectJournal(bytes.NewReader(tampered)); err == nil {
		t.Fatal("unknown directory effect field accepted")
	}
	next := journal
	next.Sequence++
	next.Directories = append([]ClientDirectoryEffect(nil), journal.Directories...)
	after := effect.Parent
	after.Identity = "1:3"
	next.Directories[0].After, next.Directories[0].Phase = &after, EffectCommitted
	if !validJournalAdvance(journal, next) {
		t.Fatal("exact commit rejected")
	}
	wrong := next
	wrong.Directories = append([]ClientDirectoryEffect(nil), next.Directories...)
	wrong.Directories[0].Path = "/Users/fixture"
	if validJournalAdvance(journal, wrong) {
		t.Fatal("commit changed immutable directory target")
	}
	wrong = next
	wrong.Sequence++
	wrong.Directories = append([]ClientDirectoryEffect(nil), next.Directories...)
	changed := after
	changed.Identity = "1:4"
	wrong.Directories[0].After = &changed
	if validJournalAdvance(next, wrong) {
		t.Fatal("committed receipt rewritten")
	}
}
