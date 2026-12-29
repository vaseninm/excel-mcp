//go:build darwin || linux

package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Immutable selection intent. The pair's native commit, not this receipt's
// existence, activates it. The source pair and previous trust/leaf/effect scope
// remain in the exact protected bundle/SSL receipts. No public writer accepts
// this struct, and generic pair recovery cannot finish a root transition.
type tlsAnchorSelection struct {
	Version       int                              `json:"version"`
	Bundle        FileProof                        `json:"bundle"`
	SSL           FileProof                        `json:"ssl"`
	Runtime       RuntimeConfig                    `json:"runtime"`
	Installation  Installation                     `json:"installation"`
	PlanID        string                           `json:"plan_id"`
	PreviewSHA256 string                           `json:"preview_sha256"`
	CreatedAt     time.Time                        `json:"created_at"`
	ExpiresAt     time.Time                        `json:"expires_at"`
	ApprovedAt    time.Time                        `json:"approved_at"`
	Prerequisites *tlsAnchorSelectionPrerequisites `json:"prerequisites,omitempty"`
}

// Retained native before-proofs for explicit crash continuation. They are not
// permanent constraints on later enrollment/key rotation or runtime readers.
// Old package-local reader fixtures have no such receipt and cannot resume.
type tlsAnchorSelectionPrerequisites struct {
	Helper                ResourceStamp `json:"helper"`
	Agent                 FileProof     `json:"agent"`
	Owner                 FileProof     `json:"owner"`
	Keyring               FileProof     `json:"keyring"`
	Enrollment            FileProof     `json:"enrollment"`
	EnrollmentPublication FileProof     `json:"enrollment_publication"`
	Journal               FileProof     `json:"journal"`
}

func (proofs tlsAnchorSelectionPrerequisites) validate(runtime RuntimeConfig) error {
	if proofs.Helper.Validate() != nil || proofs.Helper.Path != path.Join(runtime.AppBundle, "Contents/MacOS", macTrustHelperName) {
		return ErrInvalidModel
	}
	for _, proof := range []FileProof{proofs.Agent, proofs.Owner, proofs.Keyring, proofs.Enrollment, proofs.EnrollmentPublication} {
		if proof.validate(true) != nil || !proof.Exists || proof.Mode != 0o600 {
			return ErrInvalidModel
		}
	}
	if proofs.Journal.validate(true) != nil || proofs.Journal.Exists && proofs.Journal.Mode != 0o600 {
		return ErrInvalidModel
	}
	return nil
}

// Description only, never a write capability. Its digest is distinct from
// candidate/bundle/SSL/pre-activation scopes, and its original deadline cannot
// be extended by private-pair metadata or a later leaf renewal.
type ExpiredAnchorSelectionPreview struct {
	Version             int       `json:"version"`
	Scope               string    `json:"scope"`
	PlanID              string    `json:"plan_id"`
	InstallationID      string    `json:"installation_id"`
	SourceGeneration    uint64    `json:"source_generation"`
	SelectedGeneration  uint64    `json:"selected_generation"`
	Origin              string    `json:"origin"`
	PreviousFingerprint string    `json:"previous_fingerprint"`
	SelectedFingerprint string    `json:"selected_fingerprint"`
	CreatedAt           time.Time `json:"created_at"`
	ExpiresAt           time.Time `json:"expires_at"`
}

func (record tlsAnchorSelection) preview(bundle tlsAnchorPublication) ExpiredAnchorSelectionPreview {
	return ExpiredAnchorSelectionPreview{Version: ModelVersion, Scope: "committed-expired-anchor-runtime-selection-only", PlanID: record.PlanID,
		InstallationID: bundle.Source.Runtime.InstallationID, SourceGeneration: bundle.Source.Runtime.Generation, SelectedGeneration: bundle.Generation,
		Origin: bundle.Source.Runtime.Origin, PreviousFingerprint: bundle.Previous.Fingerprint, SelectedFingerprint: bundle.Info.CAFingerprint,
		CreatedAt: record.CreatedAt, ExpiresAt: record.ExpiresAt}
}

func anchorSelectionCandidate(bundle tlsAnchorPublication, ssl tlsAnchorSSLTrustRecord, approved time.Time) (RuntimeConfig, Installation) {
	runtime := bundle.Source.Runtime
	runtime.Generation = bundle.Generation
	directory := path.Join(runtime.StateDir, tlsAnchorDirectoryName(bundle.Generation))
	runtime.TLS = TLSPaths{CA: path.Join(directory, "ca.pem"), Certificate: path.Join(directory, "server-chain.pem"),
		PrivateKey: path.Join(directory, "server-key.pem"), AnchorGeneration: bundle.Generation}
	installation := bundle.Source.Installation
	installation.Resources = slices.Clone(installation.Resources)
	installation.Generation, installation.UpdatedAt, installation.State = runtime.Generation, approved, StateWaitingRestart
	if ssl.Effect.After != nil {
		owned := OwnedResource{Kind: ResourceTrust, Stamp: ResourceStamp{Path: ssl.Effect.Target.Certificate.Path,
			Identity: ssl.Effect.After.RecordIdentity, SHA256: ssl.Effect.After.RecordSHA256}}
		found := false
		for index := range installation.Resources {
			if installation.Resources[index].Kind == ResourceTrust {
				installation.Resources[index], found = owned, true
			}
		}
		if !found {
			installation.Resources = append(installation.Resources, owned)
		}
	}
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	return runtime, installation
}

func (record tlsAnchorSelection) Validate(bundle tlsAnchorPublication, ssl tlsAnchorSSLTrustRecord, platform Platform) error {
	if version(record.Version) != nil || bundle.Validate(platform) != nil || bundle.Phase != EffectCommitted ||
		ssl.Validate(bundle, platform) != nil || ssl.Effect.Phase != EffectCommitted || ssl.Effect.After == nil || ssl.AcknowledgedAt == nil ||
		!identity(record.PlanID) || record.PlanID == ssl.PlanID || !digest(record.PreviewSHA256) || !timestamp(record.CreatedAt) || !timestamp(record.ExpiresAt) ||
		record.ExpiresAt != record.CreatedAt.Add(15*time.Minute) || !timestamp(record.ApprovedAt) || record.ApprovedAt.Before(record.CreatedAt) ||
		!record.ApprovedAt.Before(record.ExpiresAt) || record.CreatedAt.Before(ssl.Effect.UpdatedAt) || record.Bundle != ssl.Publication {
		return ErrInvalidModel
	}
	for _, proof := range []FileProof{record.Bundle, record.SSL} {
		if proof.validate(true) != nil || !proof.Exists || proof.Mode != 0o600 {
			return ErrInvalidModel
		}
	}
	if record.Prerequisites != nil && record.Prerequisites.validate(bundle.Source.Runtime) != nil {
		return ErrInvalidModel
	}
	if record.Prerequisites != nil {
		proof := record.Prerequisites.Journal
		if ssl.PreviousJournal == nil && proof.Exists || ssl.PreviousJournal != nil && (!proof.Exists || proof.Identity != ssl.PreviousJournal.Stamp.Identity || proof.SHA256 != ssl.PreviousJournal.Stamp.SHA256) {
			return ErrInvalidModel
		}
	}
	sslRaw, _ := json.Marshal(ssl)
	previewRaw, _ := json.Marshal(record.preview(bundle))
	runtime, installation := anchorSelectionCandidate(bundle, ssl, record.ApprovedAt)
	if record.PreviewSHA256 != contentDigest(previewRaw) || record.SSL.SHA256 != contentDigest(sslRaw) || record.Runtime != runtime || !reflect.DeepEqual(record.Installation, installation) ||
		record.Runtime.ValidatePlatform(platform) != nil || record.Installation.Validate() != nil ||
		!validAnchorPairShape(bundle.Source.Runtime, bundle.Source.Installation, record.Runtime, record.Installation) {
		return ErrInvalidModel
	}
	return nil
}

// Called with the existing installation lock. Every reader derives the root
// from native receipts; an anchor path/fingerprint from runtime JSON is never
// sufficient. No write, reconciliation, enrollment initialization or trust
// evaluation is performed, and metadata is not live SSL/Excel readiness.
func nativeAnchorSelection(directory StateDirectory, platform Platform, pair InitialPublication) (tlsAnchorSelection, tlsAnchorPublication, tlsAnchorSSLTrustRecord, error) {
	return nativeAnchorSelectionCached(directory, platform, pair, make(map[string]nativeAnchorRecords))
}

// Cache is local to one locked observation. It avoids exponential lineage
// verification; no proof is reused across a lock, native call or checkpoint.
type nativeAnchorRecords struct {
	selection tlsAnchorSelection
	bundle    tlsAnchorPublication
	ssl       tlsAnchorSSLTrustRecord
}

func anchorPairHistory(pair InitialPublication) map[uint64]string {
	history := make(map[uint64]string, len(pair.History)+1)
	for _, previous := range pair.History {
		history[previous.Generation] = previous.Runtime.SHA256
	}
	history[pair.Runtime.Generation] = pair.Installation.RuntimeSHA256
	return history
}

func nativeAnchorSelectionCached(directory StateDirectory, platform Platform, pair InitialPublication, cache map[string]nativeAnchorRecords) (tlsAnchorSelection, tlsAnchorPublication, tlsAnchorSSLTrustRecord, error) {
	rawPair, err := json.Marshal(pair)
	if err != nil {
		return tlsAnchorSelection{}, tlsAnchorPublication{}, tlsAnchorSSLTrustRecord{}, ErrStateCorrupt
	}
	key := contentDigest(rawPair)
	if found, ok := cache[key]; ok {
		return found.selection, found.bundle, found.ssl, nil
	}
	var selection tlsAnchorSelection
	var bundle tlsAnchorPublication
	var ssl tlsAnchorSSLTrustRecord
	state := &PrivateState{directory: directory, platform: platform}
	native, ok := directory.(CheckpointStateDirectory)
	if !ok || pair.AnchorSelection == nil || pair.Runtime.TLS.AnchorGeneration == 0 {
		return selection, bundle, ssl, ErrTLSMaterial
	}
	selectionName := anchorReceiptName("selection", pair.Runtime.TLS.AnchorGeneration, true)
	file, err := directory.Read(selectionName)
	scoped := true
	if errors.Is(err, ErrStateMissing) {
		selectionName, scoped = tlsAnchorSelectionFile, false
		file, err = directory.Read(selectionName)
	}
	proof, proofErr := native.ReadProof(selectionName)
	if err != nil || proofErr != nil || proof != *pair.AnchorSelection || proof.Identity != file.Stamp.Identity || proof.SHA256 != file.Stamp.SHA256 ||
		decode(bytes.NewReader(file.Data), &selection) != nil {
		return selection, bundle, ssl, ErrStateCorrupt
	}
	bundle, _, err = readTLSAnchorPublicationNamed(state, anchorReceiptName("publication", pair.Runtime.TLS.AnchorGeneration, scoped))
	if err != nil {
		return selection, bundle, ssl, err
	}
	ssl, _, err = readAnchorSSLTrustRecord(state, bundle)
	if err != nil || selection.Validate(bundle, ssl, platform) != nil || scoped != (bundle.Source.Runtime.TLS.AnchorGeneration != 0) {
		return selection, bundle, ssl, ErrStateCorrupt
	}
	for name, expected := range map[string]FileProof{anchorBundleReceiptName(bundle, "publication"): selection.Bundle, anchorBundleReceiptName(bundle, "ssl-trust"): selection.SSL} {
		observed, err := native.ReadProof(name)
		if err != nil || observed != expected {
			return selection, bundle, ssl, ErrStateConflict
		}
	}
	if pair.Runtime.TLS.AnchorGeneration != bundle.Generation || len(pair.History) < len(bundle.Source.History)+1 {
		return selection, bundle, ssl, ErrStateCorrupt
	}
	for index, old := range bundle.Source.History {
		if pair.History[index] != old {
			return selection, bundle, ssl, ErrStateCorrupt
		}
	}
	source := pair.History[len(bundle.Source.History)]
	if source.Generation != bundle.Source.Runtime.Generation || source.Runtime != bundle.Source.PreparedRuntime.Proof ||
		source.Installation != bundle.Source.PreparedInstallation.Proof || source.CommittedAt != bundle.Source.UpdatedAt {
		return selection, bundle, ssl, ErrStateCorrupt
	}
	if pair.Runtime.Generation == bundle.Generation {
		if pair.Runtime != selection.Runtime || !reflect.DeepEqual(pair.Installation, selection.Installation) || pair.Before == nil ||
			pair.Before.Runtime != bundle.Source.Runtime || !reflect.DeepEqual(pair.Before.Installation, bundle.Source.Installation) ||
			pair.Before.RuntimeProof != source.Runtime || pair.Before.InstallationProof != source.Installation {
			return selection, bundle, ssl, ErrStateCorrupt
		}
	} else {
		selected := pair.History[bundle.Generation-1]
		raw, _ := json.Marshal(selection.Installation)
		if selected.Generation != bundle.Generation || selected.Runtime.SHA256 != selection.Installation.RuntimeSHA256 || selected.Installation.SHA256 != contentDigest(raw) ||
			pair.Before == nil || pair.Before.Runtime.TLS.AnchorGeneration != bundle.Generation {
			return selection, bundle, ssl, ErrStateCorrupt
		}
	}
	// The immutable bundle and full original native CA provenance must still
	// match. Missing/corrupt provenance produces review, never a guessed root.
	root, ok := directory.(*localStateDirectory)
	if !ok {
		return selection, bundle, ssl, ErrUnsupportedPlatform
	}
	files := &localTLSMaterialFiles{root: root, installedName: tlsAnchorDirectoryName(bundle.Generation), stageName: anchorBundleStageName(bundle)}
	installed, staged, err := files.presence()
	if err != nil || !installed || staged {
		return selection, bundle, ssl, ErrTLSMaterial
	}
	tlsRecord := TLSInitialPublication{Version: ModelVersion, InstallationID: selection.Runtime.InstallationID, Generation: bundle.Generation,
		RuntimeSHA256: bundle.Source.Installation.RuntimeSHA256, Directory: bundle.Directory, Files: bundle.Files, Phase: EffectCommitted,
		CreatedAt: bundle.CreatedAt, UpdatedAt: bundle.UpdatedAt}
	material, err := files.verify(tlsRecord, false)
	if err != nil {
		return selection, bundle, ssl, err
	}
	info, err := ValidateTLSMaterial(material, bundle.Info.LeafNotBefore)
	clearTLSMaterial(material)
	if err != nil || info != bundle.Info {
		return selection, bundle, ssl, ErrTLSMaterial
	}
	initial, stamp, err := (&PrivateTLSMaterial{state: state}).ownedRecord(Snapshot{Runtime: bundle.Source.Runtime})
	if err != nil || !reflect.DeepEqual(initial, bundle.Initial) || stamp != (FileStamp{Identity: bundle.InitialStamp.Identity, SHA256: bundle.InitialStamp.SHA256}) {
		return selection, bundle, ssl, ErrStateConflict
	}
	var oldMaterial *TLSMaterial
	if bundle.Source.Runtime.TLS.AnchorGeneration == 0 {
		oldFiles, fileErr := newTLSMaterialFiles(state)
		if fileErr != nil {
			return selection, bundle, ssl, fileErr
		}
		oldMaterial, err = oldFiles.verify(initial, false)
	} else {
		_, previous, _, lineageErr := nativeAnchorSelectionCached(directory, platform, bundle.Source, cache)
		if lineageErr != nil || previous.Info.CAFingerprint != bundle.Previous.Fingerprint || previous.Files["ca.pem"].Identity != bundle.Previous.Certificate.Identity ||
			previous.Files["ca.pem"].SHA256 != bundle.Previous.Certificate.SHA256 {
			return selection, bundle, ssl, ErrResourceReceipt
		}
		oldFiles := &localTLSMaterialFiles{root: root, installedName: tlsAnchorDirectoryName(previous.Generation), stageName: anchorBundleStageName(previous)}
		oldMaterial, err = oldFiles.verify(TLSInitialPublication{Version: ModelVersion, InstallationID: bundle.Source.Runtime.InstallationID,
			Generation: previous.Generation, RuntimeSHA256: previous.Source.Installation.RuntimeSHA256, Directory: previous.Directory, Files: previous.Files,
			Phase: EffectCommitted, CreatedAt: previous.CreatedAt, UpdatedAt: previous.UpdatedAt}, false)
	}
	if err != nil {
		return selection, bundle, ssl, err
	}
	defer clearTLSMaterial(oldMaterial)
	oldInfo, err := ValidateTLSMaterial(oldMaterial, bundle.Previous.NotBefore)
	if err != nil || oldInfo.CAFingerprint != bundle.Previous.Fingerprint {
		return selection, bundle, ssl, ErrTLSMaterial
	}
	// Later roots retain the same generic journal, including effects dispatched
	// under older roots. Bind every archived effect through the verified source
	// lineage instead of accepting a matching path or rewriting its generation.
	if ssl.PreviousJournal != nil && !trustEffectsBoundForPair(state, ssl.PreviousJournal.Journal, bundle.Source, anchorPairHistory(bundle.Source), cache) {
		return selection, bundle, ssl, ErrResourceReceipt
	}
	oldLeaf, stamp, err := readTLSLeafPublicationFor(state, bundle.Source.Runtime)
	if ssl.PreviousLeaf == nil {
		if !errors.Is(err, ErrStateMissing) {
			return selection, bundle, ssl, ErrStateConflict
		}
	} else {
		proof, proofErr := native.ReadProof(tlsLeafJournalName(bundle.Source.Runtime))
		if err != nil || proofErr != nil || proof != *ssl.PreviousLeafProof || proof.Identity != stamp.Identity || proof.SHA256 != stamp.SHA256 ||
			!reflect.DeepEqual(oldLeaf, *ssl.PreviousLeaf) {
			return selection, bundle, ssl, ErrStateConflict
		}
		for _, leaf := range append(slices.Clone(oldLeaf.History), oldLeaf.Leaf) {
			files, err := tlsLeafFilesForRecord(state, leaf)
			if err != nil {
				return selection, bundle, ssl, err
			}
			material, err := files.verify(leaf, false, oldMaterial, leaf.Info.LeafNotBefore)
			if err != nil {
				return selection, bundle, ssl, err
			}
			clearTLSMaterial(material)
		}
	}
	cache[key] = nativeAnchorRecords{selection: selection, bundle: bundle, ssl: ssl}
	return selection, bundle, ssl, nil
}

func validateNativeAnchorSelection(directory StateDirectory, platform Platform, pair InitialPublication) error {
	if pair.Runtime.TLS.AnchorGeneration == 0 && pair.AnchorSelection == nil {
		return nil
	}
	_, _, _, err := nativeAnchorSelection(directory, platform, pair)
	return err
}

// Separate replacement SSL effects deliberately never enter the initial
// generic journal. Only the protected selection can supply their provenance.
func selectedAnchorTrustInstallLocked(state *PrivateState, pair InitialPublication) (TrustEffect, error) {
	_, _, ssl, err := nativeAnchorSelection(state.directory, state.platform, pair)
	if err != nil || ssl.Effect.Phase != EffectCommitted || ssl.Effect.After == nil {
		return TrustEffect{}, ErrResourceReceipt
	}
	return ssl.Effect, nil
}

func selectedTLSAnchor(state *PrivateState, snapshot Snapshot) (*TLSMaterial, error) {
	pair, _, err := readInitialPublication(state.directory, state.platform)
	if err != nil {
		return nil, err
	}
	_, bundle, _, err := nativeAnchorSelection(state.directory, state.platform, pair)
	if err != nil || snapshot.Runtime.TLS.AnchorGeneration != bundle.Generation {
		return nil, ErrTLSMaterial
	}
	root, ok := state.directory.(*localStateDirectory)
	if !ok {
		return nil, ErrUnsupportedPlatform
	}
	files := &localTLSMaterialFiles{root: root, installedName: tlsAnchorDirectoryName(bundle.Generation), stageName: anchorBundleStageName(bundle)}
	return files.verify(TLSInitialPublication{Version: ModelVersion, InstallationID: snapshot.Runtime.InstallationID, Generation: bundle.Generation,
		RuntimeSHA256: bundle.Source.Installation.RuntimeSHA256, Directory: bundle.Directory, Files: bundle.Files, Phase: EffectCommitted,
		CreatedAt: bundle.CreatedAt, UpdatedAt: bundle.UpdatedAt}, false)
}

// Historical generic trust effects remain bound to the root that dispatched
// them. The separate replacement SSL receipt is NOT rewritten/adopted into the
// old journal, even though it was dispatched while the old scope was active.
func trustEffectsBoundForState(state *PrivateState, journal FileEffectJournal, expected RuntimeConfig, history map[uint64]string) bool {
	if expected.TLS.AnchorGeneration == 0 {
		return trustEffectsBound(journal, expected, state.platform, history)
	}
	pair, _, err := readInitialPublication(state.directory, state.platform)
	if err != nil || pair.Runtime != expected {
		return false
	}
	return trustEffectsBoundForPair(state, journal, pair, history, make(map[string]nativeAnchorRecords))
}

func trustEffectsBoundForPair(state *PrivateState, journal FileEffectJournal, pair InitialPublication, history map[uint64]string, cache map[string]nativeAnchorRecords) bool {
	expected := pair.Runtime
	if expected.TLS.AnchorGeneration == 0 {
		return trustEffectsBound(journal, expected, state.platform, history)
	}
	_, bundle, ssl, err := nativeAnchorSelectionCached(state.directory, state.platform, pair, cache)
	if err != nil {
		return false
	}
	older := FileEffectJournal{Trusts: []TrustEffect{}}
	for _, effect := range journal.Trusts {
		if effect.Generation < bundle.Generation {
			// A matching old path/hash alone cannot invent a past dispatch.
			found := false
			if ssl.PreviousJournal != nil {
				for _, old := range ssl.PreviousJournal.Journal.Trusts {
					if old.ID == effect.ID && (reflect.DeepEqual(old, effect) || validTrustAdvance(old, effect)) {
						found = true
					}
				}
			}
			if !found {
				return false
			}
			older.Trusts = append(older.Trusts, effect)
			continue
		}
		bound, valid := effectRuntimeDigest(expected, effect.Generation, history)
		if !valid || !trustTargetBound(effect.Target, expected, state.platform) || effect.RuntimeSHA256 != bound {
			return false
		}
	}
	return len(older.Trusts) == 0 || trustEffectsBoundForPair(state, older, bundle.Source, history, cache)
}

func anchorRecoveryNames(state *PrivateState, pair InitialPublication) (map[string]bool, error) {
	return anchorRecoveryNamesWithDispatch(state, pair, pair)
}

func anchorRecoveryNamesWithDispatch(state *PrivateState, pair InitialPublication, current InitialPublication) (map[string]bool, error) {
	_, bundle, ssl, err := nativeAnchorSelection(state.directory, state.platform, pair)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{anchorBundleReceiptName(bundle, "selection"): true, anchorBundleReceiptName(bundle, "publication"): true, anchorBundleReceiptName(bundle, "ssl-trust"): true,
		tlsAnchorDirectoryName(bundle.Generation): true, tlsInitialFile: true}
	if bundle.Source.Runtime.TLS.AnchorGeneration != 0 {
		previous, err := anchorRecoveryNamesWithDispatch(state, bundle.Source, current)
		if err != nil {
			return nil, err
		}
		for name := range previous {
			names[name] = true
		}
	} else {
		previous, err := ownedInitialServiceRecoveryNames(state, bundle.Source)
		if err != nil {
			return nil, err
		}
		for name := range previous {
			names[name] = true
		}
	}
	if _, _, err := readHistoricalAnchorTrustRemovalLocked(state, current, bundle, ssl); err == nil {
		names[historicalAnchorTrustRemovalName(bundle.Generation)] = true
	} else if !errors.Is(err, ErrStateMissing) {
		return nil, err
	}
	if _, _, err := readAnchorListenerForPair(state, pair); err == nil {
		names[anchorListenerName(bundle)] = true
	} else if !errors.Is(err, ErrStateMissing) {
		return nil, err
	}
	listed, err := state.directory.Names()
	if err != nil {
		return nil, err
	}
	prefix := tlsAnchorDirectoryName(bundle.Generation) + "-service-"
	for _, name := range listed {
		if !ownedAnchorListenerReceiptName(name) || !strings.HasPrefix(name, prefix) {
			continue
		}
		record, _, err := readAnchorListenerNamed(state, pair, name)
		if err != nil || record.Runtime == nil {
			return nil, ErrInitialListener
		}
		if err := anchorListenerHistoryIntentLocked(state, pair, record); err != nil {
			return nil, err
		}
		names[name] = true
	}
	if ssl.PreviousLeaf != nil {
		names[tlsLeafJournalName(bundle.Source.Runtime)], names[tlsLeafDirectoryName(ssl.PreviousLeaf.Leaf.Generation)] = true, true
		for _, old := range ssl.PreviousLeaf.History {
			names[tlsLeafDirectoryName(old.Generation)] = true
		}
	}
	return names, nil
}

// During private-pair recovery the pair may be pending, so ordinary journal
// loaders correctly refuse it. Read only the typed start provenance here and
// bind its hashes to the protected pair history; this does not classify/replay.
func anchorListenerHistoryIntentLocked(state *PrivateState, pair InitialPublication, record anchorListenerRecord) error {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(pair.Runtime.StateDir, "setup"), state.platform.UserID, false)
	if err != nil {
		return ErrInitialListener
	}
	defer directory.Close()
	if lockEffectJournal(directory, false) != nil {
		return ErrInitialListener
	}
	file, err := directory.Read(journalFile)
	if err != nil {
		return ErrInitialListener
	}
	journal, err := ReadFileEffectJournal(bytes.NewReader(file.Data))
	if err != nil || journal.InstallationID != pair.Runtime.InstallationID {
		return ErrInitialListener
	}
	for _, effect := range journal.Services {
		if effect.ID != record.EffectID {
			continue
		}
		bound, valid := effectRuntimeDigest(pair.Runtime, effect.Generation, anchorPairHistory(pair))
		agent, agentErr := ManagedLaunchAgent(pair.Runtime, state.platform)
		if !valid || bound != effect.RuntimeSHA256 || agentErr != nil || effect.Agent != agent {
			return ErrInitialListener
		}
		if effect.Action != ServiceStart || effect.Generation != record.Preview.Generation || effect.RuntimeSHA256 != record.Listener.RuntimeSHA256 || effect.Origin != record.Preview.Origin ||
			effect.BeforeFile == nil || *effect.BeforeFile != record.Agent || effect.BeforeService == nil || effect.BeforeService.Loaded || effect.CreatedAt.Before(record.ApprovedAt) || !effect.CreatedAt.Before(record.Preview.ExpiresAt) {
			return ErrInitialListener
		}
		if record.Listener.Phase == EffectCommitted && (effect.Phase == EffectIntent || effect.Phase == EffectCommitted) && (effect.AfterService == nil || effect.AfterService.Service.ProcessID == record.Listener.ConsumerPID) {
			return nil
		}
		if record.Listener.Phase == EffectIntent && effect.Phase == EffectIntent && pair.Installation.RuntimeSHA256 == record.Listener.RuntimeSHA256 {
			return nil
		}
		return ErrInitialListener
	}
	return ErrInitialListener
}
