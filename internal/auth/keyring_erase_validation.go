package auth

import (
	"bytes"
	"encoding/json"
)

// ValidateRecoveryKeyringForErase is read-only and returns no signing material.
// In particular it cannot create, migrate, rotate or repair a keyring.
func ValidateRecoveryKeyringForErase(data []byte) error {
	if len(data) > maxKeyringStateSize || rejectDuplicateJSONKeys(data) != nil {
		return ErrKeyringStateCorrupt
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var state keyringStateFile
	if decoder.Decode(&state) != nil || ensureKeyringEOF(decoder) != nil {
		return ErrKeyringStateCorrupt
	}
	if _, err := decodeKeyringKeys(state); err != nil {
		return ErrKeyringStateCorrupt
	}
	return nil
}
