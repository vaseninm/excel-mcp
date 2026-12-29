//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"os"
	"path"
	"reflect"
	"runtime"
	"time"

	"excel-mcp/internal/auth"
)

// Display evidence only. Neither an eligible item nor these verified flags is
// native removal consent, historical-time TLS readiness or Excel readiness.
type HistoricalAnchorSSLTrustReview struct {
	Version                    int                `json:"version"`
	Scope                      string             `json:"scope"`
	InstallationID             string             `json:"installation_id"`
	Generation                 uint64             `json:"generation"`
	ReplacementFingerprint     string             `json:"replacement_fingerprint"`
	ReplacementSSLVerified     bool               `json:"replacement_ssl_verified"`
	ReplacementServiceVerified bool               `json:"replacement_service_verified"`
	Item                       UninstallTrustItem `json:"item"`
	ObservedAt                 time.Time          `json:"observed_at"`
}

// There is deliberately no Bootstrap, Bootout, apply or remove interface here.
// Public callers cannot supply any native boundary, target or saved proof.
type historicalAnchorTrustBoundary struct {
	service    UninstallServiceObserver
	verifier   RelayIdentityVerifier
	run        func(context.Context, string, []byte, bool) ([]byte, error)
	clock      func() time.Time
	generation uint64
}

type historicalAnchorTrustFacts struct {
	snapshot   Snapshot
	pair       InitialPublication
	pairStamp  FileStamp
	selection  tlsAnchorSelection
	bundle     tlsAnchorPublication
	ssl        tlsAnchorSSLTrustRecord
	edgeBundle tlsAnchorPublication
	edgeSSL    tlsAnchorSSLTrustRecord
	journal    FileEffectJournalSnapshot
	proofs     tlsAnchorSelectionPrerequisites
	agent      LaunchAgent
	oldEffect  TrustEffect
	oldTarget  TrustTarget
	newTarget  TrustTarget
	oldCA      []byte
	oldLeaf    []byte
	newCA      []byte
	newLeaf    []byte
}

// ObserveHistoricalAnchorSSLTrust reviews the immediately preceding root in
// the protected lineage. It grants no removal or outcome-classification authority.
// It never opens a first-install session or changes active trust ownership.
func ObserveHistoricalAnchorSSLTrust(ctx context.Context, platform Platform) (HistoricalAnchorSSLTrustReview, error) {
	return observeHistoricalAnchorSSLTrust(ctx, platform, historicalAnchorTrustBoundary{})
}

func captureHistoricalAnchorTrust(ctx context.Context, platform Platform, now time.Time) (facts historicalAnchorTrustFacts, resultErr error) {
	return captureHistoricalAnchorTrustAt(ctx, platform, now, 0)
}

func captureHistoricalAnchorTrustAt(ctx context.Context, platform Platform, now time.Time, generation uint64) (facts historicalAnchorTrustFacts, resultErr error) {
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || runtime.GOOS != "darwin" || platform.OS != "darwin" || platform.UserID != os.Getuid() {
		return facts, ErrUnsupportedPlatform
	}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		return facts, err
	}
	defer func() {
		if state.Close() != nil {
			facts, resultErr = historicalAnchorTrustFacts{}, ErrStateConflict
		}
	}()
	state.mu.Lock()
	defer state.mu.Unlock()
	return captureHistoricalAnchorTrustAtLocked(ctx, state, now, nil, generation)
}

// The caller already owns the installation lock. Only the exact in-flight
// prepared receipt supplied by a native publisher may be present; unknown
// prepared files remain a conflict. No HTTPS is performed under this lock.
func captureHistoricalAnchorTrustLocked(ctx context.Context, state *PrivateState, now time.Time, prepared *StatePreparedFile) (facts historicalAnchorTrustFacts, resultErr error) {
	return captureHistoricalAnchorTrustAtLocked(ctx, state, now, prepared, 0)
}

func captureHistoricalAnchorTrustAtLocked(ctx context.Context, state *PrivateState, now time.Time, prepared *StatePreparedFile, generation uint64) (facts historicalAnchorTrustFacts, resultErr error) {
	platform := state.platform
	if state.directory == nil || ctx == nil || ctx.Err() != nil || !timestamp(now) {
		return facts, ErrResourceReceipt
	}
	var err error
	facts.snapshot, err = state.load()
	if err != nil {
		return facts, err
	}
	facts.pair, facts.pairStamp, err = readInitialPublication(state.directory, platform)
	if err != nil || facts.pair.Phase != EffectCommitted || facts.snapshot.Runtime.TLS.AnchorGeneration == 0 {
		return facts, ErrResourceReceipt
	}
	facts.selection, facts.bundle, facts.ssl, err = nativeAnchorSelection(state.directory, platform, facts.pair)
	if err != nil || facts.ssl.PreviousJournal == nil {
		return facts, ErrResourceReceipt
	}
	_, facts.edgeBundle, facts.edgeSSL, err = nativeHistoricalAnchorEdge(state, facts.pair, generation)
	if err != nil {
		return facts, err
	}
	names, err := state.directory.Names()
	if err != nil {
		return facts, err
	}
	for _, name := range names {
		if statePreparedName(name) {
			native, ok := state.directory.(CheckpointStateDirectory)
			if !ok || prepared == nil || prepared.Validate() != nil || name != prepared.Name {
				return facts, ErrResourceReceipt // Never adopt an interrupted unknown write.
			}
			proof, err := native.ReadProof(name)
			if err != nil || proof != prepared.Proof {
				return facts, ErrResourceReceipt
			}
		}
	}
	facts.agent, err = ManagedLaunchAgent(facts.snapshot.Runtime, platform)
	if err != nil {
		return facts, err
	}
	files, err := NewLocalLaunchAgentFiles(facts.snapshot.Runtime, platform)
	if err != nil {
		return facts, err
	}
	file, err := files.Read(facts.agent)
	if err != nil || ownedAgentFile(facts.snapshot, facts.agent, file) != nil {
		return facts, ErrServiceConflict
	}
	helper, err := macTrustHelperStamp(path.Join(facts.snapshot.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName), platform.UserID)
	if err != nil {
		return facts, err
	}
	facts.proofs, err = captureAnchorSelectionPrerequisites(state, facts.snapshot.Runtime, helper, files, facts.agent)
	if err != nil {
		return facts, err
	}
	credential, err := auth.LoadPairingCredential(auth.PairingConfig{Directory: path.Join(facts.snapshot.Runtime.StateDir, "auth")})
	if err != nil {
		return facts, ErrResourceReceipt
	}
	credential.Close()
	if _, err := readRepairEnrollmentLocked(state, facts.snapshot.Runtime); err != nil {
		return facts, err
	}
	confirmed, err := captureAnchorSelectionPrerequisites(state, facts.snapshot.Runtime, helper, files, facts.agent)
	if err != nil || confirmed != facts.proofs {
		return facts, ErrResourceReceipt
	}
	facts.journal, err = anchorStartReadJournalLocked(state, facts.snapshot)
	if err != nil || unresolvedUninstallJournal(facts.journal.Journal) {
		return facts, ErrResourceReceipt
	}
	// Derive the old owned entry ONLY from the immutable source and archived
	// dispatch. The active installation's ssl-trust entry belongs to the NEW CA.
	facts.oldTarget, facts.newTarget = facts.edgeBundle.Previous, anchorSSLTarget(facts.bundle, platform)
	facts.oldEffect, err = historicalAnchorInstallLocked(state, facts.edgeBundle, facts.edgeSSL)
	if err != nil {
		return facts, err
	}
	old := facts.oldEffect
	if old.Validate() != nil || old.Phase != EffectCommitted || old.After == nil || old.Target != facts.oldTarget {
		return facts, ErrResourceReceipt
	}
	oldOwned := OwnedResource{Kind: ResourceTrust, Stamp: ResourceStamp{Path: old.Target.Certificate.Path, Identity: old.After.RecordIdentity, SHA256: old.After.RecordSHA256}}
	newOwned := OwnedResource{Kind: ResourceTrust, Stamp: ResourceStamp{Path: facts.newTarget.Certificate.Path, Identity: facts.ssl.Effect.After.RecordIdentity, SHA256: facts.ssl.Effect.After.RecordSHA256}}
	if !historicalAnchorOwned(facts.edgeBundle.Source.Installation, oldOwned) || !historicalAnchorOwned(facts.snapshot.Installation, newOwned) || facts.oldTarget == facts.newTarget {
		return facts, ErrResourceReceipt
	}
	var currentOld TrustEffect
	for _, effect := range facts.journal.Journal.Trusts {
		if effect.Target.Certificate.Path == facts.oldTarget.Certificate.Path {
			currentOld = effect
		}
	}
	if facts.edgeBundle.Source.Runtime.TLS.AnchorGeneration == 0 && !reflect.DeepEqual(currentOld, old) {
		return facts, ErrResourceReceipt
	}
	// Only old record identity is historical. Replacement crypto and HTTPS
	// below use the actual current time, never this expired certificate's date.
	facts.oldCA, facts.oldLeaf, err = readMacTrustPublicBundle(platform, Snapshot{Runtime: facts.edgeBundle.Source.Runtime}, facts.oldTarget)
	if err != nil {
		return facts, err
	}
	anchor, err := initialTLSAnchor(state, facts.snapshot)
	if err != nil {
		return facts, err
	}
	defer clearTLSMaterial(anchor)
	material := anchor
	if facts.snapshot.Runtime.TLS.LeafGeneration != 0 {
		material, err = loadSelectedTLSLeaf(state, facts.snapshot, anchor, now)
		if err != nil {
			return facts, err
		}
		defer clearTLSMaterial(material)
	}
	info, err := ValidateTLSMaterial(material, now)
	ca, caOK := tlsSinglePEM(material.caPEM, "CERTIFICATE")
	leaf, _ := pem.Decode(material.chainPEM)
	if err != nil || !caOK || leaf == nil || leaf.Type != "CERTIFICATE" || info.CAFingerprint != facts.newTarget.Fingerprint {
		return facts, ErrTLSMaterial
	}
	facts.newCA, facts.newLeaf = ca, leaf.Bytes // Public DER only, no retained keys.
	if ctx.Err() != nil {
		return facts, ErrSetupApproval
	}
	return facts, nil
}

// Walk only protected, strictly descending native selectors. A canonical ID
// that is absent from this installation's lineage grants no authority.
func nativeHistoricalAnchorEdge(state *PrivateState, current InitialPublication, generation uint64) (InitialPublication, tlsAnchorPublication, tlsAnchorSSLTrustRecord, error) {
	scope := current
	for depth := 0; depth <= MaxPrivatePairHistory; depth++ {
		_, bundle, ssl, err := nativeAnchorSelection(state.directory, state.platform, scope)
		if err != nil {
			return InitialPublication{}, tlsAnchorPublication{}, tlsAnchorSSLTrustRecord{}, err
		}
		if generation == 0 || generation == bundle.Generation {
			return scope, bundle, ssl, nil
		}
		if generation >= bundle.Generation || bundle.Source.Runtime.TLS.AnchorGeneration == 0 {
			break
		}
		scope = bundle.Source
	}
	return InitialPublication{}, tlsAnchorPublication{}, tlsAnchorSSLTrustRecord{}, ErrResourceReceipt
}

// A later predecessor's install effect is retained in its own protected SSL
// receipt, not the generic initial journal. Never infer it from active ownership.
func historicalAnchorInstallLocked(state *PrivateState, bundle tlsAnchorPublication, ssl tlsAnchorSSLTrustRecord) (TrustEffect, error) {
	var effect TrustEffect
	if bundle.Source.Runtime.TLS.AnchorGeneration == 0 {
		if ssl.PreviousJournal == nil {
			return effect, ErrResourceReceipt
		}
		for _, previous := range ssl.PreviousJournal.Journal.Trusts {
			if previous.Target.Certificate.Path == bundle.Previous.Certificate.Path {
				effect = previous
			}
		}
	} else {
		_, _, previous, err := nativeAnchorSelection(state.directory, state.platform, bundle.Source)
		if err != nil {
			return effect, err
		}
		effect = previous.Effect
	}
	if effect.Validate() != nil || effect.Phase != EffectCommitted || effect.After == nil || effect.Target != bundle.Previous {
		return effect, ErrResourceReceipt
	}
	return effect, nil
}

func historicalAnchorOwned(installation Installation, resource OwnedResource) bool {
	for _, owned := range installation.Resources {
		if owned == resource {
			return true
		}
	}
	return false
}

func observeHistoricalAnchorSSLTrust(ctx context.Context, platform Platform, boundary historicalAnchorTrustBoundary) (result HistoricalAnchorSSLTrustReview, resultErr error) {
	if ctx == nil || ctx.Err() != nil {
		return result, ErrSetupApproval
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if boundary.clock == nil {
		boundary.clock = func() time.Time { return time.Now().UTC() }
	}
	last := boundary.clock()
	facts, err := captureHistoricalAnchorTrustAt(ctx, platform, last, boundary.generation)
	if err != nil {
		return result, err
	}
	if boundary.service == nil {
		boundary.service, err = NewLocalLaunchd(facts.snapshot.Runtime, platform)
	}
	if err != nil || boundary.service == nil {
		return result, ErrServiceUnavailable
	}
	if boundary.verifier == nil {
		boundary.verifier = LocalRelayIdentityVerifier{Platform: platform}
	}
	if boundary.run == nil {
		boundary.run = runMacTrustHelper
	}
	guard := func() error {
		now := boundary.clock()
		if !timestamp(now) || now.Before(last) || ctx.Err() != nil {
			return ErrSetupApproval
		}
		last = now
		fresh, err := captureHistoricalAnchorTrustAt(ctx, platform, now, boundary.generation)
		if err != nil || !reflect.DeepEqual(fresh, facts) {
			return ErrResourceReceipt
		}
		return nil
	}
	observe := func(target TrustTarget, ca, leaf []byte) (MacTrustObservation, error) {
		raw, err := json.Marshal(macTrustRequest{Version: ModelVersion, Action: "observe", Target: target, CA: ca, Leaf: leaf})
		if err != nil || len(raw) > MaxDocumentBytes {
			return MacTrustObservation{}, ErrTrustConflict
		}
		reply, err := boundary.run(ctx, facts.proofs.Helper.Path, raw, false)
		if err != nil || guard() != nil {
			return MacTrustObservation{}, ErrTrustUnavailable
		}
		return decodeMacTrustResponse(reply, target)
	}
	newSSL := func() error {
		observed, err := observe(facts.newTarget, facts.newCA, facts.newLeaf)
		proof, proofErr := macSSLTrustProof(facts.newTarget, observed)
		if err != nil || proofErr != nil || !proof.NarrowSSL || proof != *facts.ssl.Effect.After {
			return ErrTrustConflict
		}
		return nil
	}
	if newSSL() != nil {
		return result, ErrTrustConflict
	}
	old, err := observe(facts.oldTarget, facts.oldCA, facts.oldLeaf)
	if err != nil {
		return result, err
	}
	// Release every installation lock before HTTPS. The service itself reloads
	// protected metadata for identity; a matching label or PID is insufficient.
	service, err := boundary.service.Inspect(ctx, facts.agent)
	if err != nil || !service.valid() || !service.Loaded || service.ProcessID == 0 {
		return result, ErrServiceRepair
	}
	identity, err := boundary.verifier.Verify(ctx, facts.snapshot.Runtime)
	if err != nil || identity.InstallationID != facts.snapshot.Runtime.InstallationID || identity.Generation != facts.snapshot.Runtime.Generation ||
		identity.Origin != facts.snapshot.Runtime.Origin || identity.ProcessID != service.ProcessID || guard() != nil {
		return result, ErrServiceConflict
	}
	currentService, err := boundary.service.Inspect(ctx, facts.agent)
	if err != nil || currentService != service || ctx.Err() != nil {
		return result, ErrServiceConflict
	}
	freshOld, err := observe(facts.oldTarget, facts.oldCA, facts.oldLeaf)
	if err != nil || !reflect.DeepEqual(freshOld, old) || newSSL() != nil || guard() != nil {
		return result, ErrTrustConflict
	}
	// Native SSL observation may outlive the second post-HTTPS job check. Do
	// not label a replacement verified if the job changed during that helper.
	finalService, err := boundary.service.Inspect(ctx, facts.agent)
	if err != nil || finalService != service || guard() != nil {
		return result, ErrServiceConflict
	}
	item := UninstallTrustItem{Path: facts.oldTarget.Certificate.Path, Fingerprint: facts.oldTarget.Fingerprint, NotAfter: facts.oldTarget.NotAfter, State: "review-required"}
	proof, proofErr := uninstallSSLRecordProof(facts.oldTarget, old)
	expected := *facts.oldEffect.After
	expected.NarrowSSL = false
	if proofErr == nil {
		switch {
		case !proof.CertificatePresent:
			item.State = "certificate-missing"
		case proof.CertificateIdentity != expected.CertificateIdentity:
		case !proof.RecordPresent:
			item.State = "record-missing"
		case proof == expected:
			item.State = "owned-ssl-record"
		}
	}
	result = HistoricalAnchorSSLTrustReview{Version: ModelVersion, Scope: "historical-anchor-ssl-removal-review-only",
		InstallationID: facts.snapshot.Runtime.InstallationID, Generation: facts.snapshot.Runtime.Generation, ReplacementFingerprint: facts.newTarget.Fingerprint,
		ReplacementSSLVerified: true, ReplacementServiceVerified: true, Item: item, ObservedAt: last}
	return result, nil
}
