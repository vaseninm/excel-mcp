//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path"
	"reflect"
	"sync"
	"time"
)

type UninstallOwnedFileRecoveryPreview struct {
	Version        int                    `json:"version"`
	Scope          string                 `json:"scope"`
	PlanID         string                 `json:"plan_id"`
	InstallationID string                 `json:"installation_id"`
	Generation     uint64                 `json:"generation"`
	CreatedAt      time.Time              `json:"created_at"`
	ExpiresAt      time.Time              `json:"expires_at"`
	Item           UninstallOwnedFileItem `json:"item"`
}

type UninstallOwnedFileRecoveryResult struct {
	Confirmed             bool `json:"ownership_confirmed"`
	PublicationDispatched bool `json:"publication_dispatched"`
	OwnershipPending      bool `json:"ownership_pending"`
	Cancelled             bool `json:"cancelled"`
}

type UninstallOwnedFileRecoverySession struct {
	native *uninstallOwnedFileRecoveryState
}
type uninstallOwnedFileRecoveryState struct {
	mu               sync.Mutex
	state            *PrivateState
	observer         UninstallServiceObserver
	review           ownedFileRecoveryReview
	preview          UninstallOwnedFileRecoveryPreview
	digest           string
	consumed         bool
	observedAt       time.Time
	publicationTime  time.Time
	lastPair         InitialPublication
	lastPairStamp    FileStamp
	publicationProof FileProof
	startOwnership   bool // Only a separately minted committed-quarantine session.
	initialPair      *InitialPublication
	checkpoint       func(string) error // Fixture-only; never an IPC action.
}

type ownedFileRecoveryReview struct {
	pair             InitialPublication
	stamp            FileStamp
	publicationProof FileProof
	journal          FileEffectJournalSnapshot
	effect           OwnedFileQuarantineEffect
	bootstrap        closedBootstrapProof
	agent            LaunchAgent
}

func (UninstallOwnedFileRecoverySession) String() string {
	return "owned file metadata recovery session [INTERNAL]"
}
func (UninstallOwnedFileRecoverySession) GoString() string {
	return "owned file metadata recovery session [INTERNAL]"
}
func (UninstallOwnedFileRecoverySession) MarshalJSON() ([]byte, error) {
	return []byte(`"owned file metadata recovery session [INTERNAL]"`), nil
}

// Uses an already-held installation/recovery lock. Only a recorded exact
// metadata pair is eligible: this cannot initiate an unrecorded ownership
// update, classify an unknown native move, or invoke a file/trust/service writer.
// A nil observer constructs the fixed native read-only own-job capability; no
// runtime path, effect ID, receipt or observer is accepted from public JSON.
func BeginUninstallOwnedFileRecovery(ctx context.Context, state *PrivateState, observer UninstallServiceObserver,
	clock func() time.Time, random io.Reader) (*UninstallOwnedFileRecoverySession, UninstallOwnedFileRecoveryPreview, string, error) {
	var preview UninstallOwnedFileRecoveryPreview
	if ctx == nil || ctx.Err() != nil || state == nil || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	if !timestamp(created) {
		return nil, preview, "", ErrSetupApproval
	}
	state.mu.Lock()
	review, err := readOwnedFileRecoveryLocked(state)
	state.mu.Unlock()
	if err != nil {
		return nil, preview, "", err
	}
	if created.Before(review.pair.UpdatedAt) || created.Before(review.journal.Journal.UpdatedAt) || created.Before(review.bootstrap.ledger.Document.UpdatedAt) {
		return nil, preview, "", ErrSetupApproval
	}
	if observer == nil {
		observer, err = NewLocalLaunchd(review.pair.Runtime, state.platform)
		if err != nil {
			return nil, preview, "", err
		}
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = UninstallOwnedFileRecoveryPreview{Version: ModelVersion, Scope: "recorded-owned-file-metadata-only", PlanID: id,
		InstallationID: review.pair.Runtime.InstallationID, Generation: review.pair.Runtime.Generation,
		CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute),
		Item: UninstallOwnedFileItem{Kind: review.effect.Kind, Path: review.effect.Path, State: "committed-quarantine"}}
	native := &uninstallOwnedFileRecoveryState{state: state, observer: observer, review: review, preview: preview,
		observedAt: created, lastPair: review.pair, lastPairStamp: review.stamp, publicationProof: review.publicationProof}
	state.mu.Lock()
	defer state.mu.Unlock()
	for count := 0; count < 2; count++ {
		if ownedFileRecoveryConsent(ctx, native, clock) != nil || checkOwnedFileRecoveryLocked(ctx, native, "") != nil || ownedFileRecoveryConsent(ctx, native, clock) != nil {
			return nil, UninstallOwnedFileRecoveryPreview{}, "", ErrResourceReceipt
		}
	}
	raw, _ := json.Marshal(preview)
	native.digest = contentDigest(raw)
	return &UninstallOwnedFileRecoverySession{native: native}, preview, native.digest, nil
}

// Fresh approval covers only completion/confirmation of this recorded pair.
// Every attempt consumes the session, including cancellation and failure. A
// lost acknowledgement requires a new preview, never another use of this one.
func RecoverApprovedUninstallOwnedFile(ctx context.Context, state *PrivateState, session *UninstallOwnedFileRecoverySession,
	choice SetupApplyChoice, clock func() time.Time) (UninstallOwnedFileRecoveryResult, error) {
	return recoverApprovedUninstallOwnedFile(ctx, state, session, choice, clock, false)
}

func recoverApprovedUninstallOwnedFile(ctx context.Context, state *PrivateState, session *UninstallOwnedFileRecoverySession,
	choice SetupApplyChoice, clock func() time.Time, startOwnership bool) (UninstallOwnedFileRecoveryResult, error) {
	var result UninstallOwnedFileRecoveryResult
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
	if ctx == nil || ctx.Err() != nil || state == nil || native.state != state || native.startOwnership != startOwnership || clock == nil || choice.Validate() != nil ||
		choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return result, ErrSetupApproval
	}
	result.OwnershipPending = true
	if choice.Action == "cancel" || !choice.ApproveEffects {
		result.Cancelled = true
		return result, nil
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	guard := func(point string) error {
		if native.checkpoint != nil && native.checkpoint(point) != nil {
			return ErrStateDurability
		}
		if ownedFileRecoveryConsent(ctx, native, clock) != nil || checkOwnedFileRecoveryLocked(ctx, native, point) != nil || ownedFileRecoveryConsent(ctx, native, clock) != nil {
			return ErrResourceReceipt
		}
		return nil
	}
	if err := guard("recovery:before-publication"); err != nil {
		return result, err
	}
	if startOwnership || native.review.pair.Phase != EffectCommitted {
		directory, ok := state.directory.(CheckpointStateDirectory)
		if !ok {
			return result, ErrUnsupportedPlatform
		}
		native.publicationTime = native.observedAt
		original := state.directory
		state.directory = &ownedFileRecoveryDirectory{CheckpointStateDirectory: directory, native: native, guard: guard}
		defer func() { state.directory = original }()
		result.PublicationDispatched = true
		if startOwnership {
			before, err := state.load()
			if err != nil {
				return result, err
			}
			runtime, installation, err := quarantinedFileOwnershipCandidate(before, native.review.effect, native.publicationTime)
			if err != nil {
				return result, err
			}
			previous := native.review.pair
			prior := PrivatePairBefore{Runtime: before.Runtime, Installation: before.Installation,
				RuntimeProof: previous.PreparedRuntime.Proof, InstallationProof: previous.PreparedInstallation.Proof}
			history := append(append([]PrivatePairCommit(nil), previous.History...), PrivatePairCommit{Generation: before.Runtime.Generation,
				Runtime: prior.RuntimeProof, Installation: prior.InstallationProof, CommittedAt: previous.UpdatedAt})
			native.initialPair = &InitialPublication{Version: ModelVersion, Runtime: runtime, Installation: installation,
				Before: &prior, History: history, Phase: EffectIntent, CreatedAt: native.publicationTime, UpdatedAt: native.publicationTime}
			if _, err := state.publishJournalledWithCheckpoint(before, runtime, installation, native.publicationTime, guard); err != nil {
				return result, err
			}
		} else {
			if _, err := state.finishInitialPublicationWithCheckpoint(state.directory.(CheckpointStateDirectory), native.publicationTime, guard); err != nil {
				return result, err
			}
		}
	}
	// Already committed/lost final response is confirmed read-only. Do not
	// replay publication, advance generation or clean up more private files.
	if err := guard("recovery:confirmed"); err != nil {
		return result, err
	}
	result.Confirmed, result.OwnershipPending = true, false
	return result, nil
}

func ownedFileRecoveryConsent(ctx context.Context, native *uninstallOwnedFileRecoveryState, clock func() time.Time) error {
	now := clock()
	if ctx.Err() != nil || !timestamp(now) || now.Before(native.observedAt) || !now.Before(native.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	native.observedAt = now
	return nil
}

// Independent strict journal read works during this narrowly proved pending
// pair without enabling the ordinary state/auth/runtime consumers. Its hashes
// come only from the protected committed before-history, never caller models.
func readOwnedFileRecoveryJournalLocked(state *PrivateState, pair InitialPublication) (result FileEffectJournalSnapshot, resultErr error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(pair.Runtime.StateDir, "setup"), state.platform.UserID, false)
	if err != nil {
		return result, ErrResourceReceipt
	}
	defer func() {
		if directory.Close() != nil {
			result, resultErr = FileEffectJournalSnapshot{}, ErrResourceReceipt
		}
	}()
	if lockEffectJournal(directory, false) != nil || pair.Before == nil {
		return result, ErrResourceReceipt
	}
	file, err := directory.Read(journalFile)
	if err != nil {
		return result, ErrResourceReceipt
	}
	journal, err := ReadFileEffectJournal(bytes.NewReader(file.Data))
	runtime, platform := pair.Before.Runtime, state.platform
	history := make(map[uint64]string, len(pair.History))
	for _, old := range pair.History {
		history[old.Generation] = old.Runtime.SHA256
	}
	if err != nil || unresolvedUninstallJournal(journal) || journal.InstallationID != runtime.InstallationID || journal.Generation > runtime.Generation ||
		!serviceEffectsBound(journal, runtime, platform, history) || !trustEffectsBoundForState(state, journal, runtime, history) ||
		!manifestEffectsBound(journal, runtime, platform) || !clientDirectoryEffectsBound(journal, runtime, history) ||
		!manifestDirectoryEffectsBound(journal, runtime, platform, history) || !ownedFileQuarantinesBound(journal, runtime, platform, history) {
		return result, ErrResourceReceipt
	}
	return FileEffectJournalSnapshot{Journal: journal, Stamp: file.Stamp}, nil
}

func readOwnedFileRecoveryLocked(state *PrivateState) (ownedFileRecoveryReview, error) {
	var review ownedFileRecoveryReview
	if state.directory == nil {
		return review, ErrStateClosed
	}
	pair, stamp, err := readInitialPublication(state.directory, state.platform)
	if err != nil || pair.Before == nil {
		return review, ErrResourceReceipt
	}
	directory, ok := state.directory.(CheckpointStateDirectory)
	if !ok {
		return review, ErrUnsupportedPlatform
	}
	publicationProof, err := directory.ReadProof(initialPublicationFile)
	if err != nil || publicationProof.Identity != stamp.Identity || publicationProof.SHA256 != stamp.SHA256 {
		return review, ErrResourceReceipt
	}
	journal, err := readOwnedFileRecoveryJournalLocked(state, pair)
	if err != nil {
		return review, err
	}
	before := Snapshot{Runtime: pair.Before.Runtime, Installation: pair.Before.Installation}
	matches := 0
	for index, effect := range journal.Journal.Quarantines {
		runtime, installation, err := quarantinedFileOwnershipCandidate(before, effect, pair.CreatedAt)
		if err != nil || runtime != pair.Runtime || !reflect.DeepEqual(installation, pair.Installation) {
			continue
		}
		for _, later := range journal.Journal.Quarantines[index+1:] {
			if later.Path == effect.Path {
				return review, ErrResourceReceipt
			}
		}
		matches++
		review.effect = effect
	}
	if matches != 1 {
		return review, ErrResourceReceipt
	}
	bootstrap, err := readClosedBootstrapProof(state.platform, pair.Before.Runtime)
	if err != nil {
		return review, err
	}
	agent, err := ManagedLaunchAgent(pair.Before.Runtime, state.platform)
	if err != nil {
		return review, err
	}
	review.pair, review.stamp, review.journal, review.bootstrap, review.agent = pair, stamp, journal, bootstrap, agent
	review.publicationProof = publicationProof
	if checkOwnedFileRecoveryFilesLocked(state, pair, review.effect) != nil {
		return ownedFileRecoveryReview{}, ErrResourceReceipt
	}
	return review, nil
}

func checkOwnedFileRecoveryFilesLocked(state *PrivateState, pair InitialPublication, effect OwnedFileQuarantineEffect) error {
	directory, ok := state.directory.(CheckpointStateDirectory)
	if !ok {
		return ErrUnsupportedPlatform
	}
	for _, item := range []struct {
		name string
		file *StatePreparedFile
	}{{runtimeFile, pair.PreparedRuntime}, {installationFile, pair.PreparedInstallation}} {
		decision, err := privatePairFileDecision(directory, item.name, item.file, pair.beforeProof(item.name))
		if err != nil || pair.Phase == EffectCommitted && decision.Phase != EffectCommitted {
			return ErrResourceReceipt
		}
	}
	files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{{Path: effect.Path}: true}}
	decision, err := observeOwnedFileQuarantine(files, effect)
	if err != nil || decision.Phase != EffectCommitted || decision.RetrySafe {
		return ErrResourceReceipt
	}
	return nil
}

// Accept only the precise record advances made by the fixed private publisher
// at its known checkpoints. Identical bytes at a substituted record inode, an
// unannounced update, history changes or rollback of prepared proofs fail shut.
func advanceOwnedFileRecoveryPair(native *uninstallOwnedFileRecoveryState, pair InitialPublication, stamp FileStamp, point string) error {
	last := native.lastPair
	if reflect.DeepEqual(pair, last) {
		if stamp != native.lastPairStamp {
			return ErrResourceReceipt
		}
		return nil
	}
	if native.startOwnership && native.initialPair != nil && last.Phase == EffectCommitted && point == "pair:intent" &&
		stamp != native.lastPairStamp && reflect.DeepEqual(pair, *native.initialPair) {
		native.lastPair, native.lastPairStamp = pair, stamp
		return nil
	}
	if native.publicationTime.IsZero() || pair.UpdatedAt != native.publicationTime || pair.UpdatedAt.Before(last.UpdatedAt) || last.Phase != EffectIntent || stamp == native.lastPairStamp {
		return ErrResourceReceipt
	}
	next := last
	next.UpdatedAt = pair.UpdatedAt
	switch point {
	case "pair:runtime.json:prepared":
		if pair.PreparedRuntime == nil || reflect.DeepEqual(last.PreparedRuntime, pair.PreparedRuntime) {
			return ErrResourceReceipt
		}
		next.PreparedRuntime = pair.PreparedRuntime
	case "pair:installation.json:prepared":
		if pair.PreparedInstallation == nil || reflect.DeepEqual(last.PreparedInstallation, pair.PreparedInstallation) {
			return ErrResourceReceipt
		}
		next.PreparedInstallation = pair.PreparedInstallation
	case "pair:commit:after":
		next.Phase = EffectCommitted
	default:
		return ErrResourceReceipt
	}
	if !reflect.DeepEqual(next, pair) {
		return ErrResourceReceipt
	}
	native.lastPair, native.lastPairStamp = pair, stamp
	return nil
}

// Called with state.mu and the installation lock held, never calls state.Load,
// reacquires that lock or enables a new native effect. Observations are checked
// on both sides of the read-only native service query.
func checkOwnedFileRecoveryLocked(ctx context.Context, native *uninstallOwnedFileRecoveryState, point string) error {
	check := func() error {
		state := native.state
		if ctx.Err() != nil || state.directory == nil {
			return ErrResourceReceipt
		}
		pair, stamp, err := readInitialPublication(state.directory, state.platform)
		directory, ok := state.directory.(CheckpointStateDirectory)
		if !ok {
			return ErrUnsupportedPlatform
		}
		publicationProof, proofErr := directory.ReadProof(initialPublicationFile)
		if err != nil || proofErr != nil || publicationProof != native.publicationProof || advanceOwnedFileRecoveryPair(native, pair, stamp, point) != nil || checkOwnedFileRecoveryFilesLocked(state, pair, native.review.effect) != nil ||
			quarantineOwnershipJournalUnchangedLocked(state, native.review.journal) != nil {
			return ErrResourceReceipt
		}
		bootstrapRuntime := pair.Runtime
		if pair.Before != nil {
			bootstrapRuntime = pair.Before.Runtime
		}
		bootstrap, err := readClosedBootstrapProof(state.platform, bootstrapRuntime)
		if err != nil || !reflect.DeepEqual(bootstrap, native.review.bootstrap) {
			return ErrResourceReceipt
		}
		return nil
	}
	if check() != nil {
		return ErrResourceReceipt
	}
	service, err := native.observer.Inspect(ctx, native.review.agent)
	if err != nil || !service.valid() || service.Loaded || check() != nil {
		return ErrResourceReceipt
	}
	return nil
}

// Bind every record publication to the exact native prepared inode BEFORE
// rename. Reading a new hash/stamp after an acknowledged write alone could
// otherwise adopt a same-byte replacement in the final acknowledgement gap.
// This wrapper forwards once, grants only the fixed private record write, and
// refreshes original consent/native prerequisites before its own native effect.
type ownedFileRecoveryDirectory struct {
	CheckpointStateDirectory
	native *uninstallOwnedFileRecoveryState
	guard  func(string) error
}

func (directory *ownedFileRecoveryDirectory) Publish(name string, data []byte, before *FileStamp) error {
	if name != initialPublicationFile || before == nil || *before != directory.native.lastPairStamp || directory.guard("recovery:record-before") != nil {
		return ErrResourceReceipt
	}
	var expected FileProof
	err := directory.CheckpointStateDirectory.PublishCheckpoint(name, data, before, func(prepared StatePreparedFile) error {
		expected = prepared.Proof
		return directory.guard("recovery:record-prepared")
	})
	if err != nil {
		return err
	}
	actual, err := directory.ReadProof(name)
	if err != nil || actual != expected {
		return ErrStateDurability
	}
	directory.native.publicationProof = expected
	return nil
}
