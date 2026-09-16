// Package operations persists mutation identity and outcome independently of
// transport requests. The ledger never stores tool arguments or result bodies.
package operations

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"excel-mcp/internal/relay"
)

const formatVersion = 1

const (
	DefaultResultTTL       = 24 * time.Hour
	DefaultResultQuota     = int64(256 << 20)
	DefaultCleanupInterval = 15 * time.Minute
)

const (
	RecoveryReasonSnapshotNotRegistered = "snapshot_not_registered"
	RecoveryReasonSnapshotPending       = "snapshot_pending"
	RecoveryReasonBaselinePending       = "baseline_pending"
	RecoveryReasonBaselineUnverified    = "baseline_unverified"
	RecoveryReasonRestoreBlocked        = "restore_blocked"
	RecoveryReasonNotSupported          = "recovery_not_supported"
)

var (
	ErrInvalidIdentity     = errors.New("invalid operation identity")
	ErrOperationNotFound   = errors.New("operation not found")
	ErrOperationConflict   = errors.New("operation id conflict")
	ErrCompletionConflict  = errors.New("operation completion conflict")
	ErrJournalCorrupt      = errors.New("operation journal corrupt")
	ErrInsecurePermissions = errors.New("operation journal permissions are not owner-only")
)

type DispatchState string

const (
	DispatchQueued             DispatchState = "queued"
	DispatchPossiblyDispatched DispatchState = "possibly_dispatched"
	DispatchTerminal           DispatchState = "terminal"
)

type BodyKind string

const (
	BodyResult BodyKind = "result"
	BodyError  BodyKind = "error"
)

type Recovery struct {
	State        string `json:"state"`
	SnapshotID   string `json:"snapshot_id,omitempty"`
	RestoreToken string `json:"restore_token,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

type RecoveryReadiness struct {
	Snapshot bool `json:"snapshot"`
	Baseline bool `json:"baseline"`
}

func UnavailableRecovery(reason string) Recovery {
	return Recovery{State: "unavailable", Reason: reason}
}

type Identity struct {
	OperationID relay.OperationID
	SessionID   relay.SessionID
	Tool        string
	Arguments   json.RawMessage
	Correlation relay.Correlation
	Recovery    Recovery
}

// Record is the durable, payload-free deduplication ledger entry.
type Record struct {
	OperationID              relay.OperationID     `json:"operation_id"`
	SessionID                relay.SessionID       `json:"session"`
	Tool                     string                `json:"tool"`
	Fingerprint              string                `json:"fingerprint"`
	Dispatch                 DispatchState         `json:"dispatch_state"`
	Execution                relay.ExecutionState  `json:"execution_state"`
	Outcome                  relay.MutationOutcome `json:"mutation_outcome"`
	Correlation              relay.Correlation     `json:"correlation"`
	CreatedAt                time.Time             `json:"created_at"`
	UpdatedAt                time.Time             `json:"updated_at"`
	TerminalAt               time.Time             `json:"terminal_at,omitempty"`
	ResultDigest             string                `json:"result_digest,omitempty"`
	ResultKind               BodyKind              `json:"result_kind,omitempty"`
	ResultRef                string                `json:"result_ref,omitempty"`
	ResultSize               int64                 `json:"result_size,omitempty"`
	ResultExpired            bool                  `json:"result_expired,omitempty"`
	Recovery                 Recovery              `json:"recovery"`
	RecoveryReadiness        RecoveryReadiness     `json:"recovery_readiness"`
	SnapshotDigest           string                `json:"snapshot_digest,omitempty"`
	FootprintDigest          string                `json:"footprint_digest,omitempty"`
	BaselineDigest           string                `json:"baseline_digest,omitempty"`
	BaselineAttestation      string                `json:"baseline_attestation,omitempty"`
	RestoreSourceOperationID relay.OperationID     `json:"restore_source_operation_id,omitempty"`
	RestoreTokenDigest       string                `json:"restore_token_digest,omitempty"`
}

// Status is returned without contacting Excel. Body is loaded from the
// separate result store and is never embedded in the ledger.
type Status struct {
	Record          Record
	ResultAvailable bool
	ResultExpired   bool
	Body            json.RawMessage
}

// MarshalJSON emits the public operation_status shape. It deliberately omits
// fingerprint and transport correlation metadata.
func (s Status) MarshalJSON() ([]byte, error) {
	value := map[string]any{
		"operation_id":     s.Record.OperationID,
		"session":          s.Record.SessionID,
		"tool":             s.Record.Tool,
		"execution_state":  s.Record.Execution,
		"mutation_outcome": s.Record.Outcome,
		"recovery":         s.Record.Recovery,
		"retry_safe":       s.Record.Execution == relay.ExecutionNotStarted,
		"result_available": s.ResultAvailable,
		"result_expired":   s.ResultExpired,
	}
	if s.ResultAvailable {
		if s.Record.ResultKind == BodyResult {
			value["result"] = json.RawMessage(s.Body)
		} else {
			value["error"] = json.RawMessage(s.Body)
		}
	}
	return json.Marshal(value)
}

type Config struct {
	Directory        string
	Now              func() time.Time
	ResultTTL        time.Duration
	ResultQuotaBytes int64
}

type Store interface {
	Lookup(Identity) (Status, bool, error)
	Reserve(Identity) (Status, bool, error)
	MarkPossiblyDispatched(relay.OperationID, relay.Correlation) error
	RegisterSnapshot(relay.OperationID, relay.Correlation, relay.RecoverySnapshotBinding) error
	RegisterBaseline(relay.OperationID, relay.Correlation, relay.RecoveryBaselineBinding) error
	RecoveryBaselineAttestation(relay.OperationID, relay.SessionID, string, string) (string, error)
	AuthorizeRestore(relay.OperationID, relay.Correlation, relay.OperationID, relay.BaselineAttestationClaims, string, string) error
	MarkRestored(relay.OperationID, string, string, relay.OperationID, relay.Correlation) error
	MarkUnknown(relay.OperationID) error
	Complete(relay.OperationID, relay.Correlation, relay.Completion, json.RawMessage, Recovery) (relay.CompletionDisposition, error)
	Status(relay.OperationID) (Status, error)
}

// AuthorizeRestore durably binds a verified source token to the exact
// restore_operation identity. Storing only the token digest makes a lost HTTP
// ACK safely retryable, including after relay restart, without persisting the
// bearer token itself.
func (j *Journal) AuthorizeRestore(restoreOperationID relay.OperationID, restoreCorrelation relay.Correlation, sourceOperationID relay.OperationID, attestation relay.BaselineAttestationClaims, snapshotID, restoreToken string) error {
	if restoreOperationID == "" || sourceOperationID == "" || restoreOperationID == sourceOperationID || snapshotID == "" || restoreToken == "" {
		return fmt.Errorf("%w: invalid restore authorization", ErrInvalidIdentity)
	}
	tokenDigest := payloadDigest([]byte(restoreToken))
	j.mu.Lock()
	defer j.mu.Unlock()
	source, ok := j.ledger.Operations[string(sourceOperationID)]
	if !ok {
		return fmt.Errorf("%w: %s", ErrOperationNotFound, sourceOperationID)
	}
	restore, ok := j.ledger.Operations[string(restoreOperationID)]
	if !ok {
		return fmt.Errorf("%w: %s", ErrOperationNotFound, restoreOperationID)
	}
	if !sourceReadyForRestore(source) || source.SessionID != restoreCorrelation.SessionID || source.Tool != attestation.OperationKind || source.Recovery.State != "ready" || source.Recovery.SnapshotID != snapshotID || source.Recovery.RestoreToken != restoreToken || !recoveryBindingMatches(source, attestation) {
		return fmt.Errorf("%w: source recovery is not ready", ErrOperationConflict)
	}
	if !sameCorrelation(restore.Correlation, restoreCorrelation) || restore.SessionID != source.SessionID || restore.Tool != "restore_operation" || restore.Dispatch != DispatchPossiblyDispatched || (restore.Execution != relay.ExecutionRunning && restore.Execution != relay.ExecutionUnknown) || !restoreFingerprintMatches(restore, restoreToken) {
		return fmt.Errorf("%w: restore operation %s is not authorized", ErrOperationConflict, restoreOperationID)
	}
	if restore.RestoreSourceOperationID != "" || restore.RestoreTokenDigest != "" {
		if restore.RestoreSourceOperationID == sourceOperationID && restore.RestoreTokenDigest == tokenDigest {
			return nil
		}
		return fmt.Errorf("%w: restore operation %s has another binding", ErrOperationConflict, restoreOperationID)
	}
	restore.RestoreSourceOperationID = sourceOperationID
	restore.RestoreTokenDigest = tokenDigest
	restore.UpdatedAt = j.now().UTC()
	return j.replaceRecord(restore)
}

// RegisterSnapshot durably binds the host-issued restore token and opaque
// workbook snapshot reference before the Add-in may begin its target mutation.
// The snapshot payload itself is never persisted in this journal.
func (j *Journal) RegisterSnapshot(operationID relay.OperationID, correlation relay.Correlation, binding relay.RecoverySnapshotBinding) error {
	recovery := Recovery{
		State:        "pending",
		SnapshotID:   binding.SnapshotID,
		RestoreToken: binding.RestoreToken,
		Reason:       RecoveryReasonBaselinePending,
	}
	if err := validateRecovery(recovery); err != nil || !supportedRecoveryTool(binding.OperationKind) || !validSHA256Digest(binding.SnapshotDigest) || !validSHA256Digest(binding.FootprintDigest) {
		if err == nil {
			err = fmt.Errorf("%w: invalid snapshot recovery binding", ErrInvalidIdentity)
		}
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	record, ok := j.ledger.Operations[string(operationID)]
	if !ok {
		return fmt.Errorf("%w: %s", ErrOperationNotFound, operationID)
	}
	if !sameCorrelation(record.Correlation, correlation) {
		return fmt.Errorf("%w: correlation for %s", ErrOperationConflict, operationID)
	}
	if record.Dispatch != DispatchPossiblyDispatched || (record.Execution != relay.ExecutionRunning && record.Execution != relay.ExecutionUnknown) {
		return fmt.Errorf("%w: operation %s is %s/%s", ErrOperationConflict, operationID, record.Dispatch, record.Execution)
	}
	if record.Tool != binding.OperationKind {
		return fmt.Errorf("%w: recovery operation kind does not match %s", ErrOperationConflict, operationID)
	}
	if record.Recovery == recovery {
		if record.RecoveryReadiness == (RecoveryReadiness{Snapshot: true}) && record.SnapshotDigest == binding.SnapshotDigest && record.FootprintDigest == binding.FootprintDigest {
			return nil
		}
		return fmt.Errorf("%w: snapshot binding differs for %s", ErrOperationConflict, operationID)
	}
	if record.Recovery != UnavailableRecovery(RecoveryReasonSnapshotNotRegistered) {
		return fmt.Errorf("%w: snapshot already registered for %s", ErrOperationConflict, operationID)
	}
	record.Recovery = recovery
	record.RecoveryReadiness = RecoveryReadiness{Snapshot: true}
	record.SnapshotDigest = binding.SnapshotDigest
	record.FootprintDigest = binding.FootprintDigest
	record.UpdatedAt = j.now().UTC()
	return j.replaceRecord(record)
}

// RegisterBaseline durably records that the Add-in captured and round-trip
// verified the actual post-mutation footprint while it still held the mutation
// queue. The baseline payload remains workbook-owned; only its host-computed
// digest is retained in the ledger.
func (j *Journal) RegisterBaseline(operationID relay.OperationID, correlation relay.Correlation, binding relay.RecoveryBaselineBinding) error {
	if binding.SnapshotID == "" || !supportedRecoveryTool(binding.OperationKind) || !validSHA256Digest(binding.SnapshotDigest) || !validSHA256Digest(binding.FootprintDigest) || !validSHA256Digest(binding.BaselineDigest) || binding.BaselineAttestation == "" {
		return fmt.Errorf("%w: complete baseline binding is required", ErrInvalidIdentity)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	record, ok := j.ledger.Operations[string(operationID)]
	if !ok {
		return fmt.Errorf("%w: %s", ErrOperationNotFound, operationID)
	}
	if !sameCorrelation(record.Correlation, correlation) {
		return fmt.Errorf("%w: correlation for %s", ErrOperationConflict, operationID)
	}
	ready := Recovery{State: "ready", SnapshotID: binding.SnapshotID, RestoreToken: record.Recovery.RestoreToken}
	if record.Recovery == ready && record.RecoveryReadiness == (RecoveryReadiness{Snapshot: true, Baseline: true}) && record.BaselineDigest == binding.BaselineDigest && record.BaselineAttestation == binding.BaselineAttestation {
		return nil
	}
	if record.Dispatch != DispatchPossiblyDispatched || (record.Execution != relay.ExecutionRunning && record.Execution != relay.ExecutionUnknown) {
		return fmt.Errorf("%w: operation %s is %s/%s", ErrOperationConflict, operationID, record.Dispatch, record.Execution)
	}
	if record.Tool != binding.OperationKind || record.Recovery.State != "pending" || record.Recovery.SnapshotID != binding.SnapshotID || record.Recovery.RestoreToken == "" || !record.RecoveryReadiness.Snapshot || record.RecoveryReadiness.Baseline || record.SnapshotDigest != binding.SnapshotDigest || record.FootprintDigest != binding.FootprintDigest {
		return fmt.Errorf("%w: snapshot is not pending for %s", ErrOperationConflict, operationID)
	}
	record.Recovery = ready
	record.RecoveryReadiness.Baseline = true
	record.BaselineDigest = binding.BaselineDigest
	record.BaselineAttestation = binding.BaselineAttestation
	record.UpdatedAt = j.now().UTC()
	return j.replaceRecord(record)
}

func (j *Journal) RecoveryBaselineAttestation(sourceOperationID relay.OperationID, sessionID relay.SessionID, snapshotID, restoreToken string) (string, error) {
	if sourceOperationID == "" || sessionID == "" || snapshotID == "" || restoreToken == "" {
		return "", fmt.Errorf("%w: recovery attestation identity", ErrInvalidIdentity)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	record, ok := j.ledger.Operations[string(sourceOperationID)]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrOperationNotFound, sourceOperationID)
	}
	if record.SessionID != sessionID || record.Recovery.State != "ready" || record.Recovery.SnapshotID != snapshotID || record.Recovery.RestoreToken != restoreToken || !record.RecoveryReadiness.Snapshot || !record.RecoveryReadiness.Baseline || record.BaselineAttestation == "" {
		return "", fmt.Errorf("%w: source recovery is not ready", ErrOperationConflict)
	}
	return record.BaselineAttestation, nil
}

// MarkRestored atomically consumes the source operation's durable ready state
// and stages the current restore_operation's recovery result after the Add-in
// has verified the restored footprint. It clears the source bearer token and
// baseline digest while retaining the opaque snapshot reference for status.
func (j *Journal) MarkRestored(sourceOperationID relay.OperationID, snapshotID, restoreToken string, restoreOperationID relay.OperationID, restoreCorrelation relay.Correlation) error {
	if sourceOperationID == "" || restoreOperationID == "" || sourceOperationID == restoreOperationID || snapshotID == "" || restoreToken == "" {
		return fmt.Errorf("%w: distinct operation ids, snapshot id and restore token are required", ErrInvalidIdentity)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	source, ok := j.ledger.Operations[string(sourceOperationID)]
	if !ok {
		return fmt.Errorf("%w: %s", ErrOperationNotFound, sourceOperationID)
	}
	restore, ok := j.ledger.Operations[string(restoreOperationID)]
	if !ok {
		return fmt.Errorf("%w: %s", ErrOperationNotFound, restoreOperationID)
	}
	restored := Recovery{State: "restored", SnapshotID: snapshotID}
	tokenDigest := payloadDigest([]byte(restoreToken))
	if source.Recovery == restored && restore.Recovery == restored && sameCorrelation(restore.Correlation, restoreCorrelation) && restore.RestoreSourceOperationID == sourceOperationID && restore.RestoreTokenDigest == tokenDigest {
		return nil
	}
	if !sourceReadyForRestore(source) || source.Recovery.State != "ready" || source.Recovery.SnapshotID != snapshotID || source.Recovery.RestoreToken != restoreToken || !source.RecoveryReadiness.Snapshot || !source.RecoveryReadiness.Baseline || !validSHA256Digest(source.BaselineDigest) || source.BaselineAttestation == "" {
		return fmt.Errorf("%w: recovery is not ready for %s", ErrOperationConflict, sourceOperationID)
	}
	if !sameCorrelation(restore.Correlation, restoreCorrelation) || restore.SessionID != source.SessionID || restore.Tool != "restore_operation" || restore.Dispatch != DispatchPossiblyDispatched || (restore.Execution != relay.ExecutionRunning && restore.Execution != relay.ExecutionUnknown) || restore.RestoreSourceOperationID != sourceOperationID || restore.RestoreTokenDigest != tokenDigest {
		return fmt.Errorf("%w: restore operation %s is not current", ErrOperationConflict, restoreOperationID)
	}
	now := j.now().UTC()
	source.Recovery = restored
	source.RecoveryReadiness = RecoveryReadiness{}
	source.SnapshotDigest = ""
	source.FootprintDigest = ""
	source.BaselineDigest = ""
	source.BaselineAttestation = ""
	source.UpdatedAt = now
	restore.Recovery = restored
	restore.UpdatedAt = now
	updated := cloneLedger(j.ledger)
	updated.Operations[string(sourceOperationID)] = source
	updated.Operations[string(restoreOperationID)] = restore
	if err := j.commitLedger(updated); err != nil {
		return err
	}
	j.ledger = updated
	return nil
}

// sourceReadyForRestore accepts a normal terminal source and the one
// conservative non-terminal state whose workbook baseline is nevertheless
// proven: a possibly-dispatched operation already settled to unknown while a
// verified ready recovery record was registered. Running operations remain
// ineligible even if baseline registration races ahead of result delivery.
func sourceReadyForRestore(source Record) bool {
	return source.Dispatch == DispatchTerminal ||
		(source.Dispatch == DispatchPossiblyDispatched &&
			source.Execution == relay.ExecutionUnknown &&
			source.Outcome == relay.MutationUnknown)
}

type Journal struct {
	mu          sync.Mutex
	directory   string
	ledgerPath  string
	resultsDir  string
	now         func() time.Time
	resultTTL   time.Duration
	resultQuota int64
	ledger      ledgerFile
	writeFile   func(string, []byte, os.FileMode) error
}

type ledgerFile struct {
	Version    int               `json:"version"`
	Operations map[string]Record `json:"operations"`
}

type bodyFile struct {
	Version     int               `json:"version"`
	OperationID relay.OperationID `json:"operation_id"`
	Digest      string            `json:"digest"`
	Kind        BodyKind          `json:"kind"`
	Body        json.RawMessage   `json:"body"`
}

type CleanupReport struct {
	Expired       int
	Evicted       int
	BodiesRemoved int
	ActiveBytes   int64
}

func Open(config Config) (*Journal, error) {
	if strings.TrimSpace(config.Directory) == "" {
		return nil, fmt.Errorf("%w: directory is required", ErrInvalidIdentity)
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.ResultTTL < 0 || config.ResultQuotaBytes < 0 {
		return nil, fmt.Errorf("%w: result TTL and quota cannot be negative", ErrInvalidIdentity)
	}
	if config.ResultTTL == 0 {
		config.ResultTTL = DefaultResultTTL
	}
	if config.ResultQuotaBytes == 0 {
		config.ResultQuotaBytes = DefaultResultQuota
	}
	if err := ensurePrivateDirectory(config.Directory); err != nil {
		return nil, err
	}
	resultsDir := filepath.Join(config.Directory, "results")
	if err := ensurePrivateDirectory(resultsDir); err != nil {
		return nil, err
	}
	j := &Journal{
		directory:   config.Directory,
		ledgerPath:  filepath.Join(config.Directory, "operations.json"),
		resultsDir:  resultsDir,
		now:         config.Now,
		resultTTL:   config.ResultTTL,
		resultQuota: config.ResultQuotaBytes,
		writeFile:   atomicWriteFile,
		ledger: ledgerFile{
			Version:    formatVersion,
			Operations: make(map[string]Record),
		},
	}
	if err := j.load(); err != nil {
		return nil, err
	}
	if err := j.recoverInflight(); err != nil {
		return nil, err
	}
	if _, err := j.Cleanup(j.now()); err != nil {
		return nil, fmt.Errorf("startup result cleanup: %w", err)
	}
	return j, nil
}

// Lookup checks durable identity without creating a record. A mismatched
// target/tool/fingerprint is a conflict even when no workbook is connected.
func (j *Journal) Lookup(identity Identity) (Status, bool, error) {
	fingerprint, err := fingerprint(identity.Tool, identity.Arguments)
	if err != nil {
		return Status{}, false, err
	}
	if err := validateIdentity(identity); err != nil {
		return Status{}, false, err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, err := j.cleanupLocked(j.now().UTC(), false); err != nil {
		return Status{}, false, err
	}
	existing, ok := j.ledger.Operations[string(identity.OperationID)]
	if !ok {
		return Status{}, false, nil
	}
	if existing.SessionID != identity.SessionID || existing.Tool != identity.Tool || existing.Fingerprint != fingerprint {
		return Status{}, false, fmt.Errorf("%w: %s", ErrOperationConflict, identity.OperationID)
	}
	status, err := j.statusLocked(existing)
	return status, true, err
}

// Reserve atomically creates a durable operation identity or returns the
// existing status for an identical operation. Arguments are fingerprinted but
// never persisted.
func (j *Journal) Reserve(identity Identity) (Status, bool, error) {
	fingerprint, err := fingerprint(identity.Tool, identity.Arguments)
	if err != nil {
		return Status{}, false, err
	}
	if err := validateIdentity(identity); err != nil {
		return Status{}, false, err
	}
	if identity.Recovery.State != "" {
		if err := validateRecovery(identity.Recovery); err != nil {
			return Status{}, false, err
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, err := j.cleanupLocked(j.now().UTC(), false); err != nil {
		return Status{}, false, err
	}
	if existing, ok := j.ledger.Operations[string(identity.OperationID)]; ok {
		if existing.SessionID != identity.SessionID || existing.Tool != identity.Tool || existing.Fingerprint != fingerprint {
			return Status{}, false, fmt.Errorf("%w: %s", ErrOperationConflict, identity.OperationID)
		}
		status, err := j.statusLocked(existing)
		return status, false, err
	}
	now := j.now().UTC()
	recovery := identity.Recovery
	if recovery.State == "" {
		recovery = UnavailableRecovery(RecoveryReasonSnapshotNotRegistered)
	}
	record := Record{
		OperationID: identity.OperationID,
		SessionID:   identity.SessionID,
		Tool:        identity.Tool,
		Fingerprint: fingerprint,
		Dispatch:    DispatchQueued,
		Execution:   relay.ExecutionNotStarted,
		Outcome:     relay.MutationNotApplied,
		Correlation: identity.Correlation,
		CreatedAt:   now,
		UpdatedAt:   now,
		Recovery:    recovery,
	}
	updated := cloneLedger(j.ledger)
	updated.Operations[string(identity.OperationID)] = record
	if err := j.commitLedger(updated); err != nil {
		return Status{}, false, err
	}
	j.ledger = updated
	return Status{Record: record}, true, nil
}

func (j *Journal) MarkPossiblyDispatched(operationID relay.OperationID, correlation relay.Correlation) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, err := j.cleanupLocked(j.now().UTC(), false); err != nil {
		return err
	}
	record, ok := j.ledger.Operations[string(operationID)]
	if !ok {
		return fmt.Errorf("%w: %s", ErrOperationNotFound, operationID)
	}
	if !sameCorrelation(record.Correlation, correlation) {
		return fmt.Errorf("%w: correlation for %s", ErrOperationConflict, operationID)
	}
	if record.Dispatch != DispatchQueued || record.Execution != relay.ExecutionNotStarted {
		return fmt.Errorf("%w: operation %s is %s/%s", ErrOperationConflict, operationID, record.Dispatch, record.Execution)
	}
	record.Dispatch = DispatchPossiblyDispatched
	record.Execution = relay.ExecutionRunning
	record.Outcome = relay.MutationUnknown
	record.UpdatedAt = j.now().UTC()
	return j.replaceRecord(record)
}

func (j *Journal) MarkUnknown(operationID relay.OperationID) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	record, ok := j.ledger.Operations[string(operationID)]
	if !ok {
		return fmt.Errorf("%w: %s", ErrOperationNotFound, operationID)
	}
	if record.Dispatch == DispatchTerminal {
		return nil
	}
	if record.Dispatch != DispatchPossiblyDispatched {
		return fmt.Errorf("%w: operation %s was not dispatched", ErrOperationConflict, operationID)
	}
	record.Execution = relay.ExecutionUnknown
	record.Outcome = relay.MutationUnknown
	record.UpdatedAt = j.now().UTC()
	return j.replaceRecord(record)
}

// Complete durably stores the body before publishing its terminal ledger
// reference. Identical repeats are idempotent; conflicting results are rejected.
func (j *Journal) Complete(operationID relay.OperationID, correlation relay.Correlation, completion relay.Completion, body json.RawMessage, recovery Recovery) (relay.CompletionDisposition, error) {
	if completion.Execution != relay.ExecutionSucceeded && completion.Execution != relay.ExecutionFailed {
		return "", fmt.Errorf("%w: non-terminal execution %s", ErrCompletionConflict, completion.Execution)
	}
	if payloadDigest(body) != completion.PayloadDigest || completion.PayloadDigest == "" {
		return "", fmt.Errorf("%w: payload digest", ErrCompletionConflict)
	}
	if recovery.State != "" {
		if err := validateRecovery(recovery); err != nil {
			return "", err
		}
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, err := j.cleanupLocked(j.now().UTC(), false); err != nil {
		return "", err
	}
	record, ok := j.ledger.Operations[string(operationID)]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrOperationNotFound, operationID)
	}
	if !sameCorrelation(record.Correlation, correlation) {
		return "", fmt.Errorf("%w: correlation for %s", ErrOperationConflict, operationID)
	}
	if record.Dispatch == DispatchTerminal {
		if record.Execution == completion.Execution && record.Outcome == completion.Outcome && record.ResultDigest == completion.PayloadDigest {
			if recovery.State != "" && recovery != record.Recovery {
				return "", fmt.Errorf("%w: recovery metadata for %s", ErrCompletionConflict, operationID)
			}
			return relay.CompletionDuplicate, nil
		}
		return "", fmt.Errorf("%w: %s", ErrCompletionConflict, operationID)
	}
	if record.Dispatch != DispatchPossiblyDispatched {
		return "", fmt.Errorf("%w: operation %s was not dispatched", ErrCompletionConflict, operationID)
	}
	if recovery.State == "restored" && (record.Tool != "restore_operation" || record.Recovery != recovery) {
		return "", fmt.Errorf("%w: restored state requires verified restore completion", ErrCompletionConflict)
	}
	if recovery.State == "ready" && (record.Recovery != recovery || !record.RecoveryReadiness.Snapshot || !record.RecoveryReadiness.Baseline || !validSHA256Digest(record.BaselineDigest) || record.BaselineAttestation == "") {
		return "", fmt.Errorf("%w: ready recovery was not durably registered", ErrCompletionConflict)
	}
	if recovery.State == "blocked" && (record.Recovery.State != "pending" ||
		record.Recovery.SnapshotID != recovery.SnapshotID ||
		record.Recovery.RestoreToken != recovery.RestoreToken ||
		record.BaselineDigest != "" || record.BaselineAttestation != "" || record.RecoveryReadiness.Baseline) {
		return "", fmt.Errorf("%w: blocked recovery does not match the durable pending registration", ErrCompletionConflict)
	}
	if record.Recovery.State == "ready" && recovery.State != "" && recovery != record.Recovery {
		return "", fmt.Errorf("%w: ready recovery cannot be replaced", ErrCompletionConflict)
	}
	kind := BodyError
	if completion.Execution == relay.ExecutionSucceeded {
		if completion.Outcome != relay.MutationApplied {
			return "", fmt.Errorf("%w: successful mutation must be applied", ErrCompletionConflict)
		}
		kind = BodyResult
	} else if completion.Outcome != relay.MutationNotApplied && completion.Outcome != relay.MutationApplied && completion.Outcome != relay.MutationUnknown {
		return "", fmt.Errorf("%w: invalid failed mutation outcome", ErrCompletionConflict)
	}
	ref := bodyReference(operationID)
	storedBody := bodyFile{Version: formatVersion, OperationID: operationID, Digest: completion.PayloadDigest, Kind: kind, Body: append(json.RawMessage(nil), body...)}
	resultSize, err := j.persistBody(ref, storedBody)
	if err != nil {
		return "", err
	}
	now := j.now().UTC()
	record.Dispatch = DispatchTerminal
	record.Execution = completion.Execution
	record.Outcome = completion.Outcome
	record.ResultDigest = completion.PayloadDigest
	record.ResultKind = kind
	record.ResultRef = ref
	record.ResultSize = resultSize
	record.ResultExpired = false
	record.TerminalAt = now
	if recovery.State != "" {
		record.Recovery = recovery
	}
	record.UpdatedAt = now
	updated := cloneLedger(j.ledger)
	updated.Operations[string(operationID)] = record
	updated, _, removals := j.planCleanup(updated, now)
	if err := j.commitLedger(updated); err != nil {
		return "", err
	}
	j.ledger = updated
	_, _ = j.removeBodies(removals)
	return relay.CompletionApplied, nil
}

func (j *Journal) Status(operationID relay.OperationID) (Status, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, err := j.cleanupLocked(j.now().UTC(), false); err != nil {
		return Status{}, err
	}
	record, ok := j.ledger.Operations[string(operationID)]
	if !ok {
		return Status{}, fmt.Errorf("%w: %s", ErrOperationNotFound, operationID)
	}
	return j.statusLocked(record)
}

// Cleanup expires terminal result bodies by their original terminal timestamp,
// then evicts the oldest remaining bodies until the configured quota is met.
// Deduplication and recovery metadata remain in the ledger.
func (j *Journal) Cleanup(now time.Time) (CleanupReport, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.cleanupLocked(now.UTC(), true)
}

// RunCleanup runs periodic cleanup until the caller cancels ctx. The caller
// owns the goroutine, which keeps Journal lifecycle explicit and leak-free.
func (j *Journal) RunCleanup(ctx context.Context, interval time.Duration) error {
	if interval < 0 {
		return fmt.Errorf("%w: cleanup interval cannot be negative", ErrInvalidIdentity)
	}
	if interval == 0 {
		interval = DefaultCleanupInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := j.Cleanup(j.now()); err != nil {
				return err
			}
		}
	}
}

func (j *Journal) cleanupLocked(now time.Time, strictRemoval bool) (CleanupReport, error) {
	updated, report, removals := j.planCleanup(j.ledger, now)
	if report.Expired != 0 || report.Evicted != 0 {
		if err := j.commitLedger(updated); err != nil {
			return CleanupReport{}, fmt.Errorf("persist result cleanup: %w", err)
		}
		j.ledger = updated
	}
	removed, err := j.removeBodies(removals)
	report.BodiesRemoved = removed
	if err != nil && strictRemoval {
		return report, err
	}
	if strictRemoval {
		orphanRemoved, orphanErr := j.removeExpiredOrphans(now)
		report.BodiesRemoved += orphanRemoved
		if orphanErr != nil {
			return report, orphanErr
		}
	}
	return report, nil
}

type cleanupCandidate struct {
	key      string
	record   Record
	terminal time.Time
}

func (j *Journal) planCleanup(source ledgerFile, now time.Time) (ledgerFile, CleanupReport, []string) {
	updated := cloneLedger(source)
	report := CleanupReport{}
	active := make([]cleanupCandidate, 0, len(updated.Operations))
	removalSet := make(map[string]struct{})

	for key, record := range updated.Operations {
		if record.Dispatch != DispatchTerminal {
			continue
		}
		if record.ResultExpired {
			removalSet[bodyReference(record.OperationID)] = struct{}{}
			continue
		}
		if !now.Before(record.TerminalAt.Add(j.resultTTL)) {
			removalSet[record.ResultRef] = struct{}{}
			record.ResultRef = ""
			record.ResultSize = 0
			record.ResultExpired = true
			updated.Operations[key] = record
			report.Expired++
			continue
		}
		report.ActiveBytes += record.ResultSize
		active = append(active, cleanupCandidate{key: key, record: record, terminal: record.TerminalAt})
	}

	sort.Slice(active, func(i, k int) bool {
		if active[i].terminal.Equal(active[k].terminal) {
			return active[i].record.OperationID < active[k].record.OperationID
		}
		return active[i].terminal.Before(active[k].terminal)
	})
	for _, candidate := range active {
		if report.ActiveBytes <= j.resultQuota {
			break
		}
		record := candidate.record
		removalSet[record.ResultRef] = struct{}{}
		report.ActiveBytes -= record.ResultSize
		record.ResultRef = ""
		record.ResultSize = 0
		record.ResultExpired = true
		updated.Operations[candidate.key] = record
		report.Evicted++
	}

	removals := make([]string, 0, len(removalSet))
	for ref := range removalSet {
		if ref != "" {
			removals = append(removals, ref)
		}
	}
	sort.Strings(removals)
	return updated, report, removals
}

func (j *Journal) removeBodies(refs []string) (int, error) {
	removed := 0
	var removalErrors []error
	for _, ref := range refs {
		err := os.Remove(filepath.Join(j.resultsDir, ref))
		switch {
		case err == nil:
			removed++
		case errors.Is(err, os.ErrNotExist):
			// Logical deletion was already durable; there is nothing to retry.
		default:
			removalErrors = append(removalErrors, fmt.Errorf("remove operation result %s: %w", ref, err))
		}
	}
	return removed, errors.Join(removalErrors...)
}

// removeExpiredOrphans bounds bodies left by a crash after body persistence
// but before the terminal ledger commit. Active bodies are never inspected or
// removed here; orphan age is measured from the durable file timestamp.
func (j *Journal) removeExpiredOrphans(now time.Time) (int, error) {
	active := make(map[string]struct{})
	for _, record := range j.ledger.Operations {
		if record.Dispatch == DispatchTerminal && !record.ResultExpired {
			active[record.ResultRef] = struct{}{}
		}
	}
	entries, err := os.ReadDir(j.resultsDir)
	if err != nil {
		return 0, fmt.Errorf("scan operation results: %w", err)
	}
	removed := 0
	var removalErrors []error
	for _, entry := range entries {
		if entry.IsDir() || !isBodyReference(entry.Name()) {
			continue
		}
		if _, ok := active[entry.Name()]; ok {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			removalErrors = append(removalErrors, fmt.Errorf("stat orphan operation result %s: %w", entry.Name(), infoErr))
			continue
		}
		if now.Before(info.ModTime().UTC().Add(j.resultTTL)) {
			continue
		}
		if removeErr := os.Remove(filepath.Join(j.resultsDir, entry.Name())); removeErr == nil {
			removed++
		} else if !errors.Is(removeErr, os.ErrNotExist) {
			removalErrors = append(removalErrors, fmt.Errorf("remove orphan operation result %s: %w", entry.Name(), removeErr))
		}
	}
	return removed, errors.Join(removalErrors...)
}

func isBodyReference(name string) bool {
	if len(name) != sha256.Size*2+len(".json") || !strings.HasSuffix(name, ".json") {
		return false
	}
	_, err := hex.DecodeString(strings.TrimSuffix(name, ".json"))
	return err == nil
}

func (j *Journal) load() error {
	data, err := os.ReadFile(j.ledgerPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read operation journal: %w", err)
	}
	info, err := os.Stat(j.ledgerPath)
	if err != nil {
		return fmt.Errorf("stat operation journal: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: %s has mode %o", ErrInsecurePermissions, j.ledgerPath, info.Mode().Perm())
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var ledger ledgerFile
	if err := decoder.Decode(&ledger); err != nil {
		return fmt.Errorf("%w: %v", ErrJournalCorrupt, err)
	}
	if err := ensureEOF(decoder); err != nil {
		return fmt.Errorf("%w: %v", ErrJournalCorrupt, err)
	}
	if ledger.Version != formatVersion || ledger.Operations == nil {
		return fmt.Errorf("%w: unsupported version or missing operations", ErrJournalCorrupt)
	}
	changed := false
	for key, record := range ledger.Operations {
		if migrated, ok := migrateLegacyRecovery(record, j.now().UTC()); ok {
			record = migrated
			ledger.Operations[key] = record
			changed = true
		}
		if key != string(record.OperationID) || validateRecord(record) != nil {
			return fmt.Errorf("%w: invalid record %q", ErrJournalCorrupt, key)
		}
	}
	j.ledger = ledger
	if changed {
		if err := j.commitLedger(ledger); err != nil {
			return fmt.Errorf("persist recovery contract migration: %w", err)
		}
	}
	return nil
}

func migrateLegacyRecovery(record Record, now time.Time) (Record, bool) {
	if record.RecoveryReadiness != (RecoveryReadiness{}) || record.SnapshotDigest != "" || record.FootprintDigest != "" || record.BaselineAttestation != "" {
		return record, false
	}
	if record.Recovery.State != "pending" && record.Recovery.State != "ready" && record.Recovery.State != "blocked" {
		return record, false
	}
	if record.Recovery.SnapshotID == "" || record.Recovery.RestoreToken == "" || (record.BaselineDigest != "" && !validSHA256Digest(record.BaselineDigest)) {
		return record, false
	}
	record.Recovery.State = "blocked"
	record.Recovery.Reason = RecoveryReasonBaselineUnverified
	record.BaselineDigest = ""
	record.UpdatedAt = now
	return record, true
}

func (j *Journal) recoverInflight() error {
	updated := cloneLedger(j.ledger)
	changed := false
	now := j.now().UTC()
	for key, record := range updated.Operations {
		if record.Dispatch == DispatchPossiblyDispatched && record.Execution != relay.ExecutionUnknown {
			record.Execution = relay.ExecutionUnknown
			record.Outcome = relay.MutationUnknown
			record.UpdatedAt = now
			updated.Operations[key] = record
			changed = true
		}
	}
	if !changed {
		return nil
	}
	if err := j.commitLedger(updated); err != nil {
		return fmt.Errorf("persist recovered operation journal: %w", err)
	}
	j.ledger = updated
	return nil
}

func (j *Journal) replaceRecord(record Record) error {
	updated := cloneLedger(j.ledger)
	updated.Operations[string(record.OperationID)] = record
	if err := j.commitLedger(updated); err != nil {
		return err
	}
	j.ledger = updated
	return nil
}

func (j *Journal) commitLedger(ledger ledgerFile) error {
	encoded, err := json.Marshal(ledger)
	if err != nil {
		return fmt.Errorf("encode operation journal: %w", err)
	}
	if err := j.writeFile(j.ledgerPath, encoded, 0o600); err != nil {
		return fmt.Errorf("persist operation journal: %w", err)
	}
	return nil
}

func (j *Journal) statusLocked(record Record) (Status, error) {
	status := Status{Record: record, ResultExpired: record.ResultExpired}
	if record.Dispatch != DispatchTerminal || record.ResultRef == "" {
		return status, nil
	}
	stored, err := j.readBody(record.ResultRef)
	if err != nil {
		return Status{}, err
	}
	if stored.Version != formatVersion || stored.OperationID != record.OperationID || stored.Digest != record.ResultDigest || stored.Kind != record.ResultKind || payloadDigest(stored.Body) != stored.Digest {
		return Status{}, fmt.Errorf("%w: result body mismatch", ErrJournalCorrupt)
	}
	status.ResultAvailable = true
	status.Body = append(json.RawMessage(nil), stored.Body...)
	return status, nil
}

func (j *Journal) persistBody(ref string, body bodyFile) (int64, error) {
	existing, err := j.readBody(ref)
	if err == nil {
		if existing.OperationID == body.OperationID && existing.Digest == body.Digest && existing.Kind == body.Kind && bytes.Equal(existing.Body, body.Body) {
			info, statErr := os.Stat(filepath.Join(j.resultsDir, ref))
			if statErr != nil {
				return 0, fmt.Errorf("stat operation result: %w", statErr)
			}
			return info.Size(), nil
		}
		return 0, fmt.Errorf("%w: durable body for %s", ErrCompletionConflict, body.OperationID)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	if err := j.writeFile(filepath.Join(j.resultsDir, ref), encoded, 0o600); err != nil {
		return 0, fmt.Errorf("persist operation result: %w", err)
	}
	return int64(len(encoded)), nil
}

func (j *Journal) readBody(ref string) (bodyFile, error) {
	path := filepath.Join(j.resultsDir, ref)
	data, err := os.ReadFile(path)
	if err != nil {
		return bodyFile{}, fmt.Errorf("read operation result: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return bodyFile{}, fmt.Errorf("stat operation result: %w", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return bodyFile{}, fmt.Errorf("%w: result %s has mode %o", ErrInsecurePermissions, ref, info.Mode().Perm())
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var stored bodyFile
	if err := decoder.Decode(&stored); err != nil {
		return bodyFile{}, fmt.Errorf("%w: result body: %v", ErrJournalCorrupt, err)
	}
	if err := ensureEOF(decoder); err != nil {
		return bodyFile{}, fmt.Errorf("%w: result body: %v", ErrJournalCorrupt, err)
	}
	return stored, nil
}

func validateIdentity(identity Identity) error {
	if identity.OperationID == "" || identity.SessionID == "" || strings.TrimSpace(identity.Tool) == "" {
		return fmt.Errorf("%w: operation id, session and tool are required", ErrInvalidIdentity)
	}
	if identity.Correlation.OperationID != identity.OperationID || identity.Correlation.SessionID != identity.SessionID || identity.Correlation.RequestID == "" || identity.Correlation.Nonce == "" || identity.Correlation.DeliveryID == "" {
		return fmt.Errorf("%w: correlation", ErrInvalidIdentity)
	}
	return nil
}

func validateRecovery(recovery Recovery) error {
	switch recovery.State {
	case "unavailable":
		if recovery.Reason == "" || recovery.SnapshotID != "" || recovery.RestoreToken != "" {
			return fmt.Errorf("%w: invalid unavailable recovery", ErrInvalidIdentity)
		}
	case "pending":
		if recovery.SnapshotID == "" || recovery.Reason == "" {
			return fmt.Errorf("%w: invalid %s recovery", ErrInvalidIdentity, recovery.State)
		}
	case "blocked":
		if recovery.SnapshotID == "" || recovery.RestoreToken == "" || recovery.Reason == "" {
			return fmt.Errorf("%w: invalid blocked recovery", ErrInvalidIdentity)
		}
	case "ready":
		if recovery.SnapshotID == "" || recovery.RestoreToken == "" || recovery.Reason != "" {
			return fmt.Errorf("%w: invalid ready recovery", ErrInvalidIdentity)
		}
	case "restored":
		if recovery.SnapshotID == "" || recovery.RestoreToken != "" {
			return fmt.Errorf("%w: invalid restored recovery", ErrInvalidIdentity)
		}
	default:
		return fmt.Errorf("%w: unknown recovery state %q", ErrInvalidIdentity, recovery.State)
	}
	if recovery.Reason != "" && !allowedRecoveryReason(recovery.Reason) {
		return fmt.Errorf("%w: recovery reason must be a stable non-payload code", ErrInvalidIdentity)
	}
	return nil
}

func allowedRecoveryReason(reason string) bool {
	switch reason {
	case RecoveryReasonSnapshotNotRegistered,
		RecoveryReasonSnapshotPending,
		RecoveryReasonBaselinePending,
		RecoveryReasonBaselineUnverified,
		RecoveryReasonRestoreBlocked,
		RecoveryReasonNotSupported:
		return true
	default:
		return false
	}
}

func validateRecord(record Record) error {
	if record.OperationID == "" || record.SessionID == "" || record.Tool == "" || record.Fingerprint == "" || record.CreatedAt.IsZero() || record.UpdatedAt.IsZero() {
		return ErrJournalCorrupt
	}
	if record.UpdatedAt.Before(record.CreatedAt) || record.Correlation.OperationID != record.OperationID || record.Correlation.SessionID != record.SessionID || record.Correlation.RequestID == "" || record.Correlation.Nonce == "" || record.Correlation.DeliveryID == "" {
		return ErrJournalCorrupt
	}
	if len(record.Fingerprint) != sha256.Size*2 {
		return ErrJournalCorrupt
	}
	if _, err := hex.DecodeString(record.Fingerprint); err != nil {
		return ErrJournalCorrupt
	}
	if err := validateRecovery(record.Recovery); err != nil {
		return ErrJournalCorrupt
	}
	for _, digest := range []string{record.SnapshotDigest, record.FootprintDigest, record.BaselineDigest} {
		if digest != "" && !validSHA256Digest(digest) {
			return ErrJournalCorrupt
		}
	}
	switch record.Recovery.State {
	case "unavailable", "restored":
		if record.RecoveryReadiness != (RecoveryReadiness{}) || record.SnapshotDigest != "" || record.FootprintDigest != "" || record.BaselineDigest != "" || record.BaselineAttestation != "" {
			return ErrJournalCorrupt
		}
	case "blocked":
		if record.Recovery.Reason == RecoveryReasonBaselineUnverified && record.RecoveryReadiness == (RecoveryReadiness{}) && record.SnapshotDigest == "" && record.FootprintDigest == "" && record.BaselineDigest == "" && record.BaselineAttestation == "" {
			break
		}
		fallthrough
	case "pending":
		if record.RecoveryReadiness != (RecoveryReadiness{Snapshot: true}) || !validSHA256Digest(record.SnapshotDigest) || !validSHA256Digest(record.FootprintDigest) || record.BaselineDigest != "" || record.BaselineAttestation != "" {
			return ErrJournalCorrupt
		}
	case "ready":
		if record.RecoveryReadiness != (RecoveryReadiness{Snapshot: true, Baseline: true}) || !validSHA256Digest(record.SnapshotDigest) || !validSHA256Digest(record.FootprintDigest) || !validSHA256Digest(record.BaselineDigest) || record.BaselineAttestation == "" {
			return ErrJournalCorrupt
		}
	default:
		return ErrJournalCorrupt
	}
	if (record.RestoreSourceOperationID == "") != (record.RestoreTokenDigest == "") {
		return ErrJournalCorrupt
	}
	if record.RestoreSourceOperationID != "" && (record.Tool != "restore_operation" || record.RestoreSourceOperationID == record.OperationID || !validSHA256Digest(record.RestoreTokenDigest)) {
		return ErrJournalCorrupt
	}
	switch record.Dispatch {
	case DispatchQueued:
		if record.Execution != relay.ExecutionNotStarted || record.Outcome != relay.MutationNotApplied || !record.TerminalAt.IsZero() || record.ResultRef != "" || record.ResultDigest != "" || record.ResultKind != "" || record.ResultSize != 0 || record.ResultExpired {
			return ErrJournalCorrupt
		}
	case DispatchPossiblyDispatched:
		if (record.Execution != relay.ExecutionRunning && record.Execution != relay.ExecutionUnknown) || record.Outcome != relay.MutationUnknown || !record.TerminalAt.IsZero() || record.ResultRef != "" || record.ResultDigest != "" || record.ResultKind != "" || record.ResultSize != 0 || record.ResultExpired {
			return ErrJournalCorrupt
		}
	case DispatchTerminal:
		if (record.Execution != relay.ExecutionSucceeded && record.Execution != relay.ExecutionFailed) || record.TerminalAt.IsZero() || record.TerminalAt.Before(record.CreatedAt) || record.UpdatedAt.Before(record.TerminalAt) || record.ResultDigest == "" {
			return ErrJournalCorrupt
		}
		if record.ResultExpired {
			if record.ResultRef != "" || record.ResultSize != 0 {
				return ErrJournalCorrupt
			}
		} else if record.ResultRef != bodyReference(record.OperationID) || record.ResultSize <= 0 {
			return ErrJournalCorrupt
		}
		if (record.Execution == relay.ExecutionSucceeded && (record.Outcome != relay.MutationApplied || record.ResultKind != BodyResult)) || (record.Execution == relay.ExecutionFailed && record.ResultKind != BodyError) {
			return ErrJournalCorrupt
		}
	default:
		return ErrJournalCorrupt
	}
	return nil
}

func validSHA256Digest(value string) bool {
	if len(value) != sha256.Size*2 || strings.ToLower(value) != value {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func supportedRecoveryTool(tool string) bool {
	switch tool {
	case "set_range", "delete_sheet", "delete_rows", "delete_columns":
		return true
	default:
		return false
	}
}

func recoveryBindingMatches(record Record, attestation relay.BaselineAttestationClaims) bool {
	return record.RecoveryReadiness.Snapshot && record.RecoveryReadiness.Baseline &&
		record.SessionID == relay.SessionID(attestation.SessionID) &&
		string(record.OperationID) == attestation.SourceOperationID &&
		record.Tool == attestation.OperationKind &&
		record.Recovery.SnapshotID == attestation.SnapshotID &&
		record.SnapshotDigest == attestation.SnapshotDigest &&
		record.FootprintDigest == attestation.FootprintDigest &&
		record.BaselineDigest == attestation.BaselineDigest &&
		record.BaselineAttestation != ""
}

func restoreFingerprintMatches(record Record, restoreToken string) bool {
	candidates := []map[string]any{
		{"operation_id": record.OperationID, "restore_token": restoreToken},
		{"session": record.SessionID, "operation_id": record.OperationID, "restore_token": restoreToken},
	}
	for _, candidate := range candidates {
		arguments, err := json.Marshal(candidate)
		if err != nil {
			continue
		}
		value, err := fingerprint("restore_operation", arguments)
		if err == nil && value == record.Fingerprint {
			return true
		}
	}
	return false
}

func fingerprint(tool string, arguments json.RawMessage) (string, error) {
	if strings.TrimSpace(tool) == "" {
		return "", fmt.Errorf("%w: tool is required", ErrInvalidIdentity)
	}
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", fmt.Errorf("%w: decode arguments: %v", ErrInvalidIdentity, err)
	}
	if err := ensureEOF(decoder); err != nil {
		return "", fmt.Errorf("%w: decode arguments: %v", ErrInvalidIdentity, err)
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("%w: encode arguments: %v", ErrInvalidIdentity, err)
	}
	hash := sha256.New()
	_, _ = io.WriteString(hash, tool)
	_, _ = hash.Write([]byte{0})
	_, _ = hash.Write(canonical)
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func payloadDigest(payload []byte) string {
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}

func bodyReference(operationID relay.OperationID) string {
	digest := sha256.Sum256([]byte(operationID))
	return hex.EncodeToString(digest[:]) + ".json"
}

func sameCorrelation(left, right relay.Correlation) bool {
	return left == right
}

func cloneLedger(source ledgerFile) ledgerFile {
	clone := ledgerFile{Version: source.Version, Operations: make(map[string]Record, len(source.Operations))}
	for key, record := range source.Operations {
		clone.Operations[key] = record
	}
	return clone
}

func ensurePrivateDirectory(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("create operation state directory: %w", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat operation state directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("operation state path is not a directory: %s", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%w: %s has mode %o", ErrInsecurePermissions, path, info.Mode().Perm())
	}
	return nil
}

func atomicWriteFile(path string, data []byte, mode os.FileMode) (returnErr error) {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".journal-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer func() {
		_ = temporary.Close()
		if returnErr != nil {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(mode); err != nil {
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		return nil
	}
	directoryHandle, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer directoryHandle.Close()
	return directoryHandle.Sync()
}

func ensureEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

// Records returns a stable payload-free snapshot for diagnostics and tests.
func (j *Journal) Records() []Record {
	j.mu.Lock()
	defer j.mu.Unlock()
	result := make([]Record, 0, len(j.ledger.Operations))
	for _, record := range j.ledger.Operations {
		result = append(result, record)
	}
	sort.Slice(result, func(i, k int) bool { return result[i].OperationID < result[k].OperationID })
	return result
}
