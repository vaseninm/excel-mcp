//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Status must tell an owned manifest written by an earlier app version from the
// current one, and must never call someone else's file merely outdated.
func TestLocalDiagnosticManifestRecognisesEarlierFormats(t *testing.T) {
	platform := statePlatform(t)
	runtime := stateRuntime(platform)
	target, err := ManagedManifest(runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	invitation, err := ParseInvitation(InvitationPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	observe := func(raw []byte) error {
		t.Helper()
		writeFixture(t, target.Path, raw)
		client := ClientTarget{Path: target.Path}
		files := &LocalClientFiles{userID: platform.UserID, targets: map[ClientTarget]bool{client: true}}
		file, err := files.Read(client)
		if err != nil {
			t.Fatal(err)
		}
		resource := OwnedResource{Kind: ResourceManifest, Stamp: ResourceStamp{Path: target.Path, Identity: file.Stamp.Identity, SHA256: file.Stamp.SHA256}}
		return LocalDiagnosticManifest{Platform: platform}.ObserveManifest(context.Background(), runtime, resource)
	}
	for format, outdated := range map[manifestFormat]bool{manifestCurrent: false, manifestPlainPane: true, manifestUnbranded: true} {
		material, err := renderManifest(target, 3, invitation, format)
		if err != nil {
			t.Fatal(err)
		}
		err = observe(material.data)
		if outdated && !errors.Is(err, ErrDiagnosticManifestOutdated) || !outdated && err != nil {
			t.Fatal(format, "observed as", err)
		}
	}
	if err := observe([]byte("unknown but recorded")); errors.Is(err, ErrDiagnosticManifestOutdated) {
		t.Fatal("an unknown file was called an earlier version")
	}
}

// The automatic update must end in the format that status calls current;
// otherwise every launch would replace the manifest again.
func TestManifestRefreshBringsEveryEarlierFormatToTheCurrentOne(t *testing.T) {
	for _, format := range []manifestFormat{manifestPlainPane, manifestUnbranded} {
		f := newManifestFixture(t, true)
		old, err := renderManifest(f.files.Target(), 4, f.secret, format)
		if err != nil {
			t.Fatal(err)
		}
		writeFixture(t, f.files.Target().Path, old.Bytes())
		before, err := f.files.Read(f.files.Target())
		if err != nil {
			t.Fatal(err)
		}
		f.own(before)
		f.refresh(t)
		updated, err := f.install(f.checkpoints())
		if err != nil {
			t.Fatal(err)
		}
		after, revision, _, err := parseManifestFormat(updated.Target, updated.XML)
		if err != nil || after != manifestCurrent || revision != 5 {
			t.Fatal(format, "was refreshed to", after, revision, err)
		}
	}
}
