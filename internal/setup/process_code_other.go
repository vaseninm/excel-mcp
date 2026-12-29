//go:build !darwin

package setup

func processCodeHash(int) ([20]byte, error) { return [20]byte{}, ErrUnsupportedPlatform }
