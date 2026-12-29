//go:build darwin || linux

package setup

import (
	"bytes"
	"encoding/json"
	"reflect"
	"time"
)

// Independent historical removal receipt. It never removes active trust
// ownership, rewrites the archived install effect, or grants service authority.
type historicalAnchorTrustRemovalRecord struct {
	Version        int                    `json:"version"`
	ID             string                 `json:"id"`
	Runtime        RuntimeConfig          `json:"runtime"`
	RuntimeSHA256  string                 `json:"runtime_sha256"`
	Selection      FileProof              `json:"selection"`
	Install        TrustEffect            `json:"installation_receipt"`
	Consent        sslTrustRemovalConsent `json:"removal_consent"`
	Before         TrustProof             `json:"before"`
	After          *TrustProof            `json:"after,omitempty"`
	AcknowledgedAt *time.Time             `json:"acknowledged_at,omitempty"`
	Phase          EffectPhase            `json:"phase"`
	CreatedAt      time.Time              `json:"created_at"`
	UpdatedAt      time.Time              `json:"updated_at"`
}

func (record historicalAnchorTrustRemovalRecord) validate(pair InitialPublication, bundle tlsAnchorPublication, ssl tlsAnchorSSLTrustRecord, platform Platform) error {
	raw, err := json.Marshal(record.Runtime)
	history := map[uint64]string{}
	for _, previous := range pair.History {
		history[previous.Generation] = previous.Runtime.SHA256
	}
	if pair.Before != nil {
		history[pair.Before.Runtime.Generation] = pair.Before.RuntimeProof.SHA256
	}
	if pair.Phase == EffectCommitted {
		history[pair.Runtime.Generation] = pair.Installation.RuntimeSHA256
	}
	if err != nil || version(record.Version) != nil || !effectIdentity(record.ID) || record.ID == record.Install.ID || record.ID == ssl.Effect.ID ||
		record.Runtime.ValidatePlatform(platform) != nil || record.RuntimeSHA256 != contentDigest(raw) || history[record.Runtime.Generation] != record.RuntimeSHA256 ||
		record.Runtime.InstallationID != pair.Runtime.InstallationID || record.Runtime.StateDir != pair.Runtime.StateDir || record.Runtime.AppBundle != pair.Runtime.AppBundle ||
		record.Runtime.Executable != pair.Runtime.Executable || record.Runtime.Listen != pair.Runtime.Listen || record.Runtime.Origin != pair.Runtime.Origin ||
		record.Runtime.TLS.AnchorGeneration < bundle.Generation || record.Runtime.TLS.CA != pair.Runtime.TLS.CA ||
		pair.AnchorSelection == nil || record.Selection != *pair.AnchorSelection || record.Selection.validate(true) != nil || !record.Selection.Exists ||
		record.Install.Validate() != nil || record.Install.Phase != EffectCommitted || record.Install.After == nil || record.Install.Target != bundle.Previous ||
		record.Consent.Target != bundle.Previous || !record.Consent.valid(record.CreatedAt) ||
		!timestamp(record.CreatedAt) || !timestamp(record.UpdatedAt) || record.UpdatedAt.Before(record.CreatedAt) || record.CreatedAt.Before(record.Install.UpdatedAt) ||
		record.CreatedAt.Before(ssl.Effect.UpdatedAt) {
		return ErrResourceReceipt
	}
	var installed TrustEffect
	if bundle.Source.Runtime.TLS.AnchorGeneration == 0 && ssl.PreviousJournal == nil {
		return ErrResourceReceipt
	}
	if bundle.Source.Runtime.TLS.AnchorGeneration == 0 {
		for _, previous := range ssl.PreviousJournal.Journal.Trusts {
			if previous.Target.Certificate.Path == bundle.Previous.Certificate.Path {
				installed = previous
			}
		}
	}
	proof := *record.Install.After
	proof.NarrowSSL = false
	if bundle.Source.Runtime.TLS.AnchorGeneration == 0 && !reflect.DeepEqual(installed, record.Install) || record.Before != proof ||
		!historicalAnchorOwned(bundle.Source.Installation, OwnedResource{Kind: ResourceTrust, Stamp: ResourceStamp{
			Path: bundle.Previous.Certificate.Path, Identity: proof.RecordIdentity, SHA256: proof.RecordSHA256}}) {
		return ErrResourceReceipt
	}
	if (record.After == nil) != (record.AcknowledgedAt == nil) || record.After != nil &&
		(!removedSSLProof(record.Before, *record.After) || !timestamp(*record.AcknowledgedAt) || !record.Consent.valid(*record.AcknowledgedAt) || record.UpdatedAt.Before(*record.AcknowledgedAt)) {
		return ErrResourceReceipt
	}
	switch record.Phase {
	case EffectIntent, EffectUnknown, EffectConflict:
	case EffectNotApplied:
		if record.After != nil {
			return ErrResourceReceipt
		}
	case EffectCommitted:
		if record.After == nil {
			return ErrResourceReceipt
		}
	default:
		return ErrResourceReceipt
	}
	return nil
}

func readHistoricalAnchorTrustRemovalLocked(state *PrivateState, pair InitialPublication, bundle tlsAnchorPublication, ssl tlsAnchorSSLTrustRecord) (historicalAnchorTrustRemovalRecord, FileStamp, error) {
	var record historicalAnchorTrustRemovalRecord
	file, err := state.directory.Read(historicalAnchorTrustRemovalName(bundle.Generation))
	if err != nil {
		return record, FileStamp{}, err
	}
	if decode(bytes.NewReader(file.Data), &record) != nil {
		return record, FileStamp{}, ErrResourceReceipt
	}
	// Bind both the old target edge and the current-at-dispatch root. Later
	// replacement may archive that root; it must never rebind this receipt.
	_, edge, edgeSSL, edgeErr := nativeHistoricalAnchorEdge(state, pair, bundle.Generation)
	dispatchScope, _, _, scopeErr := nativeHistoricalAnchorEdge(state, pair, record.Runtime.TLS.AnchorGeneration)
	if edgeErr != nil || scopeErr != nil || !reflect.DeepEqual(edge, bundle) || !reflect.DeepEqual(edgeSSL, ssl) || record.validate(dispatchScope, bundle, ssl, state.platform) != nil {
		return record, FileStamp{}, ErrResourceReceipt
	}
	installed, err := historicalAnchorInstallLocked(state, bundle, ssl)
	if err != nil || !reflect.DeepEqual(installed, record.Install) {
		return record, FileStamp{}, ErrResourceReceipt
	}
	return record, file.Stamp, nil
}

// All immutable dispatch fields and any acknowledged proof survive fresh
// classification. Observed absence alone cannot manufacture a native ACK.
func validHistoricalTrustRemovalAdvance(before, next historicalAnchorTrustRemovalRecord) bool {
	a, b := before, next
	a.Phase, b.Phase, a.UpdatedAt, b.UpdatedAt = "", "", time.Time{}, time.Time{}
	a.After, b.After, a.AcknowledgedAt, b.AcknowledgedAt = nil, nil, nil, nil
	if !reflect.DeepEqual(a, b) || next.UpdatedAt.Before(before.UpdatedAt) ||
		before.After != nil && (!reflect.DeepEqual(before.After, next.After) || !reflect.DeepEqual(before.AcknowledgedAt, next.AcknowledgedAt)) {
		return false
	}
	if before.Phase != EffectIntent && before.Phase != EffectUnknown {
		return false
	}
	return next.Phase == EffectUnknown || next.Phase == EffectConflict || next.Phase == EffectNotApplied ||
		next.Phase == EffectCommitted && next.After != nil || next.Phase == EffectIntent && before.After == nil && next.After != nil
}
