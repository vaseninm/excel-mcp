//go:build !darwin && !linux

package setup

func readPrivateTrustCA(directory StateDirectory) (StoredFile, error) {
	return portableTrustCA(directory)
}
