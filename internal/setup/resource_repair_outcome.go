//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"io"
	"path"
	"reflect"
	"sync"
	"time"
)

type ResourceRepairOutcomePreview struct {
	Version        int          `json:"version"`
	Scope          string       `json:"scope"`
	PlanID         string       `json:"plan_id"`
	InstallationID string       `json:"installation_id"`
	Generation     uint64       `json:"generation"`
	EffectID       string       `json:"effect_id"`
	Kind           ResourceKind `json:"kind"`
	Client         Client       `json:"client,omitempty"`
	Path           string       `json:"path"`
	Outcome        EffectPhase  `json:"outcome"`
	CreatedAt      time.Time    `json:"created_at"`
	ExpiresAt      time.Time    `json:"expires_at"`
}
type ResourceRepairOutcomeResult struct {
	Cancelled      bool
	Outcome        EffectPhase
	JournalPending bool
}
type ResourceRepairOutcomeSession struct{ native *resourceRepairOutcomeState }
type resourceRepairOutcomeState struct {
	mu         sync.Mutex
	state      *PrivateState
	before     Snapshot
	pair       InitialPublication
	pairStamp  FileStamp
	journal    FileEffectJournalSnapshot
	preview    ResourceRepairOutcomePreview
	digest     string
	current    FileProof
	directory  DirectoryProof
	clock      func() time.Time
	observedAt time.Time
	consumed   bool
}

func (ResourceRepairOutcomeSession) String() string {
	return "resource repair outcome session [INTERNAL]"
}
func (session ResourceRepairOutcomeSession) GoString() string { return session.String() }
func (session ResourceRepairOutcomeSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}
func (session *ResourceRepairOutcomeSession) Close() error {
	if session != nil && session.native != nil {
		session.native.mu.Lock()
		defer session.native.mu.Unlock()
		session.native.consumed = true
	}
	return nil
}

// Observation/classification only. The selected ID must be a latest repair
// receipt still bound to retained old ownership. No file writer, invitation
// issuer, native job/trust operation, cleanup or implicit retry is available.
func BeginResourceRepairOutcome(ctx context.Context, state *PrivateState, effectID string, clock func() time.Time,
	random io.Reader) (*ResourceRepairOutcomeSession, ResourceRepairOutcomePreview, string, error) {
	return beginRecordedFileOutcome(ctx, state, effectID, clock, random, true)
}

// This separate scope can classify original recorded file publications as well
// as missing-resource repair writes. It cannot publish resource ownership,
// generate keys, replay a file effect, or accept an incomplete initial private
// pair. Service bootstrap/bootout, trust and mkdir use their typed observers.
func BeginRecordedFileOutcome(ctx context.Context, state *PrivateState, effectID string, clock func() time.Time,
	random io.Reader) (*ResourceRepairOutcomeSession, ResourceRepairOutcomePreview, string, error) {
	return beginRecordedFileOutcome(ctx, state, effectID, clock, random, false)
}

func beginRecordedFileOutcome(ctx context.Context, state *PrivateState, effectID string, clock func() time.Time,
	random io.Reader, repairOnly bool) (*ResourceRepairOutcomeSession, ResourceRepairOutcomePreview, string, error) {
	var preview ResourceRepairOutcomePreview
	if ctx == nil || ctx.Err() != nil || state == nil || state.platform.OS != "darwin" || !effectIdentity(effectID) || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	before, err := state.Load()
	if err != nil || !timestamp(created) || created.Before(before.Installation.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, preview, "", err
	}
	journal, err := store.Load()
	if err != nil || created.Before(journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	state.mu.Lock()
	pair, pairStamp, pairErr := readInitialPublication(state.directory, state.platform)
	state.mu.Unlock()
	if pairErr != nil || pair.Phase != EffectCommitted || pair.Runtime != before.Runtime || !reflect.DeepEqual(pair.Installation, before.Installation) || created.Before(pair.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	var source *ResourceRepairSource
	var phase EffectPhase
	var selected OwnedResource
	foundEffect := false
	for index, effect := range journal.Journal.Effects {
		if effect.ID != effectID {
			continue
		}
		source, phase = effect.Repair, effect.Phase
		selected, foundEffect = OwnedResource{Kind: effect.Kind, Client: effect.Client, Stamp: ResourceStamp{Path: effect.Path}}, true
		if !effect.Desired.Exists || !repairOnly && effect.Repair != nil {
			return nil, preview, "", ErrResourceReceipt
		}
		for _, later := range journal.Journal.Effects[index+1:] {
			if later.Path == effect.Path {
				return nil, preview, "", ErrResourceReceipt
			}
		}
	}
	for index, effect := range journal.Journal.Services {
		if effect.ID != effectID || effect.Action != ServiceFile {
			continue
		}
		source, phase = effect.Repair, effect.Phase
		selected, foundEffect = OwnedResource{Kind: ResourceService, Stamp: ResourceStamp{Path: effect.Agent.Path}}, true
		if !repairOnly && effect.Repair != nil {
			return nil, preview, "", ErrResourceReceipt
		}
		for _, later := range journal.Journal.Services[index+1:] {
			if later.Agent.Path == effect.Agent.Path {
				return nil, preview, "", ErrResourceReceipt
			}
		}
	}
	if !foundEffect || repairOnly && source == nil || phase == EffectConflict || phase == EffectNotApplied {
		return nil, preview, "", ErrResourceReceipt
	}
	if repairOnly {
		found := false
		for _, resource := range before.Installation.Resources {
			found = found || resource == source.Resource
		}
		if !found {
			return nil, preview, "", ErrResourceReceipt
		}
		selected = source.Resource
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = ResourceRepairOutcomePreview{Version: ModelVersion, Scope: "resource-repair-outcome-classification-only", PlanID: id,
		InstallationID: before.Runtime.InstallationID, Generation: before.Runtime.Generation, EffectID: effectID, Kind: selected.Kind,
		Client: selected.Client, Path: selected.Stamp.Path, CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute)}
	if !repairOnly {
		preview.Scope = "recorded-file-outcome-classification-only"
	}
	native := &resourceRepairOutcomeState{state: state, before: before, pair: pair, pairStamp: pairStamp, journal: journal, preview: preview, clock: clock, observedAt: created}
	native.current, native.directory, err = native.observe()
	if err != nil {
		return nil, ResourceRepairOutcomePreview{}, "", err
	}
	preview.Outcome, err = native.decision(created)
	if err != nil {
		return nil, ResourceRepairOutcomePreview{}, "", err
	}
	native.preview = preview
	if native.guard(ctx) != nil {
		return nil, ResourceRepairOutcomePreview{}, "", ErrResourceReceipt
	}
	raw, _ := json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &ResourceRepairOutcomeSession{native: native}, preview, native.digest, nil
}

func (native *resourceRepairOutcomeState) observe() (FileProof, DirectoryProof, error) {
	var proof FileProof
	var directory DirectoryProof
	switch native.preview.Kind {
	case ResourceManifest:
		files, err := NewLocalManifestFiles(native.before.Runtime, native.state.platform)
		if err != nil || files.Target().Path != native.preview.Path {
			return proof, directory, ErrResourceReceipt
		}
		file, err := files.Read(files.Target())
		if err != nil {
			return proof, directory, err
		}
		directory, err = files.ReadDirectory()
		return file.Proof, directory, err
	case ResourceService:
		files, err := NewLocalLaunchAgentFiles(native.before.Runtime, native.state.platform)
		if err != nil || files.Agent().Path != native.preview.Path {
			return proof, directory, ErrResourceReceipt
		}
		file, err := files.Read(files.Agent())
		if err != nil {
			return proof, directory, err
		}
		directory, err = files.ReadDirectory()
		return file.Proof, directory, err
	case ResourceClient:
		target := ClientTarget{Client: native.preview.Client, Path: native.preview.Path}
		files, err := NewLocalClientFiles(native.state.platform.UserID, []ClientTarget{target})
		if err != nil {
			return proof, directory, err
		}
		file, err := files.Read(target)
		if err != nil {
			return proof, directory, err
		}
		proof, err = ClientFileProof(file)
		if err != nil {
			return proof, directory, err
		}
		_, directory, err = files.readClientDirectory(target, path.Dir(target.Path))
		return proof, directory, err
	}
	return proof, directory, ErrResourceReceipt
}

func (native *resourceRepairOutcomeState) decision(now time.Time) (EffectPhase, error) {
	for _, effect := range native.journal.Journal.Effects {
		if effect.ID == native.preview.EffectID {
			decision, err := ReconcileFileEffect(effect, native.current, now)
			// New commit classification always requires the prepared native inode.
			// Legacy exact desired hashes/identities do not manufacture this proof.
			if err == nil && decision.Phase == EffectCommitted && effect.After == nil && effect.Prepared == nil {
				return EffectUnknown, nil
			}
			return decision.Phase, err
		}
	}
	for _, effect := range native.journal.Journal.Services {
		if effect.ID != native.preview.EffectID || effect.Action != ServiceFile || effect.BeforeFile == nil {
			continue
		}
		if effect.AfterFile != nil {
			if native.current == *effect.AfterFile {
				return EffectCommitted, nil
			}
			return EffectConflict, nil
		}
		if native.current == *effect.BeforeFile {
			return EffectNotApplied, nil
		}
		if effect.Prepared != nil && native.current == effect.Prepared.Proof && effect.validFile(native.current) {
			return EffectCommitted, nil
		}
		if effect.Prepared == nil && effect.validFile(native.current) {
			return EffectUnknown, nil
		}
		return EffectConflict, nil
	}
	return "", ErrResourceReceipt
}

func (native *resourceRepairOutcomeState) consent(ctx context.Context) error {
	now := native.clock()
	if ctx == nil || ctx.Err() != nil || !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.observedAt = now
	return nil
}
func (native *resourceRepairOutcomeState) guard(ctx context.Context) error {
	if native.consent(ctx) != nil {
		return ErrSetupApproval
	}
	current, err := native.state.Load()
	store, storeErr := NewPrivateFileEffectJournal(native.state)
	if err != nil || storeErr != nil || !reflect.DeepEqual(current, native.before) {
		return ErrResourceReceipt
	}
	native.state.mu.Lock()
	pair, pairStamp, pairErr := readInitialPublication(native.state.directory, native.state.platform)
	native.state.mu.Unlock()
	if pairErr != nil || pairStamp != native.pairStamp || !reflect.DeepEqual(pair, native.pair) {
		return ErrResourceReceipt
	}
	journal, err := store.Load()
	proof, directory, proofErr := native.observe()
	if err != nil || proofErr != nil || !reflect.DeepEqual(journal, native.journal) || proof != native.current || directory != native.directory {
		return ErrResourceReceipt
	}
	return native.consent(ctx)
}

func ClassifyApprovedResourceRepairOutcome(ctx context.Context, state *PrivateState, session *ResourceRepairOutcomeSession,
	choice SetupApplyChoice) (result ResourceRepairOutcomeResult, resultErr error) {
	if state == nil || session == nil || session.native == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed || native.state != state {
		return result, ErrSetupApproval
	}
	native.consumed = true
	if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	if native.guard(ctx) != nil {
		return result, ErrResourceReceipt
	}
	ctx, cancel := context.WithTimeout(ctx, native.preview.ExpiresAt.Sub(native.clock()))
	defer cancel()
	phase, err := native.decision(native.clock())
	if err != nil || phase != native.preview.Outcome {
		return result, ErrResourceReceipt
	}
	next := native.journal.Journal
	next.Generation, next.Sequence, next.UpdatedAt = native.before.Runtime.Generation, next.Sequence+1, native.clock()
	next.Effects, next.Services = append(make([]FileEffect, 0, len(next.Effects)), next.Effects...), append([]ServiceEffect(nil), next.Services...)
	changed := false
	for index := range next.Effects {
		effect := &next.Effects[index]
		if effect.ID != native.preview.EffectID {
			continue
		}
		changed = effect.Phase != phase
		effect.Phase, effect.UpdatedAt = phase, next.UpdatedAt
		if phase == EffectCommitted {
			effect.After = &native.current
		}
	}
	for index := range next.Services {
		effect := &next.Services[index]
		if effect.ID != native.preview.EffectID {
			continue
		}
		changed = effect.Phase != phase
		effect.Phase, effect.UpdatedAt = phase, next.UpdatedAt
		if phase == EffectCommitted {
			effect.AfterFile = &native.current
		}
	}
	if !changed {
		result.Outcome = phase
		return result, native.guard(ctx)
	}
	if native.guard(ctx) != nil {
		return result, ErrResourceReceipt
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return result, err
	}
	result.JournalPending = true
	published, err := store.Publish(&native.journal, next)
	if err != nil {
		return result, err
	}
	native.journal = published
	result.Outcome, result.JournalPending = phase, false
	return result, native.guard(ctx)
}
