//go:build darwin || linux

package setup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func journalFixture(t *testing.T) (Platform, *PrivateState, *PrivateFileEffectJournal, FileEffectJournal) {
	t.Helper()
	platform, state, snapshot := newState(t)
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	effect := testFileEffect()
	effect.Path = filepath.Join(platform.HomeDir, "config.toml")
	journal := FileEffectJournal{Version: ModelVersion, InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation, Sequence: 1, UpdatedAt: effect.UpdatedAt, Effects: []FileEffect{effect}}
	return platform, state, store, journal
}

func nextJournal(snapshot FileEffectJournalSnapshot) FileEffectJournal {
	next := snapshot.Journal
	next.Sequence++
	next.UpdatedAt = next.UpdatedAt.Add(time.Second)
	next.Effects = append([]FileEffect(nil), next.Effects...)
	return next
}

func TestJournalPreparedAndBackupCheckpointsAreImmutableAndSingleStep(t *testing.T) {
	_, _, store, journal := journalFixture(t)
	intent, err := store.Publish(nil, journal)
	if err != nil {
		t.Fatal(err)
	}
	ref := ClientBackupRef{ID: "backup-v1." + strings.Repeat("a", 32), Client: ClientCodex, BeforeExists: true, BeforeSHA256: intent.Journal.Effects[0].Before.SHA256,
		InstallationID: journal.InstallationID, Generation: journal.Generation, TargetPath: journal.Effects[0].Path}
	next := nextJournal(intent)
	next.Effects[0].Backup = &ref
	backed, err := store.Publish(&intent, next)
	if err != nil {
		t.Fatal(err)
	}
	proof := backed.Journal.Effects[0].Desired
	proof.Identity = "dev:prepared-inode"
	prepared := ClientPreparedFile{Name: ".excel-mcp-client-" + strings.Repeat("b", 32), Proof: proof}
	next = nextJournal(backed)
	next.Effects[0].Prepared = &prepared
	staged, err := store.Publish(&backed, next)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutation := range []func(*FileEffect){
		func(e *FileEffect) { e.Backup = nil },
		func(e *FileEffect) {
			ref := *e.Backup
			ref.ID = "backup-v1." + strings.Repeat("c", 32)
			e.Backup = &ref
		},
		func(e *FileEffect) { e.Prepared = nil },
		func(e *FileEffect) { p := *e.Prepared; p.Proof.Identity = "dev:replacement-inode"; e.Prepared = &p },
		func(e *FileEffect) {
			p := *e.Prepared
			p.Name = ".excel-mcp-client-" + strings.Repeat("d", 32)
			e.Prepared = &p
		},
	} {
		next = nextJournal(staged)
		mutation(&next.Effects[0])
		if _, err := store.Publish(&staged, next); err != ErrInvalidModel {
			t.Fatal("checkpoint rewritten", err)
		}
	}
	next = nextJournal(intent)
	next.Effects[0].Backup = &ref
	next.Effects[0].Prepared = &prepared
	if validJournalAdvance(intent.Journal, next) {
		t.Fatal("combined checkpoint skipped durable backup boundary")
	}
}

func TestPrivateEffectJournalDurableIntentCommitCASAndReadOnlyMissing(t *testing.T) {
	platform, state, store, journal := journalFixture(t)
	root := filepath.Join(platform.ConfigDir, "excel-live-mcp/setup")
	if _, err := store.Load(); !errors.Is(err, ErrStateMissing) {
		t.Fatal("missing journal adopted", err)
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read-only load created journal directory")
	}
	intent, err := store.Publish(nil, journal)
	if err != nil {
		t.Fatal(err)
	}
	for filename, mode := range map[string]os.FileMode{root: 0o700, filepath.Join(root, journalFile): 0o600, filepath.Join(root, lockFile): 0o600} {
		info, err := os.Lstat(filename)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatal("journal is not private")
		}
	}
	loaded, err := store.Load()
	if err != nil || loaded.Stamp != intent.Stamp {
		t.Fatal("intent not durably readable", err)
	}
	if _, err := store.Publish(nil, journal); !errors.Is(err, ErrStateConflict) {
		t.Fatal("existing journal overwritten", err)
	}
	after := journal.Effects[0].Desired
	after.Identity = "dev:owned-after"
	next := nextJournal(intent)
	next.Effects[0], err = CommitFileEffect(journal.Effects[0], after, next.UpdatedAt)
	if err != nil {
		t.Fatal(err)
	}
	committed, err := store.Publish(&intent, next)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(&intent, next); !errors.Is(err, ErrStateConflict) {
		t.Fatal("stale journal replayed", err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reopenedJournal, err := NewPrivateFileEffectJournal(reopened)
	if err != nil {
		t.Fatal(err)
	}
	readback, err := reopenedJournal.Load()
	if err != nil || readback.Stamp != committed.Stamp || readback.Journal.Effects[0].Phase != EffectCommitted {
		t.Fatal("restart lost commit", err)
	}
	if _, err := store.Load(); err != ErrStateClosed {
		t.Fatal("closed scope reused")
	}
}

func TestPrivateEffectJournalDoesNotAdoptCorruptPartialUnknownOrRedirectedRecords(t *testing.T) {
	for _, mode := range []string{"malformed", "symlink", "writable", "missing lock", "partial", "unknown file", "changed identity"} {
		t.Run(mode, func(t *testing.T) {
			platform, _, store, journal := journalFixture(t)
			intent, err := store.Publish(nil, journal)
			if err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(platform.ConfigDir, "excel-live-mcp/setup")
			filename := filepath.Join(root, journalFile)
			switch mode {
			case "malformed":
				writeFixture(t, filename, []byte(`{"secret":"do-not-echo"}`))
			case "symlink":
				// Only a known fixture journal is moved; no user state is touched.
				if err := os.Rename(filename, filename+".fixture-backup"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filename+".fixture-backup", filename); err != nil {
					t.Fatal(err)
				}
			case "writable":
				if err := os.Chmod(filename, 0o644); err != nil {
					t.Fatal(err)
				}
			case "missing lock":
				if err := os.Rename(filepath.Join(root, lockFile), filepath.Join(root, "fixture-old-lock")); err != nil {
					t.Fatal(err)
				}
			case "partial":
				if err := os.Rename(filename, filepath.Join(platform.HomeDir, "fixture-journal-retained.json")); err != nil {
					t.Fatal(err)
				}
			case "unknown file":
				writeFixture(t, filepath.Join(root, "unrecognized.json"), []byte(`{}`))
			case "changed identity":
				data, err := os.ReadFile(filename)
				if err != nil {
					t.Fatal(err)
				}
				writeFixture(t, filepath.Join(root, "replacement.json"), data)
				if err := os.Rename(filepath.Join(root, "replacement.json"), filename); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "changed identity" {
				if _, err := store.Publish(&intent, nextJournal(intent)); err != ErrStateConflict {
					t.Fatal("substituted journal accepted", err)
				}
			} else {
				if _, err := store.Load(); err == nil || strings.Contains(err.Error(), "do-not-echo") {
					t.Fatal("unsafe journal adopted/leaked", err)
				}
				if _, err := store.Publish(nil, journal); err == nil {
					t.Fatal("unsafe journal regenerated")
				}
			}
		})
	}
}

func TestJournalAdvanceRetainsHistoryUnknownOutcomesAndImmutableIntent(t *testing.T) {
	_, _, store, journal := journalFixture(t)
	intent, err := store.Publish(nil, journal)
	if err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*FileEffectJournal){
		func(j *FileEffectJournal) { j.InstallationID = "install-v1." + strings.Repeat("f", 32) },
		func(j *FileEffectJournal) { j.Sequence = 1 }, func(j *FileEffectJournal) { j.Generation++ },
		func(j *FileEffectJournal) { j.Effects = nil }, func(j *FileEffectJournal) { j.Effects[0].Desired.SHA256 = strings.Repeat("d", 64) },
		func(j *FileEffectJournal) { j.Effects[0].Path = "/Users/other/config.toml" },
	} {
		next := nextJournal(intent)
		edit(&next)
		if _, err := store.Publish(&intent, next); err == nil {
			t.Fatal("journal intent/history tampered")
		}
	}
	next := nextJournal(intent)
	next.Effects[0].Phase = EffectUnknown
	next.Effects[0].UpdatedAt = next.UpdatedAt
	unknown, err := store.Publish(&intent, next)
	if err != nil {
		t.Fatal(err)
	}
	retry := nextJournal(unknown)
	retry.Effects[0].Phase = EffectIntent
	retry.Effects[0].UpdatedAt = retry.UpdatedAt
	if _, err := store.Publish(&unknown, retry); err == nil {
		t.Fatal("unknown result reset to writable intent")
	}
	retry = nextJournal(unknown)
	added := retry.Effects[0]
	added.ID = "effect-v1." + strings.Repeat("2", 32)
	added.Phase = EffectIntent
	added.CreatedAt = retry.UpdatedAt
	added.UpdatedAt = retry.UpdatedAt
	retry.Effects = append(retry.Effects, added)
	if _, err := store.Publish(&unknown, retry); err == nil {
		t.Fatal("unknown predecessor bypassed by new ID")
	}
}
