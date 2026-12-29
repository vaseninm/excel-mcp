//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"time"
)

// Fresh metadata classification or separately approved exact continuation of a
// recorded publication. Neither scope generates credentials or directories.
type recordedEnrollmentOutcomePreview struct {
	Version        int         `json:"version"`
	Scope          string      `json:"scope"`
	PlanID         string      `json:"plan_id"`
	InstallationID string      `json:"installation_id"`
	Generation     uint64      `json:"generation"`
	CreatedAt      time.Time   `json:"created_at"`
	ExpiresAt      time.Time   `json:"expires_at"`
	Outcome        EffectPhase `json:"outcome"`
}
type recordedEnrollmentOutcomeSession struct {
	mu           sync.Mutex
	env          DiscoveryEnvironment
	store        PrivateEnrollmentStore
	before       Snapshot
	pair         FileStamp
	journal      *FileEffectJournalSnapshot
	record       EnrollmentPublication
	stamp        FileStamp
	actual       FileProof
	preview      recordedEnrollmentOutcomePreview
	digest       string
	observedAt   time.Time
	consumed     bool
	continuation bool
	checkpoint   func(string) error
}

func (s *recordedEnrollmentOutcomeSession) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.consumed = true
	return nil
}

func enrollmentPublicationOutcome(record EnrollmentPublication, actual FileProof) EffectPhase {
	if record.Prepared != nil && actual == record.Prepared.Proof {
		return EffectCommitted
	}
	if record.Before == nil && !actual.Exists || record.Before != nil && actual == record.Before.Proof {
		return EffectNotApplied
	}
	raw, _ := json.Marshal(record.Document)
	if actual.Exists && actual.SHA256 == contentDigest(raw) {
		return EffectUnknown
	}
	return EffectConflict
}

func beginRecordedEnrollmentOutcome(ctx context.Context, env DiscoveryEnvironment) (session *recordedEnrollmentOutcomeSession, public recordedEnrollmentOutcomePreview, previewDigest string, resultErr error) {
	return beginRecordedEnrollmentScope(ctx, env, false)
}

func beginRecordedEnrollmentContinuation(ctx context.Context, env DiscoveryEnvironment) (*recordedEnrollmentOutcomeSession, recordedEnrollmentOutcomePreview, string, error) {
	return beginRecordedEnrollmentScope(ctx, env, true)
}

func beginRecordedEnrollmentScope(ctx context.Context, env DiscoveryEnvironment, continuation bool) (session *recordedEnrollmentOutcomeSession, public recordedEnrollmentOutcomePreview, previewDigest string, resultErr error) {
	if ctx == nil || ctx.Err() != nil || env.Platform.OS != "darwin" {
		return nil, public, "", ErrSetupApproval
	}
	if env.Clock == nil {
		env.Clock = func() time.Time { return time.Now().UTC() }
	}
	created := env.Clock()
	state, err := OpenPrivateState(env.Platform, env.StateBackend, false)
	if err != nil {
		return nil, public, "", err
	}
	before, err := state.Load()
	if err != nil {
		state.Close()
		return nil, public, "", err
	}
	if state.Close() != nil {
		return nil, public, "", ErrResourceReceipt
	}
	store := PrivateEnrollmentStore{Platform: env.Platform, Backend: env.StateBackend, Expected: before.Runtime}
	state, directory, runtime, err := store.open(ctx, false)
	if err != nil {
		return nil, public, "", err
	}
	defer func() {
		directoryErr, stateErr := directory.Close(), state.Close()
		if directoryErr != nil || stateErr != nil {
			session, public, previewDigest, resultErr = nil, recordedEnrollmentOutcomePreview{}, "", ErrEnrollmentOutcome
		}
	}()
	record, stamp, err := readEnrollmentPublication(directory, runtime)
	if err != nil || !timestamp(created) || created.Before(record.CreatedAt) {
		return nil, public, "", ErrEnrollment
	}
	pair, pairStamp, err := readInitialPublication(state.directory, env.Platform)
	if err != nil || pair.Phase != EffectCommitted || pair.Runtime != before.Runtime || !reflect.DeepEqual(pair.Installation, before.Installation) || created.Before(pair.UpdatedAt) {
		return nil, public, "", ErrResourceReceipt
	}
	jstore, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, public, "", err
	}
	journal, err := jstore.Load()
	var expectedJournal *FileEffectJournalSnapshot
	if err == nil {
		if unresolvedUninstallJournal(journal.Journal) || created.Before(journal.Journal.UpdatedAt) {
			return nil, public, "", ErrResourceReceipt
		}
		expectedJournal = &journal
	} else if !errors.Is(err, ErrStateMissing) {
		return nil, public, "", err
	}
	actual, err := directory.ReadProof(enrollmentFile)
	if err != nil {
		return nil, public, "", err
	}
	outcome := enrollmentPublicationOutcome(record, actual)
	if record.Phase == EffectCommitted && outcome != EffectCommitted {
		return nil, public, "", ErrEnrollment
	}
	if continuation && (record.Phase != EffectIntent || outcome != EffectNotApplied || enrollmentContinuationInventory(directory, record) != nil) {
		return nil, public, "", ErrEnrollmentOutcome
	}
	id, err := NewIdentity(env.Random)
	if err != nil {
		return nil, public, "", err
	}
	public = recordedEnrollmentOutcomePreview{Version: ModelVersion, Scope: "recorded-enrollment-publication-metadata-only", PlanID: id, InstallationID: runtime.InstallationID,
		Generation: runtime.Generation, CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute), Outcome: outcome}
	if continuation {
		public.Scope = "recorded-enrollment-exact-publication-continuation-only"
	}
	raw, _ := json.Marshal(public)
	s := &recordedEnrollmentOutcomeSession{env: env, store: store, before: before, pair: pairStamp, journal: expectedJournal, record: record, stamp: stamp, actual: actual, preview: public, digest: contentDigest(raw), observedAt: created, continuation: continuation}
	return s, public, s.digest, nil
}

func (s *recordedEnrollmentOutcomeSession) Apply(ctx context.Context, choice SetupApplyChoice) (cancelled bool, out SetupResourceRepairOutcome, resultErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out = SetupResourceRepairOutcome{Outcome: s.preview.Outcome, EffectPending: s.record.Phase != EffectCommitted}
	if s.consumed {
		return false, out, ErrSetupApproval
	}
	s.consumed = true
	if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != s.preview.PlanID || choice.PreviewSHA256 != s.digest {
		return false, out, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		return true, SetupResourceRepairOutcome{}, nil
	}
	check := func() error {
		now := s.env.Clock()
		if ctx.Err() != nil || !timestamp(now) || now.Before(s.observedAt) || !now.Before(s.preview.ExpiresAt) {
			return ErrSetupApproval
		}
		s.observedAt = now
		return nil
	}
	if check() != nil {
		return false, out, ErrSetupApproval
	}
	ctx, cancel := context.WithTimeout(ctx, s.preview.ExpiresAt.Sub(s.env.Clock()))
	defer cancel()
	state, directory, runtime, err := s.store.open(ctx, false)
	if err != nil {
		return false, out, err
	}
	defer func() {
		directoryErr, stateErr := directory.Close(), state.Close()
		if directoryErr != nil || stateErr != nil {
			out.EffectPending, resultErr = true, ErrEnrollmentOutcome
		}
	}()
	before, err := state.Load()
	pair, stamp, pairErr := readInitialPublication(state.directory, s.env.Platform)
	if err != nil || pairErr != nil || pair.Phase != EffectCommitted || stamp != s.pair || !reflect.DeepEqual(before, s.before) || runtime != s.before.Runtime {
		return false, out, ErrResourceReceipt
	}
	jstore, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return false, out, err
	}
	journal, jerr := jstore.Load()
	if s.journal == nil {
		if !errors.Is(jerr, ErrStateMissing) {
			return false, out, ErrResourceReceipt
		}
	} else if jerr != nil || !reflect.DeepEqual(journal, *s.journal) {
		return false, out, ErrResourceReceipt
	}
	record, recordStamp, err := readEnrollmentPublication(directory, runtime)
	actual, aerr := directory.ReadProof(enrollmentFile)
	if err != nil || aerr != nil || recordStamp != s.stamp || !reflect.DeepEqual(record, s.record) || actual != s.actual || check() != nil {
		return false, out, ErrResourceReceipt
	}
	if s.continuation {
		checkpoint := func(point string) error {
			if s.checkpoint != nil && s.checkpoint(point) != nil {
				return ErrStateDurability
			}
			return check()
		}
		if err := continueRecordedEnrollment(directory, runtime, &record, &recordStamp, actual, checkpoint); err != nil {
			return false, out, err
		}
		out.Outcome, out.EffectPending = EffectCommitted, false
		return false, out, nil
	}
	if s.preview.Outcome != EffectCommitted {
		// Preserve the original unresolved intent for explicit review. In
		// particular NotApplied is not permission to reissue/replay authority.
		out.EffectPending = true
		return false, out, ErrEnrollmentOutcome
	}
	if record.Phase != EffectCommitted {
		record.Phase = EffectCommitted
		raw, _ := json.Marshal(record)
		if record.Validate() != nil || check() != nil || directory.Publish(enrollmentPublicationFile, raw, &recordStamp) != nil {
			return false, out, ErrEnrollmentOutcome
		}
	}
	if _, _, _, err := readCommittedEnrollment(directory, runtime); err != nil || check() != nil {
		return false, out, ErrEnrollmentOutcome
	}
	out.EffectPending = false
	return false, out, nil
}
