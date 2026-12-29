//go:build darwin || linux

package setup

// Reuse the anchored read-only file boundary, with one locally derived exact
// path. This is not a client target and exposes no client publication capability.
func readManagedCA(filename string, uid int) ([]byte, error) {
	target := ClientTarget{Path: filename}
	files := &LocalClientFiles{userID: uid, targets: map[ClientTarget]bool{target: true}}
	file, err := files.Read(target)
	if err != nil || !file.Exists || file.Mode != 0o600 || len(file.Data) > MaxDocumentBytes {
		return nil, ErrUnsafePath
	}
	return file.Data, nil
}
