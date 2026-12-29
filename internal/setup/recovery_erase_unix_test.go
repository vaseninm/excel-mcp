//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"sync"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/operations"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/sessions"
	"golang.org/x/sys/unix"
)

func recoveryEraseFixture(t *testing.T) (*PrivateState, Snapshot, *uninstallFilesServiceFixture, *time.Time, map[string][]byte) {
	t.Helper()
	state, _, _, observer, now := uninstallOwnedFilesFixture(t, ResourceService)
	session, preview, digest := beginOwnedFiles(t, state, observer, now)
	if _, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return *now }, nil); err != nil {
		t.Fatal(err)
	}
	before, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	root := before.Runtime.StateDir
	// Move only this helper's opaque fixture outside the erase inventory.
	if err := os.Rename(path.Join(root, "recovery/quarantine-retained-key"), path.Join(path.Dir(root), "fixture-opaque-recovery-retained")); err != nil {
		t.Fatal(err)
	}
	keys, err := auth.InitializeKeyring(auth.KeyringConfig{Directory: path.Join(root, "recovery")})
	if err != nil {
		t.Fatal(err)
	}
	keys.Close()
	store, err := sessions.OpenResumeStore(sessions.ResumeStoreConfig{Directory: path.Join(root, "sessions"), Now: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Issue(); err != nil {
		t.Fatal(err)
	}
	if os.MkdirAll(path.Join(root, "operations/results"), 0o700) != nil {
		t.Fatal("operations directory")
	}
	writeFixture(t, path.Join(root, "operations/operations.json"), []byte(`{"version":1,"operations":{}}`))
	writeFixture(t, path.Join(root, "serve.lock"), nil)
	files := map[string][]byte{}
	for _, name := range []string{"recovery/signing-keyring.json", "operations/operations.json", "sessions/sessions.json", "auth/quarantine-retained-key"} {
		raw, err := os.ReadFile(path.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = raw
	}
	*now = now.Add(time.Minute)
	return state, before, observer, now, files
}

func recoveryEraseChoice(preview RecoveryErasePreview, digest string) RecoveryEraseChoice {
	return RecoveryEraseChoice{Version: ModelVersion, Action: "approve-recovery-erase", PlanID: preview.PlanID, PreviewSHA256: digest,
		ApproveErase: true, AcceptRestoreLoss: true, AcceptStatusLoss: true, AcceptNoForensicWipe: true}
}

// Use the real operation writer only to prepare isolated data. Erase preview
// must validate it without opening the writer, recovering inflight records or
// performing TTL cleanup. This includes both result kinds and an unknown write.
func recoveryEraseOperationBodies(t *testing.T, root string, now *time.Time) map[string][]byte {
	t.Helper()
	journal, err := operations.Open(operations.Config{Directory: path.Join(root, "operations"), Now: func() time.Time { return *now }})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	for index, operationID := range []relay.OperationID{"erase-result", "erase-error", "erase-unknown"} {
		correlation := relay.Correlation{OperationID: operationID, SessionID: "erase-session", RequestID: "erase-request", Nonce: "erase-nonce", DeliveryID: "erase-delivery"}
		identity := operations.Identity{OperationID: operationID, SessionID: correlation.SessionID, Tool: "set_range", Arguments: json.RawMessage(`{"range":"A1","values":[[1]]}`), Correlation: correlation}
		if _, created, err := journal.Reserve(identity); err != nil || !created {
			t.Fatal("fixture reserve", err)
		}
		if err := journal.MarkPossiblyDispatched(operationID, correlation); err != nil {
			t.Fatal(err)
		}
		if index == 2 {
			if err := journal.MarkUnknown(operationID); err != nil {
				t.Fatal(err)
			}
			continue
		}
		body := json.RawMessage(`{"fixture":"owned-result-body"}`)
		completion := relay.Completion{Execution: relay.ExecutionSucceeded, Outcome: relay.MutationApplied, PayloadDigest: contentDigest(body)}
		if index == 1 {
			body = json.RawMessage(`{"fixture":"owned-error-body"}`)
			completion = relay.Completion{Execution: relay.ExecutionFailed, Outcome: relay.MutationUnknown, PayloadDigest: contentDigest(body)}
		}
		if _, err := journal.Complete(operationID, correlation, completion, body, operations.Recovery{}); err != nil {
			t.Fatal("fixture completion", err)
		}
		status, err := journal.Status(operationID)
		if err != nil || !status.ResultAvailable {
			t.Fatal("fixture body unavailable", err)
		}
		name := path.Join("operations/results", status.Record.ResultRef)
		raw, err := os.ReadFile(path.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = raw
	}
	ledger, err := os.ReadFile(path.Join(root, "operations/operations.json"))
	if err != nil {
		t.Fatal(err)
	}
	files["operations/operations.json"] = ledger
	return files
}

func TestRecoveryEraseIncludesExactResultErrorAndUnknownOperationInventory(t *testing.T) {
	state, before, observer, now, originals := recoveryEraseFixture(t)
	for name, raw := range recoveryEraseOperationBodies(t, before.Runtime.StateDir, now) {
		originals[name] = raw
	}
	// All bodies are past the default TTL. Inventory must not silently run the
	// operation writer's cleanup or classify the unknown mutation as terminal.
	*now = now.Add(48 * time.Hour)
	session, preview, digest, err := BeginRecoveryEraseConsent(context.Background(), state, observer, func() time.Time { return *now }, nil)
	if err != nil || preview.Files != 5 {
		t.Fatal("nonempty erase preview", preview, err)
	}
	defer session.Close()
	var total int64
	for name, data := range originals {
		raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, name))
		if err != nil || !bytes.Equal(raw, data) {
			t.Fatal("preview cleaned or recovered operation inventory")
		}
		if name != "auth/quarantine-retained-key" {
			total += int64(len(data))
		}
	}
	if preview.Bytes != total {
		t.Fatal("body bytes omitted from warning")
	}
	result, err := EraseApprovedRecovery(context.Background(), state, session, recoveryEraseChoice(preview, digest), func() time.Time { return *now })
	if err != nil || !result.Committed || result.FilesErased != 5 {
		t.Fatal("nonempty recovery erasure", result, err)
	}
	for name, data := range originals {
		raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, name))
		if name == "auth/quarantine-retained-key" {
			if err != nil || !bytes.Equal(raw, data) {
				t.Fatal("owner auth changed")
			}
		} else if err != nil || len(raw) != 0 {
			t.Fatal("recognised recovery body retained")
		}
	}
}

func TestRecoveryEraseRefusesUnboundOrChangedOperationBodies(t *testing.T) {
	for _, issue := range []string{"payload-digest", "operation-binding", "body-kind", "duplicate-field", "missing-body", "hard-linked-body"} {
		t.Run(issue, func(t *testing.T) {
			state, before, observer, now, originals := recoveryEraseFixture(t)
			files := recoveryEraseOperationBodies(t, before.Runtime.StateDir, now)
			var name string
			for candidate := range files {
				if path.Dir(candidate) == "operations/results" {
					name = candidate
					break
				}
			}
			if name == "" {
				t.Fatal("missing fixture body")
			}
			target := path.Join(before.Runtime.StateDir, name)
			raw := files[name]
			switch issue {
			case "payload-digest", "operation-binding", "body-kind":
				var body map[string]json.RawMessage
				if json.Unmarshal(raw, &body) != nil {
					t.Fatal("fixture body codec")
				}
				field, value := "body", `{"fixture":"tampered"}`
				if issue == "operation-binding" {
					field, value = "operation_id", `"another-operation"`
				} else if issue == "body-kind" {
					field, value = "kind", `"unsupported"`
				}
				body[field] = json.RawMessage(value)
				raw, _ = json.Marshal(body)
				writeFixture(t, target, raw)
			case "duplicate-field":
				writeFixture(t, target, bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1))
			case "missing-body":
				if os.Rename(target, path.Join(path.Dir(before.Runtime.StateDir), "retained-fixture-body")) != nil {
					t.Fatal("missing body fixture")
				}
			case "hard-linked-body":
				if os.Link(target, path.Join(path.Dir(before.Runtime.StateDir), "retained-fixture-body")) != nil {
					t.Fatal("hard link fixture")
				}
			}
			if session, _, _, err := BeginRecoveryEraseConsent(context.Background(), state, observer, func() time.Time { return *now }, nil); err == nil || session != nil {
				t.Fatal("unproven operation body offered for erasure")
			}
			for _, retained := range []string{"recovery/signing-keyring.json", "sessions/sessions.json", "auth/quarantine-retained-key"} {
				raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, retained))
				if err != nil || !bytes.Equal(raw, originals[retained]) {
					t.Fatal("failed inventory erased other data")
				}
			}
			if _, err := os.Stat(path.Join(before.Runtime.StateDir, recoveryErasureFile)); !os.IsNotExist(err) {
				t.Fatal("failed inventory wrote erasure intent")
			}
		})
	}
}

func TestRecoveryEraseSeparateConsentErasesOnlyRecognisedDataAndRetainsMetadata(t *testing.T) {
	state, before, observer, now, originals := recoveryEraseFixture(t)
	session, preview, digest, err := BeginRecoveryEraseConsent(context.Background(), state, observer, func() time.Time { return *now }, nil)
	if err != nil || preview.Files != 3 || len(preview.Warnings) != 5 {
		t.Fatal("erase preview", preview, err)
	}
	for name, data := range originals {
		if raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, name)); err != nil || !bytes.Equal(raw, data) {
			t.Fatal("preview changed recovery")
		}
	}
	raw, _ := json.Marshal(session)
	if string(raw) != `"recovery erase session [INTERNAL]"` {
		t.Fatal("session leaked")
	}
	result, err := EraseApprovedRecovery(context.Background(), state, session, recoveryEraseChoice(preview, digest), func() time.Time { return *now })
	if err != nil || !result.Committed || result.Pending || result.FilesErased != 3 {
		t.Fatal("erase", result, err)
	}
	for name, data := range originals {
		raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, name))
		if name == "auth/quarantine-retained-key" {
			if err != nil || !bytes.Equal(raw, data) {
				t.Fatal("owner auth changed")
			}
		} else if err != nil || len(raw) != 0 {
			t.Fatal("recovery data remains")
		}
	}
	after, err := state.Load()
	if err != nil || !reflect.DeepEqual(after, before) {
		t.Fatal("minimal ownership/TLS changed")
	}
	if _, _, _, err := BeginRecoveryEraseConsent(context.Background(), state, observer, func() time.Time { return *now }, nil); err == nil {
		t.Fatal("erase receipt replay allowed")
	}
	if _, err := auth.OpenKeyring(auth.KeyringConfig{Directory: path.Join(before.Runtime.StateDir, "recovery")}); err == nil {
		t.Fatal("empty keyring silently regenerated")
	}
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("fixture state close")
	}
	reopened, err := OpenPrivatePublicationRecovery(platform, nil)
	if err != nil {
		t.Fatal("fresh process cannot recognise erase receipt", err)
	}
	reopened.mu.Lock()
	pair, _, pairErr := readInitialPublication(reopened.directory, reopened.platform)
	_, _, receiptErr := boundRecoveryErasureLocked(reopened, pair)
	reopened.mu.Unlock()
	if pairErr != nil || receiptErr != nil {
		t.Fatal("erase receipt corrupt", pairErr, receiptErr)
	}
	reopened.Close()
	env := DiscoveryEnvironment{Environment: Environment{Platform: platform, Clock: func() time.Time { return *now }}}
	if _, response, err := BeginSetupMaintenance(context.Background(), env, SetupMaintenanceRequest{Version: ModelVersion}, "uninstall"); err == nil || response.RecoveryRetained || response.RecoveryEraseResult == nil || !response.RecoveryEraseResult.Committed {
		t.Fatal("fresh invocation concealed prior erasure", response, err)
	}
}

func TestRecoveryEraseRefusesUnknownUnsafeOrActiveInventory(t *testing.T) {
	for _, issue := range []string{"unknown-key", "unknown-result", "corrupt-key", "duplicate-ledger", "symlink-key", "missing-lock", "active-relay", "loaded-job"} {
		t.Run(issue, func(t *testing.T) {
			state, before, observer, now, files := recoveryEraseFixture(t)
			root := before.Runtime.StateDir
			switch issue {
			case "unknown-key":
				writeFixture(t, path.Join(root, "recovery/user-key"), []byte("foreign"))
			case "unknown-result":
				writeFixture(t, path.Join(root, "operations/results/foreign.json"), []byte("foreign"))
			case "corrupt-key":
				writeFixture(t, path.Join(root, "recovery/signing-keyring.json"), []byte(`{}`))
			case "duplicate-ledger":
				writeFixture(t, path.Join(root, "operations/operations.json"), []byte(`{"version":1,"version":1,"operations":{}}`))
			case "symlink-key":
				if os.Rename(path.Join(root, "recovery/signing-keyring.json"), path.Join(path.Dir(root), "retained-key")) != nil || os.Symlink(path.Join(path.Dir(root), "retained-key"), path.Join(root, "recovery/signing-keyring.json")) != nil {
					t.Fatal("symlink fixture")
				}
			case "missing-lock":
				if os.Rename(path.Join(root, "serve.lock"), path.Join(root, "retained-serve.lock")) != nil {
					t.Fatal("lock fixture")
				}
			case "active-relay":
				lock, err := os.OpenFile(path.Join(root, "serve.lock"), os.O_RDWR, 0)
				if err != nil || unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
					t.Fatal("active fixture")
				}
				defer lock.Close()
			case "loaded-job":
				observer.value = ServiceObservation{Loaded: true, ProcessID: 42}
			}
			if _, _, _, err := BeginRecoveryEraseConsent(context.Background(), state, observer, func() time.Time { return *now }, nil); err == nil {
				t.Fatal("unsafe erase offered")
			}
			if raw, err := os.ReadFile(path.Join(root, "sessions/sessions.json")); err != nil || !bytes.Equal(raw, files["sessions/sessions.json"]) {
				t.Fatal("refusal erased data")
			}
			if _, err := os.Stat(path.Join(root, recoveryErasureFile)); !os.IsNotExist(err) {
				t.Fatal("preview wrote erase intent")
			}
		})
	}
}

func TestRecoveryEraseConsentAndInventoryAreRecheckedBeforeDispatch(t *testing.T) {
	for _, issue := range []string{"cancel", "missing-warning", "expired", "changed-file", "replaced-file", "new-directory"} {
		t.Run(issue, func(t *testing.T) {
			state, before, observer, now, originals := recoveryEraseFixture(t)
			session, preview, digest, err := BeginRecoveryEraseConsent(context.Background(), state, observer, func() time.Time { return *now }, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			choice := recoveryEraseChoice(preview, digest)
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveErase = "cancel", false
			case "missing-warning":
				choice.AcceptStatusLoss = false
			case "expired":
				*now = preview.ExpiresAt
			case "changed-file":
				writeFixture(t, path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json"), []byte("owner edit"))
			case "replaced-file":
				name := path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json")
				if os.Rename(name, name+".retained") != nil {
					t.Fatal("replacement fixture")
				}
				writeFixture(t, name, originals["recovery/signing-keyring.json"])
			case "new-directory":
				if os.Mkdir(path.Join(before.Runtime.StateDir, "sessions/foreign"), 0o700) != nil {
					t.Fatal("directory fixture")
				}
			}
			result, err := EraseApprovedRecovery(context.Background(), state, session, choice, func() time.Time { return *now })
			if issue == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("cancel", err)
				}
			} else if err == nil || result.FilesErased != 0 {
				t.Fatal("unsafe dispatch", result, err)
			}
			if raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, "operations/operations.json")); err != nil || !bytes.Equal(raw, originals["operations/operations.json"]) {
				t.Fatal("unapproved erasure")
			}
		})
	}
}

func TestRecoveryErasePartialOutcomeNeverRestartsOrConcealsLostKey(t *testing.T) {
	state, before, observer, now, originals := recoveryEraseFixture(t)
	session, preview, digest, err := BeginRecoveryEraseConsent(context.Background(), state, observer, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	session.native.checkpoint = func(stage string) error {
		if stage == "file-erased" {
			return ErrStateDurability
		}
		return nil
	}
	result, err := EraseApprovedRecovery(context.Background(), state, session, recoveryEraseChoice(preview, digest), func() time.Time { return *now })
	if err == nil || result.Committed || !result.Pending || result.FilesErased != 1 {
		t.Fatal("partial hidden", result, err)
	}
	if raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, "operations/operations.json")); err != nil || !bytes.Equal(raw, originals["operations/operations.json"]) {
		t.Fatal("partial erasure continued")
	}
	if _, _, _, err := BeginRecoveryEraseConsent(context.Background(), state, observer, func() time.Time { return *now }, nil); err == nil {
		t.Fatal("partial erasure automatically resumed")
	}
}

func TestRecoveryEraseCopiedSessionExecutesOnce(t *testing.T) {
	state, _, observer, now, _ := recoveryEraseFixture(t)
	session, preview, digest, err := BeginRecoveryEraseConsent(context.Background(), state, observer, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	copySession := *session
	var wg sync.WaitGroup
	errors := make(chan error, 2)
	for _, session := range []*RecoveryEraseSession{session, &copySession} {
		wg.Add(1)
		go func(session *RecoveryEraseSession) {
			defer wg.Done()
			_, err := EraseApprovedRecovery(context.Background(), state, session, recoveryEraseChoice(preview, digest), func() time.Time { return *now })
			errors <- err
		}(session)
	}
	wg.Wait()
	close(errors)
	success := 0
	for err := range errors {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatal("duplicated erasure", success)
	}
}
