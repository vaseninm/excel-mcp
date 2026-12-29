//go:build !darwin && !linux && !windows

package setup

func (LocalStateBackend) OpenPrivateDirectory(string, int, bool) (StateDirectory, error) {
	return nil, ErrUnsupportedPlatform
}
