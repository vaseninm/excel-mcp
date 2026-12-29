//go:build darwin

package setup

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

const fixtureOriginAttribute = "local.excel-live-mcp.test-origin"

// macOS stamps com.apple.provenance with the writing application's own value on
// every clone and refuses to keep or remove another one. A test process cannot
// choose that value, so the fixture reproduces the same rewrite on a stand-in.
func stampCopiesLikeAnotherApplication(t *testing.T, alsoChange string) {
	t.Helper()
	name, stamped := clientOriginAttribute, clientCopyCreated
	clientOriginAttribute = fixtureOriginAttribute
	clientCopyCreated = func(fd int) {
		if err := unix.Fsetxattr(fd, fixtureOriginAttribute, []byte("this-app"), 0); err != nil {
			t.Error(err)
		}
		if alsoChange != "" {
			if err := unix.Fsetxattr(fd, alsoChange, []byte("changed"), 0); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { clientOriginAttribute, clientCopyCreated = name, stamped })
}

func TestClientFilesPublishAcceptsOnlyTheSystemOriginStamp(t *testing.T) {
	for _, origin := range []string{"", "previous-app"} {
		stampCopiesLikeAnotherApplication(t, "")
		files, target := clientFilesFixture(t, ClientClaudeDesktop, []byte(`{}`), 0o600)
		if origin != "" {
			if err := unix.Setxattr(target.Path, fixtureOriginAttribute, []byte(origin), 0); err != nil {
				t.Fatal(err)
			}
		}
		before, err := files.Read(target)
		if err != nil {
			t.Fatal(err)
		}
		var prepared ClientPreparedFile
		after, err := files.PublishCheckpoint(before, []byte(`{"ours":true}`), func(value ClientPreparedFile) error { prepared = value; return nil })
		if err != nil {
			t.Fatalf("origin %q blocked an unchanged file: %v", origin, err)
		}
		if after.MetadataSHA256 == before.MetadataSHA256 || prepared.Proof.MetadataSHA256 != after.MetadataSHA256 || prepared.SourceMetadataSHA256 != before.MetadataSHA256 {
			t.Fatal("receipt does not state the real metadata and its source")
		}
	}
	// Any other attribute change is still refused and leaves the target alone.
	stampCopiesLikeAnotherApplication(t, "local.excel-live-mcp.test-other")
	files, target := clientFilesFixture(t, ClientClaudeDesktop, []byte(`{}`), 0o600)
	before, _ := files.Read(target)
	if _, err := files.Publish(before, []byte(`{"ours":true}`)); !errors.Is(err, ErrClientMetadata) {
		t.Fatal("unrelated metadata change accepted", err)
	}
	if current, err := files.Read(target); err != nil || !sameClientFile(before, current) {
		t.Fatal("refused publication changed the target", err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(target.Path), ".excel-mcp-client-*")); len(left) != 0 {
		t.Fatal("refused publication left staging files")
	}
}

func TestFileEffectAcceptsOriginStampOnlyFromItsPreparedReceipt(t *testing.T) {
	proof := func(identity, content, metadata string) FileProof {
		return FileProof{Exists: true, Identity: identity, SHA256: clientDigest([]byte(content)), Mode: 0o600, Group: 20, MetadataSHA256: clientDigest([]byte(metadata))}
	}
	before, staged := proof("1:1", "old", "m1"), proof("1:2", "new", "m2")
	desired := proof("", "new", "m1")
	effect := FileEffect{ID: "effect-v1.123456789abcdef0123456789abcde90", Generation: 1, Kind: ResourceManifest, Path: "/tmp/example.xml",
		Before: before, Desired: desired, Phase: EffectIntent, CreatedAt: testNow(), UpdatedAt: testNow()}
	prepared := ClientPreparedFile{Name: ".excel-mcp-client-123456789abcdef0123456789abcde90", Proof: staged}
	effect.Prepared = &prepared
	if effect.Validate() == nil {
		t.Fatal("unexplained metadata change accepted")
	}
	prepared.SourceMetadataSHA256 = clientDigest([]byte("unrelated"))
	if effect.Validate() == nil {
		t.Fatal("foreign metadata source accepted")
	}
	prepared.SourceMetadataSHA256 = before.MetadataSHA256
	if err := effect.Validate(); err != nil {
		t.Fatal("origin stamp refused", err)
	}
	committed, err := CommitFileEffect(effect, staged, testNow())
	if err != nil || committed.Phase != EffectCommitted {
		t.Fatal("prepared inode not committed", err)
	}
	if _, err := CommitFileEffect(effect, proof("1:3", "new", "m2"), testNow()); err == nil {
		t.Fatal("another inode committed")
	}
	prepared.Proof.SHA256 = clientDigest([]byte("other content"))
	if effect.Validate() == nil {
		t.Fatal("origin receipt excused different content")
	}
}

func TestClientBackupSurvivesOriginStamp(t *testing.T) {
	stampCopiesLikeAnotherApplication(t, "")
	environment, _, _, _, _, _, _ := setupPairFixture(t)
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	files, target := clientFilesFixture(t, ClientClaudeDesktop, []byte(`{}`), 0o644)
	before, err := files.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	backups := &PrivateClientBackups{state: state}
	ref, err := backups.Save(before, testNow())
	if err != nil {
		t.Fatal("backup refused the system stamp", err)
	}
	proof, _ := ClientFileProof(before)
	if err := backups.Verify(ref, proof); err != nil {
		t.Fatal(err)
	}
	if data, err := backups.readVerifiedSource(ref, proof); err != nil || string(data) != `{}` {
		t.Fatal("verified source unreadable", err)
	}
	owned, _ := state.Load()
	if _, err := readRepairClientBackupEvidence(environment.Platform, owned.Runtime, ref, proof); err != nil {
		t.Fatal("repair evidence unreadable", err)
	}
	stampCopiesLikeAnotherApplication(t, "local.excel-live-mcp.test-other")
	if _, err := backups.Save(before, testNow()); err == nil {
		t.Fatal("backup with other metadata changes accepted")
	}
}

func TestSetupPairSucceedsWhenSystemStampsTheNewManifest(t *testing.T) {
	environment, request, _, _, _, _, protected := setupPairFixture(t)
	stampCopiesLikeAnotherApplication(t, "")
	for range 2 {
		session, preview, err := BeginSetupPair(context.Background(), environment, request)
		if err != nil {
			t.Fatal(err)
		}
		result, err := session.Apply(context.Background(), pairChoice(preview))
		if err != nil || result.Stage != "invitation-configured" {
			t.Fatalf("pairing failed: %+v %v", result, err)
		}
	}
	checkPairProtected(t, protected)
}

func TestSetupPairSettlesOnlyAProvenUnappliedAttempt(t *testing.T) {
	for _, mode := range []string{"unapplied", "edited", "restored-elsewhere", "declined"} {
		t.Run(mode, func(t *testing.T) {
			environment, request, before, _, _, _, protected := setupPairFixture(t)
			// The failure seen on a real Mac: intent recorded, staging refused.
			stampCopiesLikeAnotherApplication(t, "local.excel-live-mcp.test-other")
			session, preview, err := BeginSetupPair(context.Background(), environment, request)
			if err != nil {
				t.Fatal(err)
			}
			if result, err := session.Apply(context.Background(), pairChoice(preview)); err == nil || !result.ManifestPending {
				t.Fatal("fixture did not interrupt pairing", err)
			}
			stampCopiesLikeAnotherApplication(t, "")
			phase := func() EffectPhase {
				state, _ := OpenPrivateState(environment.Platform, nil, false)
				defer state.Close()
				journal, _ := NewPrivateFileEffectJournal(state)
				loaded, err := journal.Load()
				if err != nil {
					t.Fatal(err)
				}
				return loaded.Journal.Effects[1].Phase
			}
			if phase() != EffectIntent {
				t.Fatal("fixture has no unfinished step")
			}
			environment.Clock = func() time.Time { return testNow().Add(time.Second) }
			session, preview, err = BeginSetupPair(context.Background(), environment, request)
			if err != nil {
				t.Fatal("new attempt is blocked by the unfinished step", err)
			}
			if phase() != EffectIntent {
				t.Fatal("preview changed the journal")
			}
			files, _ := NewLocalManifestFiles(before.Runtime, environment.Platform)
			choice := pairChoice(preview)
			switch mode {
			case "edited":
				writeFixture(t, files.Target().Path, []byte("foreign owner edit"))
			case "restored-elsewhere":
				file, _ := files.Read(files.Target())
				if err := unix.Rename(files.Target().Path, files.Target().Path+".saved"); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, files.Target().Path, file.XML.data)
			case "declined":
				choice.ApproveEffects = false
			}
			result, err := session.Apply(context.Background(), choice)
			if mode == "unapplied" {
				if err != nil || result.Stage != "invitation-configured" || phase() != EffectNotApplied {
					t.Fatalf("safe attempt not resumed: %+v %v", result, err)
				}
			} else if result.InvitationIssued || phase() != EffectIntent || mode != "declined" && err == nil {
				t.Fatalf("unproven outcome was settled: %+v %v", result, err)
			}
			checkPairProtected(t, protected)
		})
	}
}
