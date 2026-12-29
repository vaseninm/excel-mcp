package sessions

import (
	"bytes"
	"encoding/json"
)

// ValidateResumeRegistryForErase does not issue identities or initialise an
// absent registry. Its error never contains credentials or registry bytes.
func ValidateResumeRegistryForErase(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var state resumeStoreFile
	if decoder.Decode(&state) != nil || ensureResumeEOF(decoder) != nil || state.Version != resumeStoreFormatVersion || state.Sessions == nil {
		return ErrResumeStoreCorrupt
	}
	for id, record := range state.Sessions {
		if id != string(record.SessionID) || validateResumeRecord(record) != nil {
			return ErrResumeStoreCorrupt
		}
	}
	return nil
}
