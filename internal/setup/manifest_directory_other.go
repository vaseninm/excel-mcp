//go:build !darwin && !linux

package setup

func (*LocalManifestFiles) ReadDirectory() (DirectoryProof, error) {
	return DirectoryProof{}, ErrUnsupportedPlatform
}
func (*LocalManifestFiles) readDirectoryEvidence() (DirectoryProof, DirectoryProof, error) {
	return DirectoryProof{}, DirectoryProof{}, ErrUnsupportedPlatform
}
func (*LocalManifestFiles) PrepareDirectoryCheckpoint(ManifestDirectoryCheckpoints) (DirectoryProof, error) {
	return DirectoryProof{}, ErrUnsupportedPlatform
}
