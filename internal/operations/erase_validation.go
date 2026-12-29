package operations

import (
	"bytes"
	"encoding/json"
	"sort"
)

// RecoveryEraseValidation is an internal read-only inventory capability, not
// an operation result, writer or permission to delete a pathname.
type RecoveryEraseValidation struct{ bodies map[string]bodyFile }

func (RecoveryEraseValidation) String() string                 { return "recovery erase validation [INTERNAL]" }
func (v RecoveryEraseValidation) MarshalJSON() ([]byte, error) { return json.Marshal(v.String()) }
func (v RecoveryEraseValidation) BodyNames() []string {
	names := make([]string, 0, len(v.bodies))
	for name := range v.bodies {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func ValidateRecoveryLedgerForErase(data []byte) (RecoveryEraseValidation, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var ledger ledgerFile
	if decoder.Decode(&ledger) != nil || ensureEOF(decoder) != nil || ledger.Version != formatVersion || ledger.Operations == nil {
		return RecoveryEraseValidation{}, ErrJournalCorrupt
	}
	validation := RecoveryEraseValidation{bodies: map[string]bodyFile{}}
	for id, record := range ledger.Operations {
		// No legacy migration, inflight recovery or cleanup is allowed here.
		if id != string(record.OperationID) || validateRecord(record) != nil {
			return RecoveryEraseValidation{}, ErrJournalCorrupt
		}
		if record.ResultRef != "" {
			validation.bodies[record.ResultRef] = bodyFile{Version: formatVersion, OperationID: record.OperationID, Digest: record.ResultDigest, Kind: record.ResultKind}
		}
	}
	return validation, nil
}

func (v RecoveryEraseValidation) ValidateBody(name string, data []byte) error {
	expected, found := v.bodies[name]
	if !found {
		return ErrJournalCorrupt
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var body bodyFile
	if decoder.Decode(&body) != nil || ensureEOF(decoder) != nil || body.Version != expected.Version || body.OperationID != expected.OperationID ||
		body.Digest != expected.Digest || body.Kind != expected.Kind || payloadDigest(body.Body) != expected.Digest {
		return ErrJournalCorrupt
	}
	return nil
}
