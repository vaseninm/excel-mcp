package setup

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func manifestDirectoryModelFixture() ManifestDirectoryEffect {
	return ManifestDirectoryEffect{ID: "effect-v1.0123456789abcdef0123456789abcdef", InstallationID: "install-v1.0123456789abcdef0123456789abcdef", Generation: 1,
		RuntimeSHA256: strings.Repeat("a", 64), Origin: "https://127.0.0.1:3000", Path: "/Users/fixture/Library/Containers/com.microsoft.Excel/Data/Documents/wef",
		Parent: DirectoryProof{Exists: true, Identity: "1:2", Mode: 0o700, MetadataSHA256: strings.Repeat("b", 64)}, Phase: EffectIntent, CreatedAt: testNow(), UpdatedAt: testNow()}
}

func TestManifestDirectoryModelBoundsAndImmutableJournalAdvance(t *testing.T) {
	effect := manifestDirectoryModelFixture()
	journal := FileEffectJournal{Version: ModelVersion, InstallationID: effect.InstallationID, Generation: 1, Sequence: 1, UpdatedAt: testNow(), Effects: []FileEffect{}, ManifestDirectories: []ManifestDirectoryEffect{effect}}
	raw, _ := json.Marshal(journal)
	if _, err := ReadFileEffectJournal(bytes.NewReader(raw)); err != nil || journal.effectCount() != 1 {
		t.Fatal("typed WEF intent rejected", err)
	}
	tampered := bytes.Replace(raw, []byte(`"manifest_directory_effects":[{`), []byte(`"manifest_directory_effects":[{"command":"bad",`), 1)
	if _, err := ReadFileEffectJournal(bytes.NewReader(tampered)); err == nil {
		t.Fatal("unknown effect field accepted")
	}
	for _, mode := range []string{"root", "relative", "foreign-directory", "bad-id", "foreign-install", "bad-hash", "external-origin", "missing-parent", "readonly-parent", "unsafe-parent", "commit-without-proof", "receipt-on-intent", "backward-clock", "unknown-phase"} {
		t.Run(mode, func(t *testing.T) {
			bad := effect
			switch mode {
			case "root":
				bad.Path = "/"
			case "relative":
				bad.Path = "wef"
			case "foreign-directory":
				bad.Path = "/Users/fixture/Library/Containers/com.microsoft.Word/Data/Documents/wef"
			case "bad-id":
				bad.ID = "command"
			case "foreign-install":
				bad.InstallationID = "foreign"
			case "bad-hash":
				bad.RuntimeSHA256 = "bad"
			case "external-origin":
				bad.Origin = "https://example.com"
			case "missing-parent":
				bad.Parent = DirectoryProof{}
			case "readonly-parent":
				bad.Parent.Mode = 0o500
			case "unsafe-parent":
				bad.Parent.Mode = 0o777
			case "commit-without-proof":
				bad.Phase = EffectCommitted
			case "receipt-on-intent":
				after := bad.Parent
				bad.After = &after
			case "backward-clock":
				bad.UpdatedAt = bad.CreatedAt.Add(-time.Second)
			case "unknown-phase":
				bad.Phase = "execute"
			}
			if bad.Validate() == nil {
				t.Fatal("unsafe WEF intent validated")
			}
		})
	}
	next := journal
	next.Sequence++
	next.ManifestDirectories = append([]ManifestDirectoryEffect(nil), journal.ManifestDirectories...)
	after := effect.Parent
	after.Identity = "1:3"
	next.ManifestDirectories[0].After, next.ManifestDirectories[0].Phase = &after, EffectCommitted
	if !validJournalAdvance(journal, next) {
		t.Fatal("exact typed commit refused")
	}
	for _, mode := range []string{"drop-history", "target", "origin", "parent", "runtime-hash", "lost-receipt", "replay-intent", "two-changes"} {
		t.Run(mode, func(t *testing.T) {
			bad := next
			bad.Sequence++
			bad.ManifestDirectories = append([]ManifestDirectoryEffect(nil), next.ManifestDirectories...)
			switch mode {
			case "drop-history":
				bad.ManifestDirectories = nil
			case "target":
				bad.ManifestDirectories[0].Path = "/Users/other/Library/Containers/com.microsoft.Excel/Data/Documents/wef"
			case "origin":
				bad.ManifestDirectories[0].Origin = "https://127.0.0.1:3001"
			case "parent":
				bad.ManifestDirectories[0].Parent.Identity = "1:4"
			case "runtime-hash":
				bad.ManifestDirectories[0].RuntimeSHA256 = strings.Repeat("c", 64)
			case "lost-receipt":
				bad.ManifestDirectories[0].After, bad.ManifestDirectories[0].Phase = nil, EffectUnknown
			case "replay-intent":
				bad.ManifestDirectories[0].After, bad.ManifestDirectories[0].Phase = nil, EffectIntent
			case "two-changes":
				bad.ManifestDirectories[0].Phase = EffectConflict
				file := testFileEffect()
				file.CreatedAt, file.UpdatedAt = testNow(), testNow()
				bad.Effects = []FileEffect{file}
			}
			if validJournalAdvance(next, bad) {
				t.Fatal("unsafe typed advance accepted")
			}
		})
	}
}

func TestManifestDirectoryJournalCapacityAndNamespaceCollisions(t *testing.T) {
	effect := manifestDirectoryModelFixture()
	journal := FileEffectJournal{Version: ModelVersion, InstallationID: effect.InstallationID, Generation: 1, Sequence: 1, UpdatedAt: testNow(), Effects: []FileEffect{}, ManifestDirectories: []ManifestDirectoryEffect{effect}}
	for _, mode := range []string{"duplicate-id", "pending-same-path", "file-at-directory", "client-in-wef", "client-directory-in-wef", "overfull"} {
		t.Run(mode, func(t *testing.T) {
			bad := journal
			bad.ManifestDirectories = append([]ManifestDirectoryEffect(nil), journal.ManifestDirectories...)
			switch mode {
			case "duplicate-id", "pending-same-path":
				other := effect
				if mode == "pending-same-path" {
					other.ID = "effect-v1." + strings.Repeat("a", 32)
				}
				bad.ManifestDirectories = append(bad.ManifestDirectories, other)
			case "file-at-directory", "client-in-wef":
				file := testFileEffect()
				file.CreatedAt, file.UpdatedAt = testNow(), testNow()
				file.Path = effect.Path
				if mode == "file-at-directory" {
					file.Kind, file.Client = ResourceManifest, ""
				} else {
					file.Path += "/config.toml"
				}
				bad.Effects = []FileEffect{file}
			case "client-directory-in-wef":
				client := directoryEffectModelFixture()
				client.ID = "effect-v1." + strings.Repeat("b", 32)
				client.ConfigPath, client.Path = effect.Path+"/config.toml", effect.Path
				bad.Directories = []ClientDirectoryEffect{client}
			case "overfull":
				bad.ManifestDirectories = nil
				for index := 0; index <= MaxFileEffects; index++ {
					other := effect
					other.ID = "effect-v1." + strings.Repeat("c", 32)
					bad.ManifestDirectories = append(bad.ManifestDirectories, other)
				}
			}
			if bad.Validate() == nil {
				t.Fatal("namespace/capacity collision accepted")
			}
		})
	}
}
