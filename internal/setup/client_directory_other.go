//go:build !darwin && !linux

package setup

import "io/fs"

func discoveryClientDirectoryAnchor(string, fs.FileInfo) (clientDirectoryAnchor, error) {
	return clientDirectoryAnchor{}, ErrUnsupportedPlatform
}
func (*LocalClientFiles) readClientDirectory(ClientTarget, string) (DirectoryProof, DirectoryProof, error) {
	return DirectoryProof{}, DirectoryProof{}, ErrUnsupportedPlatform
}
func (*LocalClientFiles) prepareClientDirectory(ClientTarget, string, clientDirectoryCheckpoints) (DirectoryProof, error) {
	return DirectoryProof{}, ErrUnsupportedPlatform
}
