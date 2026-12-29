//go:build darwin

package setup

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var recordedIdentity = regexp.MustCompile(`"identity":"\d+:`)

// rewriteRecordedDevice makes durable receipts look as if they were written
// while macOS had assigned another device number to the same volume.
func rewriteRecordedDevice(t *testing.T, root, device string, names ...string) {
	t.Helper()
	for _, name := range names {
		filename := filepath.Join(root, name)
		raw, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		next := recordedIdentity.ReplaceAllString(string(raw), `"identity":"`+device+`:`)
		if next == string(raw) {
			t.Fatal("receipt has no recorded identity", name)
		}
		if err := os.WriteFile(filename, []byte(next), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExpiredLeafRenewsAfterDarwinDeviceRenumbering(t *testing.T) {
	platform, runtime, info, clock := managedTLSFixture(t)
	rewriteRecordedDevice(t, runtime.StateDir, "1", initialPublicationFile, tlsInitialFile)
	clock.set(info.LeafNotAfter.Add(time.Hour))
	controller, err := NewManagedTLSController(context.Background(), platform, nil, runtime, clock.now)
	if err != nil {
		t.Fatal("expired leaf was not renewed after device renumbering", err)
	}
	first := controller.Info()
	if first.LeafFingerprint == info.LeafFingerprint || first.CAFingerprint != info.CAFingerprint {
		t.Fatal("unexpected renewed pair")
	}

	// The next reboot renumbers the volume again, now with a selected leaf.
	entries, err := os.ReadDir(runtime.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	receipts := []string{initialPublicationFile}
	for _, entry := range entries {
		if !entry.IsDir() && strings.Contains(entry.Name(), "leaf") {
			receipts = append(receipts, entry.Name())
		}
	}
	if len(receipts) < 2 {
		t.Fatal("leaf receipt not found")
	}
	rewriteRecordedDevice(t, runtime.StateDir, "2", receipts...)
	again, err := NewManagedTLSController(context.Background(), platform, nil, runtime, clock.now)
	if err != nil {
		t.Fatal("renewed leaf rejected after device renumbering", err)
	}
	if again.Info() != first {
		t.Fatal("healthy renewed leaf was replaced")
	}
}

// Receipts written before and after a renumbering name different devices. The
// enrollment ledger must not depend on what the runtime pair happened to record.
func TestEnrollmentLoadsWhenOnlyItsReceiptNamesAnotherDevice(t *testing.T) {
	store, snapshot := privateEnrollmentFixture(t)
	registry := privateEnrollmentRegistry(t, store)
	if err := registry.Initialize(context.Background()); err != nil {
		t.Fatal(err)
	}
	bootstrap := filepath.Join(snapshot.Runtime.StateDir, "auth/bootstrap")
	rewriteRecordedDevice(t, bootstrap, "1", enrollmentPublicationFile)
	loaded, err := store.Load(context.Background())
	if err != nil {
		t.Fatal("committed enrollment rejected after device renumbering", err)
	}
	filename := filepath.Join(bootstrap, enrollmentFile)
	raw, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	// Identical bytes in a replacement inode are still not the recorded file.
	replacement := filepath.Join(t.TempDir(), "copy")
	writeFixture(t, replacement, raw)
	if err := os.Rename(replacement, filename); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(context.Background()); err == nil {
		t.Fatal("accepted a replaced enrollment file", loaded.Stamp)
	}
}

func TestOwnedLaunchAgentResourceKeepsItsOwnRecordedDevice(t *testing.T) {
	stamp := ResourceStamp{Path: "/fixture", Identity: "1:42", SHA256: contentDigest(nil)}
	current := stamp
	current.Identity = "2:42"
	if !matchesRecordedResource(stamp, current) {
		t.Fatal("rejected renumbered resource")
	}
	for name, mutate := range map[string]func(*ResourceStamp){
		"inode":   func(s *ResourceStamp) { s.Identity = "2:43" },
		"content": func(s *ResourceStamp) { s.SHA256 = contentDigest([]byte("x")) },
		"path":    func(s *ResourceStamp) { s.Path = "/other" },
	} {
		changed := current
		mutate(&changed)
		if matchesRecordedResource(stamp, changed) {
			t.Fatal("accepted changed", name)
		}
	}
}

// Status must evaluate the leaf the relay serves. The original bundle stays on
// disk after renewal and expires, which would misreport working SSL trust.
func TestMacTrustBundleUsesSelectedLeafAfterRenewal(t *testing.T) {
	platform, state, _, _, leaf := tlsLeafPublicationFixture(t)
	original, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	now := testNow().Add(TLSLeafValidity)
	renewed, err := leaf.Renew(now, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clearTLSMaterial(renewed)
	current, err := state.Load()
	if err != nil || current.Runtime.TLS.Certificate == original.Runtime.TLS.Certificate {
		t.Fatal("renewed leaf was not selected", err)
	}
	target, err := LoadManagedTrustTarget(platform, nil, current, now)
	if err != nil {
		t.Fatal(err)
	}
	_, observed, err := readMacTrustPublicBundle(platform, current, target)
	if err != nil {
		t.Fatal(err)
	}
	info, err := ValidateTLSMaterial(renewed, now)
	if err != nil {
		t.Fatal(err)
	}
	if contentDigest(observed) != info.LeafFingerprint {
		t.Fatal("trust check evaluated a leaf the relay does not serve")
	}
}
