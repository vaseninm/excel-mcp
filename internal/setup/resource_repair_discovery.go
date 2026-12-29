//go:build darwin || linux

package setup

import "errors"

// Bounded, read-only hints from protected state. A suggestion deliberately
// does not claim native eligibility, write authority or readiness.
func maintenanceResourceReview(state *PrivateState, pair InitialPublication) (*SetupResourceReview, error) {
	review := &SetupResourceReview{Reason: "resource-selectors-require-fresh-native-preview", NextAction: "Cancel the metadata-only legacy preview to leave state unchanged. Select an operation or dependency-ordered sequence, request fresh previews and separately approve each step. Unknown/edited resources remain retained; do not restore a whole old configuration.", PreserveRecordedState: true}
	add := func(request SetupResourceRepairRequest) {
		for _, old := range review.Suggestions {
			if old == request {
				return
			}
		}
		if len(review.Suggestions) >= MaxResourceRepairSteps {
			review.Truncated = true
			return
		}
		review.Suggestions = append(review.Suggestions, request)
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return review, err
	}
	loaded, err := store.Load()
	if err != nil {
		if errors.Is(err, ErrStateMissing) {
			return review, nil
		}
		return review, err
	}
	j := loaded.Journal
	if unresolvedUninstallJournal(j) {
		review.Reason = "recorded-uninstall-is-terminal-or-pending"
		review.NextAction = "Only reconcile recorded uninstall metadata and retained outcomes. Do not reopen enrollment, clients or service from resource suggestions."
		return review, nil
	}
	for _, effect := range j.Effects {
		if effect.Phase == EffectNotApplied {
			continue
		}
		op := "classify-file"
		if effect.Repair != nil {
			op = "classify-repair-file"
		}
		add(SetupResourceRepairRequest{Operation: op, EffectID: effect.ID})
		if effect.Phase == EffectCommitted {
			if effect.Repair == nil {
				add(SetupResourceRepairRequest{Operation: "complete-recorded-file", EffectID: effect.ID})
			} else {
				switch effect.Kind {
				case ResourceManifest:
					add(SetupResourceRepairRequest{Operation: "complete-manifest-ownership"})
				case ResourceClient:
					add(SetupResourceRepairRequest{Operation: "complete-client-ownership", Client: effect.Client})
				}
			}
		}
	}
	for _, effect := range j.Services {
		if effect.Action == ServiceFile {
			if effect.Phase == EffectNotApplied {
				continue
			}
			op := "classify-file"
			if effect.Repair != nil {
				op = "classify-repair-file"
			}
			add(SetupResourceRepairRequest{Operation: op, EffectID: effect.ID})
			if effect.Phase == EffectCommitted && effect.Repair == nil {
				add(SetupResourceRepairRequest{Operation: "complete-early-service-file", EffectID: effect.ID})
			}
		} else if effect.Action == ServiceStart || effect.Action == ServiceStop {
			add(SetupResourceRepairRequest{Operation: "classify-service", EffectID: effect.ID})
		}
	}
	for _, effect := range j.Trusts {
		if effect.Phase != EffectCommitted && effect.Phase != EffectNotApplied {
			add(SetupResourceRepairRequest{Operation: "classify-trust", EffectID: effect.ID})
		}
	}
	for _, effect := range j.Directories {
		if effect.Phase != EffectCommitted && effect.Phase != EffectNotApplied {
			add(SetupResourceRepairRequest{Operation: "classify-client-directory", EffectID: effect.ID})
		}
	}
	for _, effect := range j.ManifestDirectories {
		if effect.Phase != EffectCommitted && effect.Phase != EffectNotApplied {
			add(SetupResourceRepairRequest{Operation: "classify-wef-directory", EffectID: effect.ID})
		}
	}
	manifestOwned := false
	for _, resource := range pair.Installation.Resources {
		switch resource.Kind {
		case ResourceManifest:
			manifestOwned = true
			add(SetupResourceRepairRequest{Operation: "missing-wef-directory"})
			add(SetupResourceRepairRequest{Operation: "missing-manifest"})
		case ResourceService:
			add(SetupResourceRepairRequest{Operation: "missing-launchagents-directory"})
			add(SetupResourceRepairRequest{Operation: "missing-plist"})
			add(SetupResourceRepairRequest{Operation: "start-owned-anchor"})
		case ResourceClient:
			add(SetupResourceRepairRequest{Operation: "missing-client-directory", Client: resource.Client})
			add(SetupResourceRepairRequest{Operation: "missing-client-entry", Client: resource.Client})
		}
	}
	add(SetupResourceRepairRequest{Operation: "classify-enrollment"})
	add(SetupResourceRepairRequest{Operation: "continue-enrollment"})
	if !manifestOwned && pair.Runtime.TLS.AnchorGeneration == 0 {
		add(SetupResourceRepairRequest{Operation: "continue-early-manifest"})
	}
	if pair.Runtime.TLS.AnchorGeneration != 0 {
		current := pair
		for depth := 0; current.Runtime.TLS.AnchorGeneration != 0; depth++ {
			if depth >= MaxPrivatePairHistory {
				return resourceRepairReview("select-anchor"), ErrResourceReceipt
			}
			_, bundle, _, err := nativeAnchorSelection(state.directory, state.platform, current)
			if err != nil || bundle.Source.Runtime.TLS.AnchorGeneration >= bundle.Generation {
				return resourceRepairReview("select-anchor"), ErrResourceReceipt
			}
			add(SetupResourceRepairRequest{Operation: "remove-historical-trust", HistoricalGeneration: bundle.Generation})
			add(SetupResourceRepairRequest{Operation: "classify-historical-trust", HistoricalGeneration: bundle.Generation})
			current = bundle.Source
		}
	}
	return review, nil
}
