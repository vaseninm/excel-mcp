//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type manifestFixture struct {
	platform Platform
	snapshot Snapshot
	files    *LocalManifestFiles
	document EnrollmentDocument
	secret   EnrollmentSecret
	now      time.Time
}

func newManifestFixture(t *testing.T, wef bool) *manifestFixture {
	t.Helper()
	platform := statePlatform(t)
	runtime := stateRuntime(platform)
	raw, _ := json.Marshal(runtime)
	snapshot := Snapshot{Runtime: runtime, Installation: Installation{Version: ModelVersion, InstallationID: runtime.InstallationID, Generation: runtime.Generation, RuntimeSHA256: contentDigest(raw), State: StateConfigured, CreatedAt: testNow(), UpdatedAt: testNow(), Resources: []OwnedResource{}}}
	files, err := NewLocalManifestFiles(runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(filepath.Dir(files.Target().Path))
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if wef {
		if err := os.Mkdir(filepath.Dir(files.Target().Path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	secret := manifestSecret(t, 1)
	return &manifestFixture{platform: platform, snapshot: snapshot, files: files, document: manifestDocument(files.Target(), secret, testNow()), secret: secret, now: testNow()}
}

func (fixture *manifestFixture) checkpoints() ManifestFileCheckpoints {
	return ManifestFileCheckpoints{Authority: func() (EnrollmentDocument, error) { return cloneEnrollment(fixture.document), nil }, Intent: func(ManifestTarget, FileProof, FileProof) error { return nil }, Prepared: func(ManifestTarget, ClientPreparedFile) error { return nil }, Commit: func(ManifestFile) error { return nil }}
}
func (fixture *manifestFixture) install(checkpoints ManifestFileCheckpoints) (ManifestFile, error) {
	return fixture.files.Install(context.Background(), fixture.snapshot, fixture.secret, func() time.Time { return fixture.now }, checkpoints)
}
func (fixture *manifestFixture) own(file ManifestFile) {
	fixture.snapshot.Installation.Resources = []OwnedResource{{Kind: ResourceManifest, Stamp: ResourceStamp{Path: file.Target.Path, Identity: file.Proof.Identity, SHA256: file.Proof.SHA256}}}
}
func (fixture *manifestFixture) refresh(t *testing.T) {
	t.Helper()
	fixture.now = fixture.now.Add(MaxInvitationLifetime)
	fixture.document.Invitations[0].Phase = InvitationCancelled
	fixture.document.Invitations[0].UpdatedAt = fixture.now
	fixture.secret = manifestSecret(t, 2)
	fixture.document.Sequence++
	fixture.document.UpdatedAt = fixture.now
	fixture.document.Invitations = append(fixture.document.Invitations, InvitationRecord{Digest: enrollmentDigest(fixture.document.InstallationID, fixture.document.Origin, fixture.secret), Phase: InvitationPending, CreatedAt: fixture.now, UpdatedAt: fixture.now, ExpiresAt: fixture.now.Add(MaxInvitationLifetime)})
}

func TestManifestNativeInstallRefreshNoOpAndUnrelatedPreservation(t *testing.T) {
	f := newManifestFixture(t, true)
	unrelated := filepath.Join(filepath.Dir(f.files.Target().Path), "foreign.xml")
	writeFixture(t, unrelated, []byte("unrelated manifest stays byte-identical"))
	foreignBefore, _ := os.Stat(unrelated)
	var events []string
	var prepared ClientPreparedFile
	checkpoints := f.checkpoints()
	checkpoints.Intent = func(target ManifestTarget, before, desired FileProof) error {
		current, err := f.files.Read(target)
		if err != nil || current.Proof != before || before.Exists || !desired.Exists || desired.Mode != 0o600 {
			t.Fatal("intent does not precede effect", err)
		}
		events = append(events, "intent")
		return nil
	}
	checkpoints.Prepared = func(target ManifestTarget, proof ClientPreparedFile) error {
		current, err := f.files.Read(target)
		if err != nil || current.Proof.Exists || proof.Validate() != nil || proof.Proof.Mode != 0o600 {
			t.Fatal("prepared evidence not before publication", err)
		}
		prepared = proof
		events = append(events, "prepared")
		return nil
	}
	checkpoints.Commit = func(after ManifestFile) error {
		if after.Proof != prepared.Proof {
			t.Fatal("commit identity differs from staging")
		}
		events = append(events, "commit")
		return nil
	}
	first, err := f.install(checkpoints)
	if err != nil || !reflect.DeepEqual(events, []string{"intent", "prepared", "commit"}) {
		t.Fatal("publication failed", events, err)
	}
	f.own(first)
	// No-op is intentionally independent of temporary invitation expiry or a
	// consumed ledger; it is not a command to generate a replacement invitation.
	f.now = f.now.Add(MaxInvitationLifetime)
	noop := f.checkpoints()
	noop.Authority = func() (EnrollmentDocument, error) { t.Fatal("no-op re-enrolls"); return EnrollmentDocument{}, nil }
	noop.Intent = func(ManifestTarget, FileProof, FileProof) error { t.Fatal("no-op writes"); return nil }
	for _, secret := range []EnrollmentSecret{f.secret, {}} {
		again, err := f.files.Install(context.Background(), f.snapshot, secret, func() time.Time { return f.now }, noop)
		if err != nil || again.Proof != first.Proof {
			t.Fatal("healthy reinstall changed manifest", err)
		}
	}
	f.now = testNow()
	f.refresh(t)
	beforeDocument := cloneEnrollment(f.document)
	updated, err := f.install(f.checkpoints())
	if err != nil || updated.Target != first.Target || updated.Proof.Identity == first.Proof.Identity {
		t.Fatal("refresh failed", err)
	}
	revision, secret, err := parseOwnedManifest(updated.Target, updated.XML)
	if err != nil || revision != 2 || secret != f.secret || !reflect.DeepEqual(beforeDocument, f.document) {
		t.Fatal("refresh changed identity or enrollment authority", err)
	}
	foreignAfter, _ := os.Stat(unrelated)
	raw, _ := os.ReadFile(unrelated)
	if !os.SameFile(foreignBefore, foreignAfter) || string(raw) != "unrelated manifest stays byte-identical" {
		t.Fatal("unrelated manifest changed")
	}
}

func TestManifestNativeLegacyBrandingNoOpAndExplicitUpgrade(t *testing.T) {
	f := newManifestFixture(t, true)
	legacy := legacyManifestFixture(f.files.Target(), 4, f.secret)
	writeFixture(t, f.files.Target().Path, legacy.Bytes())
	before, err := f.files.Read(f.files.Target())
	if err != nil {
		t.Fatal(err)
	}
	f.own(before)
	f.now = f.now.Add(MaxInvitationLifetime)
	noop := f.checkpoints()
	noop.Authority = func() (EnrollmentDocument, error) {
		t.Fatal("legacy no-op consulted enrollment")
		return EnrollmentDocument{}, nil
	}
	noop.Intent = func(ManifestTarget, FileProof, FileProof) error { t.Fatal("legacy no-op wrote a file"); return nil }
	again, err := f.files.Install(context.Background(), f.snapshot, EnrollmentSecret{}, func() time.Time { return f.now }, noop)
	if err != nil || again.Proof != before.Proof || !bytes.Equal(again.XML.Bytes(), legacy.Bytes()) {
		t.Fatal("legacy branding disrupted existing installation", err)
	}
	f.refresh(t)
	authority := cloneEnrollment(f.document)
	updated, err := f.install(f.checkpoints())
	if err != nil || updated.Target != before.Target || updated.Proof.Identity == before.Proof.Identity || !bytes.Contains(updated.XML.Bytes(), []byte(`<DisplayName DefaultValue="Excel MCP"/>`)) {
		t.Fatal("explicit branding upgrade failed", err)
	}
	revision, secret, err := parseOwnedManifest(updated.Target, updated.XML)
	if err != nil || revision != 5 || secret != f.secret || !reflect.DeepEqual(authority, f.document) {
		t.Fatal("upgrade changed installation identity or enrollment authority", err)
	}
}

func TestManifestNativeLegacyBrandingStillRequiresExactOwnership(t *testing.T) {
	for _, mode := range []string{"unowned", "edited", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			f := newManifestFixture(t, true)
			legacy := legacyManifestFixture(f.files.Target(), 1, f.secret)
			writeFixture(t, f.files.Target().Path, legacy.Bytes())
			before, err := f.files.Read(f.files.Target())
			if err != nil {
				t.Fatal(err)
			}
			if mode != "unowned" {
				f.own(before)
			}
			if mode == "edited" {
				writeFixture(t, f.files.Target().Path, bytes.ReplaceAll(legacy.Bytes(), []byte("Excel Live MCP"), []byte("Unexpected name")))
			}
			if mode == "replaced" {
				other := f.files.Target().Path + ".replacement"
				writeFixture(t, other, legacy.Bytes())
				if err := os.Rename(other, f.files.Target().Path); err != nil {
					t.Fatal(err)
				}
			}
			intent := false
			checkpoints := f.checkpoints()
			checkpoints.Intent = func(ManifestTarget, FileProof, FileProof) error { intent = true; return nil }
			if _, err := f.install(checkpoints); err == nil || intent {
				t.Fatal("legacy format bypassed ownership guard", err)
			}
		})
	}
}

func TestManifestNativeOwnershipCollisionAndUnsafePaths(t *testing.T) {
	for _, mode := range []string{"identical-unowned", "edited-owned", "replaced-owned", "missing-owned", "world-readable", "hardlink", "symlink", "unsafe-parent", "wrong-target"} {
		t.Run(mode, func(t *testing.T) {
			f := newManifestFixture(t, true)
			material, _ := generateManifest(f.files.Target(), 1, f.secret)
			if mode == "identical-unowned" {
				writeFixture(t, f.files.Target().Path, material.Bytes())
			} else if mode != "unsafe-parent" && mode != "wrong-target" {
				first, err := f.install(f.checkpoints())
				if err != nil {
					t.Fatal(err)
				}
				f.own(first)
			}
			switch mode {
			case "edited-owned":
				writeFixture(t, f.files.Target().Path, []byte("user edit"))
			case "replaced-owned":
				replacement := f.files.Target().Path + ".replacement"
				writeFixture(t, replacement, material.Bytes())
				if os.Rename(replacement, f.files.Target().Path) != nil {
					t.Fatal("replace fixture")
				}
			case "missing-owned":
				if os.Remove(f.files.Target().Path) != nil {
					t.Fatal("remove fixture")
				}
			case "world-readable":
				if os.Chmod(f.files.Target().Path, 0o644) != nil {
					t.Fatal("chmod fixture")
				}
			case "hardlink":
				if os.Link(f.files.Target().Path, f.files.Target().Path+".link") != nil {
					t.Fatal("hardlink fixture")
				}
			case "symlink":
				if os.Remove(f.files.Target().Path) != nil || os.Symlink("foreign.xml", f.files.Target().Path) != nil {
					t.Fatal("symlink fixture")
				}
			case "unsafe-parent":
				if os.Chmod(filepath.Dir(f.files.Target().Path), 0o777) != nil {
					t.Fatal("unsafe fixture")
				}
			case "wrong-target":
				target := f.files.Target()
				target.Path = filepath.Join(f.platform.HomeDir, "foreign.xml")
				if _, err := f.files.Read(target); err == nil {
					t.Fatal("foreign capability accepted")
				}
				return
			}
			intent := false
			checkpoints := f.checkpoints()
			checkpoints.Intent = func(ManifestTarget, FileProof, FileProof) error { intent = true; return nil }
			if _, err := f.install(checkpoints); err == nil || intent {
				t.Fatal("collision reached write", err)
			}
		})
	}
}

func TestManifestNativeFailureCheckpointsExpiryAndInterference(t *testing.T) {
	for _, stage := range []string{"intent", "prepared", "commit", "expired-intent", "expired-prepared", "cancelled-prepared", "authority-failure", "external-edit", "staging-substitution", "cancelled-context"} {
		t.Run(stage, func(t *testing.T) {
			f := newManifestFixture(t, true)
			first, err := f.install(f.checkpoints())
			if err != nil {
				t.Fatal(err)
			}
			f.own(first)
			f.refresh(t)
			checkpoints := f.checkpoints()
			injected := errors.New("DO-NOT-ECHO " + f.secret.Reveal())
			var proof ClientPreparedFile
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			checkpoints.Intent = func(ManifestTarget, FileProof, FileProof) error {
				if stage == "intent" {
					return injected
				}
				if stage == "expired-intent" {
					f.now = f.now.Add(MaxInvitationLifetime)
				}
				return nil
			}
			checkpoints.Prepared = func(target ManifestTarget, prepared ClientPreparedFile) error {
				proof = prepared
				switch stage {
				case "prepared":
					return injected
				case "expired-prepared":
					f.now = f.now.Add(MaxInvitationLifetime)
				case "cancelled-prepared":
					f.document.Invitations[1].Phase = InvitationCancelled
				case "external-edit":
					writeFixture(t, target.Path, []byte("later user edit"))
				case "staging-substitution":
					name := filepath.Join(filepath.Dir(target.Path), prepared.Name)
					replacement := name + ".foreign"
					writeFixture(t, replacement, []byte("foreign stage"))
					if os.Rename(replacement, name) != nil {
						t.Fatal("fixture substitution")
					}
				case "cancelled-context":
					cancel()
				}
				return nil
			}
			if stage == "authority-failure" {
				checkpoints.Authority = func() (EnrollmentDocument, error) { return EnrollmentDocument{}, injected }
			}
			if stage == "commit" {
				checkpoints.Commit = func(ManifestFile) error { return injected }
			}
			_, err = f.files.Install(ctx, f.snapshot, f.secret, func() time.Time { return f.now }, checkpoints)
			if err == nil || strings.Contains(err.Error(), f.secret.Reveal()) || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("failure not safely reported", err)
			}
			after, readErr := f.files.Read(f.files.Target())
			if readErr != nil {
				t.Fatal(readErr)
			}
			if stage == "commit" {
				if after.Proof != proof.Proof {
					t.Fatal("lost receipt rolled back published file")
				}
			} else if stage == "external-edit" {
				if string(after.XML.Bytes()) != "later user edit" {
					t.Fatal("overwrote external edit")
				}
			} else if after.Proof != first.Proof {
				t.Fatal("failed publication changed target")
			}
			entries, _ := os.ReadDir(filepath.Dir(f.files.Target().Path))
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".excel-mcp-client-") {
					if stage != "staging-substitution" {
						t.Fatal("own staging file retained after known failure")
					}
					raw, _ := os.ReadFile(filepath.Join(filepath.Dir(f.files.Target().Path), entry.Name()))
					if !bytes.Equal(raw, []byte("foreign stage")) {
						t.Fatal("foreign substituted stage deleted/changed")
					}
				}
			}
		})
	}
}

func TestManifestNativeDirectoryPreparationIsNarrowAndReadOnly(t *testing.T) {
	f := newManifestFixture(t, false)
	if proof, err := f.files.ReadDirectory(); err != nil || proof.Exists {
		t.Fatal("missing directory read", err)
	}
	if _, err := os.Stat(filepath.Dir(f.files.Target().Path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("status created wef")
	}
	var events []string
	checkpoints := ManifestDirectoryCheckpoints{Intent: func(before DirectoryProof) error {
		if before.Exists {
			t.Fatal("directory intent not absent")
		}
		events = append(events, "intent")
		return nil
	}, Commit: func(after DirectoryProof) error {
		if !after.Exists || after.Mode != 0o700 {
			t.Fatal("unsafe created directory")
		}
		events = append(events, "commit")
		return nil
	}}
	proof, err := f.files.PrepareDirectoryCheckpoint(checkpoints)
	if err != nil || !reflect.DeepEqual(events, []string{"intent", "commit"}) {
		t.Fatal("prepare directory failed", err)
	}
	if os.Chmod(filepath.Dir(f.files.Target().Path), 0o755) != nil {
		t.Fatal("fixture shared directory")
	}
	foreign := filepath.Join(filepath.Dir(f.files.Target().Path), "foreign.xml")
	writeFixture(t, foreign, []byte("preserve"))
	before, err := f.files.ReadDirectory()
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := f.files.PrepareDirectoryCheckpoint(ManifestDirectoryCheckpoints{Intent: func(DirectoryProof) error { t.Fatal("adopt existing shared directory"); return nil }, Commit: func(DirectoryProof) error { t.Fatal("claim existing shared directory"); return nil }})
	if err != nil || before != unchanged || before.Identity != proof.Identity {
		t.Fatal("shared directory changed", err)
	}
	for _, scenario := range []string{"missing-office-parent", "symlink-wef", "symlink-parent", "unsafe-wef", "intent-failure", "mkdir-collision", "parent-replaced", "commit-failure"} {
		t.Run(scenario, func(t *testing.T) {
			f := newManifestFixture(t, false)
			directory := filepath.Dir(f.files.Target().Path)
			parent := filepath.Dir(directory)
			switch scenario {
			case "missing-office-parent":
				if os.Remove(parent) != nil {
					t.Fatal("fixture remove parent")
				}
			case "symlink-wef":
				if os.Symlink(parent, directory) != nil {
					t.Fatal("fixture link")
				}
			case "symlink-parent":
				if os.Rename(parent, parent+".saved") != nil || os.Symlink(parent+".saved", parent) != nil {
					t.Fatal("fixture link parent")
				}
			case "unsafe-wef":
				if os.Mkdir(directory, 0o777) != nil || os.Chmod(directory, 0o777) != nil {
					t.Fatal("fixture unsafe wef")
				}
			}
			checkpoints := ManifestDirectoryCheckpoints{Intent: func(DirectoryProof) error {
				switch scenario {
				case "intent-failure":
					return errors.New("fixture failure")
				case "mkdir-collision":
					if os.Mkdir(directory, 0o700) != nil {
						t.Fatal("fixture concurrent mkdir")
					}
					writeFixture(t, filepath.Join(directory, "foreign.xml"), []byte("preserve"))
				case "parent-replaced":
					if os.Rename(parent, parent+".saved") != nil || os.Mkdir(parent, 0o700) != nil {
						t.Fatal("fixture parent replacement")
					}
				}
				return nil
			}, Commit: func(DirectoryProof) error {
				if scenario == "commit-failure" {
					return errors.New("fixture receipt lost")
				}
				return nil
			}}
			if _, err := f.files.PrepareDirectoryCheckpoint(checkpoints); err == nil {
				t.Fatal("unsafe/interrupted directory preparation accepted")
			}
			if scenario == "commit-failure" {
				if info, err := os.Stat(directory); err != nil || !info.IsDir() {
					t.Fatal("unknown directory outcome deleted")
				}
			}
			if scenario == "mkdir-collision" {
				if raw, err := os.ReadFile(filepath.Join(directory, "foreign.xml")); err != nil || string(raw) != "preserve" {
					t.Fatal("foreign directory removed")
				}
			}
		})
	}
}
