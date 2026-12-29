//go:build darwin || linux

package setup

import "errors"

const historicalTrustRemovalUnconfirmed = "historical-trust-removal-unconfirmed"

// Read-only receipt reporting, not a native trust observation or removal
// capability. A missing/pending receipt cannot prove either present trust or
// native absence. Only an acknowledged committed removal suppresses review.
func uninstallHistoricalTrustReview(state *PrivateState) ([]SetupMaintenanceItem, error) {
	if state == nil {
		return nil, ErrResourceReceipt
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.directory == nil {
		return nil, ErrStateClosed
	}
	pair, _, err := readInitialPublication(state.directory, state.platform)
	if err != nil || pair.Phase != EffectCommitted {
		return nil, ErrResourceReceipt
	}
	items := []SetupMaintenanceItem{}
	current := pair
	for depth := 0; current.Runtime.TLS.AnchorGeneration != 0; depth++ {
		if depth >= MaxPrivatePairHistory {
			return nil, ErrResourceReceipt
		}
		_, bundle, ssl, err := nativeAnchorSelection(state.directory, state.platform, current)
		if err != nil || bundle.Source.Runtime.TLS.AnchorGeneration >= bundle.Generation {
			return nil, ErrResourceReceipt
		}
		installed, err := historicalAnchorInstallLocked(state, bundle, ssl)
		if err != nil {
			return nil, ErrResourceReceipt
		}
		if !historicalAnchorOwned(bundle.Source.Installation, OwnedResource{Kind: ResourceTrust, Stamp: ResourceStamp{
			Path: installed.Target.Certificate.Path, Identity: installed.After.RecordIdentity, SHA256: installed.After.RecordSHA256}}) {
			return nil, ErrResourceReceipt
		}
		record, _, err := readHistoricalAnchorTrustRemovalLocked(state, pair, bundle, ssl)
		if err != nil && !errors.Is(err, ErrStateMissing) {
			return nil, ErrResourceReceipt // Corrupt provenance is never "removed".
		}
		if err != nil || record.Phase != EffectCommitted {
			items = append(items, SetupMaintenanceItem{Kind: ResourceTrust, Path: installed.Target.Certificate.Path,
				Fingerprint: installed.Target.Fingerprint, HistoricalGeneration: bundle.Generation,
				State: historicalTrustRemovalUnconfirmed})
		}
		current = bundle.Source
	}
	return items, nil
}

// Logical recovery erasure is an independent, explicitly approved policy. Its
// success must not turn unconfirmed historical trust removal into full uninstall.
func finishUninstallHistoricalTrustReport(response SetupMaintenanceResponse) (SetupMaintenanceResponse, error) {
	for _, item := range response.Retained {
		if item.State == historicalTrustRemovalUnconfirmed {
			response.Stage, response.ErrorCode, response.Complete = "historical-trust-review-required", "HISTORICAL_TRUST_REMOVAL_UNCONFIRMED", false
			return response, ErrResourceReceipt
		}
	}
	return response, nil
}
