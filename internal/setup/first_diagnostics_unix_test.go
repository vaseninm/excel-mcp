//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// Fixture-only bounded diagnostics. Never format an error, path, snapshot,
// file contents or native request: those can contain sensitive payloads.
// Wrappers forward each call exactly once and do not retry or alter outcomes.
type firstFixtureTrace struct {
	mu     sync.Mutex
	events []string
	faults []string
}

func newFirstFixtureTrace(t *testing.T, platform Platform) *firstFixtureTrace {
	t.Helper()
	trace := &firstFixtureTrace{}
	t.Cleanup(func() {
		if t.Failed() {
			trace.observeReceipts(platform)
			t.Log("first-install fixture diagnostics:", trace.summary())
		}
	})
	return trace
}

// Runs after the owned fixture server has stopped and before fixture-directory
// cleanup. Observation only: no writer, reconciliation, replay or new files.
func (trace *firstFixtureTrace) observeReceipts(platform Platform) {
	state, err := OpenPrivateState(platform, nil, false)
	trace.fault("diagnostic-state-open", err)
	if err != nil {
		return
	}
	defer state.Close()
	store, err := NewPrivateFileEffectJournal(state)
	trace.fault("diagnostic-journal-open", err)
	if err != nil {
		return
	}
	loaded, err := store.Load()
	trace.fault("diagnostic-journal-load", err)
	if err != nil {
		return
	}
	for _, effect := range loaded.Journal.Services {
		trace.event(fmt.Sprintf("service-receipt:committed=%t,pending=%t", effect.Phase == EffectCommitted, pendingService(effect)))
	}
	for _, effect := range loaded.Journal.Effects {
		trace.event(fmt.Sprintf("file-receipt:committed=%t,prepared=%t,after=%t,pending=%t",
			effect.Phase == EffectCommitted, effect.Prepared != nil, effect.After != nil,
			effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict))
	}
}

func (trace *firstFixtureTrace) event(value string) {
	if trace == nil {
		return
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if len(trace.events) == 64 {
		copy(trace.events, trace.events[1:])
		trace.events = trace.events[:63]
	}
	trace.events = append(trace.events, value)
}

func (trace *firstFixtureTrace) fault(operation string, err error) {
	if trace == nil || err == nil {
		return
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if len(trace.faults) < 32 {
		trace.faults = append(trace.faults, operation+":"+firstFixtureErrorCode(err))
	}
}

func firstFixtureErrorCode(err error) string {
	for _, item := range []struct {
		err  error
		code string
	}{
		{context.Canceled, "cancelled"}, {context.DeadlineExceeded, "deadline"},
		{ErrStateLocked, "state-locked"}, {ErrStateClosed, "state-closed"},
		{ErrStateMissing, "state-missing"}, {ErrStateCorrupt, "state-corrupt"},
		{ErrStateConflict, "state-conflict"}, {ErrStateDurability, "state-durability"},
		{ErrStateIO, "state-io"}, {ErrUnsafePath, "unsafe-path"},
		{ErrSetupApproval, "approval"}, {ErrServiceConflict, "service-conflict"},
		{ErrServiceOutcome, "service-outcome"}, {ErrEndpointIdentity, "endpoint-identity"},
		{ErrInitialListener, "initial-listener"}, {ErrTrustConflict, "trust-conflict"},
		{ErrTrustConsent, "trust-consent"}, {ErrTrustOutcome, "trust-outcome"},
		{ErrResourceReceipt, "resource-receipt"}, {ErrClientFileConflict, "client-conflict"},
		{ErrClientFileOutcome, "client-outcome"}, {ErrClientFileIO, "client-io"},
		{ErrClientMetadata, "client-metadata"},
	} {
		if errors.Is(err, item.err) {
			return item.code
		}
	}
	return "other" // Never expose err.Error(), even from a test helper.
}

func (trace *firstFixtureTrace) summary() string {
	trace.mu.Lock()
	defer trace.mu.Unlock()
	return "events=" + strings.Join(trace.events, ",") + "; faults=" + strings.Join(trace.faults, ",")
}

func (trace *firstFixtureTrace) checkpoint(stage string) error {
	switch stage {
	case "before-service-start", "before-handoff", "handoff-prepared", "before-bootstrap", "service-committed", "listener-verified",
		"before-first-clients", "before-journal-intent", "after-journal-intent", "before-journal-backup", "after-journal-backup",
		"before-journal-prepared", "after-journal-prepared", "before-file-publish", "after-file-publish", "before-journal-commit", "after-journal-commit":
		trace.event(stage)
	default:
		trace.event("other-checkpoint")
	}
	return nil
}

func (trace *firstFixtureTrace) sslOwnershipCheckpoint(stage string) error {
	switch stage {
	case "ownership:pair:intent", "ownership:pair:runtime.json:before", "ownership:pair:runtime.json:prepared", "ownership:pair:runtime.json:after",
		"ownership:pair:installation.json:before", "ownership:pair:installation.json:prepared", "ownership:pair:installation.json:after",
		"ownership:pair:commit:before", "ownership:pair:commit:after":
		trace.event(stage)
	default:
		trace.event("other-ssl-ownership-checkpoint")
	}
	return nil
}

func (trace *firstFixtureTrace) sslRemovalCheckpoint(stage string) error {
	switch stage {
	case "before-removal-intent", "removal-intent-committed", "before-native-removal", "native-removal-returned", "before-removal-commit", "removal-committed":
		trace.event(stage)
	default:
		trace.event("other-ssl-removal-checkpoint")
	}
	return nil
}

func (trace *firstFixtureTrace) serviceResult(result FirstLaunchAgentStartResult, err error) {
	trace.event(fmt.Sprintf("service-result:handoff=%t,pending=%t,consumed=%t,committed=%t,service-pending=%t,ready=%t",
		result.HandoffPrepared, result.HandoffPending, result.ListenerConsumed, result.StartCommitted, result.ServicePending, result.ServiceReady))
	trace.fault("service-result", err)
}

func (trace *firstFixtureTrace) clientResult(result FirstClientPreparation, err error) {
	trace.event(fmt.Sprintf("client-result:configured=%t,changed=%t,ownership-pending=%t,directory-pending=%t",
		result.Configured, len(result.Changed) != 0, result.OwnershipPending, result.DirectoryPending))
	trace.fault("client-result", err)
}

type firstDiagnosticBackend struct {
	StateBackend
	trace *firstFixtureTrace
}

// Used only after the removal fixture has completed initial/TLS publication.
// Preserves every checkpoint capability and forwards each call exactly once.
type sslMetadataDiagnosticDirectory struct {
	CheckpointStateDirectory
	trace *firstFixtureTrace
}

func sslMetadataDiagnosticName(name string) string {
	switch name {
	case runtimeFile, installationFile, initialPublicationFile, sslTrustRemovalFile, tlsLeafPublicationFile, tlsInitialFile:
		return name
	default:
		return "other-private-file"
	}
}

func (directory sslMetadataDiagnosticDirectory) Publish(name string, data []byte, stamp *FileStamp) error {
	err := directory.CheckpointStateDirectory.Publish(name, data, stamp)
	directory.trace.fault("SSL-private-publish:"+sslMetadataDiagnosticName(name), err)
	return err
}

func (directory sslMetadataDiagnosticDirectory) PublishCheckpoint(name string, data []byte, stamp *FileStamp, checkpoint StateFileCheckpoint) error {
	callbackFailed := false
	forward := checkpoint
	if checkpoint != nil {
		forward = func(prepared StatePreparedFile) error {
			err := checkpoint(prepared)
			callbackFailed = err != nil
			directory.trace.fault("SSL-private-callback:"+sslMetadataDiagnosticName(name), err)
			return err
		}
	}
	err := directory.CheckpointStateDirectory.PublishCheckpoint(name, data, stamp, forward)
	directory.trace.fault("SSL-private-checkpoint:"+sslMetadataDiagnosticName(name), err)
	if err != nil {
		directory.trace.event(fmt.Sprintf("SSL-private-callback-failed=%t", callbackFailed))
	}
	return err
}

func (directory sslMetadataDiagnosticDirectory) ReadProof(name string) (FileProof, error) {
	proof, err := directory.CheckpointStateDirectory.ReadProof(name)
	if err != nil && !errors.Is(err, ErrStateMissing) {
		directory.trace.fault("SSL-private-proof:"+sslMetadataDiagnosticName(name), err)
	}
	return proof, err
}

func (backend firstDiagnosticBackend) OpenPrivateDirectory(name string, owner int, create bool) (StateDirectory, error) {
	directory, err := backend.StateBackend.OpenPrivateDirectory(name, owner, create)
	backend.trace.fault("private-open", err)
	if err != nil {
		return directory, err
	}
	// Native file capabilities intentionally depend on this concrete directory.
	// Preserve it (including CheckpointStateDirectory), rather than wrapping it.
	return directory, nil
}

func firstDiagnosticTrace(approval *ApprovedFirstSSLTrust) *firstFixtureTrace {
	if backend, ok := approval.state.environment.StateBackend.(firstDiagnosticBackend); ok {
		return backend.trace
	}
	return nil
}

type firstDiagnosticVerifier struct {
	RelayIdentityVerifier
	trace *firstFixtureTrace
}

func (verifier firstDiagnosticVerifier) Verify(ctx context.Context, config RuntimeConfig) (RelayIdentity, error) {
	identity, err := verifier.RelayIdentityVerifier.Verify(ctx, config)
	verifier.trace.fault("identity-verify", err)
	verifier.trace.event(fmt.Sprintf("identity-result:verified=%t", err == nil))
	return identity, err
}

func TestFirstFixtureDiagnosticsAreBoundedAndRedacted(t *testing.T) {
	trace := &firstFixtureTrace{}
	for range 1000 {
		_ = trace.checkpoint("DO-NOT-ECHO-path-or-secret")
		_ = trace.sslOwnershipCheckpoint("DO-NOT-ECHO-path-or-secret")
		_ = trace.sslRemovalCheckpoint("DO-NOT-ECHO-path-or-secret")
		if sslMetadataDiagnosticName("DO-NOT-ECHO-path-or-secret") != "other-private-file" {
			t.Fatal("diagnostic file allowlist leaked input")
		}
		trace.fault("fixture", errors.New("DO-NOT-ECHO-native-error"))
	}
	_ = trace.checkpoint("before-file-publish")
	trace.serviceResult(FirstLaunchAgentStartResult{StartCommitted: true, ServicePending: true}, nil)
	trace.clientResult(FirstClientPreparation{}, nil)
	summary := trace.summary()
	if len(trace.events) != 64 || len(trace.faults) != 32 || strings.Contains(summary, "DO-NOT-ECHO") ||
		!strings.Contains(summary, "before-file-publish") || !strings.Contains(summary, "committed=true") ||
		len(summary) > 4096 || firstFixtureErrorCode(fmt.Errorf("DO-NOT-ECHO: %w", ErrStateLocked)) != "state-locked" {
		t.Fatal("fixture diagnostic bounds or redaction failed")
	}
}

type sslDiagnosticForwardingFixture struct {
	CheckpointStateDirectory
	publish    func(string, []byte, *FileStamp) error
	checkpoint func(string, []byte, *FileStamp, StateFileCheckpoint) error
	proof      func(string) (FileProof, error)
}

func (directory sslDiagnosticForwardingFixture) Publish(name string, data []byte, stamp *FileStamp) error {
	return directory.publish(name, data, stamp)
}

func (directory sslDiagnosticForwardingFixture) PublishCheckpoint(name string, data []byte, stamp *FileStamp, checkpoint StateFileCheckpoint) error {
	return directory.checkpoint(name, data, stamp, checkpoint)
}

func (directory sslDiagnosticForwardingFixture) ReadProof(name string) (FileProof, error) {
	return directory.proof(name)
}

func TestFirstFixtureSSLDiagnosticsForwardExactlyOnceWithoutChangingOutcomes(t *testing.T) {
	trace := &firstFixtureTrace{}
	data, stamp := []byte("fixture public bytes"), &FileStamp{Identity: "fixture public inode"}
	prepared := StatePreparedFile{Name: "fixture prepared file", Proof: FileProof{Exists: true, Identity: "fixture public inode"}}
	published, checkpointed, callbacks, reads := 0, 0, 0, 0
	callbackErr := errors.New("DO-NOT-ECHO-callback")
	nativeErr := errors.New("DO-NOT-ECHO-native")
	directory := sslMetadataDiagnosticDirectory{trace: trace, CheckpointStateDirectory: sslDiagnosticForwardingFixture{
		publish: func(name string, got []byte, before *FileStamp) error {
			published++
			if name != runtimeFile || len(got) != len(data) || &got[0] != &data[0] || before != stamp {
				t.Fatal("diagnostics changed publication input")
			}
			return nativeErr
		},
		checkpoint: func(name string, got []byte, before *FileStamp, checkpoint StateFileCheckpoint) error {
			checkpointed++
			if name != installationFile || len(got) != len(data) || &got[0] != &data[0] || before != stamp {
				t.Fatal("diagnostics changed checkpoint input")
			}
			if checkpoint == nil {
				return ErrUnsafePath // The native contract rejects a nil callback.
			}
			return checkpoint(prepared)
		},
		proof: func(name string) (FileProof, error) {
			reads++
			if name != initialPublicationFile {
				t.Fatal("diagnostics changed read input")
			}
			return prepared.Proof, nativeErr
		},
	}}
	if directory.Publish(runtimeFile, data, stamp) != nativeErr || published != 1 {
		t.Fatal("diagnostics repeated publication or replaced its error")
	}
	if directory.PublishCheckpoint(installationFile, data, stamp, nil) != ErrUnsafePath || checkpointed != 1 || callbacks != 0 {
		t.Fatal("diagnostics granted a missing callback or repeated publication")
	}
	if directory.PublishCheckpoint(installationFile, data, stamp, func(got StatePreparedFile) error {
		callbacks++
		if got != prepared {
			t.Fatal("diagnostics changed prepared proof")
		}
		return callbackErr
	}) != callbackErr || checkpointed != 2 || callbacks != 1 {
		t.Fatal("diagnostics repeated callback or replaced its error")
	}
	if proof, err := directory.ReadProof(initialPublicationFile); proof != prepared.Proof || err != nativeErr || reads != 1 {
		t.Fatal("diagnostics repeated read or replaced its result")
	}
	if strings.Contains(trace.summary(), "DO-NOT-ECHO") {
		t.Fatal("diagnostics leaked private errors")
	}
}
