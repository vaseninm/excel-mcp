//go:build !darwin && !linux

package setup

func (*LocalClientFiles) Read(ClientTarget) (ClientFileSnapshot, error) {
	return ClientFileSnapshot{}, ErrUnsupportedPlatform
}

func (*LocalClientFiles) Publish(ClientFileSnapshot, []byte) (ClientFileSnapshot, error) {
	return ClientFileSnapshot{}, ErrUnsupportedPlatform
}

func (*LocalClientFiles) PublishCheckpoint(ClientFileSnapshot, []byte, ClientFileCheckpoint) (ClientFileSnapshot, error) {
	return ClientFileSnapshot{}, ErrUnsupportedPlatform
}

func (*LocalClientFiles) CleanupPrepared(ClientTarget, ClientPreparedFile) error {
	return ErrUnsupportedPlatform
}
