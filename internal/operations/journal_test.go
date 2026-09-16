package operations

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

func TestReserveCommitFailureDoesNotPublishIdentity(t *testing.T) {
	journal := openInternalJournal(t)
	diskErr := errors.New("disk unavailable")
	journal.writeFile = func(string, []byte, os.FileMode) error { return diskErr }
	if _, _, err := journal.Reserve(internalIdentity("operation-failed-reserve")); !errors.Is(err, diskErr) {
		t.Fatalf("reserve error = %v, want disk error", err)
	}
	if records := journal.Records(); len(records) != 0 {
		t.Fatalf("failed reserve published records: %+v", records)
	}
	if _, err := journal.Status("operation-failed-reserve"); !errors.Is(err, ErrOperationNotFound) {
		t.Fatalf("status error = %v, want not found", err)
	}
}

func TestDispatchCommitFailureLeavesOperationNotStarted(t *testing.T) {
	journal := openInternalJournal(t)
	identity := internalIdentity("operation-failed-dispatch")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	diskErr := errors.New("fsync failed")
	journal.writeFile = func(string, []byte, os.FileMode) error { return diskErr }
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); !errors.Is(err, diskErr) {
		t.Fatalf("dispatch error = %v, want disk error", err)
	}
	status, err := journal.Status(identity.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Dispatch != DispatchQueued || status.Record.Execution != relay.ExecutionNotStarted {
		t.Fatalf("failed dispatch status = %+v", status.Record)
	}
}

func TestRegisterSnapshotIsDurableIdempotentAndCarriesNoPayload(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "operations")
	journal, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime }})
	if err != nil {
		t.Fatal(err)
	}
	identity := internalIdentity("operation-snapshot")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatal(err)
	}
	if err := journal.RegisterSnapshot(identity.OperationID, identity.Correlation, testSnapshotBinding("snapshot-a", "opaque-token-a")); err != nil {
		t.Fatal(err)
	}
	if err := journal.RegisterSnapshot(identity.OperationID, identity.Correlation, testSnapshotBinding("snapshot-a", "opaque-token-a")); err != nil {
		t.Fatalf("idempotent registration = %v", err)
	}
	if err := journal.RegisterSnapshot(identity.OperationID, identity.Correlation, testSnapshotBinding("snapshot-b", "opaque-token-b")); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("conflicting registration = %v", err)
	}

	restarted, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime.Add(time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	status, err := restarted.Status(identity.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	want := (Recovery{State: "pending", SnapshotID: "snapshot-a", RestoreToken: "opaque-token-a", Reason: RecoveryReasonBaselinePending})
	if status.Record.Recovery != want {
		t.Fatalf("recovery = %+v, want %+v", status.Record.Recovery, want)
	}
	if status.Record.RecoveryReadiness != (RecoveryReadiness{Snapshot: true}) || !validSHA256Digest(status.Record.SnapshotDigest) || !validSHA256Digest(status.Record.FootprintDigest) || status.Record.BaselineDigest != "" || status.Record.BaselineAttestation != "" {
		t.Fatalf("snapshot readiness = %+v", status.Record)
	}
	if _, err := restarted.RecoveryBaselineAttestation(identity.OperationID, identity.SessionID, "snapshot-a", "opaque-token-a"); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("baseline lookup before registration = %v", err)
	}
	ledger, err := os.ReadFile(filepath.Join(directory, "operations.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ledger, []byte(`"values"`)) || bytes.Contains(ledger, []byte(`"formulas"`)) {
		t.Fatalf("ledger retained workbook payload: %s", ledger)
	}
}

func TestRegisterSnapshotCommitFailureDoesNotPublishRecovery(t *testing.T) {
	journal := openInternalJournal(t)
	identity := internalIdentity("operation-failed-snapshot")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatal(err)
	}
	diskErr := errors.New("snapshot fsync failed")
	journal.writeFile = func(string, []byte, os.FileMode) error { return diskErr }
	if err := journal.RegisterSnapshot(identity.OperationID, identity.Correlation, testSnapshotBinding("snapshot-a", "opaque-token-a")); !errors.Is(err, diskErr) {
		t.Fatalf("registration error = %v", err)
	}
	status, err := journal.Status(identity.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Recovery != UnavailableRecovery(RecoveryReasonSnapshotNotRegistered) {
		t.Fatalf("failed registration published recovery: %+v", status.Record.Recovery)
	}
}

func TestRegisterSnapshotAfterMarkUnknownRequiresCurrentCorrelation(t *testing.T) {
	journal := openInternalJournal(t)
	identity := internalIdentity("operation-unknown-snapshot")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatal(err)
	}
	if err := journal.MarkUnknown(identity.OperationID); err != nil {
		t.Fatal(err)
	}

	wrongCorrelation := identity.Correlation
	wrongCorrelation.DeliveryID = "delivery-other"
	if err := journal.RegisterSnapshot(identity.OperationID, wrongCorrelation, testSnapshotBinding("snapshot-a", "opaque-token-a")); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("mismatched correlation registration = %v, want conflict", err)
	}
	if err := journal.RegisterSnapshot(identity.OperationID, identity.Correlation, testSnapshotBinding("snapshot-a", "opaque-token-a")); err != nil {
		t.Fatalf("registration after unknown = %v", err)
	}
}

func TestRegisterSnapshotRejectsQueuedOperation(t *testing.T) {
	journal := openInternalJournal(t)
	identity := internalIdentity("operation-queued-snapshot")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := journal.RegisterSnapshot(identity.OperationID, identity.Correlation, testSnapshotBinding("snapshot-a", "opaque-token-a")); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("queued registration = %v, want conflict", err)
	}
}

func TestBaselineAndRestoreTransitionsAreDurableAndBound(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "operations")
	journal, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime }})
	if err != nil {
		t.Fatal(err)
	}
	identity := internalIdentity("operation-recovery-transitions")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatal(err)
	}
	if err := journal.RegisterSnapshot(identity.OperationID, identity.Correlation, testSnapshotBinding("snapshot-a", "opaque-token-a")); err != nil {
		t.Fatal(err)
	}
	if err := journal.RegisterBaseline(identity.OperationID, identity.Correlation, testBaselineBinding("snapshot-a", "not-a-digest")); !errors.Is(err, ErrInvalidIdentity) {
		t.Fatalf("invalid baseline digest error = %v", err)
	}
	baselineDigest := payloadDigest([]byte("typed baseline"))
	if err := journal.RegisterBaseline(identity.OperationID, identity.Correlation, testBaselineBinding("snapshot-a", baselineDigest)); err != nil {
		t.Fatal(err)
	}
	if err := journal.RegisterBaseline(identity.OperationID, identity.Correlation, testBaselineBinding("snapshot-a", baselineDigest)); err != nil {
		t.Fatalf("idempotent baseline registration = %v", err)
	}
	if err := journal.RegisterBaseline(identity.OperationID, identity.Correlation, testBaselineBinding("snapshot-a", payloadDigest([]byte("different baseline")))); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("conflicting baseline registration = %v", err)
	}

	recovery := Recovery{State: "ready", SnapshotID: "snapshot-a", RestoreToken: "opaque-token-a"}
	body := json.RawMessage(`{"written":true}`)
	completion := relay.Completion{Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied, PayloadDigest: payloadDigest(body)}
	if disposition, err := journal.Complete(identity.OperationID, identity.Correlation, completion, body, recovery); err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("complete = (%s, %v)", disposition, err)
	}

	restarted, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime.Add(time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	status, err := restarted.Status(identity.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Recovery != recovery || status.Record.RecoveryReadiness != (RecoveryReadiness{Snapshot: true, Baseline: true}) || status.Record.BaselineDigest != baselineDigest || status.Record.BaselineAttestation == "" {
		t.Fatalf("ready status = %+v", status.Record)
	}
	restoreIdentity := internalIdentity("operation-restore")
	restoreIdentity.Tool = "restore_operation"
	restoreIdentity.Arguments = json.RawMessage(`{"operation_id":"operation-restore","restore_token":"opaque-token-a"}`)
	restoreIdentity.Correlation.RequestID = "request-restore"
	restoreIdentity.Correlation.Nonce = "nonce-restore"
	restoreIdentity.Correlation.DeliveryID = "delivery-restore"
	if _, created, err := restarted.Reserve(restoreIdentity); err != nil || !created {
		t.Fatalf("reserve restore = (%t, %v)", created, err)
	}
	if err := restarted.MarkPossiblyDispatched(restoreIdentity.OperationID, restoreIdentity.Correlation); err != nil {
		t.Fatal(err)
	}
	if err := restarted.AuthorizeRestore(restoreIdentity.OperationID, restoreIdentity.Correlation, identity.OperationID, testAttestationClaims(identity.OperationID, "snapshot-a", baselineDigest), "snapshot-a", "opaque-token-a"); err != nil {
		t.Fatal(err)
	}
	afterAuthorization, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime.Add(2 * time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	if err := afterAuthorization.MarkRestored(identity.OperationID, "snapshot-a", "wrong-token", restoreIdentity.OperationID, restoreIdentity.Correlation); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("wrong-token restore = %v", err)
	}
	if err := afterAuthorization.MarkRestored(identity.OperationID, "snapshot-a", "opaque-token-a", restoreIdentity.OperationID, restoreIdentity.Correlation); err != nil {
		t.Fatal(err)
	}
	if err := afterAuthorization.MarkRestored(identity.OperationID, "snapshot-a", "opaque-token-a", restoreIdentity.OperationID, restoreIdentity.Correlation); err != nil {
		t.Fatalf("idempotent restored transition = %v", err)
	}
	status, err = afterAuthorization.Status(identity.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Recovery != (Recovery{State: "restored", SnapshotID: "snapshot-a"}) || status.Record.BaselineDigest != "" {
		t.Fatalf("restored status = %+v", status.Record)
	}
	restoreStatus, err := afterAuthorization.Status(restoreIdentity.OperationID)
	if err != nil || restoreStatus.Record.Recovery != (Recovery{State: "restored", SnapshotID: "snapshot-a"}) {
		t.Fatalf("staged restore status = (%+v, %v)", restoreStatus.Record, err)
	}
	restoreBody := json.RawMessage(`{"restored":true}`)
	restoreCompletion := relay.Completion{Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied, PayloadDigest: payloadDigest(restoreBody)}
	if _, err := afterAuthorization.Complete(restoreIdentity.OperationID, restoreIdentity.Correlation, restoreCompletion, restoreBody, restoreStatus.Record.Recovery); err != nil {
		t.Fatalf("complete restore = %v", err)
	}
}

func TestUnknownReadySourceCanBeRestoredWithoutBecomingRetryable(t *testing.T) {
	journal := openInternalJournal(t)
	source := internalIdentity("operation-unknown-ready-source")
	if _, created, err := journal.Reserve(source); err != nil || !created {
		t.Fatalf("reserve source = (%t, %v)", created, err)
	}
	if err := journal.MarkPossiblyDispatched(source.OperationID, source.Correlation); err != nil {
		t.Fatal(err)
	}
	const token = "opaque-token-unknown-ready"
	if err := journal.RegisterSnapshot(source.OperationID, source.Correlation, testSnapshotBinding("snapshot-unknown-ready", token)); err != nil {
		t.Fatal(err)
	}
	if err := journal.RegisterBaseline(source.OperationID, source.Correlation, testBaselineBinding("snapshot-unknown-ready", payloadDigest([]byte("actual partial baseline")))); err != nil {
		t.Fatal(err)
	}

	restore := internalIdentity("operation-restore-unknown-ready")
	restore.Tool = "restore_operation"
	restore.Arguments = json.RawMessage(`{"operation_id":"operation-restore-unknown-ready","restore_token":"opaque-token-unknown-ready"}`)
	restore.Correlation.RequestID = "request-restore-unknown-ready"
	restore.Correlation.Nonce = "nonce-restore-unknown-ready"
	restore.Correlation.DeliveryID = "delivery-restore-unknown-ready"
	if _, created, err := journal.Reserve(restore); err != nil || !created {
		t.Fatalf("reserve restore = (%t, %v)", created, err)
	}
	if err := journal.MarkPossiblyDispatched(restore.OperationID, restore.Correlation); err != nil {
		t.Fatal(err)
	}
	if err := journal.AuthorizeRestore(restore.OperationID, restore.Correlation, source.OperationID, testAttestationClaims(source.OperationID, "snapshot-unknown-ready", payloadDigest([]byte("actual partial baseline"))), "snapshot-unknown-ready", token); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("running source authorization = %v, want conflict", err)
	}
	if err := journal.MarkUnknown(source.OperationID); err != nil {
		t.Fatal(err)
	}
	if err := journal.AuthorizeRestore(restore.OperationID, restore.Correlation, source.OperationID, testAttestationClaims(source.OperationID, "snapshot-unknown-ready", payloadDigest([]byte("actual partial baseline"))), "snapshot-unknown-ready", token); err != nil {
		t.Fatalf("authorize unknown/ready source: %v", err)
	}
	if err := journal.MarkRestored(source.OperationID, "snapshot-unknown-ready", token, restore.OperationID, restore.Correlation); err != nil {
		t.Fatalf("mark unknown/ready source restored: %v", err)
	}
	status, err := journal.Status(source.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Dispatch != DispatchPossiblyDispatched || status.Record.Execution != relay.ExecutionUnknown || status.Record.Outcome != relay.MutationUnknown || status.Record.Recovery != (Recovery{State: "restored", SnapshotID: "snapshot-unknown-ready"}) || status.Record.BaselineDigest != "" || status.ResultAvailable {
		t.Fatalf("restored unknown source status = %+v", status)
	}
}

func TestRegisterBaselineAfterMarkUnknownRequiresCurrentCorrelation(t *testing.T) {
	journal := openInternalJournal(t)
	identity := internalIdentity("operation-unknown-baseline")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatal(err)
	}
	if err := journal.RegisterSnapshot(identity.OperationID, identity.Correlation, testSnapshotBinding("snapshot-a", "opaque-token-a")); err != nil {
		t.Fatal(err)
	}
	if err := journal.MarkUnknown(identity.OperationID); err != nil {
		t.Fatal(err)
	}

	baselineDigest := payloadDigest([]byte("typed baseline"))
	wrongCorrelation := identity.Correlation
	wrongCorrelation.DeliveryID = "delivery-other"
	if err := journal.RegisterBaseline(identity.OperationID, wrongCorrelation, testBaselineBinding("snapshot-a", baselineDigest)); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("mismatched correlation baseline = %v, want conflict", err)
	}
	if err := journal.RegisterBaseline(identity.OperationID, identity.Correlation, testBaselineBinding("snapshot-a", baselineDigest)); err != nil {
		t.Fatalf("baseline after unknown = %v", err)
	}
}

func TestRegisterBaselineRejectsQueuedOperation(t *testing.T) {
	journal := openInternalJournal(t)
	identity := internalIdentity("operation-queued-baseline")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := journal.RegisterBaseline(identity.OperationID, identity.Correlation, testBaselineBinding("snapshot-a", payloadDigest([]byte("typed baseline")))); !errors.Is(err, ErrOperationConflict) {
		t.Fatalf("queued baseline = %v, want conflict", err)
	}
}

func TestCompletionCannotInventReadyRecovery(t *testing.T) {
	journal := openInternalJournal(t)
	identity := internalIdentity("operation-unregistered-ready")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"written":true}`)
	completion := relay.Completion{Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied, PayloadDigest: payloadDigest(body)}
	_, err := journal.Complete(identity.OperationID, identity.Correlation, completion, body, Recovery{State: "ready", SnapshotID: "snapshot-a", RestoreToken: "opaque-token-a"})
	if !errors.Is(err, ErrCompletionConflict) {
		t.Fatalf("unregistered ready completion error = %v", err)
	}
}

func TestBlockedCompletionMustMatchDurablePendingRecovery(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		recovery Recovery
		wantErr  bool
	}{
		{
			name:     "exact registered binding",
			recovery: Recovery{State: "blocked", SnapshotID: "snapshot-a", RestoreToken: "opaque-token-a", Reason: RecoveryReasonBaselineUnverified},
		},
		{
			name:     "different snapshot",
			recovery: Recovery{State: "blocked", SnapshotID: "snapshot-b", RestoreToken: "opaque-token-a", Reason: RecoveryReasonBaselineUnverified},
			wantErr:  true,
		},
		{
			name:     "different token",
			recovery: Recovery{State: "blocked", SnapshotID: "snapshot-a", RestoreToken: "opaque-token-b", Reason: RecoveryReasonBaselineUnverified},
			wantErr:  true,
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			journal := openInternalJournal(t)
			identity := internalIdentity("operation-blocked")
			if _, created, err := journal.Reserve(identity); err != nil || !created {
				t.Fatalf("reserve = (%t, %v)", created, err)
			}
			if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
				t.Fatal(err)
			}
			if err := journal.RegisterSnapshot(identity.OperationID, identity.Correlation, testSnapshotBinding("snapshot-a", "opaque-token-a")); err != nil {
				t.Fatal(err)
			}
			body := json.RawMessage(`{"code":"OFFICEJS_ERROR","message":"baseline unavailable"}`)
			completion := relay.Completion{Execution: relay.ExecutionFailed, Outcome: relay.MutationUnknown, PayloadDigest: payloadDigest(body)}
			_, err := journal.Complete(identity.OperationID, identity.Correlation, completion, body, testCase.recovery)
			if testCase.wantErr {
				if !errors.Is(err, ErrCompletionConflict) {
					t.Fatalf("completion error = %v, want conflict", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			status, err := journal.Status(identity.OperationID)
			if err != nil || status.Record.Recovery != testCase.recovery {
				t.Fatalf("blocked status = (%+v, %v)", status.Record.Recovery, err)
			}
			encoded, err := json.Marshal(status)
			if err != nil || protocol.ValidateOperationStatus(encoded) != nil {
				t.Fatalf("public blocked status = %s, encode=%v validate=%v", encoded, err, protocol.ValidateOperationStatus(encoded))
			}
		})
	}
}

func TestBodyOrphanCannotBeReplacedByConflictingCompletion(t *testing.T) {
	journal := openInternalJournal(t)
	identity := internalIdentity("operation-orphan")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatal(err)
	}
	realWrite := journal.writeFile
	ledgerErr := errors.New("ledger rename failed")
	journal.writeFile = func(path string, data []byte, mode os.FileMode) error {
		if path == journal.ledgerPath {
			return ledgerErr
		}
		return realWrite(path, data, mode)
	}
	firstBody := json.RawMessage(`{"result":"first"}`)
	firstCompletion := relay.Completion{Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied, PayloadDigest: payloadDigest(firstBody)}
	if _, err := journal.Complete(identity.OperationID, identity.Correlation, firstCompletion, firstBody, Recovery{}); !errors.Is(err, ledgerErr) {
		t.Fatalf("first completion error = %v, want ledger failure", err)
	}
	secondBody := json.RawMessage(`{"result":"conflict"}`)
	secondCompletion := relay.Completion{Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied, PayloadDigest: payloadDigest(secondBody)}
	if _, err := journal.Complete(identity.OperationID, identity.Correlation, secondCompletion, secondBody, Recovery{}); !errors.Is(err, ErrCompletionConflict) {
		t.Fatalf("conflicting orphan completion error = %v", err)
	}
	journal.writeFile = realWrite
	if disposition, err := journal.Complete(identity.OperationID, identity.Correlation, firstCompletion, firstBody, Recovery{}); err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("retry original completion = (%s, %v)", disposition, err)
	}
}

func TestRestartAfterBodyWriteBeforeLedgerCommitAcceptsOnlyOriginalResult(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "operations")
	journal, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime }})
	if err != nil {
		t.Fatal(err)
	}
	identity := internalIdentity("operation-orphan-restart")
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatal(err)
	}
	realWrite := journal.writeFile
	journal.writeFile = func(path string, data []byte, mode os.FileMode) error {
		if path == journal.ledgerPath {
			return errors.New("simulated crash before ledger commit")
		}
		return realWrite(path, data, mode)
	}
	body := json.RawMessage(`{"result":"survives-crash-window"}`)
	completion := relay.Completion{Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied, PayloadDigest: payloadDigest(body)}
	if _, err := journal.Complete(identity.OperationID, identity.Correlation, completion, body, Recovery{}); err == nil {
		t.Fatal("completion unexpectedly committed ledger")
	}

	restarted, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime.Add(time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	status, err := restarted.Status(identity.OperationID)
	if err != nil || status.Record.Execution != relay.ExecutionUnknown || status.ResultAvailable {
		t.Fatalf("status after crash window = (%+v, %v)", status, err)
	}
	conflictBody := json.RawMessage(`{"result":"different"}`)
	conflict := relay.Completion{Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied, PayloadDigest: payloadDigest(conflictBody)}
	if _, err := restarted.Complete(identity.OperationID, identity.Correlation, conflict, conflictBody, Recovery{}); !errors.Is(err, ErrCompletionConflict) {
		t.Fatalf("conflicting late result error = %v", err)
	}
	if disposition, err := restarted.Complete(identity.OperationID, identity.Correlation, completion, body, Recovery{}); err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("original late result = (%s, %v)", disposition, err)
	}
}

func TestStartupCleanupExpiresCrashOrphanWithoutDroppingDedupRecord(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "operations")
	j, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime }, ResultTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	identity := internalIdentity("operation-orphan-expiry")
	if _, created, err := j.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := j.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatal(err)
	}
	realWrite := j.writeFile
	j.writeFile = func(path string, data []byte, mode os.FileMode) error {
		if path == j.ledgerPath {
			return errors.New("simulated terminal ledger failure")
		}
		return realWrite(path, data, mode)
	}
	body := json.RawMessage(`{"result":"orphan-secret"}`)
	completion := relay.Completion{Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied, PayloadDigest: payloadDigest(body)}
	if _, err := j.Complete(identity.OperationID, identity.Correlation, completion, body, Recovery{}); err == nil {
		t.Fatal("completion unexpectedly committed")
	}
	ref := bodyReference(identity.OperationID)
	orphanPath := filepath.Join(directory, "results", ref)
	old := testTime.Add(-2 * time.Hour)
	if err := os.Chtimes(orphanPath, old, old); err != nil {
		t.Fatal(err)
	}

	restarted, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime }, ResultTTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphanPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("orphan stat error = %v, want not exist", err)
	}
	status, err := restarted.Status(identity.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Execution != relay.ExecutionUnknown || status.ResultAvailable || status.ResultExpired {
		t.Fatalf("dedup status after orphan cleanup = %+v", status)
	}
}

func TestCleanupCommitFailureKeepsReferencedBody(t *testing.T) {
	j := openInternalJournal(t)
	identity := internalIdentity("operation-cleanup-commit-failure")
	if _, created, err := j.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (%t, %v)", created, err)
	}
	if err := j.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"result":"must-remain-referenced"}`)
	completion := relay.Completion{Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied, PayloadDigest: payloadDigest(body)}
	if _, err := j.Complete(identity.OperationID, identity.Correlation, completion, body, Recovery{}); err != nil {
		t.Fatal(err)
	}
	realWrite := j.writeFile
	diskErr := errors.New("cleanup ledger unavailable")
	j.writeFile = func(path string, data []byte, mode os.FileMode) error {
		if path == j.ledgerPath {
			return diskErr
		}
		return realWrite(path, data, mode)
	}
	if _, err := j.Cleanup(testTime.Add(DefaultResultTTL)); !errors.Is(err, diskErr) {
		t.Fatalf("cleanup error = %v, want disk error", err)
	}
	record := j.Records()[0]
	if record.ResultExpired || record.ResultRef == "" {
		t.Fatalf("failed cleanup published ledger change: %+v", record)
	}
	if _, err := os.Stat(filepath.Join(j.resultsDir, record.ResultRef)); err != nil {
		t.Fatalf("failed cleanup removed referenced body: %v", err)
	}
}

func TestCorruptTerminalResultReferenceCannotEscapeDirectory(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "operations")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	record := Record{
		OperationID:  "operation-corrupt",
		SessionID:    "session-a",
		Tool:         "set_range",
		Fingerprint:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Dispatch:     DispatchTerminal,
		Execution:    relay.ExecutionSucceeded,
		Outcome:      relay.MutationApplied,
		Correlation:  relay.Correlation{OperationID: "operation-corrupt", SessionID: "session-a", RequestID: "request-a", Nonce: "nonce-a", DeliveryID: "delivery-a"},
		CreatedAt:    testTime,
		UpdatedAt:    testTime,
		ResultDigest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		ResultKind:   BodyResult,
		ResultRef:    "../../outside.json",
		Recovery:     UnavailableRecovery(RecoveryReasonNotSupported),
	}
	data, err := json.Marshal(ledgerFile{Version: formatVersion, Operations: map[string]Record{string(record.OperationID): record}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "operations.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(Config{Directory: directory}); !errors.Is(err, ErrJournalCorrupt) {
		t.Fatalf("open error = %v, want corrupt journal", err)
	}
}

func TestOpenMigratesLegacyUnsignedRecoveryToBlocked(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "operations")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	record := Record{
		OperationID: "operation-legacy", SessionID: "session-a", Tool: "set_range",
		Fingerprint: payloadDigest([]byte("legacy-fingerprint")), Dispatch: DispatchPossiblyDispatched,
		Execution: relay.ExecutionRunning, Outcome: relay.MutationUnknown,
		Correlation: relay.Correlation{OperationID: "operation-legacy", SessionID: "session-a", RequestID: "request-a", Nonce: "nonce-a", DeliveryID: "delivery-a"},
		CreatedAt:   testTime, UpdatedAt: testTime,
		Recovery: Recovery{State: "pending", SnapshotID: "snapshot-legacy", RestoreToken: "restore-v1.legacy.signature", Reason: RecoveryReasonBaselinePending},
	}
	data, err := json.Marshal(ledgerFile{Version: formatVersion, Operations: map[string]Record{string(record.OperationID): record}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "operations.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	journal, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime.Add(time.Minute) }})
	if err != nil {
		t.Fatal(err)
	}
	status, err := journal.Status(record.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Record.Recovery != (Recovery{State: "blocked", SnapshotID: "snapshot-legacy", RestoreToken: "restore-v1.legacy.signature", Reason: RecoveryReasonBaselineUnverified}) || status.Record.RecoveryReadiness != (RecoveryReadiness{}) {
		t.Fatalf("migrated legacy recovery = %+v", status.Record)
	}
	if _, err := Open(Config{Directory: directory, Now: func() time.Time { return testTime.Add(2 * time.Minute) }}); err != nil {
		t.Fatalf("reopen migrated journal: %v", err)
	}
}

func testSnapshotBinding(snapshotID, restoreToken string) relay.RecoverySnapshotBinding {
	return relay.RecoverySnapshotBinding{
		OperationKind:   "set_range",
		SnapshotID:      snapshotID,
		SnapshotDigest:  payloadDigest([]byte("snapshot:" + snapshotID)),
		FootprintDigest: payloadDigest([]byte("footprint:" + snapshotID)),
		RestoreToken:    restoreToken,
	}
}

func testBaselineBinding(snapshotID, baselineDigest string) relay.RecoveryBaselineBinding {
	snapshot := testSnapshotBinding(snapshotID, "unused")
	return relay.RecoveryBaselineBinding{
		OperationKind:       snapshot.OperationKind,
		SnapshotID:          snapshotID,
		SnapshotDigest:      snapshot.SnapshotDigest,
		FootprintDigest:     snapshot.FootprintDigest,
		BaselineDigest:      baselineDigest,
		BaselineAttestation: "baseline-v1.payload.signature",
	}
}

func testAttestationClaims(operationID relay.OperationID, snapshotID, baselineDigest string) relay.BaselineAttestationClaims {
	binding := testBaselineBinding(snapshotID, baselineDigest)
	return relay.BaselineAttestationClaims{
		SessionID: "session-a", SourceOperationID: string(operationID), OperationKind: binding.OperationKind,
		SnapshotID: snapshotID, SnapshotDigest: binding.SnapshotDigest, FootprintDigest: binding.FootprintDigest,
		BaselineDigest: baselineDigest,
	}
}

var testTime = time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)

func openInternalJournal(t *testing.T) *Journal {
	t.Helper()
	journal, err := Open(Config{Directory: filepath.Join(t.TempDir(), "operations"), Now: func() time.Time { return testTime }})
	if err != nil {
		t.Fatal(err)
	}
	return journal
}

func internalIdentity(operationID string) Identity {
	return Identity{
		OperationID: relay.OperationID(operationID),
		SessionID:   "session-a",
		Tool:        "set_range",
		Arguments:   json.RawMessage(`{"range":"A1","values":[[1]]}`),
		Correlation: relay.Correlation{OperationID: relay.OperationID(operationID), SessionID: "session-a", RequestID: "request-a", Nonce: "nonce-a", DeliveryID: "delivery-a"},
	}
}
