package setup

import "path"

// managedCA reads this installation's own public certificate.
func managedCA(platform Platform, backend StateBackend, filename string) ([]byte, error) {
	if platform.OS != "windows" {
		return readManagedCA(filename, platform.UserID)
	}
	if backend == nil {
		backend = LocalStateBackend{}
	}
	directory, err := backend.OpenPrivateDirectory(path.Dir(filename), platform.UserID, false)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	stored, err := portableTrustCA(directory)
	return stored.Data, err
}
