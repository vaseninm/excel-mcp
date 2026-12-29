//go:build darwin || linux

package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func privateTLSFixture(t *testing.T) (Platform, *PrivateState, Snapshot, *PrivateTLSMaterial) {
	t.Helper()
	platform, state, snapshot := newState(t)
	store, err := NewPrivateTLSMaterial(state)
	if err != nil {
		t.Fatal(err)
	}
	return platform, state, snapshot, store
}

func TestCommittedTLSBundleAfterDarwinDeviceRenumbering(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Darwin device numbering")
	}
	_, _, snapshot, store := privateTLSFixture(t)
	if _, err := store.Initialize(testNow(), nil); err != nil {
		t.Fatal(err)
	}
	record, _, err := store.ownedRecord(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	current, inode, ok := splitPrivateFileIdentity(record.Directory.Identity)
	if !ok {
		t.Fatal("invalid fixture identity")
	}
	old := "1"
	if current == old {
		old = "2"
	}
	record.Directory.Identity = old + ":" + inode
	for name, proof := range record.Files {
		_, inode, _ := splitPrivateFileIdentity(proof.Identity)
		proof.Identity = old + ":" + inode
		record.Files[name] = proof
	}
	material, err := store.files.verify(record, false)
	clearTLSMaterial(material)
	if err != nil {
		t.Fatal("committed bundle rejected after volume renumbering", err)
	}
	ca := record.Files["ca.pem"]
	ca.MetadataSHA256 = contentDigest([]byte("different metadata"))
	record.Files["ca.pem"] = ca
	if material, err := store.files.verify(record, false); err == nil {
		clearTLSMaterial(material)
		t.Fatal("accepted a changed CA proof")
	}
}

func TestPrivateTLSMaterialAtomicPublicationPrivateModesReuseAndTrustBinding(t *testing.T) {
	platform, state, snapshot, store := privateTLSFixture(t)
	names, err := state.directory.Names()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(testNow()); err != ErrStateMissing {
		t.Fatal(err)
	}
	still, err := state.directory.Names()
	if err != nil || !reflect.DeepEqual(names, still) {
		t.Fatal("read-only load created data", err)
	}
	for _, name := range []string{"auth", "recovery"} {
		if err := os.Mkdir(filepath.Join(snapshot.Runtime.StateDir, name), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(snapshot.Runtime.StateDir, name, "fixture-retained"), []byte(name+":keep"))
	}
	info, err := store.Initialize(testNow(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, mode := range map[string]os.FileMode{"tls": 0o700, "tls/ca.pem": 0o600, "tls/ca-key.pem": 0o600, "tls/server-chain.pem": 0o600, "tls/server-key.pem": 0o600, tlsInitialFile: 0o600} {
		stat, err := os.Lstat(filepath.Join(snapshot.Runtime.StateDir, name))
		if err != nil || stat.Mode().Perm() != mode {
			t.Fatal("TLS resource not private", name, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(snapshot.Runtime.StateDir, tlsStageDirectory)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("staging directory retained after success")
	}
	record, stamp, err := store.ownedRecord(snapshot)
	if err != nil || record.Phase != EffectCommitted || len(record.Files) != 4 {
		t.Fatal("commit receipt missing", err)
	}
	for name, proof := range record.Files {
		if !proof.Exists || !digest(proof.SHA256) || proof.Mode != 0o600 {
			t.Fatal(name)
		}
	}
	loaded, err := store.Initialize(testNow().Add(time.Second), bytes.NewReader(nil))
	if err != nil || loaded != info {
		t.Fatal("healthy repeat regenerated TLS", err)
	}
	_, secondStamp, err := store.ownedRecord(snapshot)
	if err != nil || secondStamp != stamp {
		t.Fatal("healthy repeat rewrote receipt", err)
	}
	target, err := LoadManagedTrustTarget(platform, nil, snapshot, testNow())
	if err != nil || target.Fingerprint != info.CAFingerprint || target.Certificate.Identity != record.Files["ca.pem"].Identity {
		t.Fatal("trust target does not match generated private CA", err)
	}
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, snapshot) {
		t.Fatal("installation/runtime changed", err)
	}
	for _, name := range []string{"auth", "recovery"} {
		data, err := os.ReadFile(filepath.Join(snapshot.Runtime.StateDir, name, "fixture-retained"))
		if err != nil || string(data) != name+":keep" {
			t.Fatal("auth/recovery changed", err)
		}
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	next, err := NewPrivateTLSMaterial(reopened)
	if err != nil {
		t.Fatal(err)
	}
	readback, err := next.Load(testNow())
	if err != nil || readback != info {
		t.Fatal("restart lost TLS identity", err)
	}
	if _, err := store.Load(testNow()); err != ErrStateClosed {
		t.Fatal("closed store remained usable", err)
	}
}

func TestPrivateTLSMaterialFailureBoundariesRecoverOnlyPreparedSameKeys(t *testing.T) {
	for _, point := range []string{"intent", "mkdir", "file:ca.pem", "file:ca-key.pem", "file:server-chain.pem", "file:server-key.pem", "prepared", "published", "committed"} {
		t.Run(point, func(t *testing.T) {
			_, _, snapshot, store := privateTLSFixture(t)
			store.checkpoint = func(current string) error {
				if current == point {
					return errors.New("sensitive injected native failure")
				}
				return nil
			}
			if _, err := store.Initialize(testNow(), nil); err != ErrStateDurability || strings.Contains(err.Error(), "sensitive") {
				t.Fatal("failure ignored/leaked", err)
			}
			store.checkpoint = nil
			record, stamp, err := store.ownedRecord(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if point == "committed" {
				if _, err := store.Load(testNow()); err != nil {
					t.Fatal("durable commit lost", err)
				}
				return
			}
			if _, err := store.Initialize(testNow(), bytes.NewReader(nil)); err != ErrTLSPublication {
				t.Fatal("pending publication regenerated keys", err)
			}
			if point == "prepared" || point == "published" {
				before := record.Files
				if _, err := store.Recover(testNow().Add(time.Second)); err != nil {
					t.Fatal("known prepared recovery failed", err)
				}
				after, _, err := store.ownedRecord(snapshot)
				if err != nil || after.Phase != EffectCommitted || !reflect.DeepEqual(before, after.Files) {
					t.Fatal("recovery replaced cryptographic files", err)
				}
				if _, err := store.Recover(testNow().Add(2 * time.Second)); err != nil {
					t.Fatal("recovery not idempotent", err)
				}
			} else {
				if _, err := store.Recover(testNow()); err != ErrTLSPublication {
					t.Fatal("partial unknown preparation adopted", err)
				}
				_, afterStamp, err := store.ownedRecord(snapshot)
				if err != nil || afterStamp != stamp {
					t.Fatal("partial data rewritten/deleted", err)
				}
				if _, err := os.Lstat(snapshot.Runtime.TLS.CA); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("partial TLS became visible")
				}
			}
		})
	}
}

func TestPrivateTLSMaterialRejectsForeignCorruptEditedAndExpiredTargets(t *testing.T) {
	for _, mode := range []string{"foreign TLS", "foreign staging", "corrupt receipt", "missing key", "corrupt key", "replaced key", "symlink key", "hardlinked key", "unsafe key", "extra file", "replaced directory", "expired leaf", "expired CA"} {
		t.Run(mode, func(t *testing.T) {
			_, _, snapshot, store := privateTLSFixture(t)
			if mode == "foreign TLS" || mode == "foreign staging" {
				name := "tls"
				if mode == "foreign staging" {
					name = tlsStageDirectory
				}
				root := filepath.Join(snapshot.Runtime.StateDir, name)
				if err := os.Mkdir(root, 0o700); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, filepath.Join(root, "foreign.txt"), []byte("preserve"))
				if _, err := store.Initialize(testNow(), nil); err == nil {
					t.Fatal("foreign TLS adopted")
				}
				data, err := os.ReadFile(filepath.Join(root, "foreign.txt"))
				if err != nil || string(data) != "preserve" {
					t.Fatal("foreign data clobbered", err)
				}
				return
			}
			info, err := store.Initialize(testNow(), nil)
			if err != nil {
				t.Fatal(err)
			}
			key := snapshot.Runtime.TLS.PrivateKey
			now := testNow()
			switch mode {
			case "corrupt receipt":
				writeFixture(t, filepath.Join(snapshot.Runtime.StateDir, tlsInitialFile), []byte(`{"private_key":"sensitive-do-not-echo"}`))
			case "missing key":
				if err := os.Rename(key, filepath.Join(snapshot.Runtime.StateDir, "retained-server-key.pem")); err != nil {
					t.Fatal(err)
				}
			case "corrupt key":
				writeFixture(t, key, []byte("sensitive-do-not-echo"))
			case "replaced key", "symlink key", "hardlinked key":
				data, err := os.ReadFile(key)
				if err != nil {
					t.Fatal(err)
				}
				retained := filepath.Join(snapshot.Runtime.StateDir, "retained-server-key.pem")
				writeFixture(t, retained, data)
				if mode == "replaced key" {
					err = os.Rename(retained, key)
				} else {
					if err = os.Rename(key, filepath.Join(snapshot.Runtime.StateDir, "original-server-key.pem")); err == nil {
						if mode == "symlink key" {
							err = os.Symlink(retained, key)
						} else {
							err = os.Link(retained, key)
						}
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			case "unsafe key":
				if err := os.Chmod(key, 0o644); err != nil {
					t.Fatal(err)
				}
			case "extra file":
				writeFixture(t, filepath.Join(snapshot.Runtime.StateDir, "tls/unknown.txt"), []byte("preserve"))
			case "replaced directory":
				old := filepath.Join(snapshot.Runtime.StateDir, "tls-retained")
				if err := os.Rename(filepath.Dir(key), old); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Dir(key), 0o700); err != nil {
					t.Fatal(err)
				}
				for _, name := range tlsMaterialNames {
					data, err := os.ReadFile(filepath.Join(old, name))
					if err != nil {
						t.Fatal(err)
					}
					writeFixture(t, filepath.Join(filepath.Dir(key), name), data)
				}
			case "expired leaf":
				now = info.LeafNotAfter
			case "expired CA":
				now = info.CANotAfter
			}
			if _, err := store.Load(now); err == nil || strings.Contains(err.Error(), "sensitive-do-not-echo") {
				t.Fatal("invalid target accepted/leaked", err)
			}
			if _, err := store.Initialize(now, nil); err == nil {
				t.Fatal("invalid/expired state regenerated")
			}
			if _, err := store.Recover(now); err == nil {
				t.Fatal("invalid state repaired over foreign changes")
			}
		})
	}
}

func TestPrivateTLSMaterialConcurrentMasterEntropyFailureAndStrictReceipt(t *testing.T) {
	platform, _, snapshot, store := privateTLSFixture(t)
	if _, err := store.Initialize(testNow(), bytes.NewReader(nil)); err != ErrTLSRandom {
		t.Fatal(err)
	}
	if _, err := store.Load(testNow()); err != ErrStateMissing {
		t.Fatal("entropy failure left publication", err)
	}
	if other, err := OpenPrivateState(platform, nil, false); err != ErrStateLocked {
		if other != nil {
			other.Close()
		}
		t.Fatal("another master acquired installation", err)
	}
	var wait sync.WaitGroup
	results := make(chan TLSMaterialInfo, 8)
	failures := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wait.Go(func() {
			info, err := store.Initialize(testNow(), nil)
			if err != nil {
				failures <- err
			} else {
				results <- info
			}
		})
	}
	wait.Wait()
	close(results)
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	var expected TLSMaterialInfo
	for info := range results {
		if expected == (TLSMaterialInfo{}) {
			expected = info
		}
		if info != expected {
			t.Fatal("parallel initializations generated different keys")
		}
	}
	record, _, err := store.ownedRecord(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(record)
	for _, data := range []string{strings.Replace(string(raw), `"version":1`, `"version":2`, 1), strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1), string(raw) + `{}`, strings.Replace(string(raw), `"files":`, `"unknown":`, 1)} {
		if _, err := ReadTLSInitialPublication(strings.NewReader(data)); err == nil {
			t.Fatal("untrusted TLS receipt accepted")
		}
	}
	for _, mutation := range []func(*TLSInitialPublication){
		func(r *TLSInitialPublication) { r.Directory = nil }, func(r *TLSInitialPublication) { r.Files = map[string]FileProof{} }, func(r *TLSInitialPublication) { r.Phase = EffectUnknown },
		func(r *TLSInitialPublication) { r.Files["ca.pem"] = r.Files["ca-key.pem"] },
	} {
		changed := record
		changed.Files = map[string]FileProof{}
		for name, proof := range record.Files {
			changed.Files[name] = proof
		}
		mutation(&changed)
		if changed.Validate() == nil {
			t.Fatal("invalid receipt model accepted")
		}
	}
}

func TestPrivateTLSMaterialPreparedPublicationNeverReplacesOccupiedDirectory(t *testing.T) {
	_, _, snapshot, store := privateTLSFixture(t)
	store.checkpoint = func(point string) error {
		if point == "prepared" {
			return ErrStateDurability
		}
		return nil
	}
	if _, err := store.Initialize(testNow(), nil); err != ErrStateDurability {
		t.Fatal(err)
	}
	store.checkpoint = nil
	root := filepath.Join(snapshot.Runtime.StateDir, "tls")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, "foreign.txt"), []byte("preserve"))
	local := store.files.(*localTLSMaterialFiles)
	if err := renameTLSDirectory(int(local.root.file.Fd())); err == nil {
		t.Fatal("native no-replace publication overwrote directory")
	}
	if _, err := store.Recover(testNow().Add(time.Second)); err != ErrStateConflict {
		t.Fatal("occupied directory adopted", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "foreign.txt"))
	if err != nil || string(data) != "preserve" {
		t.Fatal("foreign directory changed", err)
	}
	if _, err := os.Lstat(filepath.Join(snapshot.Runtime.StateDir, tlsStageDirectory, "ca-key.pem")); err != nil {
		t.Fatal("prepared key discarded", err)
	}
}

func TestPrivateTLSMaterialHealthyInstallationGenerationProgressDoesNotRotateCA(t *testing.T) {
	_, state, snapshot, store := privateTLSFixture(t)
	info, err := store.Initialize(testNow(), nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime, installation := snapshot.Runtime, snapshot.Installation
	runtime.Generation++
	installation.Generation++
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256, installation.UpdatedAt = contentDigest(raw), testNow().Add(time.Second)
	if _, err := state.Publish(snapshot, runtime, installation); err != nil {
		t.Fatal(err)
	}
	next, err := store.Initialize(testNow().Add(time.Second), bytes.NewReader(nil))
	if err != nil || next != info {
		t.Fatal("generation progress rotated TLS", err)
	}
}

type faultTLSReceiptDirectory struct {
	StateDirectory
	calls, fail int
	lose        bool
}

func (directory *faultTLSReceiptDirectory) Publish(name string, data []byte, before *FileStamp) error {
	if name != tlsInitialFile {
		return directory.StateDirectory.Publish(name, data, before)
	}
	directory.calls++
	if directory.calls == directory.fail && !directory.lose {
		return ErrStateDurability
	}
	err := directory.StateDirectory.Publish(name, data, before)
	if err == nil && directory.calls == directory.fail && directory.lose {
		return ErrStateDurability
	}
	return err
}

func TestPrivateTLSMaterialReceiptPublicationFailureAndLostReplyReconciliation(t *testing.T) {
	for boundary := 1; boundary <= 4; boundary++ {
		for _, lost := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/lost-%t", boundary, lost), func(t *testing.T) {
				_, state, snapshot, store := privateTLSFixture(t)
				original := state.directory
				state.directory = &faultTLSReceiptDirectory{StateDirectory: original, fail: boundary, lose: lost}
				if _, err := store.Initialize(testNow(), nil); err != ErrStateDurability {
					t.Fatal("publication failure ignored", err)
				}
				state.directory = original
				if boundary == 1 && !lost {
					if _, err := store.Load(testNow()); err != ErrStateMissing {
						t.Fatal("failed first intent wrote native data", err)
					}
					return
				}
				record, _, err := store.ownedRecord(snapshot)
				if err != nil {
					t.Fatal(err)
				}
				before := record.Files
				if boundary == 4 || boundary == 3 && lost {
					if _, err := store.Recover(testNow().Add(time.Second)); err != nil {
						t.Fatal("known durable state not recovered", err)
					}
					after, _, err := store.ownedRecord(snapshot)
					if err != nil || !reflect.DeepEqual(before, after.Files) {
						t.Fatal("lost receipt regenerated keys", err)
					}
				} else if _, err := store.Recover(testNow()); err != ErrTLSPublication {
					t.Fatal("partial receipt adopted", err)
				}
			})
		}
	}
}

func TestPrivateTLSMaterialStaleReceiptStopsBeforeDirectoryPublish(t *testing.T) {
	_, _, snapshot, store := privateTLSFixture(t)
	store.checkpoint = func(point string) error {
		if point == "prepared" {
			filename := filepath.Join(snapshot.Runtime.StateDir, tlsInitialFile)
			data, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			replacement := filepath.Join(snapshot.Runtime.StateDir, "retained-replacement-receipt.json")
			writeFixture(t, replacement, data)
			if err := os.Rename(replacement, filename); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	}
	if _, err := store.Initialize(testNow(), nil); err != ErrStateConflict {
		t.Fatal("stale receipt accepted", err)
	}
	if _, err := os.Lstat(snapshot.Runtime.TLS.CA); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("TLS published despite changed receipt")
	}
	if _, err := os.Lstat(filepath.Join(snapshot.Runtime.StateDir, tlsStageDirectory, "ca-key.pem")); err != nil {
		t.Fatal("prepared data erased", err)
	}
}
