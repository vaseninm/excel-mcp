package setup

import (
	"context"
	"errors"
	"net"
	"path"
	"reflect"
	"slices"
	"sync"
	"time"

	"excel-mcp/internal/auth"
)

// Separate informed owner choice after showing the actual newly prepared CA.
// This is correlation data, not an opaque effect capability by itself.
type FirstSSLTrustChoice struct {
	Version                int    `json:"version"`
	Fingerprint            string `json:"fingerprint"`
	ApproveSSL             bool   `json:"approve_ssl"`
	NoConcurrentTrustEdits bool   `json:"no_concurrent_trust_edits"`
}

type ApprovedFirstSSLTrust struct{ state *firstSSLTrustApprovalState }
type firstSSLTrustApprovalState struct {
	mu                   sync.Mutex
	parent               ApprovedSetupPreview
	prepared             FirstInstallPreparation
	consent              TrustConsent
	environment          DiscoveryEnvironment
	consumed             bool
	completed            *FirstSSLTrustResult // Native continuation only; never a JSON assertion.
	serviceFilesConsumed bool
	serviceFiles         *FirstLaunchAgentPreparation
	serviceStartConsumed bool
	serviceStart         *FirstLaunchAgentStartResult
	manifestConsumed     bool
	manifest             *FirstManifestPreparation
	clientsConsumed      bool
	clients              *FirstClientPreparation
}

func (ApprovedFirstSSLTrust) String() string   { return "first SSL trust approval [INTERNAL]" }
func (ApprovedFirstSSLTrust) GoString() string { return "first SSL trust approval [INTERNAL]" }
func (ApprovedFirstSSLTrust) MarshalJSON() ([]byte, error) {
	return []byte(`"first SSL trust approval [INTERNAL]"`), nil
}

// Read-only factory. The original native first-install approval and protected
// exact preparation must both still match. A JSON choice/fingerprint alone or
// an existing-install preview cannot create first-install trust authority.
func ApprovePreparedFirstSSLTrust(ctx context.Context, environment DiscoveryEnvironment, parent *ApprovedSetupPreview, prepared FirstInstallPreparation, choice FirstSSLTrustChoice) (*ApprovedFirstSSLTrust, error) {
	if environment.Clock == nil {
		environment.Clock = func() time.Time { return time.Now().UTC() }
	}
	now := environment.Clock()
	if parent == nil || parent.validate(ctx, environment.Platform, now) != nil || !firstWorkflowParent(parent) ||
		!firstPreparedParentMatches(parent, prepared) ||
		version(choice.Version) != nil || !choice.ApproveSSL || !choice.NoConcurrentTrustEdits || choice.Fingerprint != prepared.TrustTarget.Fingerprint ||
		!prepared.OwnerCredentialPrepared || !prepared.RecoveryPrepared {
		return nil, ErrTrustConsent
	}
	state, err := OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return nil, ErrTrustConsent
	}
	defer state.Close()
	if validateFirstTrustPreparation(ctx, state, environment, prepared) != nil || state.Close() != nil {
		return nil, ErrTrustConsent
	}
	copy := *parent
	copy.preview = cloneSetupPreview(parent.preview)
	prepared.Snapshot.Installation.Resources = slices.Clone(prepared.Snapshot.Installation.Resources)
	consent := TrustConsent{Target: prepared.TrustTarget, ApprovedAt: now}
	if !consent.valid(now) {
		return nil, ErrTrustConsent
	}
	return &ApprovedFirstSSLTrust{state: &firstSSLTrustApprovalState{parent: copy, prepared: prepared, consent: consent, environment: environment}}, nil
}

func validateFirstTrustPreparation(ctx context.Context, state *PrivateState, environment DiscoveryEnvironment, prepared FirstInstallPreparation) error {
	if validateFirstProtectedPreparation(ctx, state, environment, prepared) != nil {
		return ErrTrustConflict
	}
	return validateFirstWorkflowEffectCapacity(state, 1)
}

// Protected prerequisite reads remain usable immediately before native service
// dispatch, when that same approved operation already has its durable intent.
// Capacity/pending-effect checks remain separate and run before acquiring it.
func validateFirstProtectedPreparation(ctx context.Context, state *PrivateState, environment DiscoveryEnvironment, prepared FirstInstallPreparation) error {
	if ctx == nil || ctx.Err() != nil || state == nil {
		return ErrTrustConsent
	}
	if prepared.resumeProof != nil && checkPreparedResumeKeys(environment, prepared) != nil {
		return ErrTrustConflict
	}
	snapshot, err := state.Load()
	if err != nil || !reflect.DeepEqual(snapshot, prepared.Snapshot) {
		return ErrTrustConflict
	}
	target, err := LoadManagedTrustTarget(environment.Platform, environment.StateBackend, snapshot, environment.Clock())
	if err != nil || target != prepared.TrustTarget || prepared.TLS.CAFingerprint != target.Fingerprint {
		return ErrTrustConflict
	}
	tls, err := NewPrivateTLSMaterial(state)
	if err != nil {
		return ErrTrustConflict
	}
	info, err := tls.Load(environment.Clock())
	if err != nil || info != prepared.TLS {
		return ErrTrustConflict
	}
	// Existing-only reads: never initialize, repair or rotate protected keys.
	owner, err := auth.LoadPairingCredential(auth.PairingConfig{Directory: path.Join(snapshot.Runtime.StateDir, "auth")})
	if err != nil {
		return ErrTrustConflict
	}
	owner.Close()
	keyring, err := auth.OpenKeyring(auth.KeyringConfig{Directory: path.Join(snapshot.Runtime.StateDir, "recovery")})
	if err != nil {
		return ErrTrustConflict
	}
	keyring.Close()
	return nil
}

func validateFirstWorkflowEffectCapacity(state *PrivateState, needed int) error {
	if state == nil || needed <= 0 || needed > MaxFileEffects {
		return ErrTrustConflict
	}
	journal, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return ErrTrustConflict
	}
	loaded, err := journal.Load()
	if errors.Is(err, ErrStateMissing) {
		return nil
	}
	if err != nil || loaded.Journal.effectCount()+needed > MaxFileEffects {
		return ErrTrustConflict
	}
	// This first trust phase cannot absorb an earlier unfinished workflow or
	// another managed resource writer, even while the runtime is still Gen 1.
	for _, effect := range loaded.Journal.Effects {
		if effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict {
			return ErrTrustConflict
		}
	}
	for _, effect := range loaded.Journal.Services {
		if pendingService(effect) {
			return ErrTrustConflict
		}
	}
	for _, effect := range loaded.Journal.Trusts {
		if pendingTrust(effect) {
			return ErrTrustConflict
		}
	}
	for _, effect := range loaded.Journal.Directories {
		if pendingClientDirectory(effect) {
			return ErrTrustConflict
		}
	}
	for _, effect := range loaded.Journal.ManifestDirectories {
		if pendingManifestDirectory(effect) {
			return ErrTrustConflict
		}
	}
	return nil
}

// Internal phase progress, not a completed install/Excel readiness report.
// A healthy preexisting narrow trust observation is reuse, never ownership.
type FirstSSLTrustResult struct {
	Snapshot         Snapshot
	Proof            TrustProof
	SSLVerified      bool
	Unchanged        bool
	TrustPending     bool
	OwnershipPending bool
}

type firstSSLTrustBoundary struct {
	adapter    func(Platform, Snapshot, TrustTarget, TrustConsent, func() time.Time) (TrustEffectAdapter, error)
	checkpoint func(string) error
}

func ApplyApprovedFirstSSLTrust(ctx context.Context, approval *ApprovedFirstSSLTrust, lease *EndpointLease) (FirstSSLTrustResult, error) {
	return applyApprovedFirstSSLTrust(ctx, approval, lease, firstSSLTrustBoundary{})
}

func applyApprovedFirstSSLTrust(ctx context.Context, approval *ApprovedFirstSSLTrust, lease *EndpointLease, boundary firstSSLTrustBoundary) (FirstSSLTrustResult, error) {
	var result FirstSSLTrustResult
	if approval == nil || approval.state == nil || lease == nil || ctx == nil {
		return result, ErrTrustConsent
	}
	native := approval.state
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed {
		return result, ErrTrustConsent
	}
	native.consumed = true // Pointer/value copies share the one-shot capability.
	environment := native.environment
	clock := environment.Clock
	remaining := native.parent.preview.Plan.ExpiresAt.Sub(clock())
	if remaining <= 0 {
		return result, ErrTrustConsent
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	check := func(stage string) error {
		if native.parent.validate(ctx, environment.Platform, clock()) != nil || !native.consent.valid(clock()) ||
			boundary.checkpoint != nil && boundary.checkpoint(stage) != nil {
			return ErrTrustOutcome
		}
		return nil
	}
	if check("before-trust") != nil {
		return result, ErrTrustConsent
	}
	lease.mu.Lock()
	defer lease.mu.Unlock()
	listener, ok := lease.listener.(*net.TCPListener)
	before := native.prepared.Snapshot
	if !ok || listener == nil || listener.Addr() == nil || listener.Addr().String() != before.Runtime.Listen ||
		lease.endpoint != (EndpointCandidate{Listen: before.Runtime.Listen, Origin: before.Runtime.Origin}) {
		return result, ErrTrustConsent
	}
	state, err := OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return result, ErrTrustConflict
	}
	if err := validateFirstTrustPreparation(ctx, state, environment, native.prepared); err != nil {
		_ = state.Close()
		return result, ErrTrustConflict
	}
	if state.Close() != nil {
		return result, ErrTrustConflict
	}
	result.Snapshot = before
	effectID, err := newClientAdditionEffectID(environment.Random)
	if err != nil {
		return result, ErrTrustUnavailable
	}
	makeAdapter := boundary.adapter
	if makeAdapter == nil {
		makeAdapter = func(platform Platform, snapshot Snapshot, target TrustTarget, consent TrustConsent, clock func() time.Time) (TrustEffectAdapter, error) {
			native, err := NewLocalMacSSLTrustNative(platform, snapshot, target)
			if err != nil {
				return nil, ErrTrustUnavailable
			}
			return NewMacSSLTrustAdapter(platform, target, consent, clock, native)
		}
	}
	adapter, err := makeAdapter(environment.Platform, before, native.prepared.TrustTarget, native.consent, clock)
	if err != nil || adapter == nil || adapter.Target() != native.prepared.TrustTarget {
		return result, ErrTrustUnavailable
	}
	journal, err := NewPrivateTrustEffectJournal(environment.Platform, environment.StateBackend, before, native.prepared.TrustTarget)
	if err != nil || check("before-dispatch") != nil {
		return result, ErrTrustConflict
	}
	result.TrustPending = true
	var publication JournalledTrustPublication
	if resume := native.prepared.resumeProof; resume != nil && resume.trust != nil {
		// Confirm the recorded outcome before any new native write. Missing or
		// changed trust is review, never permission to replay the old grant.
		observed, observeErr := adapter.Observe(ctx)
		if observeErr != nil || observed != *resume.trust.After || check("recorded-trust-observed") != nil {
			return result, ErrTrustConflict
		}
		loaded, loadErr := journal.Load()
		if loadErr != nil || len(loaded.Journal.Trusts) == 0 || !reflect.DeepEqual(loaded.Journal.Trusts[len(loaded.Journal.Trusts)-1], *resume.trust) {
			return result, ErrTrustConflict
		}
		publication.Proof = observed
		effectID = resume.trust.ID
		for _, resource := range before.Installation.Resources {
			if resource.Kind == ResourceTrust {
				publication.Unchanged = true
			}
		}
	} else {
		publication, err = ApplyJournalledSSLTrust(ctx, before, environment.Platform, adapter, journal, native.consent, effectID, clock)
	}
	if err != nil {
		result.TrustPending = !settleDeclinedFirstTrust(ctx, adapter, journal, effectID, clock)
		return result, ErrTrustOutcome
	}
	result.Proof, result.SSLVerified, result.Unchanged, result.TrustPending = publication.Proof, publication.Proof.NarrowSSL, publication.Unchanged, false
	if publication.Unchanged {
		if check("trust-reused") != nil {
			return result, ErrTrustOutcome
		}
		rememberFirstTrustResult(native, result)
		return result, nil // Observation is not a durable installer ownership receipt.
	}
	result.OwnershipPending = true
	if check("trust-committed") != nil {
		return result, ErrTrustOutcome
	}
	state, err = OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return result, ErrTrustOutcome
	}
	defer state.Close()
	result.Snapshot, err = PublishCommittedTrustResource(ctx, state, before, effectID, adapter, clock())
	if err != nil {
		result.Snapshot = before
		return result, ErrTrustOutcome
	}
	result.OwnershipPending = false
	if check("ownership-committed") != nil || state.Close() != nil {
		return result, ErrTrustOutcome
	}
	rememberFirstTrustResult(native, result)
	return result, nil
}

// A refused system authorization leaves an open intent. Close it only when a
// fresh observation equals the recorded state before dispatch; every other
// outcome stays open for review. The old approval is spent either way: a later
// attempt needs a new plan, a new trust consent and its own observation.
func settleDeclinedFirstTrust(ctx context.Context, adapter TrustEffectAdapter, journal TrustEffectJournalAccess, id string, clock func() time.Time) bool {
	loaded, err := journal.Load()
	if err != nil || len(loaded.Journal.Trusts) == 0 {
		return false
	}
	last := loaded.Journal.Trusts[len(loaded.Journal.Trusts)-1]
	if last.ID != id || last.Phase != EffectIntent {
		return false
	}
	current, err := adapter.Observe(ctx)
	if err != nil || current != last.Before {
		return false
	}
	_, decision, err := ReconcileJournalledTrustEffect(ctx, adapter, journal, id, clock())
	return err == nil && decision.Phase == EffectNotApplied
}

func rememberFirstTrustResult(native *firstSSLTrustApprovalState, result FirstSSLTrustResult) {
	result.Snapshot.Installation.Resources = slices.Clone(result.Snapshot.Installation.Resources)
	native.completed = &result
}
