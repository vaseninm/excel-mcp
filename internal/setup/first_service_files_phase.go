package setup

import (
	"context"
	"net"
	"reflect"
	"slices"
)

// Internal first-install progress only. Preparing an owned plist is not a
// loaded LaunchAgent, an available relay, workbook or AI client connection.
type FirstLaunchAgentPreparation struct {
	Snapshot          Snapshot
	DirectoryPrepared bool
	DirectoryPending  bool
	FileCommitted     bool
	FilePending       bool
	OwnershipPending  bool
}

type firstServiceFilesBoundary struct{ checkpoint func(string) error }

// The original owner preview already approved the service effect. Continuing
// requires the same native child's successful separate SSL phase, never a
// serialized result or bool. This phase has no launchctl/relay/manifest/client
// capability; the first listener is retained for the later startup handoff.
func PrepareApprovedFirstLaunchAgentFiles(ctx context.Context, trust *ApprovedFirstSSLTrust, lease *EndpointLease) (FirstLaunchAgentPreparation, error) {
	return prepareApprovedFirstLaunchAgentFiles(ctx, trust, lease, firstServiceFilesBoundary{})
}

func prepareApprovedFirstLaunchAgentFiles(ctx context.Context, trust *ApprovedFirstSSLTrust, lease *EndpointLease, boundary firstServiceFilesBoundary) (FirstLaunchAgentPreparation, error) {
	var result FirstLaunchAgentPreparation
	if ctx == nil || trust == nil || trust.state == nil || lease == nil {
		return result, ErrSetupApproval
	}
	native := trust.state
	native.mu.Lock()
	defer native.mu.Unlock()
	completed := native.completed
	if native.serviceFilesConsumed || completed == nil || !completed.SSLVerified || completed.TrustPending || completed.OwnershipPending || !completed.Proof.valid() || !completed.Proof.NarrowSSL {
		return result, ErrSetupApproval
	}
	native.serviceFilesConsumed = true
	environment := native.environment
	clock := environment.Clock
	check := func(stage string) error {
		if native.parent.validate(ctx, environment.Platform, clock()) != nil || boundary.checkpoint != nil && boundary.checkpoint(stage) != nil {
			return ErrServiceOutcome
		}
		return nil
	}
	if check("before-service-files") != nil {
		return result, ErrSetupApproval
	}
	before := completed.Snapshot
	lease.mu.Lock()
	defer lease.mu.Unlock()
	listener, ok := lease.listener.(*net.TCPListener)
	if !ok || listener == nil || listener.Addr() == nil || listener.Addr().String() != before.Runtime.Listen || lease.endpoint != (EndpointCandidate{Listen: before.Runtime.Listen, Origin: before.Runtime.Origin}) {
		return result, ErrSetupApproval
	}
	state, err := OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return result, ErrServiceConflict
	}
	defer state.Close()
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, before) {
		_ = state.Close()
		return result, ErrServiceConflict
	}
	anchor, err := LoadManagedTrustTarget(environment.Platform, environment.StateBackend, before, clock())
	if err != nil || anchor != native.prepared.TrustTarget {
		return result, ErrServiceConflict
	}
	result.Snapshot = before
	files, err := NewLocalLaunchAgentFiles(before.Runtime, environment.Platform)
	if err != nil {
		return result, ErrServiceConflict
	}
	directory, err := files.ReadDirectory()
	if err != nil {
		return result, ErrServiceConflict
	}
	if directory.Exists {
		file, err := files.Read(files.Agent())
		if err != nil || file.Proof.Exists {
			return result, ErrServiceConflict
		}
	}
	needed := 1
	if !directory.Exists {
		needed++
	}
	if validateFirstWorkflowEffectCapacity(state, needed) != nil || state.Close() != nil {
		return result, ErrServiceConflict
	}
	// Allocate both bounded checkpoint identities before the first mkdir/write.
	directoryID, err := newClientAdditionEffectID(environment.Random)
	if err != nil {
		return result, ErrServiceUnavailable
	}
	fileID, err := newClientAdditionEffectID(environment.Random)
	if err != nil || fileID == directoryID {
		return result, ErrServiceUnavailable
	}
	journal, err := NewPrivateServiceEffectJournal(environment.Platform, environment.StateBackend, before)
	if err != nil {
		return result, ErrServiceConflict
	}
	if !directory.Exists {
		if check("before-directory") != nil {
			return result, ErrServiceOutcome
		}
		result.DirectoryPending = true
		if _, err := PrepareJournalledLaunchAgentDirectory(ctx, before, environment.Platform, files, journal, directoryID, clock); err != nil {
			return result, ErrServiceOutcome
		}
		result.DirectoryPending, result.DirectoryPrepared = false, true
		if check("directory-committed") != nil {
			return result, ErrServiceOutcome
		}
	}
	if check("before-file") != nil {
		return result, ErrServiceOutcome
	}
	result.FilePending = true
	if _, err := InstallJournalledLaunchAgent(ctx, before, environment.Platform, files, journal, fileID, clock); err != nil {
		return result, ErrServiceOutcome
	}
	result.FilePending, result.FileCommitted, result.OwnershipPending = false, true, true
	if check("file-committed") != nil {
		return result, ErrServiceOutcome
	}
	state, err = OpenPrivateState(environment.Platform, environment.StateBackend, false)
	if err != nil {
		return result, ErrServiceOutcome
	}
	defer state.Close()
	result.Snapshot, err = PublishCommittedFileResources(ctx, state, before, []string{fileID}, ResourceFileEvidence{Service: files}, clock())
	if err != nil {
		result.Snapshot = before
		return result, ErrServiceOutcome
	}
	result.OwnershipPending = false
	if check("service-ownership-committed") != nil || state.Close() != nil {
		return result, ErrServiceOutcome
	}
	copy := result
	copy.Snapshot.Installation.Resources = slices.Clone(result.Snapshot.Installation.Resources)
	native.serviceFiles = &copy
	return result, nil
}
