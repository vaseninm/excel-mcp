//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Test-only construction of a committed selector. There is deliberately no
// production root writer/resume entry point yet; these native fixtures test
// the common readers before the controlled-service publisher is connected.
func anchorReaderFixture(t *testing.T, history bool) (*PrivateState, Snapshot, tlsAnchorSelection, *time.Time) {
	t.Helper()
	var state *PrivateState
	var before Snapshot
	var now *time.Time
	if history {
		state, before, now = anchorSSLHistoryFixture(t)
	} else {
		state, before, now = anchorTrustReviewFixture(t)
	}
	session, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	installAnchorSSLHelperFixture(t, session)
	if result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, session, anchorSSLChoice(preview, sha)); err != nil || !result.TrustCommitted {
		t.Fatal("fixture SSL", err)
	}
	bundle, _, err := readTLSAnchorPublication(state)
	if err != nil {
		t.Fatal(err)
	}
	ssl, _, err := readAnchorSSLTrustRecord(state, bundle)
	if err != nil {
		t.Fatal(err)
	}
	native := state.directory.(CheckpointStateDirectory)
	sslProof, err := native.ReadProof(tlsAnchorSSLTrustFile)
	if err != nil {
		t.Fatal(err)
	}
	selected, installation := anchorSelectionCandidate(bundle, ssl, *now)
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	if _, err := state.PublishJournalled(before, selected, installation, *now); err == nil {
		t.Fatal("generic private update changed trust anchor")
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
	id, err := NewIdentity(nil)
	if err != nil {
		t.Fatal(err)
	}
	record := tlsAnchorSelection{Version: ModelVersion, Bundle: ssl.Publication, SSL: sslProof, Runtime: selected, Installation: installation,
		PlanID: id, CreatedAt: *now, ExpiresAt: now.Add(15 * time.Minute), ApprovedAt: *now}
	previewRaw, _ := json.Marshal(record.preview(bundle))
	record.PreviewSHA256 = contentDigest(previewRaw)
	if record.Validate(bundle, ssl, state.platform) != nil {
		t.Fatal("selection model")
	}
	raw, _ := json.Marshal(record)
	if err := native.Publish(tlsAnchorSelectionFile, raw, nil); err != nil {
		t.Fatal(err)
	}
	selectionProof, _ := native.ReadProof(tlsAnchorSelectionFile)
	source := bundle.Source
	pair := InitialPublication{Version: ModelVersion, Runtime: selected, Installation: installation, AnchorSelection: &selectionProof,
		Before:  &PrivatePairBefore{Runtime: before.Runtime, Installation: before.Installation, RuntimeProof: source.PreparedRuntime.Proof, InstallationProof: source.PreparedInstallation.Proof},
		History: append(append([]PrivatePairCommit(nil), source.History...), PrivatePairCommit{Generation: before.Runtime.Generation, Runtime: source.PreparedRuntime.Proof, Installation: source.PreparedInstallation.Proof, CommittedAt: source.UpdatedAt}),
		Phase:   EffectIntent, CreatedAt: *now, UpdatedAt: *now}
	_, stamp, _ := readInitialPublication(state.directory, state.platform)
	persist := func() {
		t.Helper()
		if pair.Validate(state.platform) != nil {
			t.Fatal("fixture pair shape")
		}
		raw, _ := json.Marshal(pair)
		if err := native.Publish(initialPublicationFile, raw, &stamp); err != nil {
			t.Fatal(err)
		}
		actual, err := native.Read(initialPublicationFile)
		if err != nil {
			t.Fatal(err)
		}
		stamp = actual.Stamp
	}
	persist()
	for _, name := range []string{runtimeFile, installationFile} {
		var raw []byte
		var beforeStamp FileStamp
		if name == runtimeFile {
			raw, _ = json.Marshal(selected)
			beforeStamp = before.RuntimeFile
		} else {
			raw, _ = json.Marshal(installation)
			beforeStamp = before.InstallationFile
		}
		if err := native.PublishCheckpoint(name, raw, &beforeStamp, func(proof StatePreparedFile) error {
			if name == runtimeFile {
				pair.PreparedRuntime = &proof
			} else {
				pair.PreparedInstallation = &proof
			}
			persist()
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	pair.Phase = EffectCommitted
	persist()
	loaded, err := state.Load()
	if err != nil || loaded.Runtime != selected {
		t.Fatal("selected fixture read", err)
	}
	return state, before, record, now
}

func TestNativeAnchorSelectionReadersRenewSelectedRootAndPreserveOldHistory(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac SSL fixture gate")
	}
	state, before, selection, now := anchorReaderFixture(t, true)
	oldLeaf, err := os.ReadFile(path.Join(before.Runtime.StateDir, tlsLeafPublicationFile))
	if err != nil {
		t.Fatal(err)
	}
	oldTree := maintenanceFixtureTree(t, path.Join(before.Runtime.StateDir, "tls"))
	journal, err := readAnchorEffectJournalLocked(state, selectionSnapshot(state, t))
	if err != nil || journal == nil || len(journal.Journal.Trusts) != 1 {
		t.Fatal("historical dispatch root lost", err)
	}
	if journal.Journal.Trusts[0].Target.Certificate.Path != before.Runtime.TLS.CA || trustTargetBound(journal.Journal.Trusts[0].Target, selection.Runtime, state.platform) {
		t.Fatal("old effect rebound to new root")
	}
	history, err := effectRuntimeHistory(state, selectionSnapshot(state, t))
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range []string{"unrecorded-ID", "new-root", "new-fingerprint", "new-before"} {
		changed := journal.Journal
		changed.Trusts = append([]TrustEffect(nil), changed.Trusts...)
		switch issue {
		case "unrecorded-ID":
			changed.Trusts[0].ID = "effect-v1." + strings.Repeat("e", 32)
		case "new-root":
			changed.Trusts[0].Target.Certificate.Path = selection.Runtime.TLS.CA
		case "new-fingerprint":
			changed.Trusts[0].Target.Fingerprint = strings.Repeat("e", 64)
		case "new-before":
			changed.Trusts[0].Before.CertificateIdentity = "changed:before"
		}
		if trustEffectsBoundForState(state, changed, selection.Runtime, history) {
			t.Fatal("invented historical trust dispatch accepted", issue)
		}
	}
	leaf, err := NewPrivateTLSLeafStore(state)
	if err != nil {
		t.Fatal(err)
	}
	material, err := leaf.Material(*now)
	info, infoErr := ValidateTLSMaterial(material, *now)
	if err != nil || infoErr != nil || info.CAFingerprint == journal.Journal.Trusts[0].Target.Fingerprint {
		t.Fatal("selected material uses old root", err, infoErr)
	}
	*now = now.Add(26 * 24 * time.Hour)
	material, err = leaf.Renew(*now, nil)
	newInfo, infoErr := ValidateTLSMaterial(material, *now)
	if err != nil || infoErr != nil || newInfo.CAFingerprint != info.CAFingerprint || newInfo.LeafFingerprint == info.LeafFingerprint {
		t.Fatal("renew selected root", err, infoErr)
	}
	current := selectionSnapshot(state, t)
	if current.Runtime.TLS.AnchorGeneration != selection.Runtime.TLS.AnchorGeneration || current.Runtime.TLS.LeafGeneration != current.Runtime.Generation || validateManagedTLSSelection(state, current) != nil {
		t.Fatal("selected renewal proof unavailable")
	}
	actualOld, _ := os.ReadFile(path.Join(before.Runtime.StateDir, tlsLeafPublicationFile))
	if !bytes.Equal(oldLeaf, actualOld) {
		t.Fatal("renewal overwrote old root leaf journal")
	}
	assertMaintenanceFixtureTree(t, path.Join(before.Runtime.StateDir, "tls"), oldTree)
	if sameManagedRuntimeScope(before.Runtime, current.Runtime) || !sameManagedRuntimeScope(selection.Runtime, current.Runtime) {
		t.Fatal("cross-root live reload allowed or same-root renewal refused")
	}
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("release fixture")
	}
	for _, use := range []RuntimeUse{RuntimeServe, RuntimeMCP, RuntimeDoctor, RuntimeIdentity} {
		managed, err := LoadManagedRuntime(path.Join(current.Runtime.StateDir, runtimeFile), platform, nil, use)
		if err != nil || managed.Config != current.Runtime {
			t.Fatal("consumer root proof", use, err)
		}
	}
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: current.Runtime}, current.Runtime, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := registry.load(context.Background()); err != nil {
		t.Fatal("enrollment after controlled new scope", err)
	}
	recovery, err := OpenPrivatePublicationRecovery(platform, nil)
	if err != nil {
		t.Fatal("receipt-derived recovery names", err)
	}
	defer recovery.Close()
}

func selectionSnapshot(state *PrivateState, t *testing.T) Snapshot {
	t.Helper()
	loaded, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func TestNativeAnchorSelectionRejectsSubstitutedProvenanceAndGenericActivation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac SSL fixture gate")
	}
	for _, issue := range []string{"selection", "bundle", "SSL", "new-CA", "new-key", "old-CA", "old-key", "old-leaf", "old-leaf-key", "source-history", "bare-json", "missing-selector", "pending-pair"} {
		t.Run(issue, func(t *testing.T) {
			state, before, _, now := anchorReaderFixture(t, true)
			current := selectionSnapshot(state, t)
			root := current.Runtime.StateDir
			var name string
			switch issue {
			case "selection":
				name = path.Join(root, tlsAnchorSelectionFile)
			case "bundle":
				name = path.Join(root, tlsAnchorPublicationFile)
			case "SSL":
				name = path.Join(root, tlsAnchorSSLTrustFile)
			case "new-CA":
				name = current.Runtime.TLS.CA
			case "new-key":
				name = current.Runtime.TLS.PrivateKey
			case "old-CA":
				name = before.Runtime.TLS.CA
			case "old-key":
				name = path.Join(root, "tls/ca-key.pem")
			case "old-leaf":
				name = path.Join(root, tlsLeafPublicationFile)
			case "old-leaf-key":
				name = before.Runtime.TLS.PrivateKey
			case "missing-selector":
				if err := os.Remove(path.Join(root, tlsAnchorSelectionFile)); err != nil {
					t.Fatal(err)
				}
			default:
				pair, stamp, err := readInitialPublication(state.directory, state.platform)
				if err != nil {
					t.Fatal(err)
				}
				if issue == "bare-json" {
					if err := os.Remove(path.Join(root, initialPublicationFile)); err != nil {
						t.Fatal(err)
					}
				} else {
					if issue == "source-history" {
						pair.History[0].Runtime.Identity = "changed:source"
					} else {
						pair.Phase = EffectIntent
					}
					raw, _ := json.Marshal(pair)
					if err := state.directory.Publish(initialPublicationFile, raw, &stamp); err != nil {
						t.Fatal(err)
					}
				}
			}
			if name != "" {
				repairReplaceFixture(t, name)
			} // Identical bytes, different native inode.
			if _, err := state.Load(); err == nil {
				t.Fatal("unproven selector was activated")
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			if _, err := state.ResumePrivatePublication(*now); err == nil {
				t.Fatal("generic resume activated/refreshed root")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func TestNativeAnchorSelectionSameRootPendingEnrollmentAndRecoveryNoCrossRootException(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac SSL fixture gate")
	}
	state, old, selection, now := anchorReaderFixture(t, true)
	leaf, err := NewPrivateTLSLeafStore(state)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(26 * 24 * time.Hour)
	leaf.checkpoint = func(point string) error {
		if point == "pair:intent" {
			return ErrStateDurability
		}
		return nil
	}
	if _, err := leaf.Renew(*now, nil); err == nil {
		t.Fatal("fixture did not interrupt selected-root leaf publication")
	}
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("release fixture lock")
	}
	for _, expected := range []RuntimeConfig{selection.Runtime, old.Runtime} {
		registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: expected}, expected, func() time.Time { return *now }, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = registry.load(context.Background())
		if (err == nil) != (expected == selection.Runtime) {
			t.Fatal("pending enrollment widened cross-root authority or lost same-root continuity", err)
		}
	}
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	if _, err := LoadManagedRuntime(path.Join(selection.Runtime.StateDir, runtimeFile), platform, nil, RuntimeIdentity); err == nil {
		t.Fatal("pending leaf exposed ordinary root/runtime readiness")
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	recovery, err := OpenPrivatePublicationRecovery(platform, nil)
	if err != nil {
		t.Fatal("selected root pending leaf recovery", err)
	}
	defer recovery.Close()
	recoverLeaf, err := NewPrivateTLSLeafStore(recovery)
	if err != nil {
		t.Fatal(err)
	}
	material, err := recoverLeaf.Recover(*now)
	info, infoErr := ValidateTLSMaterial(material, *now)
	if err != nil || infoErr != nil || info.CAFingerprint == "" {
		t.Fatal("exact selected-root leaf recovery", err, infoErr)
	}
	current := selectionSnapshot(recovery, t)
	if current.Runtime.TLS.AnchorGeneration != selection.Runtime.TLS.AnchorGeneration {
		t.Fatal("recovery replaced root")
	}
}

func TestNativeAnchorSelectionRecoveryRejectsUnrecordedAnchorNames(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac SSL fixture gate")
	}
	state, _, selection, _ := anchorReaderFixture(t, false)
	name := "tls-anchor-999-leaf-publication.json"
	if err := state.directory.Publish(name, []byte(`{}`), nil); err != nil {
		t.Fatal(err)
	}
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("release fixture lock")
	}
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	if recovery, err := OpenPrivatePublicationRecovery(platform, nil); err == nil || recovery != nil {
		t.Fatal("basename syntax became recovery ownership")
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	if _, err := os.Stat(path.Join(selection.Runtime.StateDir, name)); err != nil {
		t.Fatal("unknown receipt deleted", err)
	}
}

func TestNativeAnchorSelectionLegacyPublishCannotIntroduceRootWithoutReceipt(t *testing.T) {
	platform, runtime, _ := managedFixture(t)
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	before := selectionSnapshot(state, t)
	next := runtime
	next.Generation = runtime.Generation + 1
	directory := path.Join(next.StateDir, tlsAnchorDirectoryName(next.Generation))
	next.TLS = TLSPaths{CA: path.Join(directory, "ca.pem"), Certificate: path.Join(directory, "server-chain.pem"), PrivateKey: path.Join(directory, "server-key.pem"), AnchorGeneration: next.Generation}
	installation := before.Installation
	installation.Generation = next.Generation
	raw, _ := json.Marshal(next)
	installation.RuntimeSHA256 = contentDigest(raw)
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	if _, err := state.Publish(before, next, installation); err == nil {
		t.Fatal("legacy publisher introduced syntax-only root")
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
}

func TestNativeAnchorSelectionCodecAndImmutableHistory(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac SSL fixture gate")
	}
	state, _, selection, _ := anchorReaderFixture(t, false)
	bundle, _, _ := readTLSAnchorPublication(state)
	ssl, _, _ := readAnchorSSLTrustRecord(state, bundle)
	raw, _ := json.Marshal(selection)
	for _, body := range [][]byte{append(raw[:len(raw)-1], []byte(`,"unknown":1}`)...), []byte(strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1)), []byte(strings.Replace(string(raw), `"version":1`, `"Version":1`, 1)), bytes.Repeat([]byte("x"), MaxDocumentBytes+1)} {
		var parsed tlsAnchorSelection
		if decode(bytes.NewReader(body), &parsed) == nil {
			t.Fatal("unsafe selector codec accepted")
		}
	}
	for _, issue := range []string{"root", "source", "trust", "endpoint", "deadline", "approval", "ownership", "SSL-plan", "SSL-digest"} {
		copy := selection
		copy.Installation.Resources = append([]OwnedResource(nil), selection.Installation.Resources...)
		switch issue {
		case "root":
			copy.Runtime.TLS.AnchorGeneration++
		case "source":
			copy.Bundle.Identity = "changed:bundle"
		case "trust":
			copy.SSL.SHA256 = strings.Repeat("a", 64)
		case "endpoint":
			copy.Runtime.Listen = "127.0.0.1:45000"
		case "deadline":
			copy.ExpiresAt = copy.ExpiresAt.Add(time.Second)
		case "approval":
			copy.ApprovedAt = copy.ExpiresAt
		case "ownership":
			copy.Installation.Resources[0].Stamp.Identity = "changed:record"
		case "SSL-plan":
			copy.PlanID = ssl.PlanID
		case "SSL-digest":
			copy.PreviewSHA256 = contentDigest([]byte("not a selection preview"))
		}
		if copy.Validate(bundle, ssl, state.platform) == nil {
			t.Fatal("changed selector model accepted", issue)
		}
	}
	if len(bundle.Source.Installation.Resources) != 0 {
		t.Fatal("old empty ownership fabricated")
	}
	if _, _, err := readTLSLeafPublication(state); !errors.Is(err, ErrStateMissing) {
		t.Fatal("new root reused another leaf history", err)
	}
}
