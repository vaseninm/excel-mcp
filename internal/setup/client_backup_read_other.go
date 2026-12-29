//go:build !darwin && !linux

package setup

func (*PrivateClientBackups) readVerifiedSource(ClientBackupRef, FileProof) ([]byte, error) {
	return nil, ErrUnsupportedPlatform
}
