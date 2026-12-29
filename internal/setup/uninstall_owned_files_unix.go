//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"io"
	"path"
	"reflect"
	"slices"
	"sync"
	"time"
)

type UninstallOwnedFilesSession struct{ native *uninstallOwnedFilesState }
type uninstallOwnedFilesState struct {
	mu         sync.Mutex
	state      *PrivateState
	observer   UninstallServiceObserver
	review     uninstallOwnedFilesReview
	preview    UninstallOwnedFilesPreview
	digest     string
	consumed   bool
	checkpoint func(string) error // Fixture-only; never populated by IPC.
}

type closedBootstrapProof struct {
	ledger           EnrollmentSnapshot
	publicationStamp FileStamp
}

type uninstallOwnedFilesReview struct {
	snapshot  Snapshot
	journal   FileEffectJournalSnapshot
	bootstrap closedBootstrapProof
	agent     LaunchAgent
	items     []UninstallOwnedFileItem
	files     map[ResourceKind]ClientFileSnapshot
}

func (UninstallOwnedFilesSession) String() string { return "uninstall owned files session [INTERNAL]" }
func (UninstallOwnedFilesSession) GoString() string {
	return "uninstall owned files session [INTERNAL]"
}
func (UninstallOwnedFilesSession) MarshalJSON() ([]byte, error) {
	return []byte(`"uninstall owned files session [INTERNAL]"`), nil
}

// Called only after the enclosing owner workflow closes bootstrap and stops
// its job. A preview is metadata/correlation, never authority to supply paths.
// The caller holds the installation lock throughout this one-shot phase.
func BeginUninstallOwnedFiles(ctx context.Context, state *PrivateState, observer UninstallServiceObserver,
	clock func() time.Time, random io.Reader) (*UninstallOwnedFilesSession, UninstallOwnedFilesPreview, string, error) {
	var preview UninstallOwnedFilesPreview
	if ctx == nil || ctx.Err() != nil || state == nil || observer == nil || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	if !timestamp(created) {
		return nil, preview, "", ErrSetupApproval
	}
	review, err := observeUninstallOwnedFiles(ctx, state, observer)
	if err != nil {
		return nil, preview, "", err
	}
	if created.Before(review.snapshot.Installation.UpdatedAt) || created.Before(review.journal.Journal.UpdatedAt) || created.Before(review.bootstrap.ledger.Document.UpdatedAt) {
		return nil, preview, "", ErrSetupApproval
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = UninstallOwnedFilesPreview{Version: ModelVersion, Scope: "owned-files-quarantine-only", PlanID: id,
		InstallationID: review.snapshot.Runtime.InstallationID, Generation: review.snapshot.Runtime.Generation,
		CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute), Items: review.items}
	fresh, err := observeUninstallOwnedFiles(ctx, state, observer)
	now := clock()
	if err != nil || !reflect.DeepEqual(fresh, review) || ctx.Err() != nil || !timestamp(now) || now.Before(created) || !now.Before(preview.ExpiresAt) {
		return nil, UninstallOwnedFilesPreview{}, "", ErrSetupApproval
	}
	raw, _ := json.Marshal(preview)
	native := &uninstallOwnedFilesState{state: state, observer: observer, review: review, preview: preview, digest: contentDigest(raw)}
	preview.Items = slices.Clone(preview.Items)
	return &UninstallOwnedFilesSession{native: native}, preview, native.digest, nil
}

// Every attempt consumes native approval. A copied session shares that state;
// a JSON round-trip cannot construct it. The original deadline covers entropy,
// all native checkpoints and ownership publication, without refreshing consent.
func ApplyApprovedUninstallOwnedFiles(ctx context.Context, state *PrivateState, session *UninstallOwnedFilesSession,
	choice SetupApplyChoice, clock func() time.Time, random io.Reader) (UninstallOwnedFilesResult, error) {
	result := UninstallOwnedFilesResult{Quarantined: []UninstallOwnedFileItem{}, Retained: []UninstallOwnedFileItem{}}
	if session == nil || session.native == nil {
		return result, ErrSetupApproval
	}
	native := session.native
	native.mu.Lock()
	defer native.mu.Unlock()
	if native.consumed {
		return result, ErrSetupApproval
	}
	native.consumed = true
	if ctx == nil || ctx.Err() != nil || clock == nil || state == nil || native.state != state || choice.Validate() != nil ||
		choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	last := native.preview.CreatedAt
	consent := func() error {
		now := clock()
		if ctx.Err() != nil || !timestamp(now) || now.Before(last) || !now.Before(native.preview.ExpiresAt) {
			return ErrSetupApproval
		}
		last = now
		return nil
	}
	if consent() != nil {
		return result, ErrSetupApproval
	}
	fresh, err := observeUninstallOwnedFiles(ctx, state, native.observer)
	if err != nil || !reflect.DeepEqual(fresh.snapshot, native.review.snapshot) || !reflect.DeepEqual(fresh.journal, native.review.journal) ||
		!reflect.DeepEqual(fresh.bootstrap, native.review.bootstrap) || fresh.agent != native.review.agent {
		return result, ErrResourceReceipt
	}
	candidates := []UninstallOwnedFileItem{}
	for _, item := range native.review.items {
		before, approved := native.review.files[item.Kind]
		actual, available := fresh.files[item.Kind]
		if !approved || !available || !sameClientFile(before, actual) {
			if approved {
				item.State = "review-required"
			}
			result.Retained = append(result.Retained, item)
			continue
		}
		candidates = append(candidates, item)
	}
	guard := func() error {
		if consent() != nil {
			return ErrSetupApproval
		}
		// This also runs under state.mu during private-pair publication. Read
		// only the original committed ledger, never state.Load or an outer lock.
		actual, err := readClosedBootstrapProof(state.platform, native.review.snapshot.Runtime)
		if err != nil || !reflect.DeepEqual(actual, native.review.bootstrap) {
			return ErrEnrollmentOutcome
		}
		service, err := native.observer.Inspect(ctx, native.review.agent)
		if err != nil || !service.valid() || service.Loaded {
			return ErrServiceOutcome
		}
		return consent()
	}
	if guard() != nil {
		return result, ErrSetupApproval
	}
	if fresh.journal.Journal.effectCount()+len(candidates) > MaxFileEffects {
		return result, ErrResourceReceipt
	}
	if len(candidates) != 0 {
		pair, _, _, err := state.InitialPublicationStatus()
		if err != nil || pair.Phase != EffectCommitted || pair.Runtime != fresh.snapshot.Runtime ||
			!reflect.DeepEqual(pair.Installation, fresh.snapshot.Installation) || len(pair.History)+len(candidates) > MaxPrivatePairHistory {
			return result, ErrStateConflict
		}
	}
	// Allocate and check ALL IDs before the first native effect. No late
	// entropy, collision or known journal/pair-capacity failure strands a file.
	ids := make([]string, len(candidates))
	seen := uninstallJournalIDs(fresh.journal.Journal)
	for index := range ids {
		ids[index], err = newClientAdditionEffectID(random)
		if err != nil || seen[ids[index]] {
			return result, ErrResourceReceipt
		}
		seen[ids[index]] = true
		if err := guard(); err != nil {
			return result, err
		}
	}
	expected := fresh.snapshot
	for index, item := range candidates {
		if err := guard(); err != nil {
			return result, err
		}
		current, err := state.Load()
		if err != nil || !reflect.DeepEqual(current, expected) {
			return result, ErrStateConflict
		}
		files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{{Path: item.Path}: true}}
		actual, err := files.Read(ClientTarget{Path: item.Path})
		if err != nil || !sameClientFile(actual, native.review.files[item.Kind]) {
			item.State = "review-required"
			result.Retained = append(result.Retained, item)
			continue
		}
		hook := func(point string) error {
			if native.checkpoint != nil {
				return native.checkpoint(string(item.Kind) + ":" + point)
			}
			return nil
		}
		result.Pending = true // A lost publication reply must stay uncertain.
		moved, err := quarantineOwnedFileWithHooks(ctx, state, item.Kind, ids[index], clock, guard, nil, hook)
		result.OwnershipPending = moved.effect.Phase == EffectCommitted
		if moved.committed {
			quarantined := item
			quarantined.State = "quarantined"
			result.Quarantined = append(result.Quarantined, quarantined)
			result.Pending = false
		}
		if err != nil {
			return result, err
		}
		ownership, err := finishOwnedFileQuarantineOwnership(ctx, state, ids[index], clock, guard, hook)
		if ownership.committed {
			result.OwnershipPending = false
		}
		if err != nil {
			return result, err
		}
		expected, err = state.Load()
		if err != nil {
			return result, err
		}
	}
	return result, guard()
}

func observeUninstallOwnedFiles(ctx context.Context, state *PrivateState, observer UninstallServiceObserver) (uninstallOwnedFilesReview, error) {
	var review uninstallOwnedFilesReview
	if ctx == nil || ctx.Err() != nil || state == nil || observer == nil {
		return review, ErrSetupApproval
	}
	snapshot, err := state.Load()
	if err != nil {
		return review, err
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return review, err
	}
	journal, err := store.Load()
	if err != nil || unresolvedUninstallJournal(journal.Journal) {
		return review, ErrResourceReceipt
	}
	bootstrap, err := readClosedBootstrapProof(state.platform, snapshot.Runtime)
	if err != nil {
		return review, err
	}
	agent, err := ManagedLaunchAgent(snapshot.Runtime, state.platform)
	if err != nil {
		return review, err
	}
	service, err := observer.Inspect(ctx, agent)
	if err != nil || !service.valid() || service.Loaded {
		return review, ErrServiceOutcome
	}
	review = uninstallOwnedFilesReview{snapshot: snapshot, journal: journal, bootstrap: bootstrap, agent: agent,
		items: []UninstallOwnedFileItem{}, files: map[ResourceKind]ClientFileSnapshot{}}
	for _, resource := range snapshot.Installation.Resources {
		if resource.Kind != ResourceService && resource.Kind != ResourceManifest {
			continue
		}
		item := UninstallOwnedFileItem{Kind: resource.Kind, Path: resource.Stamp.Path, State: "review-required"}
		source, err := managedQuarantineSource(snapshot.Runtime, state.platform, resource.Kind)
		if err == nil && source == resource.Stamp.Path {
			target := ClientTarget{Path: source}
			files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{target: true}}
			file, readErr := files.Read(target)
			proof, proofErr := nativeFileProof(file)
			probe := OwnedFileQuarantineEffect{Kind: resource.Kind, Path: source, Before: proof, Generation: snapshot.Runtime.Generation, CreatedAt: journal.Journal.UpdatedAt}
			if readErr == nil && proofErr == nil && !file.Exists {
				item.State = "missing"
			} else if readErr == nil && proofErr == nil && proof.Exists && proof.Mode == 0o600 &&
				proof.Identity == resource.Stamp.Identity && proof.SHA256 == resource.Stamp.SHA256 && ownedFileQuarantineInstallReceipt(journal.Journal, probe) {
				item.State = "owned-file"
				review.files[resource.Kind] = file
			}
		}
		review.items = append(review.items, item)
	}
	current, err := state.Load()
	head, journalErr := store.Load()
	closed, bootstrapErr := readClosedBootstrapProof(state.platform, snapshot.Runtime)
	service, serviceErr := observer.Inspect(ctx, agent)
	if ctx.Err() != nil || err != nil || journalErr != nil || bootstrapErr != nil || serviceErr != nil || !service.valid() || service.Loaded ||
		!reflect.DeepEqual(current, snapshot) || !reflect.DeepEqual(head, journal) || !reflect.DeepEqual(closed, bootstrap) {
		return uninstallOwnedFilesReview{}, ErrResourceReceipt
	}
	return review, nil
}

// Independent held-installation-lock read. It is safe inside a state.mu-held
// publication callback, and cannot create or repair a ledger. Both publication
// and authority inode/content proofs must remain the exact committed closure.
func readClosedBootstrapProof(platform Platform, runtime RuntimeConfig) (result closedBootstrapProof, resultErr error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(runtime.StateDir, "auth/bootstrap"), platform.UserID, false)
	if err != nil {
		return result, ErrEnrollmentOutcome
	}
	defer func() {
		if directory.Close() != nil {
			result, resultErr = closedBootstrapProof{}, ErrEnrollmentOutcome
		}
	}()
	native, ok := directory.(CheckpointStateDirectory)
	if !ok || directory.Lock(false) != nil {
		return result, ErrEnrollmentOutcome
	}
	names, err := directory.Names()
	if err != nil {
		return result, ErrEnrollmentOutcome
	}
	for _, name := range names {
		if name != lockFile && name != enrollmentFile && name != enrollmentPublicationFile && !statePreparedName(name) {
			return result, ErrEnrollmentOutcome
		}
	}
	ledger, _, stamp, err := readCommittedEnrollment(native, runtime)
	if err != nil || ledger.Document.ClosedAt == nil {
		return result, ErrEnrollmentOutcome
	}
	return closedBootstrapProof{ledger: ledger, publicationStamp: stamp}, nil
}
