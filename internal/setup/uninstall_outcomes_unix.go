//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"slices"
	"sync"
	"time"
)

type UninstallOutcomeItem struct {
	Kind       ResourceKind `json:"kind"`
	Path       string       `json:"path"`
	State      EffectPhase  `json:"state"`
	NextAction string       `json:"next_action"`
}

type UninstallOutcomeReview struct {
	items    []UninstallOutcomeItem
	before   Snapshot
	journal  FileEffectJournalSnapshot
	record   *sslTrustRemovalRecord
	stamp    FileStamp
	sslProof *TrustProof
}

func (review UninstallOutcomeReview) Items() []UninstallOutcomeItem {
	return slices.Clone(review.items)
}
func (UninstallOutcomeReview) String() string { return "uninstall outcomes [INTERNAL]" }
func (review UninstallOutcomeReview) MarshalJSON() ([]byte, error) {
	return json.Marshal(review.Items())
}

// Read-only resource-level classification. A lost native acknowledgement never
// becomes a committed removal merely because the desired after-state exists.
// Pending pairs must first be handled by their separate exact metadata scope.
func ObserveUninstallOutcomes(ctx context.Context, state *PrivateState, ssl UninstallSSLTrustObserver) (UninstallOutcomeReview, error) {
	var review UninstallOutcomeReview
	if ctx == nil || ctx.Err() != nil || state == nil {
		return review, ErrSetupApproval
	}
	before, err := state.Load()
	if err != nil {
		return review, err
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return review, err
	}
	journal, err := store.Load()
	if err != nil {
		return review, err
	}
	review.before, review.journal, review.items = before, journal, []UninstallOutcomeItem{}
	for _, effect := range journal.Journal.Quarantines {
		if effect.Phase == EffectCommitted {
			continue
		}
		files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{{Path: effect.Path}: true}}
		decision, err := observeOwnedFileQuarantine(files, effect)
		phase := decision.Phase
		if err != nil {
			phase = EffectConflict
		}
		if phase != EffectNotApplied && phase != EffectConflict {
			phase = EffectUnknown
		}
		next := "manual-review-no-replay"
		if phase == EffectNotApplied {
			next = "fresh-removal-approval-required"
		}
		review.items = append(review.items, UninstallOutcomeItem{Kind: effect.Kind, Path: effect.Path, State: phase, NextAction: next})
	}
	record, stamp, recordErr := readSSLTrustRemoval(state)
	if recordErr != nil && !errors.Is(recordErr, ErrStateMissing) {
		return UninstallOutcomeReview{}, recordErr
	}
	if recordErr == nil && record.Phase != EffectCommitted {
		review.record, review.stamp = &record, stamp
		phase := EffectUnknown
		if record.Phase == EffectConflict {
			phase = EffectConflict
		}
		if !unresolvedUninstallJournal(journal.Journal) {
			if ssl == nil {
				ssl, _ = newLocalSSLTrustOwnershipObserver(state, before, record.Consent.Target)
			}
			if ssl != nil {
				state.mu.Lock()
				check := func() error {
					pair, _, err := readInitialPublication(state.directory, state.platform)
					bound, actual, boundErr := boundSSLTrustRemovalLocked(state, pair)
					if err != nil || pair.Phase != EffectCommitted || pair.Runtime != before.Runtime || !reflect.DeepEqual(pair.Installation, before.Installation) ||
						boundErr != nil || actual != stamp || !reflect.DeepEqual(bound, record) || quarantineOwnershipJournalUnchangedLocked(state, journal) != nil {
						return ErrResourceReceipt
					}
					return nil
				}
				var observed MacTrustObservation
				var observeErr error
				if local, ok := ssl.(*LocalMacSSLTrustNative); ok {
					observed, observeErr = local.observeSSLRemovalPublication(ctx, state, before, record.Consent.Target, check)
				} else if check() == nil {
					observed, observeErr = ssl.Observe(ctx, record.Consent.Target)
				} else {
					observeErr = ErrResourceReceipt
				}
				proof, proofErr := uninstallSSLRecordProof(record.Consent.Target, observed)
				if observeErr == nil && proofErr == nil && check() == nil {
					review.sslProof = &proof
					if record.Phase == EffectConflict {
						phase = EffectConflict
					} else if proof == record.Before {
						phase = EffectNotApplied
					} else if !removedSSLProof(record.Before, proof) {
						phase = EffectConflict
					}
				}
				state.mu.Unlock()
			}
		}
		next := "manual-review-no-replay"
		if phase == EffectNotApplied {
			next = "fresh-removal-approval-required"
		}
		review.items = append(review.items, UninstallOutcomeItem{Kind: ResourceTrust, Path: record.Resource.Stamp.Path, State: phase, NextAction: next})
	}
	current, err := state.Load()
	head, headErr := store.Load()
	if err != nil || headErr != nil || ctx.Err() != nil || !reflect.DeepEqual(current, before) || !reflect.DeepEqual(head, journal) {
		return UninstallOutcomeReview{}, ErrResourceReceipt
	}
	return review, nil
}

type UninstallOutcomePreview struct {
	Version        int                    `json:"version"`
	Scope          string                 `json:"scope"`
	PlanID         string                 `json:"plan_id"`
	InstallationID string                 `json:"installation_id"`
	CreatedAt      time.Time              `json:"created_at"`
	ExpiresAt      time.Time              `json:"expires_at"`
	Items          []UninstallOutcomeItem `json:"items"`
}
type UninstallOutcomeSession struct{ native *uninstallOutcomeState }
type uninstallOutcomeState struct {
	mu         sync.Mutex
	state      *PrivateState
	ssl        UninstallSSLTrustObserver
	service    UninstallServiceObserver
	review     UninstallOutcomeReview
	bootstrap  closedBootstrapProof
	agent      LaunchAgent
	preview    UninstallOutcomePreview
	digest     string
	consumed   bool
	observedAt time.Time
}

func (UninstallOutcomeSession) String() string           { return "uninstall reconciliation session [INTERNAL]" }
func (session UninstallOutcomeSession) GoString() string { return session.String() }
func (session UninstallOutcomeSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(session.String())
}

func BeginUninstallOutcomeReconciliation(ctx context.Context, state *PrivateState, ssl UninstallSSLTrustObserver, service UninstallServiceObserver,
	clock func() time.Time, random io.Reader) (*UninstallOutcomeSession, UninstallOutcomePreview, string, error) {
	var preview UninstallOutcomePreview
	if ctx == nil || ctx.Err() != nil || state == nil || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	if !timestamp(created) {
		return nil, preview, "", ErrSetupApproval
	}
	review, err := ObserveUninstallOutcomes(ctx, state, ssl)
	if err != nil || created.Before(review.before.Installation.UpdatedAt) || created.Before(review.journal.Journal.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	bootstrap, err := readClosedBootstrapProof(state.platform, review.before.Runtime)
	if err != nil || created.Before(bootstrap.ledger.Document.UpdatedAt) {
		return nil, preview, "", ErrResourceReceipt
	}
	agent, err := ManagedLaunchAgent(review.before.Runtime, state.platform)
	if err != nil {
		return nil, preview, "", err
	}
	if service == nil {
		service, err = NewLocalLaunchd(review.before.Runtime, state.platform)
		if err != nil {
			return nil, preview, "", err
		}
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = UninstallOutcomePreview{Version: ModelVersion, Scope: "native-outcome-classification-only", PlanID: id,
		InstallationID: review.before.Runtime.InstallationID, CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute), Items: review.Items()}
	native := &uninstallOutcomeState{state: state, ssl: ssl, service: service, review: review, bootstrap: bootstrap, agent: agent, preview: preview, observedAt: created}
	if checkUninstallOutcomeSession(ctx, native, clock) != nil {
		return nil, UninstallOutcomePreview{}, "", ErrResourceReceipt
	}
	raw, _ := json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &UninstallOutcomeSession{native: native}, preview, native.digest, nil
}

func checkUninstallOutcomeSession(ctx context.Context, native *uninstallOutcomeState, clock func() time.Time) error {
	now := clock()
	if ctx.Err() != nil || !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.observedAt = now
	fresh, err := ObserveUninstallOutcomes(ctx, native.state, native.ssl)
	closed, closedErr := readClosedBootstrapProof(native.state.platform, native.review.before.Runtime)
	job, jobErr := native.service.Inspect(ctx, native.agent)
	// Inspection is an external boundary. Do not adopt changes made while the
	// owned job was being observed as authority for a classification write.
	final, finalErr := ObserveUninstallOutcomes(ctx, native.state, native.ssl)
	finalClosed, finalClosedErr := readClosedBootstrapProof(native.state.platform, native.review.before.Runtime)
	after := clock()
	if err != nil || closedErr != nil || jobErr != nil || finalErr != nil || finalClosedErr != nil || !job.valid() || job.Loaded || !reflect.DeepEqual(fresh, native.review) || !reflect.DeepEqual(closed, native.bootstrap) ||
		!reflect.DeepEqual(final, native.review) || !reflect.DeepEqual(finalClosed, native.bootstrap) ||
		ctx.Err() != nil || !timestamp(after) || after.Before(now) || !after.Before(native.preview.ExpiresAt) {
		return ErrResourceReceipt
	}
	native.observedAt = after
	return nil
}

// Only classification receipts change. Even a proven retained inode cannot
// authorise another rename, deletion, native SSL call or forgotten ownership.
func ReconcileApprovedUninstallOutcomes(ctx context.Context, state *PrivateState, session *UninstallOutcomeSession, choice SetupApplyChoice,
	clock func() time.Time) ([]UninstallOutcomeItem, error) {
	if session == nil || session.native == nil {
		return nil, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed {
		return nil, ErrSetupApproval
	}
	native.consumed = true
	if ctx == nil || state == nil || native.state != state || clock == nil || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return nil, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		return native.review.Items(), nil
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, err
	}
	for index := range native.review.journal.Journal.Quarantines {
		old := native.review.journal.Journal.Quarantines[index]
		if old.Phase != EffectIntent && old.Phase != EffectUnknown {
			continue
		}
		if checkUninstallOutcomeSession(ctx, native, clock) != nil {
			return native.review.Items(), ErrResourceReceipt
		}
		files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{{Path: old.Path}: true}}
		decision, err := observeOwnedFileQuarantine(files, old)
		phase := decision.Phase
		if err != nil {
			phase = EffectConflict
		}
		if phase != EffectNotApplied && phase != EffectConflict {
			phase = EffectUnknown
		}
		if old.Phase == phase {
			continue
		}
		next := native.review.journal.Journal
		next.Quarantines = append([]OwnedFileQuarantineEffect(nil), next.Quarantines...)
		next.Generation, next.Sequence, next.UpdatedAt = native.review.before.Runtime.Generation, next.Sequence+1, clock()
		if ctx.Err() != nil || !timestamp(next.UpdatedAt) || next.UpdatedAt.Before(native.observedAt) || !next.UpdatedAt.Before(native.preview.ExpiresAt) {
			return native.review.Items(), ErrSetupApproval
		}
		native.observedAt = next.UpdatedAt
		next.Quarantines[index].Phase, next.Quarantines[index].UpdatedAt = phase, next.UpdatedAt
		updated, err := store.Publish(&native.review.journal, next)
		if err != nil {
			return native.review.Items(), err
		}
		fresh, err := ObserveUninstallOutcomes(ctx, state, native.ssl)
		if err != nil || !reflect.DeepEqual(fresh.before, native.review.before) || !reflect.DeepEqual(fresh.journal, updated) ||
			!reflect.DeepEqual(fresh.record, native.review.record) || fresh.stamp != native.review.stamp {
			return native.review.Items(), ErrResourceReceipt
		}
		native.review = fresh
		// One receipt per approval; a resolved quarantine may expose new SSL
		// observations, which never receive authority from the old preview.
		return fresh.Items(), checkUninstallOutcomeSession(ctx, native, clock)
	}
	if native.review.record != nil && (native.review.record.Phase == EffectIntent || native.review.record.Phase == EffectUnknown) {
		if checkUninstallOutcomeSession(ctx, native, clock) != nil {
			return native.review.Items(), ErrResourceReceipt
		}
		next := *native.review.record
		next.Phase = EffectUnknown
		for _, item := range native.review.items {
			if item.Kind == ResourceTrust {
				next.Phase = item.State
			}
		}
		next.UpdatedAt = clock()
		if ctx.Err() != nil || !timestamp(next.UpdatedAt) || next.UpdatedAt.Before(native.observedAt) || !next.UpdatedAt.Before(native.preview.ExpiresAt) {
			return native.review.Items(), ErrSetupApproval
		}
		if next.Phase != native.review.record.Phase {
			stamp, err := publishSSLTrustRemoval(state, native.review.record, &native.review.stamp, next)
			if err != nil {
				return native.review.Items(), err
			}
			native.review.record, native.review.stamp = &next, stamp
			for index := range native.review.items {
				if native.review.items[index].Kind == ResourceTrust {
					native.review.items[index].State = next.Phase
				}
			}
		}
	}
	return native.review.Items(), checkUninstallOutcomeSession(ctx, native, clock)
}
