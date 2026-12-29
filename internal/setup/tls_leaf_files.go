package setup

import (
	"strconv"
	"time"
)

const tlsLeafStageDirectory = "tls-leaf-prepared"

var tlsLeafNames = []string{"server-chain.pem", "server-key.pem"}

// This package-private receipt is for a whole immutable leaf directory, not
// an active-runtime selection or permission to replay an interrupted write.
// The renewal coordinator must durably journal intent/proofs before dispatch.
type tlsLeafDirectoryRecord struct {
	Version        int                  `json:"version"`
	InstallationID string               `json:"installation_id"`
	Generation     uint64               `json:"generation"`
	Info           TLSMaterialInfo      `json:"info"`
	Directory      DirectoryProof       `json:"directory"`
	Files          map[string]FileProof `json:"files"`
}

func (record tlsLeafDirectoryRecord) Validate() error {
	info := record.Info
	if version(record.Version) != nil || !identity(record.InstallationID) || record.Generation < 2 ||
		info.Version != ModelVersion || info.InstallationID != record.InstallationID || !digest(info.CAFingerprint) || !digest(info.LeafFingerprint) ||
		!timestamp(info.CANotBefore) || !timestamp(info.CANotAfter) || !timestamp(info.LeafNotBefore) || !timestamp(info.LeafNotAfter) ||
		!info.CANotAfter.After(info.CANotBefore) || !info.LeafNotAfter.After(info.LeafNotBefore) ||
		info.LeafNotAfter.Sub(info.LeafNotBefore) > TLSLeafValidity || info.LeafNotBefore.Before(info.CANotBefore) || info.LeafNotAfter.After(info.CANotAfter) ||
		!record.Directory.valid() || !record.Directory.Exists || record.Directory.Mode != 0o700 || len(record.Files) != len(tlsLeafNames) {
		return ErrInvalidModel
	}
	seen := map[string]bool{}
	for _, name := range tlsLeafNames {
		proof, found := record.Files[name]
		if !found || proof.validate(true) != nil || !proof.Exists || proof.Mode != 0o600 || seen[proof.Identity] {
			return ErrInvalidModel
		}
		seen[proof.Identity] = true
	}
	return nil
}

func tlsLeafDirectoryName(generation uint64) string {
	return "tls-leaf-" + strconv.FormatUint(generation, 10)
}

type tlsLeafFiles interface {
	createStage() (DirectoryProof, error)
	writeStage(*TLSMaterial, func(string) error) (map[string]FileProof, error)
	verify(tlsLeafDirectoryRecord, bool, *TLSMaterial, time.Time) (*TLSMaterial, error)
	publish(tlsLeafDirectoryRecord, *TLSMaterial, time.Time) error
}
