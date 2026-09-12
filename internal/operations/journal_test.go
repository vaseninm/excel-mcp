package operations

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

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
