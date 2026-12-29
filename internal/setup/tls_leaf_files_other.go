//go:build !darwin && !linux

package setup

func newTLSLeafFiles(state *PrivateState, before Snapshot) (tlsLeafFiles, error) {
	if state == nil {
		return nil, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return newTLSLeafFilesLocked(state, before)
}

func newTLSLeafFilesLocked(state *PrivateState, before Snapshot) (tlsLeafFiles, error) {
	return portableNextLeafFiles(state, before)
}

func tlsLeafFilesForRecord(state *PrivateState, record tlsLeafDirectoryRecord) (tlsLeafFiles, error) {
	return portableRecordedLeafFiles(state, record)
}
