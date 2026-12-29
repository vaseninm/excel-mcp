//go:build darwin || linux

package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func tlsLeafPublicationFixture(t *testing.T) (Platform, *PrivateState, Snapshot, *PrivateTLSMaterial, *PrivateTLSLeafStore) {
	t.Helper()
	platform := statePlatform(t)
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	snapshot, err := state.InitializeJournalled(stateRuntime(platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	initial, err := NewPrivateTLSMaterial(state)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := initial.Initialize(testNow(), nil); err != nil {
		t.Fatal(err)
	}
	leaf, err := NewPrivateTLSLeafStore(state)
	if err != nil {
		t.Fatal(err)
	}
	return platform, state, snapshot, initial, leaf
}

func TestTLSLeafPublicationSelectsAtomicPairReusesAndPreservesState(t *testing.T) {
	platform, state, before, initial, leaf := tlsLeafPublicationFixture(t)
	info, err := initial.Load(testNow())
	if err != nil {
		t.Fatal(err)
	}
	for _, directory := range []string{"auth", "recovery", "operations"} {
		if err := os.Mkdir(filepath.Join(before.Runtime.StateDir, directory), 0o700); err != nil {
			t.Fatal(err)
		}
		writeFixture(t, filepath.Join(before.Runtime.StateDir, directory, "retained"), []byte(directory+":unchanged"))
	}
	if _, err := leaf.Renew(testNow(), bytes.NewReader(nil)); err != nil {
		t.Fatal("healthy source read entropy", err)
	}
	if _, err := state.directory.Read(tlsLeafPublicationFile); err != ErrStateMissing {
		t.Fatal("healthy source created renewal record", err)
	}
	at := info.LeafNotAfter.Add(-TLSLeafRenewBefore)
	renewed, err := leaf.Renew(at, nil)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := ValidateTLSMaterial(renewed, at)
	if err != nil || updated.CAFingerprint != info.CAFingerprint || updated.LeafFingerprint == info.LeafFingerprint {
		t.Fatal("invalid renewal", err)
	}
	after, err := state.Load()
	if err != nil || after.Runtime.Generation != before.Runtime.Generation+1 || after.Runtime.TLS.LeafGeneration != after.Runtime.Generation ||
		after.Runtime.Origin != before.Runtime.Origin || after.Runtime.TLS.CA != before.Runtime.TLS.CA ||
		!reflect.DeepEqual(after.Installation.Resources, before.Installation.Resources) {
		t.Fatal("runtime/installation not coherently selected", err)
	}
	loaded, err := initial.Load(at)
	if err != nil || loaded != updated {
		t.Fatal("ordinary TLS load did not select committed generation", err)
	}
	record, stamp, err := readTLSLeafPublication(state)
	if err != nil || record.Phase != EffectCommitted {
		t.Fatal("leaf receipt not committed", err)
	}
	if _, err := leaf.Renew(at.Add(time.Second), bytes.NewReader(nil)); err != nil {
		t.Fatal("healthy repeat generated a pair", err)
	}
	_, stillStamp, err := readTLSLeafPublication(state)
	if err != nil || stillStamp != stamp {
		t.Fatal("healthy repeat rewrote receipt", err)
	}
	for _, directory := range []string{"auth", "recovery", "operations"} {
		data, err := os.ReadFile(filepath.Join(before.Runtime.StateDir, directory, "retained"))
		if err != nil || string(data) != directory+":unchanged" {
			t.Fatal("non-TLS state changed", err)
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
	next, err := NewPrivateTLSLeafStore(reopened)
	if err != nil {
		t.Fatal(err)
	}
	if material, err := next.Material(at); err != nil {
		t.Fatal("restart lost selected generation", err)
	} else if observed, err := ValidateTLSMaterial(material, at); err != nil || observed != updated {
		t.Fatal("restart selected another pair", err)
	}
}

func TestTLSLeafPublicationFailureRequiresExactExplicitRecovery(t *testing.T) {
	for _, point := range []string{"intent", "mkdir", "file:server-chain.pem", "file:server-key.pem", "prepared", "published", "runtime", "committed"} {
		t.Run(point, func(t *testing.T) {
			_, state, _, initial, leaf := tlsLeafPublicationFixture(t)
			info, _ := initial.Load(testNow())
			at := info.LeafNotAfter.Add(-TLSLeafRenewBefore)
			leaf.checkpoint = func(actual string) error {
				if actual == point {
					return errors.New("private injected failure")
				}
				return nil
			}
			if _, err := leaf.Renew(at, nil); err != ErrStateDurability {
				t.Fatal("fault ignored/leaked", err)
			}
			leaf.checkpoint = nil
			record, _, err := readTLSLeafPublication(state)
			if err != nil {
				t.Fatal(err)
			}
			if point == "committed" {
				if _, err := leaf.Material(at); err != nil {
					t.Fatal("lost committed response invalidated generation", err)
				}
				return
			}
			if _, err := leaf.Renew(at, bytes.NewReader(nil)); err != ErrTLSPublication {
				t.Fatal("pending publication blindly renewed", err)
			}
			material, err := leaf.Recover(at)
			if point == "prepared" || point == "published" || point == "runtime" {
				if err != nil {
					t.Fatal("exact prepared generation not recovered", err)
				}
				observed, err := ValidateTLSMaterial(material, at)
				if err != nil || observed != record.Leaf.Info {
					t.Fatal("recovery generated another pair", err)
				}
			} else if err != ErrTLSPublication {
				t.Fatal("partial stage adopted", err)
			}
		})
	}
}

func TestTLSLeafPublicationOfflineAndConcurrentRenewals(t *testing.T) {
	_, _, _, initial, leaf := tlsLeafPublicationFixture(t)
	info, _ := initial.Load(testNow())
	at := info.LeafNotAfter.Add(24 * time.Hour)
	var workers sync.WaitGroup
	results := make(chan TLSMaterialInfo, 6)
	for i := 0; i < 6; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			material, err := leaf.Renew(at, nil)
			if err != nil {
				t.Error("concurrent startup renewal", err)
				return
			}
			observed, err := ValidateTLSMaterial(material, at)
			if err != nil {
				t.Error(err)
				return
			}
			results <- observed
		}()
	}
	workers.Wait()
	close(results)
	var previous TLSMaterialInfo
	for result := range results {
		if previous != (TLSMaterialInfo{}) && previous != result {
			t.Fatal("concurrent startup issued multiple identities")
		}
		previous = result
	}
	if previous == (TLSMaterialInfo{}) || previous.CAFingerprint != info.CAFingerprint || previous.LeafFingerprint == info.LeafFingerprint {
		t.Fatal("offline startup did not renew under the same CA")
	}
}

func TestTLSLeafPublicationRecoversExactPrivatePairAtEveryBoundary(t *testing.T) {
	for _, point := range []string{"pair:intent", "pair:runtime.json:before", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:before", "pair:installation.json:prepared", "pair:installation.json:after", "pair:commit:before", "pair:commit:after"} {
		t.Run(point, func(t *testing.T) {
			platform, state, _, initial, leaf := tlsLeafPublicationFixture(t)
			info, _ := initial.Load(testNow())
			at := info.LeafNotAfter.Add(-TLSLeafRenewBefore)
			leaf.checkpoint = func(actual string) error {
				if actual == point {
					return errors.New("PRIVATE-PAIR-FAULT")
				}
				return nil
			}
			if _, err := leaf.Renew(at, nil); err != ErrStateDurability {
				t.Fatal("pair boundary did not fail redacted", err)
			}
			record, stamp, err := readTLSLeafPublication(state)
			if err != nil || record.Phase != tlsPreparedPhase {
				t.Fatal("missing exact pending leaf evidence", err)
			}
			if _, err := leaf.Renew(at, bytes.NewReader(nil)); err == nil {
				t.Fatal("private-pair failure automatically replayed")
			}
			_, stillStamp, err := readTLSLeafPublication(state)
			if err != nil || stamp != stillStamp {
				t.Fatal("automatic retry changed pending receipt", err)
			}
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
			ordinary, err := OpenPrivateState(platform, nil, false)
			if point != "pair:commit:after" && err == nil {
				ordinary.Close()
				t.Fatal("uncommitted pair accepted after restart")
			}
			if ordinary != nil {
				ordinary.Close()
			}
			recovery, err := OpenPrivatePublicationRecovery(platform, nil)
			if err != nil {
				t.Fatal("explicit recovery cannot read exact journal", err)
			}
			defer recovery.Close()
			resumed, err := NewPrivateTLSLeafStore(recovery)
			if err != nil {
				t.Fatal(err)
			}
			material, err := resumed.Recover(at.Add(time.Second))
			if err != nil {
				t.Fatal("exact private-pair recovery failed", err)
			}
			observed, err := ValidateTLSMaterial(material, at.Add(time.Second))
			if err != nil || observed != record.Leaf.Info {
				t.Fatal("explicit recovery generated a different leaf", err)
			}
			snapshot, err := recovery.Load()
			if err != nil || snapshot.Runtime.TLS.LeafGeneration != record.Leaf.Generation {
				t.Fatal("recovery selected another generation", err)
			}
		})
	}
}

func TestTLSLeafPublicationMultipleGenerationsAndResourceUpdates(t *testing.T) {
	_, state, before, initial, leaf := tlsLeafPublicationFixture(t)
	info, _ := initial.Load(testNow())
	caFingerprint := info.CAFingerprint
	for i := 0; i < 4; i++ {
		at := info.LeafNotAfter.Add(-TLSLeafRenewBefore)
		material, err := leaf.Renew(at, nil)
		if err != nil {
			t.Fatal("later leaf generation failed", i, err)
		}
		updated, err := ValidateTLSMaterial(material, at)
		if err != nil || updated.CAFingerprint != caFingerprint || updated.LeafFingerprint == info.LeafFingerprint {
			t.Fatal("later generation changed anchor/reused leaf", err)
		}
		info = updated
		current, err := state.Load()
		if err != nil {
			t.Fatal(err)
		}
		if err := validateManagedTLSSelection(state, current); err != nil {
			t.Fatal("committed native selector not accepted", err)
		}
		runtime, installation := current.Runtime, current.Installation
		runtime.Generation++
		installation.Generation = runtime.Generation
		installation.UpdatedAt = at.Add(time.Second)
		raw, _ := json.Marshal(runtime)
		installation.RuntimeSHA256 = contentDigest(raw)
		advanced, err := state.PublishJournalled(current, runtime, installation, at.Add(time.Second))
		if err != nil || !sameManagedRuntimeScope(before.Runtime, advanced.Runtime) || advanced.Runtime.TLS != current.Runtime.TLS {
			t.Fatal("ordinary resource generation lost active leaf", err)
		}
		if err := validateManagedTLSSelection(state, advanced); err != nil {
			t.Fatal("resource update invalidated selected leaf proof", err)
		}
	}
	record, _, err := readTLSLeafPublication(state)
	if err != nil || len(record.History) != 3 || record.Leaf.Generation != 8 {
		t.Fatal("leaf history is not exact/bounded", err)
	}
}

func TestTLSLeafPublicationPendingBlocksUnrelatedPrivateGeneration(t *testing.T) {
	_, state, before, initial, leaf := tlsLeafPublicationFixture(t)
	info, _ := initial.Load(testNow())
	at := info.LeafNotAfter.Add(-TLSLeafRenewBefore)
	leaf.checkpoint = func(point string) error {
		if point == "prepared" {
			return ErrStateDurability
		}
		return nil
	}
	if _, err := leaf.Renew(at, nil); err != ErrStateDurability {
		t.Fatal(err)
	}
	runtime, installation := before.Runtime, before.Installation
	runtime.Generation++
	installation.Generation++
	installation.UpdatedAt = at
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	if _, err := state.PublishJournalled(before, runtime, installation, at); err != ErrTLSPublication {
		t.Fatal("unrelated write invalidated pending TLS before-proof", err)
	}
	after, err := state.Load()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("refusal changed private pair", err)
	}
}

func TestTLSLeafPublicationRecoveryRejectsChangedImmutableTarget(t *testing.T) {
	for _, point := range []string{"published", "pair:runtime.json:after"} {
		t.Run(point, func(t *testing.T) {
			_, state, before, initial, leaf := tlsLeafPublicationFixture(t)
			info, _ := initial.Load(testNow())
			at := info.LeafNotAfter.Add(-TLSLeafRenewBefore)
			leaf.checkpoint = func(actual string) error {
				if actual == point {
					return ErrStateDurability
				}
				return nil
			}
			if _, err := leaf.Renew(at, nil); err != ErrStateDurability {
				t.Fatal(err)
			}
			leaf.checkpoint = nil
			record, _, err := readTLSLeafPublication(state)
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(before.Runtime.StateDir, tlsLeafDirectoryName(record.Leaf.Generation), "server-chain.pem")
			writeFixture(t, name, []byte("foreign-target-must-be-preserved"))
			if _, err := leaf.Recover(at); err == nil {
				t.Fatal("explicit recovery adopted changed leaf target")
			}
			raw, err := os.ReadFile(name)
			if err != nil || string(raw) != "foreign-target-must-be-preserved" {
				t.Fatal("refusal deleted/overwrote unknown data", err)
			}
		})
	}
}

func TestTLSLeafSelectorCannotBePublishedWithoutPreparedNativeReceipt(t *testing.T) {
	_, state, before, _, _ := tlsLeafPublicationFixture(t)
	runtime := leafSelection(before.Runtime, 2)
	installation := before.Installation
	installation.Generation = runtime.Generation
	installation.UpdatedAt = testNow().Add(time.Second)
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	if _, err := state.PublishJournalled(before, runtime, installation, installation.UpdatedAt); err != ErrTLSPublication {
		t.Fatal("JSON selector became publication authority", err)
	}
	after, err := state.Load()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("unproven selector changed owned private pair", err)
	}
}

func TestTLSLeafPublicationExpiredAnchorRequiresRepairWithoutJournalOrNewEntropy(t *testing.T) {
	_, state, before, initial, leaf := tlsLeafPublicationFixture(t)
	info, err := initial.Load(testNow())
	if err != nil {
		t.Fatal(err)
	}
	if material, err := leaf.Renew(info.CANotAfter, bytes.NewReader(nil)); material != nil || err != ErrTLSMaterial {
		t.Fatal("expired anchor caused automatic replacement or entropy read", err)
	}
	after, err := state.Load()
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("root expiry changed installation", err)
	}
	if _, err := state.directory.Read(tlsLeafPublicationFile); err != ErrStateMissing {
		t.Fatal("root expiry created a renewal intent", err)
	}
}
