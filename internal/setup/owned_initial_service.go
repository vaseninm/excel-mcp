//go:build darwin || linux

package setup

import (
	"path"
	"strings"
	"time"
)

// Missing bootstrap is a distinct, exact early-install state. No ledger/key
// initialization is available from this read-only/start capability.
func captureOwnedServicePrerequisites(state *PrivateState, config RuntimeConfig, helper ResourceStamp, files *LocalLaunchAgentFiles, agent LaunchAgent) (tlsAnchorSelectionPrerequisites, *DirectoryProof, error) {
	proofs, err := captureAnchorSelectionPrerequisites(state, config, helper, files, agent)
	if err == nil {
		return proofs, nil, nil
	}
	if config.TLS.AnchorGeneration != 0 {
		return proofs, nil, err
	}
	parent, err := absentEarlyBootstrap(state)
	if err != nil {
		return proofs, nil, err
	}
	proofs = tlsAnchorSelectionPrerequisites{Helper: helper}
	file, err := files.Read(agent)
	if err != nil || !file.Proof.Exists || file.Proof.Mode != 0600 {
		return proofs, nil, ErrResourceReceipt
	}
	proofs.Agent = file.Proof
	proofs.Owner, err = anchorPrivateProof(state, "auth/pairing.json")
	if err != nil || !proofs.Owner.Exists || proofs.Owner.Mode != 0600 {
		return proofs, nil, ErrResourceReceipt
	}
	proofs.Keyring, err = anchorPrivateProof(state, "recovery/signing-keyring.json")
	if err != nil || !proofs.Keyring.Exists || proofs.Keyring.Mode != 0600 {
		return proofs, nil, ErrResourceReceipt
	}
	proofs.Journal, err = anchorSelectionJournalProof(state, config)
	if err != nil || !proofs.Journal.Exists {
		return proofs, nil, ErrResourceReceipt
	}
	confirmed, err := absentEarlyBootstrap(state)
	if err != nil || parent != confirmed {
		return proofs, nil, ErrEnrollment
	}
	return proofs, &parent, nil
}

func ownedInitialServiceTrust(state *PrivateState, snapshot Snapshot, journal FileEffectJournalSnapshot, now time.Time) (FileProof, TrustEffect, error) {
	var effect TrustEffect
	if snapshot.Runtime.TLS.AnchorGeneration != 0 {
		return FileProof{}, effect, ErrResourceReceipt
	}
	anchor, err := initialTLSAnchor(state, snapshot)
	if err != nil {
		return FileProof{}, effect, err
	}
	defer clearTLSMaterial(anchor)
	target, err := LoadManagedTrustTarget(state.platform, nil, snapshot, now)
	if err != nil {
		return FileProof{}, effect, err
	}
	for _, old := range journal.Journal.Trusts {
		if old.Target.Certificate.Path == snapshot.Runtime.TLS.CA {
			effect = old
		}
	}
	recordedTarget := effect.Target
	if matchesRecordedResource(recordedTarget.Certificate, target.Certificate) {
		recordedTarget.Certificate = target.Certificate
	}
	if effect.Validate() != nil || effect.Phase != EffectCommitted || effect.After == nil || recordedTarget != target ||
		!historicalAnchorOwned(snapshot.Installation, OwnedResource{Kind: ResourceTrust, Stamp: ResourceStamp{Path: target.Certificate.Path, Identity: effect.After.RecordIdentity, SHA256: effect.After.RecordSHA256}}) {
		return FileProof{}, effect, ErrTrustConflict
	}
	proof, err := state.directory.(CheckpointStateDirectory).ReadProof(tlsInitialFile)
	if err != nil || !proof.Exists || proof.Mode != 0600 {
		return FileProof{}, effect, ErrResourceReceipt
	}
	if path.Dir(target.Certificate.Path) != path.Join(snapshot.Runtime.StateDir, "tls") {
		return FileProof{}, effect, ErrResourceReceipt
	}
	return proof, effect, nil
}

func (native *anchorServiceState) trustTarget() TrustTarget {
	if native.initialTrust != nil {
		return native.initialTrust.Target
	}
	return anchorSSLTarget(native.bundle, native.platform)
}
func (native *anchorServiceState) trustProof() TrustProof {
	if native.initialTrust != nil && native.initialTrust.After != nil {
		return *native.initialTrust.After
	}
	if native.ssl.Effect.After != nil {
		return *native.ssl.Effect.After
	}
	return TrustProof{}
}

func ownedInitialServiceRecoveryNames(state *PrivateState, pair InitialPublication) (map[string]bool, error) {
	names := map[string]bool{}
	listed, err := state.directory.Names()
	if err != nil {
		return nil, err
	}
	for _, name := range listed {
		if !ownedAnchorListenerReceiptName(name) || !strings.HasPrefix(name, "tls-anchor-0-service-") {
			continue
		}
		record, _, err := readAnchorListenerNamed(state, pair, name)
		if err != nil || anchorListenerHistoryIntentLocked(state, pair, record) != nil {
			return nil, ErrInitialListener
		}
		names[name] = true
	}
	return names, nil
}
