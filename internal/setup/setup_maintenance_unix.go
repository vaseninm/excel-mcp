//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path"
	"reflect"
	"sync"
	"time"
)

type maintenanceBoundary struct {
	service    func(Platform, Snapshot) (LaunchdStopAdapter, error)
	verifier   func(Platform) RelayIdentityVerifier
	ssl        func(*PrivateState, Snapshot, TrustTarget) (UninstallSSLTrustObserver, error)
	checkpoint func(string) error
	resource   resourceRepairFixtureBoundary
}
type setupMaintenanceState struct {
	mu                   sync.Mutex
	environment          DiscoveryEnvironment
	preview              SetupMaintenancePreview
	digest               string
	pair                 InitialPublication
	pairStamp            FileStamp
	journalStamp         FileStamp
	observedAt           time.Time
	runtimeDecision      FileEffectDecision
	installationDecision FileEffectDecision
	boundary             maintenanceBoundary
	consumed             bool
}

func BeginSetupMaintenance(ctx context.Context, environment DiscoveryEnvironment, request SetupMaintenanceRequest, action string) (*SetupMaintenanceSession, SetupMaintenanceResponse, error) {
	return beginSetupMaintenance(ctx, environment, request, action, maintenanceBoundary{})
}

func beginSetupMaintenance(ctx context.Context, environment DiscoveryEnvironment, request SetupMaintenanceRequest, action string, boundary maintenanceBoundary) (*SetupMaintenanceSession, SetupMaintenanceResponse, error) {
	if request.RepairSequence != nil {
		if action != "repair" {
			return nil, SetupMaintenanceResponse{}, ErrSetupApproval
		}
		return beginResourceRepairSequence(ctx, environment, request, boundary)
	}
	if request.Repair != nil {
		if action != "repair" {
			return nil, SetupMaintenanceResponse{}, ErrSetupApproval
		}
		return beginSetupResourceRepair(ctx, environment, request, boundary)
	}
	response := SetupMaintenanceResponse{Version: ModelVersion, Action: action, Stage: "failed", RecoveryRetained: true, ErrorCode: "MAINTENANCE_REVIEW_REQUIRED"}
	if ctx == nil || ctx.Err() != nil || action != "repair" && action != "uninstall" || environment.Platform.Validate() != nil || environment.Platform.OS != "darwin" ||
		(SetupReadRequest{Version: request.Version, Discovery: request.Discovery}).Validate() != nil || request.RecoveryPolicy != "" && request.RecoveryPolicy != "retain" && request.RecoveryPolicy != "request-erase" ||
		action == "repair" && request.RecoveryPolicy == "request-erase" {
		return nil, response, ErrSetupApproval
	}
	if environment.Clock == nil {
		environment.Clock = func() time.Time { return time.Now().UTC() }
	}
	created := environment.Clock()
	if !timestamp(created) {
		return nil, response, ErrSetupApproval
	}
	state, err := OpenPrivatePublicationRecovery(environment.Platform, environment.StateBackend)
	if err != nil {
		return nil, response, err
	}
	defer state.Close()
	pair, rt, inst, err := state.InitialPublicationStatus()
	if err != nil || pair.Before == nil && pair.Phase != EffectCommitted || created.Before(pair.UpdatedAt) ||
		request.Discovery.AppBundle != "" && request.Discovery.AppBundle != pair.Runtime.AppBundle {
		return nil, response, ErrResourceReceipt
	}
	_, stamp, err := readInitialPublication(state.directory, state.platform)
	if err != nil {
		return nil, response, err
	}
	state.mu.Lock()
	erasure, _, erasureErr := boundRecoveryErasureLocked(state, pair)
	state.mu.Unlock()
	if erasureErr == nil {
		// A retained erase intent may have lost an acknowledgement after an
		// inode was truncated. Never advertise full recovery retention or
		// silently offer another erase/reinitialisation attempt.
		response.Stage, response.ErrorCode, response.RecoveryRetained = "recovery-erasure-recorded", "RECOVERY_ERASURE_REVIEW_REQUIRED", false
		response.RecoveryEraseResult = &RecoveryEraseResult{FilesErased: len(erasure.Erased), Pending: erasure.Phase != EffectCommitted, Committed: erasure.Phase == EffectCommitted}
		return nil, response, ErrResourceReceipt
	}
	if !errors.Is(erasureErr, ErrStateMissing) {
		return nil, response, erasureErr
	}
	journalStamp, err := maintenanceJournalStamp(state)
	if err != nil {
		return nil, response, err
	}
	id, err := NewIdentity(environment.Random)
	if err != nil {
		return nil, response, err
	}
	policy := request.RecoveryPolicy
	if policy == "" {
		policy = "retain"
	}
	installation := pair.Installation
	if pair.Phase != EffectCommitted {
		installation = pair.Before.Installation
	}
	preview := SetupMaintenancePreview{Version: ModelVersion, Action: action, PlanID: id, InstallationID: pair.Runtime.InstallationID,
		Generation: pair.Runtime.Generation, CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute), RecoveryPolicy: policy, Items: []SetupMaintenanceItem{}}
	preview.Scope = "installation-owned-uninstall"
	if action == "repair" {
		preview.Scope = "recorded-uninstall-metadata-only"
		if pair.Phase == EffectCommitted {
			response.ResourceReview, err = maintenanceResourceReview(state, pair)
			if err != nil {
				return nil, response, err
			}
		} else {
			response.ResourceReview = &SetupResourceReview{Reason: "recorded-private-pair-publication-pending", NextAction: "Reconcile only the exact recorded private pair metadata first. Then request a fresh resource preview; no external write is authorized by this legacy scope.", PreserveRecordedState: true}
		}
	}
	for _, resource := range installation.Resources {
		preview.Items = append(preview.Items, SetupMaintenanceItem{Kind: resource.Kind, Client: resource.Client, Path: resource.Stamp.Path, State: "owned-resource-review"})
	}
	if action == "uninstall" && pair.Phase == EffectCommitted {
		history, err := uninstallHistoricalTrustReview(state)
		if err != nil {
			return nil, response, err
		}
		preview.Items = append(preview.Items, history...)
	}
	raw, _ := json.Marshal(preview)
	native := &setupMaintenanceState{environment: environment, preview: preview, digest: contentDigest(raw), pair: pair, pairStamp: stamp,
		journalStamp: journalStamp, runtimeDecision: rt, installationDecision: inst, boundary: boundary}
	now := environment.Clock()
	if ctx.Err() != nil || !timestamp(now) || now.Before(created) || !now.Before(preview.ExpiresAt) {
		return nil, response, ErrSetupApproval
	}
	native.observedAt = now
	public := preview
	public.Items = append([]SetupMaintenanceItem(nil), preview.Items...)
	response.Stage, response.ErrorCode, response.PlanID, response.PreviewSHA256, response.Preview = "preview", "", id, native.digest, &public
	return &SetupMaintenanceSession{native: native}, response, nil
}
func (native *setupMaintenanceState) expiry() time.Time { return native.preview.ExpiresAt }
func (native *setupMaintenanceState) close() error {
	native.mu.Lock()
	defer native.mu.Unlock()
	native.consumed = true
	return nil
}

func (native *setupMaintenanceState) apply(ctx context.Context, choice SetupApplyChoice, approveSSL SetupSSLRemovalApprover, approveErase SetupRecoveryEraseApprover) (response SetupMaintenanceResponse, resultErr error) {
	native.mu.Lock()
	defer native.mu.Unlock()
	response = SetupMaintenanceResponse{Version: ModelVersion, Action: native.preview.Action, Stage: "approval", RecoveryRetained: true, ErrorCode: "MAINTENANCE_APPROVAL_REQUIRED"}
	if native.consumed {
		return response, ErrSetupApproval
	}
	native.consumed = true
	if ctx == nil || ctx.Err() != nil || choice.Validate() != nil || choice.PlanID != native.preview.PlanID || choice.PreviewSHA256 != native.digest {
		return response, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveEffects {
		response.Stage, response.ErrorCode = "cancelled", ""
		return response, nil
	}
	response.ErrorCode = ""
	remaining := native.preview.ExpiresAt.Sub(native.environment.Clock())
	if remaining <= 0 {
		return response, ErrSetupApproval
	}
	ctx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	last := native.observedAt
	// Child scopes cannot refresh the parent's authority: invalid/expired/
	// rewound parent time becomes an invalid child timestamp at every checkpoint.
	clock := func() time.Time {
		now := native.environment.Clock()
		if ctx.Err() != nil || !timestamp(now) || now.Before(last) || !now.Before(native.preview.ExpiresAt) {
			return time.Time{}
		}
		last = now
		return now
	}
	check := func(stage string) error {
		response.Stage = stage
		if !timestamp(clock()) || native.boundary.checkpoint != nil && native.boundary.checkpoint(stage) != nil || !timestamp(clock()) {
			return ErrSetupApproval
		}
		return nil
	}
	defer func() {
		if resultErr != nil && response.ErrorCode == "" {
			response.ErrorCode = "MAINTENANCE_REVIEW_REQUIRED"
		}
	}()
	state, err := OpenPrivatePublicationRecovery(native.environment.Platform, native.environment.StateBackend)
	if err != nil {
		return response, err
	}
	defer func() { _ = state.Close() }()
	pair, rt, inst, err := state.InitialPublicationStatus()
	_, stamp, stampErr := readInitialPublication(state.directory, state.platform)
	journalStamp, journalErr := maintenanceJournalStamp(state)
	if err != nil || stampErr != nil || journalErr != nil || journalStamp != native.journalStamp || stamp != native.pairStamp || !reflect.DeepEqual(pair, native.pair) || rt != native.runtimeDecision || inst != native.installationDecision || check("metadata-reconciliation") != nil {
		return response, ErrResourceReceipt
	}
	if pair.Phase != EffectCommitted {
		if err := native.repairRecordedPair(ctx, state, clock); err != nil {
			return response, err
		}
		response.CompletedSteps = append(response.CompletedSteps, "recorded-metadata-reconciled")
	}
	before, err := state.Load()
	if err != nil {
		return response, err
	}
	if native.preview.Action == "uninstall" {
		history, err := uninstallHistoricalTrustReview(state)
		if err != nil {
			return response, err
		}
		response.Retained = append(response.Retained, history...)
	}
	// Capacity is checked before closing bootstrap or stopping the job. Each
	// child still derives and preflights its own exact native effect IDs.
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return response, err
	}
	initialJournal, err := store.Load()
	if err != nil {
		return response, err
	}
	if native.preview.Action == "uninstall" {
		needed := 1 // At most one owned-service stop receipt.
		pairs := 0
		for _, resource := range before.Installation.Resources {
			if resource.Kind == ResourceManifest || resource.Kind == ResourceService || resource.Kind == ResourceClient {
				needed++
				pairs++
			} else if resource.Kind == ResourceTrust {
				pairs++
			}
		}
		if initialJournal.Journal.effectCount()+needed > MaxFileEffects || len(pair.History)+pairs > MaxPrivatePairHistory {
			return response, ErrResourceReceipt
		}
	}
	makeService := native.boundary.service
	if makeService == nil {
		makeService = func(platform Platform, snapshot Snapshot) (LaunchdStopAdapter, error) {
			return NewLocalLaunchd(snapshot.Runtime, platform)
		}
	}
	service, err := makeService(state.platform, before)
	if err != nil || service == nil {
		return response, ErrServiceUnavailable
	}
	if native.preview.Action == "uninstall" {
		if check("bootstrap-close") != nil || state.Close() != nil {
			return response, ErrSetupApproval
		}
		registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: native.environment.Platform, Backend: native.environment.StateBackend, Expected: before.Runtime}, before.Runtime, clock, native.environment.Random)
		if err != nil || registry.CloseBootstrap(ctx) != nil {
			return response, ErrEnrollmentOutcome
		}
		state, err = OpenPrivateState(native.environment.Platform, native.environment.StateBackend, false)
		if err != nil {
			return response, err
		}
		current, err := state.Load()
		if err != nil || !reflect.DeepEqual(current, before) || check("service-stop") != nil {
			return response, ErrStateConflict
		}
		response.CompletedSteps = append(response.CompletedSteps, "bootstrap-closed")
		agent, _ := ManagedLaunchAgent(before.Runtime, state.platform)
		job, err := service.Inspect(ctx, agent)
		if err != nil || !job.valid() {
			return response, ErrServiceUnavailable
		}
		if job.Loaded {
			if state.Close() != nil {
				return response, ErrStateDurability
			}
			files, err := NewLocalLaunchAgentFiles(before.Runtime, native.environment.Platform)
			if err != nil {
				return response, err
			}
			verifier := RelayIdentityVerifier(LocalRelayIdentityVerifier{Platform: native.environment.Platform, Backend: native.environment.StateBackend})
			if native.boundary.verifier != nil {
				verifier = native.boundary.verifier(native.environment.Platform)
			}
			journal, err := NewPrivateServiceEffectJournal(native.environment.Platform, native.environment.StateBackend, before)
			if err != nil {
				return response, err
			}
			id, err := newClientAdditionEffectID(native.environment.Random)
			if err != nil || !timestamp(clock()) {
				return response, ErrSetupApproval
			}
			if _, err := StopJournalledLaunchAgent(ctx, before, native.environment.Platform, files, service, verifier, journal, id, clock); err != nil {
				return response, err
			}
			state, err = OpenPrivateState(native.environment.Platform, native.environment.StateBackend, false)
			if err != nil {
				return response, err
			}
			current, err = state.Load()
			if err != nil || !reflect.DeepEqual(current, before) {
				return response, ErrStateConflict
			}
		}
		response.CompletedSteps = append(response.CompletedSteps, "owned-service-unloaded")
	}
	if check("outcome-reconciliation") != nil {
		return response, ErrSetupApproval
	}
	store, err = NewPrivateFileEffectJournal(state)
	if err != nil {
		return response, err
	}
	journal, err := store.Load()
	if err != nil {
		return response, err
	}
	var outcomeSSL UninstallSSLTrustObserver
	if record, _, err := readSSLTrustRemoval(state); err == nil && record.Phase != EffectCommitted {
		if native.boundary.ssl != nil {
			current, err := state.Load()
			if err != nil {
				return response, err
			}
			outcomeSSL, err = native.boundary.ssl(state, current, record.Consent.Target)
			if err != nil {
				return response, err
			}
		}
	} else if err != nil && !errors.Is(err, ErrStateMissing) {
		return response, err
	}
	review, err := ObserveUninstallOutcomes(ctx, state, outcomeSSL)
	if err != nil {
		return response, err
	}
	if unresolvedUninstallJournal(journal.Journal) || len(review.Items()) != 0 {
		session, preview, digest, err := BeginUninstallOutcomeReconciliation(ctx, state, outcomeSSL, service, clock, native.environment.Random)
		if err != nil {
			return response, err
		}
		if _, err := ReconcileApprovedUninstallOutcomes(ctx, state, session, maintenanceChildChoice(preview.PlanID, digest), clock); err != nil {
			return response, err
		}
		journal, err = store.Load()
		if err != nil || unresolvedUninstallJournal(journal.Journal) {
			return response, ErrResourceReceipt
		}
		response.CompletedSteps = append(response.CompletedSteps, "native-outcome-classified")
		for _, item := range preview.Items {
			if item.State == EffectUnknown || item.State == EffectConflict {
				response.Retained = append(response.Retained, SetupMaintenanceItem{Kind: item.Kind, Path: item.Path, State: string(item.State)})
				response.Stage, response.ErrorCode = "manual-review-required", "NATIVE_OUTCOME_UNRESOLVED"
				return response, ErrResourceReceipt
			}
		}
	}
	// Only positively committed moves can start a new metadata pair.
	for count := 0; count < 2; count++ {
		current, err := state.Load()
		if err != nil {
			return response, err
		}
		needed := false
		journal, err = store.Load()
		if err != nil {
			return response, err
		}
		for _, effect := range journal.Journal.Quarantines {
			if _, _, err := quarantinedFileOwnershipCandidate(current, effect, clock()); err == nil {
				needed = true
			}
		}
		if !needed {
			break
		}
		session, preview, digest, err := BeginUninstallQuarantinedFileOwnership(ctx, state, service, clock, native.environment.Random)
		if err != nil {
			return response, err
		}
		if _, err := CompleteApprovedUninstallQuarantinedFileOwnership(ctx, state, session, maintenanceChildChoice(preview.PlanID, digest), clock); err != nil {
			return response, err
		}
		response.CompletedSteps = append(response.CompletedSteps, "quarantine-ownership-completed")
	}
	if check("client-ownership-reconciliation") != nil {
		return response, ErrSetupApproval
	}
	clientRepair, clientPreview, clientDigest, err := BeginUninstallClientOwnershipRepair(ctx, state, clock, native.environment.Random)
	if err != nil {
		return response, err
	}
	if _, err := RepairApprovedUninstallClientOwnership(ctx, state, clientRepair, maintenanceChildChoice(clientPreview.PlanID, clientDigest), clock); err != nil {
		return response, err
	}
	if record, _, err := readSSLTrustRemoval(state); err == nil && record.Phase == EffectCommitted {
		if err := native.repairSSLPair(ctx, state, clock); err != nil {
			return response, err
		}
	} else if err != nil && !errors.Is(err, ErrStateMissing) {
		return response, err
	}
	if native.preview.Action == "repair" {
		// This scope reconciles recorded uninstall effects. It never labels a
		// damaged running installation "repaired" or silently reinstalls it.
		response.Stage, response.ErrorCode, response.Complete = "metadata-reconciled", "", true
		return response, nil
	}
	if check("owned-files") != nil {
		return response, ErrSetupApproval
	}
	fileSession, filePreview, fileDigest, err := BeginUninstallOwnedFiles(ctx, state, service, clock, native.environment.Random)
	if err != nil {
		return response, err
	}
	fileSession.native.checkpoint = native.boundary.checkpoint
	fileResult, err := ApplyApprovedUninstallOwnedFiles(ctx, state, fileSession, maintenanceChildChoice(filePreview.PlanID, fileDigest), clock, native.environment.Random)
	response.OwnedFilesResult = &fileResult
	for _, item := range fileResult.Retained {
		response.Retained = append(response.Retained, SetupMaintenanceItem{Kind: item.Kind, Path: item.Path, State: item.State})
	}
	if err != nil {
		return response, err
	}
	response.CompletedSteps = append(response.CompletedSteps, "owned-files-processed")
	if check("client-entries") != nil {
		return response, ErrSetupApproval
	}
	clientSession, clientPreview, clientDigest, err := BeginUninstallClientRemoval(ctx, state, clock, native.environment.Random)
	if err != nil {
		return response, err
	}
	clientResult, err := ApplyApprovedUninstallClients(ctx, state, clientSession, maintenanceChildChoice(clientPreview.PlanID, clientDigest), clock, native.environment.Random)
	for _, item := range clientResult.Retained {
		response.Retained = append(response.Retained, SetupMaintenanceItem{Kind: ResourceClient, Client: item.Client, Path: item.Path, State: item.State})
	}
	if err != nil {
		return response, err
	}
	response.CompletedSteps = append(response.CompletedSteps, "client-entries-processed")
	if check("ssl-removal") != nil {
		return response, ErrSetupApproval
	}
	current, err := state.Load()
	if err != nil {
		return response, err
	}
	for _, resource := range current.Installation.Resources {
		if resource.Kind != ResourceTrust {
			continue
		}
		observer, err := native.sslObserver(state, current)
		if err != nil {
			return response, err
		}
		sslSession, sslPreview, sslDigest, err := BeginSSLTrustRemovalConsent(ctx, state, observer, clock, native.environment.Random)
		if err != nil {
			response.Retained = append(response.Retained, SetupMaintenanceItem{Kind: ResourceTrust, Path: resource.Stamp.Path, State: "review-required"})
			break
		}
		if approveSSL == nil {
			return response, ErrTrustConsent
		}
		sslChoice, err := approveSSL(ctx, sslPreview, sslDigest)
		if err != nil || !timestamp(clock()) {
			return response, ErrTrustConsent
		}
		approval, err := ApproveSSLTrustRemoval(ctx, state, sslSession, sslChoice, clock)
		if err != nil || approval == nil {
			return response, ErrTrustConsent
		}
		if _, err := RemoveApprovedSSLTrust(ctx, state, approval, clock, native.environment.Random); err != nil {
			return response, err
		}
		if err := native.repairSSLPair(ctx, state, clock); err != nil {
			return response, err
		}
		response.CompletedSteps = append(response.CompletedSteps, "ssl-trust-removed")
	}
	current, err = state.Load()
	if err != nil {
		return response, err
	}
	for _, resource := range current.Installation.Resources {
		if resource.Kind == ResourceService || resource.Kind == ResourceManifest || resource.Kind == ResourceClient || resource.Kind == ResourceTrust {
			response.Stage, response.ErrorCode = "manual-review-required", "OWNED_RESOURCES_RETAINED"
			return response, ErrResourceReceipt
		}
	}
	if check("recovery-policy") != nil {
		return response, ErrSetupApproval
	}
	// Re-derive historical reporting from the current committed lineage before
	// optional erase. Neither this read nor its result authorizes an old CA write.
	history, err := uninstallHistoricalTrustReview(state)
	if err != nil {
		return response, err
	}
	retained := make([]SetupMaintenanceItem, 0, len(response.Retained)+len(history))
	for _, item := range response.Retained {
		if item.State != historicalTrustRemovalUnconfirmed {
			retained = append(retained, item)
		}
	}
	response.Retained = append(retained, history...)
	if native.preview.RecoveryPolicy == "request-erase" {
		if approveErase == nil {
			response.Stage = "recovery-erase-approval-required"
			return response, ErrSetupApproval
		}
		erase, preview, digest, err := BeginRecoveryEraseConsent(ctx, state, service, clock, native.environment.Random)
		if err != nil {
			return response, err
		}
		defer erase.Close()
		choice, err := approveErase(ctx, preview, digest)
		if err != nil || !timestamp(clock()) {
			return response, ErrSetupApproval
		}
		result, err := EraseApprovedRecovery(ctx, state, erase, choice, clock)
		response.RecoveryEraseResult = &result
		response.RecoveryRetained = result.FilesErased == 0 && !result.Committed
		if err != nil {
			return response, err
		}
		if result.Committed {
			response.CompletedSteps = append(response.CompletedSteps, "recovery-data-erased")
			response.Stage, response.ErrorCode, response.Complete = "uninstalled-recovery-erased", "", true
			return finishUninstallHistoricalTrustReport(response)
		}
	}
	response.Stage, response.ErrorCode, response.Complete = "uninstalled-recovery-retained", "", true
	return finishUninstallHistoricalTrustReport(response)
}

func maintenanceJournalStamp(state *PrivateState) (FileStamp, error) {
	state.mu.Lock()
	defer state.mu.Unlock()
	pair, _, err := readInitialPublication(state.directory, state.platform)
	if err != nil {
		return FileStamp{}, err
	}
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(pair.Runtime.StateDir, "setup"), state.platform.UserID, false)
	if err != nil {
		return FileStamp{}, err
	}
	defer directory.Close()
	if lockEffectJournal(directory, false) != nil {
		return FileStamp{}, ErrResourceReceipt
	}
	file, err := directory.Read(journalFile)
	journal, decodeErr := ReadFileEffectJournal(bytes.NewReader(file.Data))
	if err != nil || decodeErr != nil || journal.InstallationID != pair.Runtime.InstallationID || journal.Generation > pair.Runtime.Generation {
		return FileStamp{}, ErrResourceReceipt
	}
	return file.Stamp, nil
}

func maintenanceChildChoice(id, digest string) SetupApplyChoice {
	return SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: id, PreviewSHA256: digest, ApproveEffects: true}
}
func (native *setupMaintenanceState) sslObserver(state *PrivateState, before Snapshot) (UninstallSSLTrustObserver, error) {
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		return nil, err
	}
	journal, err := store.Load()
	if err != nil {
		return nil, err
	}
	var target TrustTarget
	for _, receipt := range journal.Journal.Trusts {
		if receipt.Phase == EffectCommitted && receipt.Target.Certificate.Path == before.Runtime.TLS.CA {
			target = receipt.Target
		}
	}
	if before.Runtime.TLS.AnchorGeneration != 0 {
		pair, _, err := readInitialPublication(state.directory, state.platform)
		if err != nil || pair.Phase != EffectCommitted || !reflect.DeepEqual(pair.Runtime, before.Runtime) || !reflect.DeepEqual(pair.Installation, before.Installation) {
			return nil, ErrResourceReceipt
		}
		installed, err := selectedAnchorTrustInstallLocked(state, pair)
		if err != nil || installed.Phase != EffectCommitted || installed.After == nil {
			return nil, ErrResourceReceipt
		}
		target = installed.Target
	}
	if target.Validate() != nil {
		return nil, ErrResourceReceipt
	}
	if native.boundary.ssl != nil {
		return native.boundary.ssl(state, before, target)
	}
	observer, err := newLocalSSLTrustOwnershipObserver(state, before, target)
	current, loadErr := state.Load()
	if err != nil || loadErr != nil || !reflect.DeepEqual(current, before) {
		return nil, ErrResourceReceipt
	}
	observer.removalEnabled = true // Still needs a separate exact native consent.
	return observer, nil
}
func (native *setupMaintenanceState) repairSSLPair(ctx context.Context, state *PrivateState, clock func() time.Time) error {
	var observer UninstallSSLTrustObserver
	if native.boundary.ssl != nil {
		state.mu.Lock()
		pair, _, err := readInitialPublication(state.directory, state.platform)
		record, _, recordErr := boundSSLTrustRemovalLocked(state, pair)
		before, beforeErr := state.load()
		if pair.Before != nil {
			prior := Snapshot{Runtime: pair.Before.Runtime, Installation: pair.Before.Installation,
				RuntimeFile: FileStamp{Identity: pair.Before.RuntimeProof.Identity, SHA256: pair.Before.RuntimeProof.SHA256}, InstallationFile: FileStamp{Identity: pair.Before.InstallationProof.Identity, SHA256: pair.Before.InstallationProof.SHA256}}
			rt, inst, candidateErr := sslRemovalOwnershipCandidate(prior, record, pair.CreatedAt)
			if candidateErr == nil && rt == pair.Runtime && reflect.DeepEqual(inst, pair.Installation) {
				before, beforeErr = prior, nil
			}
		}
		state.mu.Unlock()
		if err != nil || recordErr != nil || beforeErr != nil {
			return ErrResourceReceipt
		}
		observer, err = native.boundary.ssl(state, before, record.Consent.Target)
		if err != nil {
			return err
		}
	}
	session, preview, digest, err := BeginSSLTrustOwnershipRepair(ctx, state, observer, clock, native.environment.Random)
	if err != nil {
		return err
	}
	_, err = RepairApprovedSSLTrustOwnership(ctx, state, session, maintenanceChildChoice(preview.PlanID, digest), clock)
	return err
}
func (native *setupMaintenanceState) repairRecordedPair(ctx context.Context, state *PrivateState, clock func() time.Time) error {
	state.mu.Lock()
	pair, _, err := readInitialPublication(state.directory, state.platform)
	state.mu.Unlock()
	if err != nil || pair.Before == nil {
		return ErrResourceReceipt
	}
	before := Snapshot{Runtime: pair.Before.Runtime, Installation: pair.Before.Installation}
	var service UninstallServiceObserver
	if native.boundary.service != nil {
		service, err = native.boundary.service(state.platform, before)
		if err != nil {
			return err
		}
	}
	session, preview, digest, err := BeginUninstallOwnedFileRecovery(ctx, state, service, clock, native.environment.Random)
	if err == nil {
		_, err = RecoverApprovedUninstallOwnedFile(ctx, state, session, maintenanceChildChoice(preview.PlanID, digest), clock)
		return err
	}
	return native.repairSSLPair(ctx, state, clock) // Exact derived candidate still required.
}
