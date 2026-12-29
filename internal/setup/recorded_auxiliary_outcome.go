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

// Classification only: no mkdir, trust writer, file restore or ownership
// publisher. A missing ACK remains unknown even when native data looks right.
type recordedAuxiliaryOutcomeState struct {
	mu          sync.Mutex
	state       *PrivateState
	before      Snapshot
	pair        InitialPublication
	pairStamp   FileStamp
	journal     FileEffectJournalSnapshot
	preview     ResourceRepairOutcomePreview
	digest      string
	clock       func() time.Time
	last        time.Time
	operation   string
	index       int
	observer    UninstallSSLTrustObserver
	observation auxiliaryOutcomeObservation
	consumed    bool
}
type auxiliaryOutcomeObservation struct {
	parent  DirectoryProof
	current DirectoryProof
	trust   TrustProof
	phase   EffectPhase
}
type recordedAuxiliaryOutcomeSession struct {
	native *recordedAuxiliaryOutcomeState
}

func (s *recordedAuxiliaryOutcomeSession) Close() error {
	if s != nil && s.native != nil {
		s.native.mu.Lock()
		defer s.native.mu.Unlock()
		s.native.consumed = true
	}
	return nil
}

func beginRecordedAuxiliaryOutcome(ctx context.Context, state *PrivateState, operation, id string, observer UninstallSSLTrustObserver, clock func() time.Time, random io.Reader) (*recordedAuxiliaryOutcomeSession, ResourceRepairOutcomePreview, string, error) {
	var preview ResourceRepairOutcomePreview
	if state == nil || ctx == nil || ctx.Err() != nil || clock == nil || !effectIdentity(id) {
		return nil, preview, "", ErrInvalidModel
	}
	created := clock()
	before, err := state.Load()
	pair, stamp, pairErr := readInitialPublication(state.directory, state.platform)
	store, storeErr := NewPrivateFileEffectJournal(state)
	if err != nil || pairErr != nil || storeErr != nil || pair.Phase != EffectCommitted {
		return nil, preview, "", ErrResourceReceipt
	}
	journal, err := store.Load()
	if err != nil || !timestamp(created) || created.Before(journal.Journal.UpdatedAt) || created.Before(pair.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	native := &recordedAuxiliaryOutcomeState{state: state, before: before, pair: pair, pairStamp: stamp, journal: journal, clock: clock, last: created, operation: operation, index: -1, observer: observer}
	preview = ResourceRepairOutcomePreview{Version: ModelVersion, Scope: "recorded-auxiliary-outcome-classification-only", InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, EffectID: id, CreatedAt: created, ExpiresAt: created.Add(MaxInvitationLifetime)}
	switch operation {
	case "classify-trust":
		for i, e := range journal.Journal.Trusts {
			if e.ID == id {
				native.index = i
				preview.Kind, preview.Path = ResourceTrust, e.Target.Certificate.Path
			}
		}
		if native.index >= 0 {
			effect := journal.Journal.Trusts[native.index]
			if before.Runtime.TLS.AnchorGeneration != 0 || !trustTargetBound(effect.Target, before.Runtime, state.platform) {
				return nil, preview, "", ErrTrustConflict
			}
			for _, later := range journal.Journal.Trusts[native.index+1:] {
				if later.Target.Certificate.Path == effect.Target.Certificate.Path {
					return nil, preview, "", ErrResourceReceipt
				}
			}
			if native.observer == nil {
				native.observer, err = newLocalSSLTrustOwnershipObserver(state, before, effect.Target)
			}
			if err != nil {
				return nil, preview, "", err
			}
		}
	case "classify-client-directory":
		for i, e := range journal.Journal.Directories {
			if e.ID == id {
				native.index = i
				preview.Kind, preview.Path, preview.Client = ResourceClient, e.Path, e.Client
			}
		}
		if native.index >= 0 {
			for _, later := range journal.Journal.Directories[native.index+1:] {
				if later.Path == preview.Path {
					return nil, preview, "", ErrResourceReceipt
				}
			}
		}
	case "classify-wef-directory":
		for i, e := range journal.Journal.ManifestDirectories {
			if e.ID == id {
				native.index = i
				preview.Kind, preview.Path = ResourceManifest, e.Path
			}
		}
		if native.index >= 0 {
			for _, later := range journal.Journal.ManifestDirectories[native.index+1:] {
				if later.Path == preview.Path {
					return nil, preview, "", ErrResourceReceipt
				}
			}
		}
	default:
		return nil, preview, "", ErrInvalidModel
	}
	if native.index < 0 {
		return nil, preview, "", ErrResourceReceipt
	}
	preview.PlanID, err = NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	native.preview = preview
	if native.guard(ctx) != nil {
		return nil, preview, "", ErrResourceReceipt
	}
	observed, err := native.observe(ctx)
	if err != nil || native.guard(ctx) != nil {
		return nil, preview, "", ErrResourceReceipt
	}
	native.observation = observed
	native.preview.Outcome = observed.phase
	raw, _ := json.Marshal(native.preview)
	native.digest = contentDigest(raw)
	return &recordedAuxiliaryOutcomeSession{native}, native.preview, native.digest, nil
}

func (s *recordedAuxiliaryOutcomeState) guard(ctx context.Context) error {
	now := s.clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(s.last) || !now.Before(s.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	s.last = now
	current, err := s.state.Load()
	pair, stamp, pairErr := readInitialPublication(s.state.directory, s.state.platform)
	store, storeErr := NewPrivateFileEffectJournal(s.state)
	if err != nil || pairErr != nil || storeErr != nil || !reflect.DeepEqual(current, s.before) || !reflect.DeepEqual(pair, s.pair) || stamp != s.pairStamp {
		return ErrResourceReceipt
	}
	if s.operation == "classify-trust" {
		expected := s.journal.Journal.Trusts[s.index].Target
		target, err := LoadManagedTrustTarget(s.state.platform, nil, current, expected.NotBefore)
		if err != nil || target != expected {
			return ErrTrustConflict
		}
	}
	journal, err := store.Load()
	if err != nil || !reflect.DeepEqual(journal, s.journal) {
		return ErrResourceReceipt
	}
	return nil
}
func (s *recordedAuxiliaryOutcomeState) observe(ctx context.Context) (auxiliaryOutcomeObservation, error) {
	var result auxiliaryOutcomeObservation
	var parent DirectoryProof
	var after *DirectoryProof
	var err error
	switch s.operation {
	case "classify-trust":
		effect := s.journal.Journal.Trusts[s.index]
		observed, err := observeUninstallTrust(ctx, s.observer, effect.Target, s.state)
		if err != nil {
			return result, err
		}
		result.trust, err = macSSLTrustProof(effect.Target, observed)
		if err != nil {
			return result, err
		}
		decision, err := ReconcileTrustEffect(effect, result.trust, s.last)
		result.phase = decision.Phase
		return result, err
	case "classify-client-directory":
		effect := s.journal.Journal.Directories[s.index]
		target := ClientTarget{Client: effect.Client, Path: effect.ConfigPath}
		files, e := NewLocalClientFiles(s.state.platform.UserID, []ClientTarget{target})
		if e != nil {
			return result, e
		}
		result.parent, result.current, err = files.readClientDirectory(target, effect.Path)
		parent, after = effect.Parent, effect.After
	case "classify-wef-directory":
		effect := s.journal.Journal.ManifestDirectories[s.index]
		files, e := NewLocalManifestFiles(s.before.Runtime, s.state.platform)
		if e != nil {
			return result, e
		}
		result.parent, result.current, err = files.readDirectoryEvidence()
		parent, after = effect.Parent, effect.After
	default:
		return result, ErrInvalidModel
	}
	if err != nil {
		return result, err
	}
	result.phase = EffectConflict
	if result.parent == parent {
		if after != nil {
			if result.current == *after {
				result.phase = EffectCommitted
			}
		} else if !result.current.Exists {
			result.phase = EffectNotApplied
		} else {
			result.phase = EffectUnknown
		}
	}
	return result, nil
}
func classifyApprovedAuxiliaryOutcome(ctx context.Context, session *recordedAuxiliaryOutcomeSession, choice SetupApplyChoice) (ResourceRepairOutcomeResult, error) {
	var result ResourceRepairOutcomeResult
	if session == nil || session.native == nil {
		return result, ErrSetupApproval
	}
	s := session.native
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.consumed {
		return result, ErrSetupApproval
	}
	s.consumed = true
	if choice.Validate() != nil || choice.PlanID != s.preview.PlanID || choice.PreviewSHA256 != s.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" {
		result.Cancelled = true
		return result, nil
	}
	if s.guard(ctx) != nil {
		return result, ErrResourceReceipt
	}
	observed, err := s.observe(ctx)
	if err != nil || observed != s.observation || s.guard(ctx) != nil {
		return result, ErrResourceReceipt
	}
	next := s.journal.Journal
	phase := observed.phase
	var previous EffectPhase
	switch s.operation {
	case "classify-trust":
		next.Trusts = append([]TrustEffect(nil), next.Trusts...)
		previous = next.Trusts[s.index].Phase
		next.Trusts[s.index].Phase, next.Trusts[s.index].UpdatedAt = phase, s.last
	case "classify-client-directory":
		next.Directories = append([]ClientDirectoryEffect(nil), next.Directories...)
		previous = next.Directories[s.index].Phase
		next.Directories[s.index].Phase, next.Directories[s.index].UpdatedAt = phase, s.last
	case "classify-wef-directory":
		next.ManifestDirectories = append([]ManifestDirectoryEffect(nil), next.ManifestDirectories...)
		previous = next.ManifestDirectories[s.index].Phase
		next.ManifestDirectories[s.index].Phase, next.ManifestDirectories[s.index].UpdatedAt = phase, s.last
	default:
		return result, ErrInvalidModel
	}
	if previous != phase {
		if previous == EffectNotApplied {
			return result, ErrResourceReceipt
		}
		next.Generation, next.Sequence, next.UpdatedAt = s.before.Runtime.Generation, next.Sequence+1, s.last
		store, err := NewPrivateFileEffectJournal(s.state)
		if err != nil {
			return result, err
		}
		if _, err = store.Publish(&s.journal, next); err != nil {
			return result, err
		}
	}
	result.Outcome = phase
	return result, nil
}
