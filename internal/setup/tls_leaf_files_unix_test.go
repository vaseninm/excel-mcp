//go:build darwin || linux

package setup

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func tlsLeafFilesFixture(t *testing.T) (*PrivateState, Snapshot, *PrivateTLSMaterial, tlsLeafFiles, *TLSMaterial, *TLSMaterial, tlsLeafDirectoryRecord) {
	t.Helper()
	_, state, snapshot, store := privateTLSFixture(t)
	info, err := store.Initialize(testNow(), nil)
	if err != nil {
		t.Fatal(err)
	}
	initial, _, err := store.ownedRecord(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	anchor, err := store.files.verify(initial, false)
	if err != nil {
		t.Fatal(err)
	}
	at := info.LeafNotAfter.Add(-TLSLeafRenewBefore)
	next, err := RenewTLSMaterial(anchor, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	renewed, err := ValidateTLSMaterial(next, at)
	if err != nil {
		t.Fatal(err)
	}
	files, err := newTLSLeafFiles(state, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	directory, err := files.createStage()
	if err != nil {
		t.Fatal(err)
	}
	record := tlsLeafDirectoryRecord{Version: ModelVersion, InstallationID: snapshot.Runtime.InstallationID,
		Generation: snapshot.Runtime.Generation + 1, Info: renewed, Directory: directory}
	return state, snapshot, store, files, anchor, next, record
}

func TestTLSLeafFilesAtomicWholePairAndOriginalBundleUnchanged(t *testing.T) {
	state, snapshot, store, files, anchor, next, record := tlsLeafFilesFixture(t)
	initial, initialStamp, err := store.ownedRecord(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	record.Files, err = files.writeStage(next, func(string) error { return nil })
	if err != nil || record.Validate() != nil {
		t.Fatal("leaf pair not completely prepared", err)
	}
	at := record.Info.LeafNotBefore.Add(5 * time.Minute)
	if _, err := files.verify(record, true, anchor, at); err != nil {
		t.Fatal(err)
	}
	if err := files.publish(record, anchor, at); err != nil {
		t.Fatal(err)
	}
	loaded, err := files.verify(record, false, anchor, at)
	if err != nil || !bytes.Equal(loaded.chainPEM, next.chainPEM) || !bytes.Equal(loaded.serverKeyPEM, next.serverKeyPEM) ||
		!bytes.Equal(loaded.caPEM, anchor.caPEM) || !bytes.Equal(loaded.caKeyPEM, anchor.caKeyPEM) {
		t.Fatal("published pair changed", err)
	}
	root := snapshot.Runtime.StateDir
	if _, err := os.Lstat(filepath.Join(root, tlsLeafStageDirectory)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staging remained after publication")
	}
	for name, mode := range map[string]os.FileMode{"": 0o700, "server-chain.pem": 0o600, "server-key.pem": 0o600} {
		stat, err := os.Lstat(filepath.Join(root, tlsLeafDirectoryName(record.Generation), name))
		if err != nil || stat.Mode().Perm() != mode {
			t.Fatal("leaf resource not private", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, tlsLeafDirectoryName(record.Generation), "ca-key.pem")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("CA key copied into leaf generation")
	}
	still, stamp, err := store.ownedRecord(snapshot)
	if err != nil || stamp != initialStamp || !reflect.DeepEqual(still, initial) {
		t.Fatal("original TLS receipt changed", err)
	}
	original, err := store.files.verify(initial, false)
	if err != nil || !bytes.Equal(original.caPEM, anchor.caPEM) || !bytes.Equal(original.caKeyPEM, anchor.caKeyPEM) ||
		!bytes.Equal(original.chainPEM, anchor.chainPEM) || !bytes.Equal(original.serverKeyPEM, anchor.serverKeyPEM) {
		t.Fatal("original TLS bundle changed", err)
	}
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, snapshot) {
		t.Fatal("low-level directory publication changed active runtime", err)
	}
	if err := files.publish(record, anchor, at); err == nil {
		t.Fatal("already published generation was blindly replayed")
	}
}

func TestTLSLeafFilesRetainPartialStageAndRejectForeignCollision(t *testing.T) {
	t.Run("partial write", func(t *testing.T) {
		_, snapshot, _, files, _, next, _ := tlsLeafFilesFixture(t)
		if _, err := files.writeStage(next, func(string) error { return errors.New("private fault must not escape") }); err != ErrStateDurability {
			t.Fatal("injected fault ignored/leaked", err)
		}
		name := filepath.Join(snapshot.Runtime.StateDir, tlsLeafStageDirectory, "server-chain.pem")
		before, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := files.writeStage(next, func(string) error { return nil }); err != ErrStateConflict {
			t.Fatal("partial stage overwritten", err)
		}
		after, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("partial stage not retained", err)
		}
	})
	t.Run("foreign target", func(t *testing.T) {
		_, snapshot, _, files, anchor, next, record := tlsLeafFilesFixture(t)
		var err error
		record.Files, err = files.writeStage(next, func(string) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(snapshot.Runtime.StateDir, tlsLeafDirectoryName(record.Generation))
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(target, "foreign"), []byte("keep"))
		if err := files.publish(record, anchor, record.Info.LeafNotBefore.Add(5*time.Minute)); err != ErrStateConflict {
			t.Fatal("foreign generation overwritten", err)
		}
		if bytes, err := os.ReadFile(filepath.Join(target, "foreign")); err != nil || string(bytes) != "keep" {
			t.Fatal("foreign data changed", err)
		}
	})
}

func TestTLSLeafFilesRejectChangedPairReceiptAnchorAndDirectory(t *testing.T) {
	for _, mode := range []string{"changed key", "changed chain", "foreign anchor", "wrong generation", "wrong info", "extra file", "directory substitution"} {
		t.Run(mode, func(t *testing.T) {
			_, snapshot, _, files, anchor, next, record := tlsLeafFilesFixture(t)
			var err error
			record.Files, err = files.writeStage(next, func(string) error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			stage := filepath.Join(snapshot.Runtime.StateDir, tlsLeafStageDirectory)
			switch mode {
			case "changed key":
				writeFixture(t, filepath.Join(stage, "server-key.pem"), []byte("private invalid key"))
			case "changed chain":
				writeFixture(t, filepath.Join(stage, "server-chain.pem"), []byte("invalid chain"))
			case "foreign anchor":
				anchor = tlsMaterialFixture(t)
			case "wrong generation":
				record.Generation++
			case "wrong info":
				record.Info.LeafFingerprint = record.Info.CAFingerprint
			case "extra file":
				writeFixture(t, filepath.Join(stage, "foreign"), []byte("keep"))
			case "directory substitution":
				if err := os.Rename(stage, filepath.Join(snapshot.Runtime.StateDir, "retained-stage")); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(stage, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := files.verify(record, true, anchor, record.Info.LeafNotBefore.Add(5*time.Minute)); err == nil {
				t.Fatal("changed/unowned generation accepted")
			}
		})
	}
}
