package setup

import (
	"context"
	"errors"
	"reflect"
	"time"
)

type TrustEffectJournalAccess interface {
	ServiceEffectJournalAccess
	Target() TrustTarget
}

// This interface is an internal trusted platform capability. There is no native
// implementation wired to setup IPC in this block. ApplySSL must compare the
// exact native before proof, preserve all unrelated records, obtain OS consent
// without collecting a password, and return verified narrow SSL-only evidence.
// A generic command runner or certificate-import result cannot implement it.
type TrustEffectAdapter interface {
	Target() TrustTarget
	Observe(context.Context) (TrustProof, error)
	ApplySSL(context.Context, TrustProof) (TrustProof, error)
}

type JournalledTrustPublication struct {
	Proof     TrustProof
	Unchanged bool
	Journal   *FileEffectJournalSnapshot
}

// ApplyJournalledSSLTrust never retries, uninstalls, broadens trust, or modifies
// certificate/key material. The owner derives this target and approval locally;
// accepting a TrustConsent from JSON alone is explicitly not authorisation.
func ApplyJournalledSSLTrust(ctx context.Context, snapshot Snapshot, platform Platform, adapter TrustEffectAdapter,
	journal TrustEffectJournalAccess, consent TrustConsent, id string, clock func() time.Time) (JournalledTrustPublication, error) {
	var result JournalledTrustPublication
	if ctx == nil || ctx.Err() != nil || adapter == nil || journal == nil || clock == nil || !effectIdentity(id) || snapshot.Runtime.ValidatePlatform(platform) != nil {
		return result, ErrInvalidModel
	}
	if _, err := validateServiceSnapshot(snapshot, platform); err != nil {
		return result, ErrInvalidModel
	}
	target := journal.Target()
	if !trustTargetBound(target, snapshot.Runtime, platform) || adapter.Target() != target {
		return result, ErrTrustConflict
	}
	now := clock()
	if !timestamp(now) || consent.Target != target || !consent.valid(now) {
		return result, ErrTrustConsent
	}
	current, err := journal.Snapshot()
	if err != nil {
		return result, err
	}
	if !reflect.DeepEqual(snapshot, current) {
		return result, ErrStateConflict
	}
	loaded, err := journal.Load()
	if err == nil {
		if loaded.Journal.Validate() != nil || loaded.Journal.InstallationID != target.InstallationID || loaded.Journal.Generation > snapshot.Runtime.Generation || now.Before(loaded.Journal.UpdatedAt) {
			return result, ErrStateCorrupt
		}
		for _, effect := range loaded.Journal.Trusts {
			if effect.Target.Certificate.Path == target.Certificate.Path && pendingTrust(effect) {
				return result, ErrTrustOutcome
			}
		}
		result.Journal = &loaded
	} else if !errors.Is(err, ErrStateMissing) {
		return result, err
	}
	before, err := adapter.Observe(ctx)
	if err != nil || !before.valid() {
		return result, ErrTrustUnavailable
	}
	if ctx.Err() != nil {
		return result, ErrTrustUnavailable
	}
	if before.NarrowSSL {
		// Reuse, not adoption of an unowned native record and not Excel readiness.
		result.Proof, result.Unchanged = before, true
		return result, nil
	}
	if before.RecordPresent {
		return result, ErrTrustConflict
	} // Preserve existing broad/foreign settings.
	effect := TrustEffect{ID: id, Generation: snapshot.Runtime.Generation, RuntimeSHA256: snapshot.Installation.RuntimeSHA256,
		Target: target, Consent: consent, Before: before, Phase: EffectIntent, CreatedAt: now, UpdatedAt: now}
	previous := result.Journal
	next := FileEffectJournal{Version: ModelVersion, InstallationID: target.InstallationID, Generation: effect.Generation, Sequence: 1,
		UpdatedAt: now, Effects: []FileEffect{}, Trusts: []TrustEffect{effect}}
	if previous != nil {
		next.Sequence = previous.Journal.Sequence + 1
		next.Effects = append(next.Effects, previous.Journal.Effects...)
		next.Services = append([]ServiceEffect(nil), previous.Journal.Services...)
		next.Trusts = append(append([]TrustEffect(nil), previous.Journal.Trusts...), effect)
		next.Directories = append([]ClientDirectoryEffect(nil), previous.Journal.Directories...)
		next.ManifestDirectories = append([]ManifestDirectoryEffect(nil), previous.Journal.ManifestDirectories...)
		next.Quarantines = append([]OwnedFileQuarantineEffect(nil), previous.Journal.Quarantines...)
	}
	intent, err := journal.Publish(previous, next)
	if err != nil {
		return result, err
	}
	result.Journal = &intent
	// Revalidate the protected anchor/pair after the unlocked durable checkpoint.
	current, err = journal.Snapshot()
	if err != nil {
		return result, err
	}
	if !reflect.DeepEqual(current, snapshot) {
		return result, ErrStateConflict
	}
	if ctx.Err() != nil || !consent.valid(clock()) {
		return result, ErrTrustConsent
	}
	after, err := adapter.ApplySSL(ctx, before)
	if err != nil {
		if errors.Is(err, ErrTrustConflict) {
			return result, ErrTrustConflict
		}
		return result, ErrTrustOutcome // Never leak native error/authorisation text.
	}
	if !after.valid() || !after.NarrowSSL || before.CertificatePresent && after.CertificateIdentity != before.CertificateIdentity || ctx.Err() != nil {
		return result, ErrTrustOutcome
	}
	result.Proof = after
	next = intent.Journal
	next.Sequence++
	next.UpdatedAt = clock()
	next.Trusts = append([]TrustEffect(nil), next.Trusts...)
	index := len(next.Trusts) - 1
	next.Trusts[index].After, next.Trusts[index].Phase, next.Trusts[index].UpdatedAt = &after, EffectCommitted, next.UpdatedAt
	committed, err := journal.Publish(&intent, next)
	if err != nil {
		return result, err
	}
	result.Journal = &committed
	return result, nil
}

// Reconciliation has observation authority only: even NotApplied is not a
// reusable old approval or proof that the native operation was never dispatched.
func ReconcileJournalledTrustEffect(ctx context.Context, adapter TrustEffectAdapter, journal TrustEffectJournalAccess,
	id string, now time.Time) (FileEffectJournalSnapshot, FileEffectDecision, error) {
	if ctx == nil || ctx.Err() != nil || adapter == nil || journal == nil || !effectIdentity(id) || !timestamp(now) {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, ErrInvalidModel
	}
	if adapter.Target() != journal.Target() {
		return FileEffectJournalSnapshot{}, FileEffectDecision{}, ErrTrustConflict
	}
	loaded, err := journal.Load()
	if err != nil {
		return loaded, FileEffectDecision{}, err
	}
	if loaded.Journal.Validate() != nil || now.Before(loaded.Journal.UpdatedAt) {
		return loaded, FileEffectDecision{}, ErrInvalidModel
	}
	index := -1
	for i, effect := range loaded.Journal.Trusts {
		if effect.ID == id {
			index = i
		}
	}
	if index < 0 {
		return loaded, FileEffectDecision{}, ErrInvalidModel
	}
	effect := loaded.Journal.Trusts[index]
	if effect.Target != journal.Target() {
		return loaded, FileEffectDecision{}, ErrTrustConflict
	}
	for _, later := range loaded.Journal.Trusts[index+1:] {
		if later.Target.Certificate.Path == effect.Target.Certificate.Path {
			return loaded, FileEffectDecision{}, ErrStateConflict
		}
	}
	current, err := adapter.Observe(ctx)
	if err != nil || !current.valid() || ctx.Err() != nil {
		return loaded, FileEffectDecision{}, ErrTrustUnavailable
	}
	decision, err := ReconcileTrustEffect(effect, current, now)
	if err != nil || decision.Phase == effect.Phase {
		return loaded, decision, err
	}
	if effect.Phase == EffectNotApplied {
		return loaded, decision, ErrStateConflict
	}
	next := loaded.Journal
	next.Generation, err = effectClassificationGeneration(journal, loaded.Journal)
	if err != nil {
		return loaded, decision, err
	}
	next.Sequence++
	next.UpdatedAt = now
	next.Trusts = append([]TrustEffect(nil), next.Trusts...)
	next.Trusts[index].Phase, next.Trusts[index].UpdatedAt = decision.Phase, now
	published, err := journal.Publish(&loaded, next)
	return published, decision, err
}
