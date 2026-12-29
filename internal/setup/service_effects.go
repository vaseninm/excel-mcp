package setup

import (
	"context"
	"errors"
	"reflect"
	"time"
)

type ServiceEffectJournalAccess interface {
	ClientEffectJournalAccess
	Snapshot() (Snapshot, error)
}

type CheckpointLaunchAgentFiles interface {
	LaunchAgentFiles
	Agent() LaunchAgent
	Install(context.Context, Snapshot, AgentFileCheckpoints) (LaunchAgentFile, error)
	ReadDirectory() (DirectoryProof, error)
	PrepareDirectoryCheckpoint(AgentDirectoryCheckpoints) (DirectoryProof, error)
}

type JournalledServicePublication struct {
	File      LaunchAgentFile
	Directory DirectoryProof
	Status    LaunchAgentStatus
	Journal   *FileEffectJournalSnapshot
}

type serviceOperation struct {
	journal  ServiceEffectJournalAccess
	snapshot Snapshot
	agent    LaunchAgent
	id       string
	clock    func() time.Time
	result   *JournalledServicePublication
	index    int
}

// These helpers are internal effect boundaries, not a JSON-plan executor or
// consent. Caller locally derives and revalidates the approved plan. The journal
// capability must release its lock between calls, never across native/TLS I/O.
// A committed plist still needs private resource ownership publication before
// starting the job. No helper writes that ownership, trust, keys, or clients.
func newServiceOperation(snapshot Snapshot, platform Platform, journal ServiceEffectJournalAccess, id string, clock func() time.Time, result *JournalledServicePublication) (*serviceOperation, error) {
	agent, err := validateServiceSnapshot(snapshot, platform)
	if err != nil || journal == nil || !effectIdentity(id) || clock == nil {
		return nil, ErrInvalidModel
	}
	current, err := journal.Snapshot()
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(current, snapshot) {
		return nil, ErrStateConflict
	}
	loaded, err := journal.Load()
	if err == nil {
		if loaded.Journal.Validate() != nil || loaded.Journal.InstallationID != agent.InstallationID || loaded.Journal.Generation > snapshot.Runtime.Generation {
			return nil, ErrStateCorrupt
		}
		for _, effect := range loaded.Journal.Services {
			if effect.Agent.Target() == agent.Target() && pendingService(effect) {
				return nil, ErrServiceOutcome
			}
		}
		result.Journal = &loaded
	} else if !errors.Is(err, ErrStateMissing) {
		return nil, err
	}
	return &serviceOperation{journal: journal, snapshot: snapshot, agent: agent, id: id, clock: clock, result: result, index: -1}, nil
}

func (operation *serviceOperation) begin(effect ServiceEffect) error {
	now := operation.clock()
	effect.ID, effect.Generation, effect.Agent = operation.id, operation.snapshot.Runtime.Generation, operation.agent
	effect.RuntimeSHA256, effect.Origin = operation.snapshot.Installation.RuntimeSHA256, operation.snapshot.Runtime.Origin
	effect.Phase, effect.CreatedAt, effect.UpdatedAt = EffectIntent, now, now
	previous := operation.result.Journal
	next := FileEffectJournal{Version: ModelVersion, InstallationID: effect.Agent.InstallationID, Generation: effect.Generation,
		Sequence: 1, UpdatedAt: now, Effects: []FileEffect{}, Services: []ServiceEffect{effect}}
	if previous != nil {
		next.Sequence = previous.Journal.Sequence + 1
		next.Effects = append(next.Effects, previous.Journal.Effects...)
		next.Services = append(append([]ServiceEffect(nil), previous.Journal.Services...), effect)
		next.Trusts = append([]TrustEffect(nil), previous.Journal.Trusts...)
		next.Directories = append([]ClientDirectoryEffect(nil), previous.Journal.Directories...)
		next.ManifestDirectories = append([]ManifestDirectoryEffect(nil), previous.Journal.ManifestDirectories...)
		next.Quarantines = append([]OwnedFileQuarantineEffect(nil), previous.Journal.Quarantines...)
	}
	intent, err := operation.journal.Publish(previous, next)
	if err != nil {
		return err
	}
	operation.result.Journal, operation.index = &intent, len(intent.Journal.Services)-1
	return nil
}

func (operation *serviceOperation) advance(change func(*ServiceEffect)) error {
	if operation.index < 0 || operation.result.Journal == nil {
		return ErrInvalidModel
	}
	previous := operation.result.Journal
	next := previous.Journal
	next.Sequence++
	next.UpdatedAt = operation.clock()
	next.Services = append([]ServiceEffect(nil), next.Services...)
	change(&next.Services[operation.index])
	next.Services[operation.index].UpdatedAt = next.UpdatedAt
	after, err := operation.journal.Publish(previous, next)
	if err != nil {
		return err
	}
	operation.result.Journal = &after
	return nil
}

func PrepareJournalledLaunchAgentDirectory(ctx context.Context, snapshot Snapshot, platform Platform, files CheckpointLaunchAgentFiles, journal ServiceEffectJournalAccess, id string, clock func() time.Time) (JournalledServicePublication, error) {
	var result JournalledServicePublication
	if ctx == nil || ctx.Err() != nil || files == nil {
		return result, ErrInvalidModel
	}
	operation, err := newServiceOperation(snapshot, platform, journal, id, clock, &result)
	if err != nil {
		return result, err
	}
	if files.Agent() != operation.agent {
		return result, ErrServiceConflict
	}
	result.Directory, err = files.PrepareDirectoryCheckpoint(AgentDirectoryCheckpoints{
		Intent: func(before DirectoryProof) error {
			if ctx.Err() != nil {
				return ErrServiceUnavailable
			}
			if err := operation.begin(ServiceEffect{Action: ServiceDirectory, BeforeDirectory: &before}); err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ErrServiceUnavailable
			}
			return nil
		},
		Commit: func(after DirectoryProof) error {
			if ctx.Err() != nil {
				return ErrServiceOutcome
			}
			return operation.advance(func(effect *ServiceEffect) { effect.AfterDirectory, effect.Phase = &after, EffectCommitted })
		},
	})
	return result, err
}

func InstallJournalledLaunchAgent(ctx context.Context, snapshot Snapshot, platform Platform, files CheckpointLaunchAgentFiles, journal ServiceEffectJournalAccess, id string, clock func() time.Time) (JournalledServicePublication, error) {
	var result JournalledServicePublication
	if ctx == nil || ctx.Err() != nil || files == nil {
		return result, ErrInvalidModel
	}
	operation, err := newServiceOperation(snapshot, platform, journal, id, clock, &result)
	if err != nil {
		return result, err
	}
	if files.Agent() != operation.agent {
		return result, ErrServiceConflict
	}
	result.File, err = files.Install(ctx, snapshot, AgentFileCheckpoints{
		Intent: func(agent LaunchAgent, before FileProof) error {
			if agent != operation.agent {
				return ErrServiceConflict
			}
			return operation.begin(ServiceEffect{Action: ServiceFile, BeforeFile: &before})
		},
		Prepared: func(agent LaunchAgent, prepared ClientPreparedFile) error {
			if agent != operation.agent {
				return ErrServiceConflict
			}
			if err := operation.advance(func(effect *ServiceEffect) { effect.Prepared = &prepared }); err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ErrServiceUnavailable
			}
			return nil
		},
		Commit: func(after LaunchAgentFile) error {
			if after.Agent != operation.agent {
				return ErrServiceConflict
			}
			return operation.advance(func(effect *ServiceEffect) { effect.AfterFile, effect.Phase = &after.Proof, EffectCommitted })
		},
	})
	return result, err
}

func StartJournalledLaunchAgent(ctx context.Context, snapshot Snapshot, platform Platform, files LaunchAgentFiles, launchd LaunchdAdapter, verifier RelayIdentityVerifier, journal ServiceEffectJournalAccess, id string, clock func() time.Time) (JournalledServicePublication, error) {
	var result JournalledServicePublication
	if ctx == nil || ctx.Err() != nil || files == nil || launchd == nil || verifier == nil {
		return result, ErrInvalidModel
	}
	operation, err := newServiceOperation(snapshot, platform, journal, id, clock, &result)
	if err != nil {
		return result, err
	}
	result.Status, err = StartLaunchAgent(ctx, snapshot, platform, files, launchd, verifier, ServiceStartCheckpoints{
		Intent: func(before LaunchAgentStatus) error {
			if before.Agent != operation.agent || before.Ready {
				return ErrServiceConflict
			}
			return operation.begin(ServiceEffect{Action: ServiceStart, BeforeFile: &before.File, BeforeService: &before.Service})
		},
		Commit: func(after LaunchAgentStatus) error {
			if after.Agent != operation.agent || !after.Ready {
				return ErrServiceConflict
			}
			proof := ServiceProof{File: after.File, Service: after.Service}
			return operation.advance(func(effect *ServiceEffect) { effect.AfterService, effect.Phase = &proof, EffectCommitted })
		},
	})
	return result, err
}

type ServiceEffectDecision struct {
	Phase     EffectPhase
	RetrySafe bool // Classification only; never permission to replay an old plan.
}

// Reconciliation is observation + durable classification ONLY. The old writer
// must have stopped. It never bootstraps, deletes a plist/shared directory,
// stops a PID or retries. Native service proof must be obtained again over TLS.
func ReconcileJournalledServiceEffect(ctx context.Context, platform Platform, files CheckpointLaunchAgentFiles, launchd LaunchdAdapter, verifier RelayIdentityVerifier, journal ServiceEffectJournalAccess, id string, now time.Time) (FileEffectJournalSnapshot, ServiceEffectDecision, error) {
	if ctx == nil || ctx.Err() != nil || files == nil || journal == nil || !effectIdentity(id) || !timestamp(now) {
		return FileEffectJournalSnapshot{}, ServiceEffectDecision{}, ErrInvalidModel
	}
	snapshot, err := journal.Snapshot()
	if err != nil {
		return FileEffectJournalSnapshot{}, ServiceEffectDecision{}, err
	}
	agent, err := validateServiceSnapshot(snapshot, platform)
	if err != nil {
		return FileEffectJournalSnapshot{}, ServiceEffectDecision{}, err
	}
	if files.Agent() != agent {
		return FileEffectJournalSnapshot{}, ServiceEffectDecision{}, ErrServiceConflict
	}
	loaded, err := journal.Load()
	if err != nil {
		return loaded, ServiceEffectDecision{}, err
	}
	index := -1
	for i, effect := range loaded.Journal.Services {
		if effect.ID == id {
			index = i
		}
	}
	if index < 0 || loaded.Journal.Validate() != nil {
		return loaded, ServiceEffectDecision{}, ErrInvalidModel
	}
	effect := loaded.Journal.Services[index]
	if now.Before(effect.UpdatedAt) || now.Before(loaded.Journal.UpdatedAt) {
		return loaded, ServiceEffectDecision{}, ErrInvalidModel
	}
	if effect.Agent != agent {
		return loaded, ServiceEffectDecision{}, ErrStateConflict
	}
	for _, later := range loaded.Journal.Services[index+1:] {
		if later.Agent.Target() == agent.Target() {
			return loaded, ServiceEffectDecision{}, ErrStateConflict
		}
	}
	decision := ServiceEffectDecision{Phase: EffectConflict}
	var directory DirectoryProof
	var file LaunchAgentFile
	var status LaunchAgentStatus
	switch effect.Action {
	case ServiceDirectory:
		directory, err = files.ReadDirectory()
		if err == nil && directory.valid() {
			if effect.AfterDirectory != nil {
				if directory == *effect.AfterDirectory {
					decision.Phase = EffectCommitted
				}
			} else if directory == *effect.BeforeDirectory {
				decision = ServiceEffectDecision{EffectNotApplied, true}
			} else {
				decision.Phase = EffectUnknown
			} // mkdir has no prepared inode; never infer ownership.
		}
	case ServiceFile:
		file, err = files.Read(agent)
		if err == nil && file.Agent == agent && file.Proof.validate(true) == nil {
			if effect.AfterFile != nil {
				if file.Proof == *effect.AfterFile {
					decision.Phase = EffectCommitted
				}
			} else if file.Proof == *effect.BeforeFile {
				decision = ServiceEffectDecision{EffectNotApplied, true}
			} else if effect.Prepared != nil && file.Proof == effect.Prepared.Proof && effect.validFile(file.Proof) {
				decision.Phase = EffectCommitted
			} else if effect.Prepared == nil && effect.validFile(file.Proof) {
				decision.Phase = EffectUnknown
			}
		}
	case ServiceStart, ServiceStop:
		if launchd == nil || verifier == nil {
			return loaded, decision, ErrInvalidModel
		}
		// Never reinterpret an uncommitted dispatch across a generation change.
		// A previously committed receipt may be observed against the current
		// protected runtime (e.g. leaf renewal), still requiring fresh TLS/PID
		// identity and the exact recorded native process/file proof.
		if snapshot.Runtime.Generation < effect.Generation || (snapshot.Runtime.Generation != effect.Generation && effect.AfterService == nil) {
			return loaded, decision, ErrStateConflict
		}
		status, err = ObserveLaunchAgent(ctx, snapshot, platform, files, launchd, verifier)
		if status.Agent == agent && status.File == *effect.BeforeFile {
			desired := err == nil && status.Ready
			if effect.Action == ServiceStop {
				desired = err == nil && status.Service == (ServiceObservation{})
			}
			if effect.AfterService != nil {
				if desired && (ServiceProof{File: status.File, Service: status.Service}) == *effect.AfterService {
					decision.Phase = EffectCommitted
				}
			} else if desired {
				decision.Phase = EffectCommitted
			} else if err == nil && status.Service == *effect.BeforeService && (effect.Action == ServiceStart || status.Ready) {
				decision.Phase = EffectNotApplied // not RetrySafe: absence cannot prove bootstrap was never dispatched.
			} else {
				decision.Phase = EffectUnknown
			}
		}
		// Auth/TLS/PID mismatch is unverified, not permission to repeat bootstrap.
		if errors.Is(err, ErrServiceConflict) {
			err = nil
		}
	}
	if err != nil {
		return loaded, decision, err
	}
	if ctx.Err() != nil {
		return loaded, decision, ErrServiceUnavailable
	}
	if decision.Phase == effect.Phase {
		return loaded, decision, nil
	}
	if effect.Phase == EffectNotApplied {
		return loaded, decision, ErrStateConflict
	}
	next := loaded.Journal
	next.Generation = snapshot.Runtime.Generation
	next.Sequence++
	next.UpdatedAt = now
	next.Services = append([]ServiceEffect(nil), next.Services...)
	current := &next.Services[index]
	current.Phase, current.UpdatedAt = decision.Phase, now
	if decision.Phase == EffectCommitted {
		switch effect.Action {
		case ServiceDirectory:
			current.AfterDirectory = &directory
		case ServiceFile:
			current.AfterFile = &file.Proof
		case ServiceStart, ServiceStop:
			current.AfterService = &ServiceProof{File: status.File, Service: status.Service}
		}
	}
	published, err := journal.Publish(&loaded, next)
	return published, decision, err
}

// Exact staging cleanup is separate from retry/undo, and never targets the
// public plist. A changed/stale/substituted staging file is preserved.
func CleanupReconciledLaunchAgentPreparation(files *LocalLaunchAgentFiles, journal ServiceEffectJournalAccess, id string) error {
	if files == nil || journal == nil || !effectIdentity(id) {
		return ErrInvalidModel
	}
	if _, err := journal.Snapshot(); err != nil {
		return err
	}
	loaded, err := journal.Load()
	if err != nil {
		return err
	}
	if loaded.Journal.Validate() != nil {
		return ErrStateCorrupt
	}
	index := -1
	for i, effect := range loaded.Journal.Services {
		if effect.ID == id {
			index = i
		}
	}
	if index < 0 {
		return ErrInvalidModel
	}
	effect := loaded.Journal.Services[index]
	if effect.Action != ServiceFile || effect.Prepared == nil || effect.Agent != files.agent || (effect.Phase != EffectNotApplied && effect.Phase != EffectCommitted) {
		return ErrInvalidModel
	}
	for _, later := range loaded.Journal.Services[index+1:] {
		if later.Agent == effect.Agent && later.Action == ServiceFile {
			return ErrStateConflict
		}
	}
	current, err := files.Read(effect.Agent)
	if err != nil {
		return err
	}
	expected := *effect.BeforeFile
	if effect.Phase == EffectCommitted {
		expected = *effect.AfterFile
	}
	if current.Proof != expected {
		return ErrServiceConflict
	}
	return files.files.CleanupPrepared(ClientTarget{Path: effect.Agent.Path}, *effect.Prepared)
}
