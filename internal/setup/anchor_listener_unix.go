//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"reflect"
	"time"
)

// Separate durable attempt, not a new first-install receipt. This file is never
// overwritten to retry a failed start. Uncertain outcomes require observation.
type anchorListenerRecord struct {
	Version       int                   `json:"version"`
	Selection     FileProof             `json:"selection"`
	Agent         FileProof             `json:"agent"`
	EffectID      string                `json:"effect_id"`
	Preview       AnchorServicePreview  `json:"preview"`
	PreviewSHA256 string                `json:"preview_sha256"`
	ApprovedAt    time.Time             `json:"approved_at"`
	Listener      InitialListenerRecord `json:"listener"`
	Runtime       *RuntimeConfig        `json:"runtime,omitempty"`
}

func (record anchorListenerRecord) validate(selection tlsAnchorSelection, pair InitialPublication) error {
	preview := record.Preview
	raw, _ := json.Marshal(preview)
	expectedRuntime, expectedSHA := selection.Runtime, selection.Installation.RuntimeSHA256
	if record.Runtime != nil {
		expectedRuntime = *record.Runtime
		encoded, _ := json.Marshal(expectedRuntime)
		expectedSHA = contentDigest(encoded)
		if preview.Scope != "owned-selected-anchor-service-cold-start-only" || expectedRuntime.Validate() != nil || expectedRuntime.TLS.AnchorGeneration != selection.Runtime.TLS.AnchorGeneration ||
			expectedRuntime.TLS.CA != selection.Runtime.TLS.CA || expectedRuntime.InstallationID != selection.Runtime.InstallationID || expectedRuntime.StateDir != selection.Runtime.StateDir ||
			expectedRuntime.Listen != selection.Runtime.Listen || expectedRuntime.Origin != selection.Runtime.Origin || expectedRuntime.AppBundle != selection.Runtime.AppBundle || expectedRuntime.Executable != selection.Runtime.Executable ||
			expectedRuntime.Generation < selection.Runtime.Generation || anchorPairHistory(pair)[expectedRuntime.Generation] != expectedSHA {
			return ErrInitialListener
		}
	} else if preview.Scope != "selected-anchor-owned-service-cold-start-only" {
		return ErrInitialListener
	}
	if version(record.Version) != nil || record.Selection.validate(true) != nil || !record.Selection.Exists || record.Selection.Mode != 0o600 ||
		pair.AnchorSelection == nil || record.Selection != *pair.AnchorSelection || record.Agent.validate(true) != nil || !record.Agent.Exists || record.Agent.Mode != 0o600 ||
		!effectIdentity(record.EffectID) || preview.validate() != nil || preview.PlanID == selection.PlanID || preview.InstallationID != selection.Runtime.InstallationID ||
		preview.Generation != expectedRuntime.Generation || preview.Origin != expectedRuntime.Origin || record.PreviewSHA256 != contentDigest(raw) ||
		!timestamp(record.ApprovedAt) || record.ApprovedAt.Before(preview.CreatedAt) || !record.ApprovedAt.Before(preview.ExpiresAt) ||
		record.Listener.Validate() != nil || record.Listener.CreatedAt.Before(record.ApprovedAt) || !record.Listener.CreatedAt.Before(preview.ExpiresAt) ||
		record.Listener.InstallationID != preview.InstallationID || record.Listener.RuntimeSHA256 != expectedSHA ||
		record.Listener.Endpoint != (EndpointCandidate{Listen: expectedRuntime.Listen, Origin: expectedRuntime.Origin}) {
		return ErrInitialListener
	}
	return nil
}

// A separate original-root proof, not a synthesized anchor selector or a new
// first-install approval. Every dispatch remains bound to native TLS history.
func (record anchorListenerRecord) validateOwnedInitial(pair InitialPublication, proof FileProof, fingerprint string) error {
	if record.Runtime == nil {
		return ErrInitialListener
	}
	config, preview := *record.Runtime, record.Preview
	raw, _ := json.Marshal(config)
	previewRaw, _ := json.Marshal(preview)
	if config.Validate() != nil || config.TLS.AnchorGeneration != 0 || pair.Runtime.TLS.AnchorGeneration != 0 ||
		config.InstallationID != pair.Runtime.InstallationID || config.StateDir != pair.Runtime.StateDir || config.AppBundle != pair.Runtime.AppBundle || config.Executable != pair.Runtime.Executable ||
		config.Listen != pair.Runtime.Listen || config.Origin != pair.Runtime.Origin || config.TLS.CA != pair.Runtime.TLS.CA || anchorPairHistory(pair)[config.Generation] != contentDigest(raw) ||
		version(record.Version) != nil || record.Selection != proof || proof.validate(true) != nil || !proof.Exists || proof.Mode != 0600 ||
		record.Agent.validate(true) != nil || !record.Agent.Exists || record.Agent.Mode != 0600 || !effectIdentity(record.EffectID) ||
		preview.validate() != nil || preview.Scope != "owned-initial-root-service-cold-start-only" || preview.Fingerprint != fingerprint || preview.InstallationID != config.InstallationID || preview.Generation != config.Generation || preview.Origin != config.Origin ||
		record.PreviewSHA256 != contentDigest(previewRaw) || !timestamp(record.ApprovedAt) || record.ApprovedAt.Before(preview.CreatedAt) || !record.ApprovedAt.Before(preview.ExpiresAt) ||
		record.Listener.Validate() != nil || record.Listener.CreatedAt.Before(record.ApprovedAt) || !record.Listener.CreatedAt.Before(preview.ExpiresAt) ||
		record.Listener.InstallationID != config.InstallationID || record.Listener.RuntimeSHA256 != contentDigest(raw) || record.Listener.Endpoint != (EndpointCandidate{Listen: config.Listen, Origin: config.Origin}) {
		return ErrInitialListener
	}
	return nil
}

// Existing installation lock only. Ordinary later same-anchor generations may
// retain a consumed receipt, but an intent can serve only its exact root pair.
func readAnchorListener(state *PrivateState) (anchorListenerRecord, FileStamp, error) {
	pair, _, err := readInitialPublication(state.directory, state.platform)
	if err != nil {
		return anchorListenerRecord{}, FileStamp{}, err
	}
	if pair.Runtime.TLS.AnchorGeneration == 0 {
		if _, err := state.directory.Read(anchorListenerFile); !errors.Is(err, ErrStateMissing) {
			return anchorListenerRecord{}, FileStamp{}, ErrInitialListener
		}
	}
	if _, err := state.directory.Read(ownedAnchorListenerName(pair.Runtime)); !errors.Is(err, ErrStateMissing) {
		return readAnchorListenerNamed(state, pair, ownedAnchorListenerName(pair.Runtime))
	}
	// A consumed start may predate a metadata/leaf generation. Select only a
	// journal-derived name, never the latest filename in a directory listing.
	journal, err := anchorStartReadJournalLocked(state, Snapshot{Runtime: pair.Runtime, Installation: pair.Installation})
	if err == nil {
		for i := len(journal.Journal.Services) - 1; i >= 0; i-- {
			effect := journal.Journal.Services[i]
			if effect.Action != ServiceStart || effect.Generation < pair.Runtime.TLS.AnchorGeneration {
				continue
			}
			config := pair.Runtime
			config.Generation = effect.Generation
			name := ownedAnchorListenerName(config)
			if _, err := state.directory.Read(name); !errors.Is(err, ErrStateMissing) {
				return readAnchorListenerNamed(state, pair, name)
			}
			break
		}
	}
	if pair.Runtime.TLS.AnchorGeneration == 0 {
		return anchorListenerRecord{}, FileStamp{}, ErrStateMissing
	}
	return readAnchorListenerForPair(state, pair)
}

func anchorListenerName(bundle tlsAnchorPublication) string {
	if bundle.Source.Runtime.TLS.AnchorGeneration == 0 {
		return anchorListenerFile
	}
	return tlsAnchorDirectoryName(bundle.Generation) + "-listener.json"
}

func readAnchorListenerForPair(state *PrivateState, pair InitialPublication) (anchorListenerRecord, FileStamp, error) {
	_, bundle, _, err := nativeAnchorSelection(state.directory, state.platform, pair)
	if err != nil {
		return anchorListenerRecord{}, FileStamp{}, err
	}
	return readAnchorListenerNamed(state, pair, anchorListenerName(bundle))
}

func readAnchorListenerNamed(state *PrivateState, pair InitialPublication, name string) (anchorListenerRecord, FileStamp, error) {
	var record anchorListenerRecord
	file, err := state.directory.Read(name)
	if err != nil {
		return record, FileStamp{}, err
	}
	if decode(bytes.NewReader(file.Data), &record) != nil {
		return record, FileStamp{}, ErrInitialListener
	}
	if pair.Runtime.TLS.AnchorGeneration == 0 {
		initial, err := state.directory.Read(tlsInitialFile)
		publication, parseErr := ReadTLSInitialPublication(bytes.NewReader(initial.Data))
		proof, proofErr := state.directory.(CheckpointStateDirectory).ReadProof(tlsInitialFile)
		anchor, anchorErr := initialTLSAnchor(state, Snapshot{Runtime: pair.Runtime, Installation: pair.Installation})
		if err != nil || parseErr != nil || proofErr != nil || anchorErr != nil {
			clearTLSMaterial(anchor)
			return record, FileStamp{}, ErrInitialListener
		}
		info, infoErr := ValidateTLSMaterial(anchor, publication.CreatedAt)
		clearTLSMaterial(anchor)
		if infoErr != nil || record.validateOwnedInitial(pair, proof, info.CAFingerprint) != nil || name != ownedAnchorListenerName(*record.Runtime) {
			return record, FileStamp{}, ErrInitialListener
		}
		return record, file.Stamp, nil
	}
	selection, bundle, ssl, err := nativeAnchorSelection(state.directory, state.platform, pair)
	if err != nil {
		return record, FileStamp{}, err
	}
	if record.validate(selection, pair) != nil || record.Preview.Fingerprint != bundle.Info.CAFingerprint || record.Preview.PlanID == ssl.PlanID ||
		record.Runtime == nil && (selection.Prerequisites == nil || record.Agent != selection.Prerequisites.Agent) ||
		record.Runtime == nil && name != anchorListenerName(bundle) || record.Runtime != nil && name != ownedAnchorListenerName(*record.Runtime) {
		return record, FileStamp{}, ErrInitialListener
	}
	return record, file.Stamp, nil
}

func anchorListenerServiceIntent(state *PrivateState, snapshot Snapshot, record anchorListenerRecord) error {
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return ErrInitialListener
	}
	loaded, err := store.Load()
	if err != nil {
		return ErrInitialListener
	}
	agent, err := ManagedLaunchAgent(snapshot.Runtime, state.platform)
	if err != nil {
		return ErrInitialListener
	}
	for _, effect := range loaded.Journal.Services {
		if effect.ID != record.EffectID {
			continue
		}
		if effect.Action != ServiceStart || effect.Agent != agent || effect.Generation != record.Preview.Generation || effect.RuntimeSHA256 != record.Listener.RuntimeSHA256 ||
			effect.Origin != record.Preview.Origin || effect.BeforeFile == nil || *effect.BeforeFile != record.Agent || effect.BeforeService == nil || effect.BeforeService.Loaded ||
			effect.CreatedAt.Before(record.ApprovedAt) || !effect.CreatedAt.Before(record.Preview.ExpiresAt) {
			return ErrInitialListener
		}
		if record.Listener.Phase == EffectIntent && effect.Phase == EffectIntent && snapshot.Installation.RuntimeSHA256 == record.Listener.RuntimeSHA256 {
			return nil
		}
		if record.Listener.Phase == EffectCommitted && (effect.Phase == EffectIntent || effect.Phase == EffectCommitted) {
			if effect.AfterService != nil && effect.AfterService.Service.ProcessID != record.Listener.ConsumerPID {
				return ErrInitialListener
			}
			return nil
		}
		return ErrInitialListener
	}
	return ErrInitialListener
}

func receiveAnchorListener(ctx context.Context, platform Platform, backend StateBackend, expected RuntimeConfig, clock func() time.Time) (net.Listener, bool, error) {
	if ctx == nil || ctx.Err() != nil || expected.ValidatePlatform(platform) != nil || clock == nil {
		return nil, true, ErrInvalidModel
	}
	state, err := OpenPrivateState(platform, backend, false)
	if err != nil {
		return nil, true, err
	}
	current, loadErr := state.Load()
	record, stamp, recordErr := readAnchorListener(state)
	if loadErr != nil || current.Runtime != expected {
		_ = state.Close()
		return nil, true, ErrStateConflict
	}
	if errors.Is(recordErr, ErrStateMissing) {
		if expected.TLS.AnchorGeneration != 0 {
			names, err := state.directory.Names()
			if err != nil {
				_ = state.Close()
				return nil, true, ErrInitialListener
			}
			for _, name := range names {
				if statePreparedName(name) {
					_ = state.Close()
					return nil, true, ErrInitialListener // Unknown interrupted intent: no bind fallback.
				}
			}
		}
		_ = state.Close()
		return nil, false, nil
	}
	if recordErr != nil || anchorListenerServiceIntent(state, current, record) != nil {
		_ = state.Close()
		return nil, true, ErrInitialListener
	}
	if err := state.Close(); err != nil {
		return nil, true, err
	}
	if record.Listener.Phase == EffectCommitted {
		return nil, true, nil // Ordinary restart, no descriptor replay.
	}
	now := clock()
	if now.Before(record.Listener.CreatedAt) || !now.Before(record.Listener.ExpiresAt) || !now.Before(record.Preview.ExpiresAt) {
		return nil, true, ErrInitialListener
	}
	listener, acknowledge, err := receiveInitialListenerNative(ctx, record.Listener)
	if err != nil {
		return nil, true, err
	}
	defer acknowledge(false)
	failed := true
	defer func() {
		if failed {
			_ = listener.Close()
		}
	}()
	state, err = OpenPrivateState(platform, backend, false)
	if err != nil {
		return nil, true, err
	}
	defer state.Close()
	current, loadErr = state.Load()
	actual, actualStamp, recordErr := readAnchorListener(state)
	now = clock()
	if loadErr != nil || recordErr != nil || current.Runtime != expected || !reflect.DeepEqual(actual, record) || actualStamp != stamp ||
		ctx.Err() != nil || now.Before(record.Listener.CreatedAt) || !now.Before(record.Listener.ExpiresAt) || !now.Before(record.Preview.ExpiresAt) ||
		anchorListenerServiceIntent(state, current, record) != nil {
		return nil, true, ErrInitialListener
	}
	record.Listener.Phase, record.Listener.ConsumerPID = EffectCommitted, os.Getpid()
	raw, _ := json.Marshal(record)
	pair, _, pairErr := readInitialPublication(state.directory, state.platform)
	if pairErr != nil {
		return nil, true, ErrInitialListener
	}
	var name string
	if record.Runtime != nil {
		name = ownedAnchorListenerName(*record.Runtime)
	} else {
		_, bundle, _, bundleErr := nativeAnchorSelection(state.directory, state.platform, pair)
		if bundleErr != nil {
			return nil, true, ErrInitialListener
		}
		name = anchorListenerName(bundle)
	}
	if err := state.directory.Publish(name, raw, &stamp); err != nil {
		return nil, true, err
	}
	if err := state.Close(); err != nil {
		return nil, true, err
	}
	_ = acknowledge(true) // Durable consume precedes ACK; never resend the FD.
	failed = false
	return listener, true, nil
}
