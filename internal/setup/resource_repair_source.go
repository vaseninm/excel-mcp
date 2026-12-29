package setup

import (
	"encoding/json"
	"reflect"
)

// ResourceRepairSource binds a replacement to the exact old private ownership
// pair. It is journal evidence, never a capability to write a caller's path.
// Keeping native proofs lets later generations verify the source against
// protected commit history without forgetting the missing resource.
type ResourceRepairSource struct {
	Before   PrivatePairBefore `json:"before"`
	Resource OwnedResource     `json:"resource"`
}

func (source ResourceRepairSource) valid(kind ResourceKind, client Client, target string, generation uint64) bool {
	before := source.Before
	runtime, installation := before.Runtime, before.Installation
	raw, err := json.Marshal(runtime)
	installationRaw, installationErr := json.Marshal(installation)
	if err != nil || installationErr != nil || runtime.Validate() != nil || installation.Validate() != nil ||
		runtime.Generation != generation || installation.Generation != generation || installation.InstallationID != runtime.InstallationID ||
		installation.RuntimeSHA256 != contentDigest(raw) || source.Resource.Validate() != nil || source.Resource.Kind != kind ||
		source.Resource.Client != client || source.Resource.Stamp.Path != target ||
		before.RuntimeProof.validate(true) != nil || !before.RuntimeProof.Exists || before.RuntimeProof.Mode != 0o600 || before.RuntimeProof.SHA256 != contentDigest(raw) ||
		before.InstallationProof.validate(true) != nil || !before.InstallationProof.Exists || before.InstallationProof.Mode != 0o600 || before.InstallationProof.SHA256 != contentDigest(installationRaw) {
		return false
	}
	count := 0
	for _, resource := range installation.Resources {
		if resource == source.Resource {
			count++
		}
	}
	return count == 1
}

// Called with state.mu held. A complete source before image must match actual
// private-pair proofs, not a digest accepted from public IPC.
func resourceRepairSourcesBound(state *PrivateState, current Snapshot, journal FileEffectJournal) bool {
	sources := []*ResourceRepairSource{}
	for _, effect := range journal.Services {
		if effect.Repair != nil {
			sources = append(sources, effect.Repair)
		}
	}
	for _, effect := range journal.Effects {
		if effect.Repair != nil {
			sources = append(sources, effect.Repair)
		}
	}
	if len(sources) == 0 {
		return true
	}
	pair, _, err := readInitialPublication(state.directory, state.platform)
	if err != nil || pair.Phase != EffectCommitted || pair.Runtime != current.Runtime || !reflect.DeepEqual(pair.Installation, current.Installation) {
		return false
	}
	for _, source := range sources {
		before := source.Before
		if before.Validate(state.platform) != nil || before.Runtime.InstallationID != current.Runtime.InstallationID ||
			before.Runtime.Generation > current.Runtime.Generation || before.Runtime.StateDir != current.Runtime.StateDir ||
			before.Runtime.Executable != current.Runtime.Executable || before.Runtime.Origin != current.Runtime.Origin {
			return false
		}
		bound := false
		if before.Runtime.Generation == current.Runtime.Generation {
			bound = before.Runtime == current.Runtime && reflect.DeepEqual(before.Installation, current.Installation) &&
				pair.PreparedRuntime != nil && pair.PreparedInstallation != nil &&
				before.RuntimeProof == pair.PreparedRuntime.Proof && before.InstallationProof == pair.PreparedInstallation.Proof
		} else {
			for _, commit := range pair.History {
				if commit.Generation == before.Runtime.Generation && commit.Runtime == before.RuntimeProof && commit.Installation == before.InstallationProof {
					bound = true
				}
			}
		}
		if !bound {
			return false
		}
	}
	return true
}
