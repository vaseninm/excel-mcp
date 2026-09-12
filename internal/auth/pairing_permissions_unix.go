//go:build !windows

package auth

import "os"

func protectPrivateAuthPath(string, bool) error {
	return nil
}

func replacePrivateAuthFile(source, destination string) error {
	return os.Rename(source, destination)
}
