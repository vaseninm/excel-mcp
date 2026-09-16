package operations_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

func TestJournalReserveDeduplicatesCanonicalArguments(t *testing.T) {
	journal := openJournal(t)
	identity := testIdentity("operation-1", "session-1", `{"sheet":"Sheet1","range":"A1"}`)

	status, created, err := journal.Reserve(identity)
	if err != nil || !created {
		t.Fatalf("first reserve = (%+v, %t, %v), want created", status, created, err)
	}

	duplicate := identity
	duplicate.Arguments = json.RawMessage(`{"range":"A1","sheet":"Sheet1"}`)
	status, created, err = journal.Reserve(duplicate)
	if err != nil || created {
		t.Fatalf("canonical duplicate reserve = (%+v, %t, %v), want existing", status, created, err)
	}
	if status.Record.OperationID != identity.OperationID || status.Record.Dispatch != operations.DispatchQueued {
		t.Fatalf("duplicate status = %+v, want queued original", status.Record)
	}
}

func TestJournalReserveRejectsConflictingIdentity(t *testing.T) {
	journal := openJournal(t)
	identity := testIdentity("operation-1", "session-1", `{"range":"A1"}`)
	if _, _, err := journal.Reserve(identity); err != nil {
		t.Fatalf("reserve = %v", err)
	}

	for _, test := range []struct {
		name string
		edit func(*operations.Identity)
	}{
		{name: "payload", edit: func(value *operations.Identity) { value.Arguments = json.RawMessage(`{"range":"B1"}`) }},
		{name: "session", edit: func(value *operations.Identity) {
			value.SessionID = "session-2"
			value.Correlation.SessionID = "session-2"
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			conflict := identity
			test.edit(&conflict)
			if _, _, err := journal.Reserve(conflict); !errors.Is(err, operations.ErrOperationConflict) {
				t.Fatalf("conflicting reserve error = %v, want ErrOperationConflict", err)
			}
		})
	}
}

func TestJournalPossiblyDispatchedIsDurableAndRecoveredUnknown(t *testing.T) {
	directory := privateDirectory(t)
	journal, err := operations.Open(operations.Config{Directory: directory})
	if err != nil {
		t.Fatalf("open journal = %v", err)
	}
	identity := testIdentity("operation-1", "session-1", `{}`)
	if _, _, err := journal.Reserve(identity); err != nil {
		t.Fatalf("reserve = %v", err)
	}
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatalf("mark possibly dispatched = %v", err)
	}
	status, err := journal.Status(identity.OperationID)
	if err != nil {
		t.Fatalf("status before restart = %v", err)
	}
	if status.Record.Dispatch != operations.DispatchPossiblyDispatched || status.Record.Execution != relay.ExecutionRunning {
		t.Fatalf("status before restart = %+v, want persisted running delivery", status.Record)
	}

	restarted, err := operations.Open(operations.Config{Directory: directory})
	if err != nil {
		t.Fatalf("restart journal = %v", err)
	}
	status, err = restarted.Status(identity.OperationID)
	if err != nil {
		t.Fatalf("status after restart = %v", err)
	}
	if status.Record.Dispatch != operations.DispatchPossiblyDispatched || status.Record.Execution != relay.ExecutionUnknown || status.Record.Outcome != relay.MutationUnknown {
		t.Fatalf("status after restart = %+v, want possibly-dispatched unknown", status.Record)
	}
}

func TestJournalTerminalResultSurvivesRestart(t *testing.T) {
	directory := privateDirectory(t)
	journal, err := operations.Open(operations.Config{Directory: directory})
	if err != nil {
		t.Fatalf("open journal = %v", err)
	}
	identity := testIdentity("operation-1", "session-1", `{}`)
	reserveAndDispatch(t, journal, identity)
	body := json.RawMessage(`{"result":"persisted"}`)
	completion := succeeded(body)
	recovery := operations.Recovery{State: "ready", SnapshotID: "snapshot-1", RestoreToken: "restore-token-1"}
	registerReadyRecovery(t, journal, identity, recovery)
	if disposition, err := journal.Complete(identity.OperationID, identity.Correlation, completion, body, recovery); err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("complete = (%s, %v), want applied", disposition, err)
	}

	restarted, err := operations.Open(operations.Config{Directory: directory})
	if err != nil {
		t.Fatalf("restart journal = %v", err)
	}
	status, err := restarted.Status(identity.OperationID)
	if err != nil {
		t.Fatalf("status = %v", err)
	}
	if status.Record.Dispatch != operations.DispatchTerminal || status.Record.Execution != relay.ExecutionSucceeded || !status.ResultAvailable || string(status.Body) != string(body) {
		t.Fatalf("restarted status = %+v body=%s, want terminal persisted result", status, status.Body)
	}
	encodedStatus, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("marshal status = %v", err)
	}
	if err := protocol.ValidateOperationStatus(encodedStatus); err != nil {
		t.Fatalf("validate public operation status = %v\n%s", err, encodedStatus)
	}
}

func TestJournalCompletionDeduplicatesAndRejectsConflict(t *testing.T) {
	journal := openJournal(t)
	identity := testIdentity("operation-1", "session-1", `{}`)
	reserveAndDispatch(t, journal, identity)
	body := json.RawMessage(`{"result":"one"}`)
	completion := succeeded(body)
	if disposition, err := journal.Complete(identity.OperationID, identity.Correlation, completion, body, operations.Recovery{}); err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("initial completion = (%s, %v), want applied", disposition, err)
	}
	if disposition, err := journal.Complete(identity.OperationID, identity.Correlation, completion, body, operations.Recovery{}); err != nil || disposition != relay.CompletionDuplicate {
		t.Fatalf("identical completion = (%s, %v), want duplicate", disposition, err)
	}

	conflictingBody := json.RawMessage(`{"result":"two"}`)
	if _, err := journal.Complete(identity.OperationID, identity.Correlation, succeeded(conflictingBody), conflictingBody, operations.Recovery{}); !errors.Is(err, operations.ErrCompletionConflict) {
		t.Fatalf("conflicting completion error = %v, want ErrCompletionConflict", err)
	}
	if _, err := journal.Complete(identity.OperationID, identity.Correlation, completion, body, operations.Recovery{State: "ready", SnapshotID: "different-snapshot", RestoreToken: "different-token"}); !errors.Is(err, operations.ErrCompletionConflict) {
		t.Fatalf("conflicting recovery error = %v, want ErrCompletionConflict", err)
	}
}

func TestJournalRejectsPayloadLikeRecoveryReason(t *testing.T) {
	journal := openJournal(t)
	identity := testIdentity("operation-secret-reason", "session-1", `{}`)
	identity.Recovery = operations.UnavailableRecovery("raw Office.js error: formula =SECRET()")
	if _, _, err := journal.Reserve(identity); !errors.Is(err, operations.ErrInvalidIdentity) {
		t.Fatalf("reserve error = %v, want invalid recovery reason", err)
	}
	if len(journal.Records()) != 0 {
		t.Fatal("invalid recovery reason was persisted")
	}
}

func TestJournalUnknownIDAndUnsafeFiles(t *testing.T) {
	t.Run("unknown id", func(t *testing.T) {
		journal := openJournal(t)
		if _, err := journal.Status("missing"); !errors.Is(err, operations.ErrOperationNotFound) {
			t.Fatalf("status missing = %v, want ErrOperationNotFound", err)
		}
	})

	t.Run("corrupt ledger", func(t *testing.T) {
		directory := privateDirectory(t)
		if err := os.WriteFile(filepath.Join(directory, "operations.json"), []byte(`{not-json`), 0o600); err != nil {
			t.Fatalf("write corrupt ledger = %v", err)
		}
		if _, err := operations.Open(operations.Config{Directory: directory}); !errors.Is(err, operations.ErrJournalCorrupt) {
			t.Fatalf("open corrupt journal = %v, want ErrJournalCorrupt", err)
		}
	})

	if runtime.GOOS != "windows" {
		t.Run("insecure directory", func(t *testing.T) {
			directory := privateDirectory(t)
			if err := os.Chmod(directory, 0o755); err != nil {
				t.Fatalf("chmod directory = %v", err)
			}
			if _, err := operations.Open(operations.Config{Directory: directory}); !errors.Is(err, operations.ErrInsecurePermissions) {
				t.Fatalf("open insecure directory = %v, want ErrInsecurePermissions", err)
			}
		})
	}
}

func TestJournalCreatesOwnerOnlyStateFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose POSIX owner mode bits")
	}
	directory := privateDirectory(t)
	journal, err := operations.Open(operations.Config{Directory: directory})
	if err != nil {
		t.Fatal(err)
	}
	identity := testIdentity("operation-permissions", "session-1", `{}`)
	reserveAndDispatch(t, journal, identity)
	body := json.RawMessage(`{"result":"stored"}`)
	if _, err := journal.Complete(identity.OperationID, identity.Correlation, succeeded(body), body, operations.Recovery{}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{directory, filepath.Join(directory, "results")} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Fatalf("directory %s mode = %o, want 700", path, info.Mode().Perm())
		}
	}
	entries, err := os.ReadDir(filepath.Join(directory, "results"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("result entries = (%d, %v)", len(entries), err)
	}
	for _, path := range []string{filepath.Join(directory, "operations.json"), filepath.Join(directory, "results", entries[0].Name())} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("file %s mode = %o, want 600", path, info.Mode().Perm())
		}
	}
}

func TestJournalLedgerNeverContainsInputsOrResultBody(t *testing.T) {
	directory := privateDirectory(t)
	journal, err := operations.Open(operations.Config{Directory: directory})
	if err != nil {
		t.Fatalf("open journal = %v", err)
	}
	identity := testIdentity("operation-1", "session-1", `{"formula":"=SUPER_SECRET_FORMULA()","code":"SUPER_SECRET_CODE","argument":"SUPER_SECRET_ARGUMENT"}`)
	reserveAndDispatch(t, journal, identity)
	body := json.RawMessage(`{"result":"SUPER_SECRET_RESULT"}`)
	if _, err := journal.Complete(identity.OperationID, identity.Correlation, succeeded(body), body, operations.Recovery{}); err != nil {
		t.Fatalf("complete = %v", err)
	}
	errorIdentity := testIdentity("operation-raw-error", "session-1", `{}`)
	reserveAndDispatch(t, journal, errorIdentity)
	errorBody := json.RawMessage(`{"error":{"message":"SUPER_SECRET_RAW_ERROR","details":{"formula":"=SECRET()"}}}`)
	errorDigest := sha256.Sum256(errorBody)
	failed := relay.Completion{Execution: relay.ExecutionFailed, Outcome: relay.MutationUnknown, PayloadDigest: hex.EncodeToString(errorDigest[:])}
	if _, err := journal.Complete(errorIdentity.OperationID, errorIdentity.Correlation, failed, errorBody, operations.Recovery{}); err != nil {
		t.Fatalf("complete error result = %v", err)
	}
	conflictingBody := json.RawMessage(`{"error":"SUPER_SECRET_CONFLICT_DIAGNOSTIC"}`)
	conflictingDigest := sha256.Sum256(conflictingBody)
	_, conflictErr := journal.Complete(errorIdentity.OperationID, errorIdentity.Correlation, relay.Completion{Execution: relay.ExecutionFailed, Outcome: relay.MutationUnknown, PayloadDigest: hex.EncodeToString(conflictingDigest[:])}, conflictingBody, operations.Recovery{})
	if !errors.Is(conflictErr, operations.ErrCompletionConflict) || strings.Contains(conflictErr.Error(), "SUPER_SECRET_CONFLICT_DIAGNOSTIC") {
		t.Fatalf("conflict diagnostic leaked body: %v", conflictErr)
	}
	ledger, err := os.ReadFile(filepath.Join(directory, "operations.json"))
	if err != nil {
		t.Fatalf("read ledger = %v", err)
	}
	for _, secret := range []string{"SUPER_SECRET_FORMULA", "SUPER_SECRET_CODE", "SUPER_SECRET_ARGUMENT", "SUPER_SECRET_RESULT", "SUPER_SECRET_RAW_ERROR", "SUPER_SECRET_CONFLICT_DIAGNOSTIC"} {
		if strings.Contains(string(ledger), secret) {
			t.Fatalf("ledger contains %q: %s", secret, ledger)
		}
	}
}

func TestJournalResultTTLDoesNotExtendOnStatusOrDuplicate(t *testing.T) {
	directory := privateDirectory(t)
	terminalTime := time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC)
	clock := newAtomicClock(terminalTime)
	j, err := operations.Open(operations.Config{
		Directory:        directory,
		Now:              clock.Now,
		ResultTTL:        time.Hour,
		ResultQuotaBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	identity := testIdentity("operation-ttl", "session-ttl", `{}`)
	reserveAndDispatch(t, j, identity)
	body := json.RawMessage(`{"result":"expires-from-first-terminal"}`)
	recovery := operations.Recovery{State: "ready", SnapshotID: "snapshot-ttl", RestoreToken: "restore-ttl"}
	registerReadyRecovery(t, j, identity, recovery)
	if disposition, err := j.Complete(identity.OperationID, identity.Correlation, succeeded(body), body, recovery); err != nil || disposition != relay.CompletionApplied {
		t.Fatalf("complete = (%s, %v)", disposition, err)
	}

	clock.Set(terminalTime.Add(30 * time.Minute))
	status, err := j.Status(identity.OperationID)
	if err != nil || !status.ResultAvailable || status.ResultExpired {
		t.Fatalf("half-life status = (%+v, %v)", status, err)
	}
	if disposition, err := j.Complete(identity.OperationID, identity.Correlation, succeeded(body), body, recovery); err != nil || disposition != relay.CompletionDuplicate {
		t.Fatalf("duplicate completion = (%s, %v)", disposition, err)
	}
	if got := j.Records()[0].TerminalAt; !got.Equal(terminalTime) {
		t.Fatalf("terminal time after duplicate = %s, want %s", got, terminalTime)
	}

	clock.Set(terminalTime.Add(time.Hour))
	status, err = j.Status(identity.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if status.ResultAvailable || !status.ResultExpired || status.Record.ResultDigest == "" || status.Record.Recovery != recovery {
		t.Fatalf("expired status = %+v", status)
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if err := protocol.ValidateOperationStatus(encoded); err != nil {
		t.Fatalf("expired protocol status = %v\n%s", err, encoded)
	}
	duplicateStatus, created, err := j.Reserve(identity)
	if err != nil || created || !duplicateStatus.ResultExpired {
		t.Fatalf("reserve expired duplicate = (%+v, %t, %v)", duplicateStatus, created, err)
	}
	if entries, err := os.ReadDir(filepath.Join(directory, "results")); err != nil || len(entries) != 0 {
		t.Fatalf("expired result files = (%d, %v)", len(entries), err)
	}
}

func TestJournalStartupCleanupExpiresBodyAndPreservesRecovery(t *testing.T) {
	directory := privateDirectory(t)
	terminalTime := time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC)
	j, err := operations.Open(operations.Config{Directory: directory, Now: func() time.Time { return terminalTime }})
	if err != nil {
		t.Fatal(err)
	}
	identity := testIdentity("operation-startup-expiry", "session-startup", `{}`)
	reserveAndDispatch(t, j, identity)
	body := json.RawMessage(`{"result":"sensitive workbook value"}`)
	recovery := operations.Recovery{State: "ready", SnapshotID: "snapshot-startup", RestoreToken: "restore-startup"}
	registerReadyRecovery(t, j, identity, recovery)
	if _, err := j.Complete(identity.OperationID, identity.Correlation, succeeded(body), body, recovery); err != nil {
		t.Fatal(err)
	}
	snapshotSentinel := filepath.Join(directory, "workbook-snapshot-sentinel")
	if err := os.WriteFile(snapshotSentinel, []byte("snapshot remains workbook-owned"), 0o600); err != nil {
		t.Fatal(err)
	}

	restarted, err := operations.Open(operations.Config{Directory: directory, Now: func() time.Time { return terminalTime.Add(operations.DefaultResultTTL) }})
	if err != nil {
		t.Fatal(err)
	}
	status, err := restarted.Status(identity.OperationID)
	if err != nil || status.ResultAvailable || !status.ResultExpired || status.Record.Recovery != recovery {
		t.Fatalf("startup-expired status = (%+v, %v)", status, err)
	}
	if _, err := os.Stat(snapshotSentinel); err != nil {
		t.Fatalf("cleanup touched snapshot sentinel: %v", err)
	}
	ledger, err := os.ReadFile(filepath.Join(directory, "operations.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ledger), "sensitive workbook value") {
		t.Fatalf("ledger retained result body: %s", ledger)
	}
}

func TestJournalQuotaEvictsOldestTerminalBodyOnly(t *testing.T) {
	directory := privateDirectory(t)
	start := time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC)
	clock := newAtomicClock(start)
	const quota = int64(1200)
	j, err := operations.Open(operations.Config{
		Directory:        directory,
		Now:              clock.Now,
		ResultTTL:        24 * time.Hour,
		ResultQuotaBytes: quota,
	})
	if err != nil {
		t.Fatal(err)
	}
	recovery := operations.Recovery{State: "ready", SnapshotID: "snapshot-quota", RestoreToken: "restore-quota"}
	identities := make([]operations.Identity, 3)
	for index := range identities {
		identities[index] = testIdentity("operation-quota-"+string(rune('a'+index)), "session-quota", `{}`)
		reserveAndDispatch(t, j, identities[index])
		registerReadyRecovery(t, j, identities[index], recovery)
		body := json.RawMessage(`{"result":"` + strings.Repeat(string(rune('a'+index)), 400) + `"}`)
		if _, err := j.Complete(identities[index].OperationID, identities[index].Correlation, succeeded(body), body, recovery); err != nil {
			t.Fatalf("complete %d: %v", index, err)
		}
		clock.Set(start.Add(time.Duration(index+1) * time.Minute))
	}

	oldest, err := j.Status(identities[0].OperationID)
	if err != nil || oldest.ResultAvailable || !oldest.ResultExpired || oldest.Record.Recovery != recovery {
		t.Fatalf("oldest status = (%+v, %v)", oldest, err)
	}
	for _, identity := range identities[1:] {
		status, err := j.Status(identity.OperationID)
		if err != nil || !status.ResultAvailable || status.ResultExpired {
			t.Fatalf("newer status for %s = (%+v, %v)", identity.OperationID, status, err)
		}
	}
	var activeBytes int64
	for _, record := range j.Records() {
		activeBytes += record.ResultSize
	}
	if activeBytes > quota {
		t.Fatalf("active result bytes = %d, quota = %d", activeBytes, quota)
	}
	duplicate, created, err := j.Reserve(identities[0])
	if err != nil || created || !duplicate.ResultExpired {
		t.Fatalf("evicted duplicate reserve = (%+v, %t, %v)", duplicate, created, err)
	}
}

func TestJournalPeriodicCleanupStopsWithContext(t *testing.T) {
	start := time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC)
	clock := newAtomicClock(start)
	j, err := operations.Open(operations.Config{
		Directory:        privateDirectory(t),
		Now:              clock.Now,
		ResultTTL:        time.Hour,
		ResultQuotaBytes: 1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	identity := testIdentity("operation-periodic", "session-periodic", `{}`)
	reserveAndDispatch(t, j, identity)
	body := json.RawMessage(`{"result":"periodic"}`)
	if _, err := j.Complete(identity.OperationID, identity.Correlation, succeeded(body), body, operations.Recovery{}); err != nil {
		t.Fatal(err)
	}
	clock.Set(start.Add(time.Hour))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- j.RunCleanup(ctx, 2*time.Millisecond) }()
	deadline := time.Now().Add(time.Second)
	for !j.Records()[0].ResultExpired && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !j.Records()[0].ResultExpired {
		cancel()
		t.Fatal("periodic cleanup did not expire result")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("cleanup runner returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cleanup runner did not stop after cancellation")
	}
}

type atomicClock struct {
	nanos atomic.Int64
}

func newAtomicClock(now time.Time) *atomicClock {
	clock := &atomicClock{}
	clock.Set(now)
	return clock
}

func (c *atomicClock) Now() time.Time {
	return time.Unix(0, c.nanos.Load()).UTC()
}

func (c *atomicClock) Set(now time.Time) {
	c.nanos.Store(now.UnixNano())
}

func openJournal(t *testing.T) *operations.Journal {
	t.Helper()
	journal, err := operations.Open(operations.Config{Directory: privateDirectory(t)})
	if err != nil {
		t.Fatalf("open journal = %v", err)
	}
	return journal
}

func privateDirectory(t *testing.T) string {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatalf("create private state directory = %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(directory, 0o700); err != nil {
			t.Fatalf("chmod private state directory = %v", err)
		}
	}
	return directory
}

func testIdentity(operationID, sessionID, arguments string) operations.Identity {
	return operations.Identity{
		OperationID: relay.OperationID(operationID),
		SessionID:   relay.SessionID(sessionID),
		Tool:        "set_range",
		Arguments:   json.RawMessage(arguments),
		Correlation: relay.Correlation{
			OperationID: relay.OperationID(operationID),
			SessionID:   relay.SessionID(sessionID),
			RequestID:   relay.RequestID("request-1"),
			Nonce:       relay.Nonce("nonce-1"),
			DeliveryID:  relay.DeliveryID("delivery-1"),
		},
	}
}

func reserveAndDispatch(t *testing.T, journal *operations.Journal, identity operations.Identity) {
	t.Helper()
	if _, created, err := journal.Reserve(identity); err != nil || !created {
		t.Fatalf("reserve = (created=%t, err=%v), want created", created, err)
	}
	if err := journal.MarkPossiblyDispatched(identity.OperationID, identity.Correlation); err != nil {
		t.Fatalf("mark possibly dispatched = %v", err)
	}
}

func registerReadyRecovery(t *testing.T, journal *operations.Journal, identity operations.Identity, recovery operations.Recovery) {
	t.Helper()
	snapshotDigest := sha256.Sum256([]byte("snapshot:" + string(identity.OperationID)))
	footprintDigest := sha256.Sum256([]byte("footprint:" + string(identity.OperationID)))
	snapshot := relay.RecoverySnapshotBinding{
		OperationKind: "set_range", SnapshotID: recovery.SnapshotID,
		SnapshotDigest: hex.EncodeToString(snapshotDigest[:]), FootprintDigest: hex.EncodeToString(footprintDigest[:]),
		RestoreToken: recovery.RestoreToken,
	}
	if err := journal.RegisterSnapshot(identity.OperationID, identity.Correlation, snapshot); err != nil {
		t.Fatalf("register snapshot = %v", err)
	}
	baselineDigest := sha256.Sum256([]byte("baseline:" + string(identity.OperationID)))
	if err := journal.RegisterBaseline(identity.OperationID, identity.Correlation, relay.RecoveryBaselineBinding{
		OperationKind: snapshot.OperationKind, SnapshotID: snapshot.SnapshotID,
		SnapshotDigest: snapshot.SnapshotDigest, FootprintDigest: snapshot.FootprintDigest,
		BaselineDigest: hex.EncodeToString(baselineDigest[:]), BaselineAttestation: "baseline-v1.payload.signature",
	}); err != nil {
		t.Fatalf("register baseline = %v", err)
	}
}

func succeeded(body []byte) relay.Completion {
	digest := sha256.Sum256(body)
	return relay.Completion{
		Execution:     relay.ExecutionSucceeded,
		Outcome:       relay.MutationApplied,
		PayloadDigest: hex.EncodeToString(digest[:]),
	}
}
