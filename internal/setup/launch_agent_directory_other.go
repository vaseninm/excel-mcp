//go:build !darwin && !linux

package setup

func (*LocalLaunchAgentFiles) PrepareDirectory(func() error) error { return ErrUnsupportedPlatform }
func (*LocalLaunchAgentFiles) ReadDirectory() (DirectoryProof, error) {
	return DirectoryProof{}, ErrUnsupportedPlatform
}
func (*LocalLaunchAgentFiles) PrepareDirectoryCheckpoint(AgentDirectoryCheckpoints) (DirectoryProof, error) {
	return DirectoryProof{}, ErrUnsupportedPlatform
}
