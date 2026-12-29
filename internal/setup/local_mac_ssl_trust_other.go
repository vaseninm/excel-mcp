//go:build !darwin && !linux

package setup

func macTrustHelperStamp(string, int) (ResourceStamp, error) {
	return ResourceStamp{}, ErrUnsupportedPlatform
}
func readMacTrustPublicBundle(Platform, Snapshot, TrustTarget) ([]byte, []byte, error) {
	return nil, nil, ErrUnsupportedPlatform
}
