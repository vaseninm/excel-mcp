//go:build !darwin && !linux

package setup

func selectedAnchorTrustInstallLocked(state *PrivateState, pair InitialPublication) (TrustEffect, error) {
	return TrustEffect{}, ErrUnsupportedPlatform
}

func validateNativeAnchorSelection(directory StateDirectory, platform Platform, pair InitialPublication) error {
	if pair.Runtime.TLS.AnchorGeneration == 0 && pair.AnchorSelection == nil {
		return nil
	}
	return ErrUnsupportedPlatform
}
func selectedTLSAnchor(state *PrivateState, snapshot Snapshot) (*TLSMaterial, error) {
	return nil, ErrUnsupportedPlatform
}
func trustEffectsBoundForState(state *PrivateState, journal FileEffectJournal, expected RuntimeConfig, history map[uint64]string) bool {
	return expected.TLS.AnchorGeneration == 0 && trustEffectsBound(journal, expected, state.platform, history)
}
func anchorRecoveryNames(state *PrivateState, pair InitialPublication) (map[string]bool, error) {
	return nil, ErrUnsupportedPlatform
}

// Windows starts the service without a socket handoff, so there is no receipt.
func ownedInitialServiceRecoveryNames(state *PrivateState, pair InitialPublication) (map[string]bool, error) {
	return map[string]bool{}, nil
}
