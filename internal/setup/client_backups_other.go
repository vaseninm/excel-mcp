//go:build !darwin && !linux

package setup

import "time"

func (*PrivateClientBackups) Save(ClientFileSnapshot, time.Time) (ClientBackupRef, error) {
	return ClientBackupRef{}, ErrUnsupportedPlatform
}

func (*PrivateClientBackups) Verify(ClientBackupRef, FileProof) error { return ErrUnsupportedPlatform }
