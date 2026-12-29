package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"time"
)

const sslTrustRemovalFile = "ssl-trust-removal.json"

// Independent removal receipt, never an install TrustConsent or permission to
// import/delete a certificate. It retains the exact historical install receipt.
type sslTrustRemovalConsent struct {
	Target                 TrustTarget `json:"target"`
	CreatedAt              time.Time   `json:"created_at"`
	ExpiresAt              time.Time   `json:"expires_at"`
	ApprovedAt             time.Time   `json:"approved_at"`
	NoConcurrentTrustEdits bool        `json:"no_concurrent_trust_edits"`
}

func (consent sslTrustRemovalConsent) valid(now time.Time) bool {
	return consent.Target.Validate() == nil && timestamp(consent.CreatedAt) && timestamp(consent.ExpiresAt) &&
		timestamp(consent.ApprovedAt) && consent.ExpiresAt.After(consent.CreatedAt) && consent.ExpiresAt.Sub(consent.CreatedAt) <= 15*time.Minute &&
		!consent.ApprovedAt.Before(consent.CreatedAt) && consent.ApprovedAt.Before(consent.ExpiresAt) &&
		!now.Before(consent.ApprovedAt) && now.Before(consent.ExpiresAt) && consent.NoConcurrentTrustEdits
}

type sslTrustRemovalRecord struct {
	Version    int                     `json:"version"`
	ID         string                  `json:"id"`
	Runtime    RuntimeConfig           `json:"runtime"`
	RuntimeSHA string                  `json:"runtime_sha256"`
	Resource   OwnedResource           `json:"resource"`
	Install    TrustEffect             `json:"installation_receipt"`
	Consent    sslTrustRemovalConsent  `json:"removal_consent"`
	Before     TrustProof              `json:"before"`
	After      *TrustProof             `json:"after,omitempty"`
	Phase      EffectPhase             `json:"phase"`
	CreatedAt  time.Time               `json:"created_at"`
	UpdatedAt  time.Time               `json:"updated_at"`
	Previous   []sslTrustRemovalRecord `json:"previous_not_applied,omitempty"`
}

func (record sslTrustRemovalRecord) validate(platform Platform) error {
	if len(record.Previous) > MaxFileEffects {
		return ErrInvalidModel
	}
	seen := map[string]bool{record.ID: true}
	for _, previous := range record.Previous {
		if previous.Previous != nil || previous.Phase != EffectNotApplied || previous.validate(platform) != nil || seen[previous.ID] ||
			previous.Resource != record.Resource || !reflect.DeepEqual(previous.Install, record.Install) || previous.Before != record.Before ||
			previous.Runtime.InstallationID != record.Runtime.InstallationID || previous.Runtime.Generation > record.Runtime.Generation || previous.UpdatedAt.After(record.CreatedAt) {
			return ErrInvalidModel
		}
		seen[previous.ID] = true
	}
	raw, err := json.Marshal(record.Runtime)
	if err != nil || record.Version != ModelVersion || !effectIdentity(record.ID) || record.Runtime.ValidatePlatform(platform) != nil ||
		record.RuntimeSHA != contentDigest(raw) || record.Resource.Validate() != nil || record.Resource.Kind != ResourceTrust ||
		record.Install.Validate() != nil || record.ID == record.Install.ID || record.Install.Phase != EffectCommitted || record.Install.After == nil ||
		record.Install.Target != record.Consent.Target || record.Install.Generation > record.Runtime.Generation ||
		!trustTargetBound(record.Consent.Target, record.Runtime, platform) ||
		record.Resource.Stamp != (ResourceStamp{Path: record.Consent.Target.Certificate.Path, Identity: record.Before.RecordIdentity, SHA256: record.Before.RecordSHA256}) ||
		!record.Before.valid() || !record.Before.CertificatePresent || !record.Before.RecordPresent || record.Before.NarrowSSL ||
		!timestamp(record.CreatedAt) || !timestamp(record.UpdatedAt) || record.UpdatedAt.Before(record.CreatedAt) ||
		record.CreatedAt.Before(record.Install.UpdatedAt) || !record.Consent.valid(record.CreatedAt) {
		return ErrInvalidModel
	}
	installed := *record.Install.After
	installed.NarrowSSL = false // Historical record ownership, not live readiness.
	if record.Before != installed {
		return ErrInvalidModel
	}
	switch record.Phase {
	case EffectCommitted:
		if record.After == nil || !removedSSLProof(record.Before, *record.After) || !record.Consent.valid(record.UpdatedAt) {
			return ErrInvalidModel
		}
	case EffectIntent, EffectUnknown, EffectNotApplied, EffectConflict:
		if record.After != nil {
			return ErrInvalidModel
		}
	default:
		return ErrInvalidModel
	}
	return nil
}

// Recovery recognises this exact private receipt, not its basename. A pending
// metadata pair may supply its proven before generation; no native effect is
// resumed and no uncommitted new generation is accepted as dispatch authority.
// Caller holds the installation lock and (for an existing state) state.mu.
func boundSSLTrustRemovalLocked(state *PrivateState, pair InitialPublication) (sslTrustRemovalRecord, FileStamp, error) {
	record, stamp, err := readSSLTrustRemovalLocked(state)
	if err != nil {
		return record, stamp, err
	}
	history := map[uint64]string{}
	for _, prior := range pair.History {
		history[prior.Generation] = prior.Runtime.SHA256
	}
	if pair.Before != nil {
		history[pair.Before.Runtime.Generation] = pair.Before.RuntimeProof.SHA256
	}
	if pair.Phase == EffectCommitted {
		history[pair.Runtime.Generation] = pair.Installation.RuntimeSHA256
	}
	if record.Runtime.InstallationID != pair.Runtime.InstallationID || record.Runtime.StateDir != pair.Runtime.StateDir ||
		record.Runtime.AppBundle != pair.Runtime.AppBundle || record.Runtime.Executable != pair.Runtime.Executable ||
		record.Runtime.Listen != pair.Runtime.Listen || record.Runtime.Origin != pair.Runtime.Origin || record.Runtime.TLS.CA != pair.Runtime.TLS.CA ||
		history[record.Runtime.Generation] != record.RuntimeSHA || history[record.Install.Generation] != record.Install.RuntimeSHA256 {
		return sslTrustRemovalRecord{}, FileStamp{}, ErrResourceReceipt
	}
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(pair.Runtime.StateDir, "setup"), state.platform.UserID, false)
	if err != nil {
		return sslTrustRemovalRecord{}, FileStamp{}, ErrResourceReceipt
	}
	defer directory.Close()
	if lockEffectJournal(directory, false) != nil {
		return sslTrustRemovalRecord{}, FileStamp{}, ErrResourceReceipt
	}
	file, err := directory.Read(journalFile)
	if err != nil {
		return sslTrustRemovalRecord{}, FileStamp{}, ErrResourceReceipt
	}
	journal, err := ReadFileEffectJournal(bytes.NewReader(file.Data))
	if err != nil || journal.InstallationID != pair.Runtime.InstallationID || journal.Generation > pair.Runtime.Generation ||
		!serviceEffectsBound(journal, pair.Runtime, state.platform, history) || !trustEffectsBoundForState(state, journal, pair.Runtime, history) ||
		!manifestEffectsBound(journal, pair.Runtime, state.platform) || !clientDirectoryEffectsBound(journal, pair.Runtime, history) ||
		!manifestDirectoryEffectsBound(journal, pair.Runtime, state.platform, history) || !ownedFileQuarantinesBound(journal, pair.Runtime, state.platform, history) || unresolvedUninstallJournal(journal) {
		return sslTrustRemovalRecord{}, FileStamp{}, ErrResourceReceipt
	}
	var latest *TrustEffect
	for index := range journal.Trusts {
		if journal.Trusts[index].Target.Certificate.Path == record.Consent.Target.Certificate.Path {
			latest = &journal.Trusts[index]
		}
	}
	if pair.Runtime.TLS.AnchorGeneration != 0 {
		installed, err := selectedAnchorTrustInstallLocked(state, pair)
		if err != nil {
			return sslTrustRemovalRecord{}, FileStamp{}, ErrResourceReceipt
		}
		latest = &installed
	}
	if latest == nil || !reflect.DeepEqual(*latest, record.Install) {
		return sslTrustRemovalRecord{}, FileStamp{}, ErrResourceReceipt
	}
	return record, stamp, nil
}

func removedSSLProof(before, after TrustProof) bool {
	return before.valid() && before.CertificatePresent && before.RecordPresent && after.valid() &&
		after.CertificatePresent && after.CertificateIdentity == before.CertificateIdentity && !after.RecordPresent
}

func readSSLTrustRemoval(state *PrivateState) (sslTrustRemovalRecord, FileStamp, error) {
	if state == nil {
		return sslTrustRemovalRecord{}, FileStamp{}, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	return readSSLTrustRemovalLocked(state)
}

func readSSLTrustRemovalLocked(state *PrivateState) (sslTrustRemovalRecord, FileStamp, error) {
	if state.directory == nil {
		return sslTrustRemovalRecord{}, FileStamp{}, ErrStateClosed
	}
	file, err := state.directory.Read(sslTrustRemovalFile)
	if err != nil {
		return sslTrustRemovalRecord{}, FileStamp{}, err
	}
	var record sslTrustRemovalRecord
	if decode(bytes.NewReader(file.Data), &record) != nil || record.validate(state.platform) != nil {
		return sslTrustRemovalRecord{}, FileStamp{}, ErrStateCorrupt
	}
	return record, file.Stamp, nil
}

// No generic record/path input is exposed to CLI. This CAS is native workflow
// authority only; pending/committed attempts cannot be replaced by a new intent.
func publishSSLTrustRemoval(state *PrivateState, before *sslTrustRemovalRecord, stamp *FileStamp, next sslTrustRemovalRecord) (FileStamp, error) {
	if state == nil {
		return FileStamp{}, ErrStateClosed
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	current, err := state.load()
	if err != nil || next.validate(state.platform) != nil || current.Runtime != next.Runtime {
		return FileStamp{}, ErrResourceReceipt
	}
	owned := false
	for _, resource := range current.Installation.Resources {
		owned = owned || resource == next.Resource
	}
	if !owned {
		return FileStamp{}, ErrResourceReceipt
	}
	loaded, actual, loadErr := readSSLTrustRemovalLocked(state)
	if before == nil {
		if !errors.Is(loadErr, ErrStateMissing) || stamp != nil || next.Phase != EffectIntent || next.After != nil {
			return FileStamp{}, ErrResourceReceipt
		}
	} else if before.Phase == EffectNotApplied {
		// A new exact native consent may start a genuinely new attempt after a
		// proven non-effect. Preserve every prior receipt; unknown/conflict never
		// take this path, and no previous native dispatch is resumed.
		prior := *before
		prior.Previous = nil
		history := append(append([]sslTrustRemovalRecord(nil), before.Previous...), prior)
		if loadErr != nil || stamp == nil || actual != *stamp || !reflect.DeepEqual(loaded, *before) || next.Phase != EffectIntent ||
			next.CreatedAt.Before(before.UpdatedAt) || !reflect.DeepEqual(next.Previous, history) || next.ID == before.ID ||
			next.Resource != before.Resource || !reflect.DeepEqual(next.Install, before.Install) || next.Before != before.Before || next.Consent.Target != before.Consent.Target {
			return FileStamp{}, ErrResourceReceipt
		}
	} else {
		if loadErr != nil || stamp == nil || actual != *stamp || !reflect.DeepEqual(loaded, *before) ||
			(before.Phase != EffectIntent && before.Phase != EffectUnknown) || next.UpdatedAt.Before(before.UpdatedAt) ||
			before.Phase == EffectUnknown && next.Phase != EffectUnknown && next.Phase != EffectNotApplied && next.Phase != EffectConflict {
			return FileStamp{}, ErrResourceReceipt
		}
		a, b := *before, next
		a.After, b.After, a.Phase, b.Phase = nil, nil, "", ""
		a.UpdatedAt, b.UpdatedAt = a.CreatedAt, a.CreatedAt
		if !reflect.DeepEqual(a, b) || next.Phase == EffectIntent {
			return FileStamp{}, ErrResourceReceipt
		}
	}
	raw, err := json.Marshal(next)
	if err != nil || len(raw) > MaxDocumentBytes {
		return FileStamp{}, ErrInvalidModel
	}
	if err := state.directory.Publish(sslTrustRemovalFile, raw, stamp); err != nil {
		return FileStamp{}, err
	}
	published, proof, err := readSSLTrustRemovalLocked(state)
	if err != nil || !reflect.DeepEqual(published, next) {
		return FileStamp{}, ErrStateDurability
	}
	return proof, nil
}
