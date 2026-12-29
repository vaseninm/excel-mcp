package setup

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

type recoveryErasureProof struct {
	Identity string `json:"identity"`
	SHA256   string `json:"sha256"`
}
type recoveryErasureEntry struct {
	Path   string               `json:"path"`
	Before recoveryErasureProof `json:"before"`
}
type recoveryErasureRecord struct {
	Version        int                    `json:"version"`
	ID             string                 `json:"id"`
	InstallationID string                 `json:"installation_id"`
	Generation     uint64                 `json:"generation"`
	RuntimeSHA256  string                 `json:"runtime_sha256"`
	Phase          EffectPhase            `json:"phase"`
	CreatedAt      time.Time              `json:"created_at"`
	UpdatedAt      time.Time              `json:"updated_at"`
	Files          []recoveryErasureEntry `json:"files"`
	Erased         []string               `json:"erased"`
}

// Receipt recognition is metadata only. A pending erasure never authorises
// truncation/resumption, and does not invent a missing signing-key generation.
// Caller owns state.mu and the installation lock.
func boundRecoveryErasureLocked(state *PrivateState, pair InitialPublication) (recoveryErasureRecord, FileStamp, error) {
	file, err := state.directory.Read(recoveryErasureFile)
	if err != nil {
		return recoveryErasureRecord{}, FileStamp{}, err
	}
	var record recoveryErasureRecord
	if decode(bytes.NewReader(file.Data), &record) != nil || record.Version != ModelVersion || !identity(record.ID) ||
		record.InstallationID != pair.Runtime.InstallationID || record.Generation != pair.Runtime.Generation ||
		record.RuntimeSHA256 != pair.Installation.RuntimeSHA256 || !timestamp(record.CreatedAt) || !timestamp(record.UpdatedAt) || record.UpdatedAt.Before(record.CreatedAt) ||
		record.CreatedAt.Before(pair.UpdatedAt) || record.Files == nil || record.Erased == nil || len(record.Files) > 120 || len(record.Erased) > len(record.Files) ||
		record.Phase != EffectIntent && record.Phase != EffectCommitted || record.Phase == EffectCommitted && len(record.Erased) != len(record.Files) {
		return recoveryErasureRecord{}, FileStamp{}, ErrResourceReceipt
	}
	seen := map[string]bool{}
	for index, entry := range record.Files {
		known := entry.Path == "recovery/signing-keyring.json" || entry.Path == "operations/operations.json" || entry.Path == "sessions/sessions.json"
		const prefix = "operations/results/"
		if strings.HasPrefix(entry.Path, prefix) {
			known = len(entry.Path) == len(prefix)+64+len(".json") && strings.HasSuffix(entry.Path, ".json") && lowerHex(entry.Path[len(prefix):len(prefix)+64], 64)
		}
		if !known || seen[entry.Path] || !safeLabel(entry.Before.Identity) || !digest(entry.Before.SHA256) || index < len(record.Erased) && record.Erased[index] != entry.Path {
			return recoveryErasureRecord{}, FileStamp{}, ErrResourceReceipt
		}
		seen[entry.Path] = true
	}
	raw, _ := json.Marshal(pair.Runtime)
	if contentDigest(raw) != record.RuntimeSHA256 {
		return recoveryErasureRecord{}, FileStamp{}, ErrResourceReceipt
	}
	return record, file.Stamp, nil
}
