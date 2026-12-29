//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"io"
	"reflect"
	"sync"
	"time"
)

type RecordedServiceOutcomePreview struct {
	Version        int           `json:"version"`
	Scope          string        `json:"scope"`
	PlanID         string        `json:"plan_id"`
	InstallationID string        `json:"installation_id"`
	Generation     uint64        `json:"generation"`
	EffectID       string        `json:"effect_id"`
	Action         ServiceAction `json:"service_action"`
	Outcome        EffectPhase   `json:"outcome"`
	CreatedAt      time.Time     `json:"created_at"`
	ExpiresAt      time.Time     `json:"expires_at"`
}

type RecordedServiceOutcomeSession struct{ native *recordedServiceOutcomeState }
type recordedServiceOutcomeState struct {
	mu        sync.Mutex
	platform  Platform
	snapshot  Snapshot
	pair      InitialPublication
	pairStamp FileStamp
	journal   FileEffectJournalSnapshot
	preview   RecordedServiceOutcomePreview
	digest    string
	clock     func() time.Time
	last      time.Time
	files     *LocalLaunchAgentFiles
	observer  LaunchdAdapter
	verifier  RelayIdentityVerifier
	consumed  bool
	proposal  *FileEffectJournal
}

func (RecordedServiceOutcomeSession) String() string {
	return "recorded service outcome session [CLASSIFICATION ONLY]"
}
func (s RecordedServiceOutcomeSession) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }
func (s *RecordedServiceOutcomeSession) Close() error {
	if s != nil && s.native != nil {
		s.native.mu.Lock()
		defer s.native.mu.Unlock()
		s.native.consumed = true
	}
	return nil
}

func BeginRecordedServiceOutcome(ctx context.Context, platform Platform, id string, clock func() time.Time, random io.Reader) (*RecordedServiceOutcomeSession, RecordedServiceOutcomePreview, string, error) {
	return beginRecordedServiceOutcome(ctx, platform, id, clock, random, nil, nil)
}

// Simulation uses the existing typed native classifier, with a journal that
// cannot publish. No installation lock is held across owner-authenticated TLS.
func beginRecordedServiceOutcome(ctx context.Context, platform Platform, id string, clock func() time.Time, random io.Reader, observer LaunchdAdapter, verifier RelayIdentityVerifier) (*RecordedServiceOutcomeSession, RecordedServiceOutcomePreview, string, error) {
	var public RecordedServiceOutcomePreview
	if ctx == nil || ctx.Err() != nil || clock == nil || !effectIdentity(id) {
		return nil, public, "", ErrSetupApproval
	}
	created := clock()
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		return nil, public, "", err
	}
	snapshot, err := state.Load()
	pair, stamp, pairErr := readInitialPublication(state.directory, platform)
	journal, journalErr := anchorStartReadJournalLocked(state, snapshot)
	closeErr := state.Close()
	if err != nil || pairErr != nil || journalErr != nil || closeErr != nil || pair.Phase != EffectCommitted || !timestamp(created) || created.Before(snapshot.Installation.UpdatedAt) || created.Before(journal.Journal.UpdatedAt) {
		return nil, public, "", ErrResourceReceipt
	}
	var action ServiceAction
	for _, effect := range journal.Journal.Services {
		if effect.ID == id {
			action = effect.Action
		}
	}
	if action == "" {
		return nil, public, "", ErrResourceReceipt
	}
	files, err := NewLocalLaunchAgentFiles(snapshot.Runtime, platform)
	if err != nil {
		return nil, public, "", err
	}
	if observer == nil {
		observer, err = NewLocalLaunchd(snapshot.Runtime, platform)
	}
	if err != nil {
		return nil, public, "", err
	}
	if verifier == nil {
		verifier = LocalRelayIdentityVerifier{Platform: platform}
	}
	plan, err := NewIdentity(random)
	if err != nil {
		return nil, public, "", err
	}
	native := &recordedServiceOutcomeState{platform: platform, snapshot: snapshot, pair: pair, pairStamp: stamp, journal: journal, clock: clock, last: created, files: files, observer: observer, verifier: verifier,
		preview: RecordedServiceOutcomePreview{Version: ModelVersion, Scope: "recorded-service-outcome-classification-only", PlanID: plan, InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation,
			EffectID: id, Action: action, CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}}
	if native.guard(ctx) != nil {
		return nil, public, "", ErrResourceReceipt
	}
	store, err := NewPrivateServiceEffectJournal(platform, nil, snapshot)
	if err != nil {
		return nil, public, "", err
	}
	_, decision, err := ReconcileJournalledServiceEffect(ctx, platform, files, observer, verifier, recordedServiceClassificationJournal{native: native, store: store}, id, clock())
	if err != nil || native.guard(ctx) != nil {
		return nil, public, "", ErrServiceOutcome
	}
	native.preview.Outcome = decision.Phase
	raw, _ := json.Marshal(native.preview)
	native.digest = contentDigest(raw)
	return &RecordedServiceOutcomeSession{native: native}, native.preview, native.digest, nil
}

func (native *recordedServiceOutcomeState) guard(ctx context.Context) error {
	now := native.clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(native.last) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.last = now
	state, err := OpenPrivateState(native.platform, nil, false)
	if err != nil {
		return err
	}
	defer state.Close()
	snapshot, err := state.Load()
	pair, stamp, pairErr := readInitialPublication(state.directory, native.platform)
	journal, journalErr := anchorStartReadJournalLocked(state, snapshot)
	if err != nil || pairErr != nil || journalErr != nil || !reflect.DeepEqual(snapshot, native.snapshot) || stamp != native.pairStamp || !reflect.DeepEqual(pair, native.pair) || !reflect.DeepEqual(journal, native.journal) {
		return ErrResourceReceipt
	}
	return nil
}

type recordedServiceClassificationJournal struct {
	native *recordedServiceOutcomeState
	store  *PrivateServiceEffectJournal
	write  bool
	ctx    context.Context
}

func (s recordedServiceClassificationJournal) Snapshot() (Snapshot, error) { return s.store.Snapshot() }
func (s recordedServiceClassificationJournal) Load() (FileEffectJournalSnapshot, error) {
	return s.store.Load()
}
func (s recordedServiceClassificationJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	if before == nil || !reflect.DeepEqual(*before, s.native.journal) {
		return FileEffectJournalSnapshot{}, ErrResourceReceipt
	}
	if !s.write {
		copy := next
		s.native.proposal = &copy
		return FileEffectJournalSnapshot{Journal: next, Stamp: before.Stamp}, nil
	}
	if s.native.proposal == nil {
		return FileEffectJournalSnapshot{}, ErrResourceReceipt
	}
	expected := *s.native.proposal
	expected.UpdatedAt = next.UpdatedAt
	expected.Services = append([]ServiceEffect(nil), expected.Services...)
	for index := range expected.Services {
		if expected.Services[index].ID == s.native.preview.EffectID {
			expected.Services[index].UpdatedAt = next.UpdatedAt
		}
	}
	if !reflect.DeepEqual(expected, next) {
		return FileEffectJournalSnapshot{}, ErrResourceReceipt
	}
	if s.native.guard(s.ctx) != nil {
		return FileEffectJournalSnapshot{}, ErrResourceReceipt
	}
	return s.store.Publish(before, next)
}

func ClassifyApprovedRecordedServiceOutcome(ctx context.Context, session *RecordedServiceOutcomeSession, choice SetupApplyChoice) (ServiceEffectDecision, error) {
	if session == nil || session.native == nil {
		return ServiceEffectDecision{}, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed {
		return ServiceEffectDecision{}, ErrSetupApproval
	}
	native.consumed = true
	if ctx == nil || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return ServiceEffectDecision{}, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		return ServiceEffectDecision{Phase: native.preview.Outcome}, nil
	}
	if native.guard(ctx) != nil {
		return ServiceEffectDecision{}, ErrResourceReceipt
	}
	store, err := NewPrivateServiceEffectJournal(native.platform, nil, native.snapshot)
	if err != nil {
		return ServiceEffectDecision{}, err
	}
	_, decision, err := ReconcileJournalledServiceEffect(ctx, native.platform, native.files, native.observer, native.verifier, recordedServiceClassificationJournal{native: native, store: store, write: true, ctx: ctx}, native.preview.EffectID, native.clock())
	return decision, err
}
