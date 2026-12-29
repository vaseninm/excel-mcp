//go:build !darwin && !linux

package setup

// Only the Mac layout is read this way; managedCA handles Windows itself.
func readManagedCA(string, int) ([]byte, error) { return nil, ErrUnsupportedPlatform }
