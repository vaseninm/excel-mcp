//go:build darwin || linux

package host

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/sessions"
	"excel-mcp/internal/setup"
)

type scopedBook struct {
	Session relay.SessionID `json:"session"`
	Resume  string          `json:"resume_credential"`
}

type hostFailedBindingStore struct {
	setup.EnrollmentStore
	publishes atomic.Int32
}

func (store *hostFailedBindingStore) Publish(context.Context, *setup.EnrollmentSnapshot, setup.EnrollmentDocument) (setup.EnrollmentSnapshot, error) {
	store.publishes.Add(1)
	return setup.EnrollmentSnapshot{}, setup.ErrEnrollmentOutcome
}

func hostScopedRegistrationBody(connection, resume string) string {
	body := map[string]any{"version": protocol.CurrentVersion, "connection_id": connection, "name": "Book " + connection, "active_sheet": "Sheet1"}
	if resume != "" {
		body["resume_credential"] = resume
	}
	raw, _ := json.Marshal(body)
	return string(raw)
}

func hostScopedBook(t *testing.T, client *http.Client, origin, key, connection string) scopedBook {
	t.Helper()
	raw := hostAuthorityCall(t, client, origin, relay.RegistrationsPath, http.MethodPost, key, hostScopedRegistrationBody(connection, ""), 200)
	var book scopedBook
	if json.Unmarshal(raw, &book) != nil || book.Session == "" || book.Resume == "" {
		t.Fatal("registration lacks durable continuity")
	}
	return book
}

func hostAnotherScopedKey(t *testing.T, client *http.Client, origin string, seed byte) string {
	t.Helper()
	raw := hostBootstrapCall(t, client, origin, relay.InvitationIssuePath, http.MethodPost, `{"version":1}`, hostTestPairingSecret(0x33), "", 200)
	var invite struct {
		Invitation string `json:"invitation"`
	}
	if json.Unmarshal(raw, &invite) != nil {
		t.Fatal("invitation decode")
	}
	key := setup.AddinCredentialPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{seed}, 32))
	body, _ := json.Marshal(map[string]any{"version": 1, "invitation": invite.Invitation, "credential": key})
	hostBootstrapCall(t, client, origin, relay.EnrollmentPath, http.MethodPost, string(body), "", origin, 200)
	return key
}

func hostScopedStream(t *testing.T, client *http.Client, origin, key string, book scopedBook, connection string) (<-chan error, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	query := url.Values{"session": {string(book.Session)}, "connection_id": {connection}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+relay.EventsPath+"?"+query.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	streamClient := &http.Client{Transport: client.Transport}
	response, err := streamClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	if response.StatusCode != 200 {
		response.Body.Close()
		t.Fatal("SSE admission", response.StatusCode)
	}
	reader := bufio.NewReader(response.Body)
	line, err := reader.ReadString('\n')
	if err != nil || line != "event: ready\n" {
		t.Fatal("missing ready frame", line, err)
	}
	done := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, reader); done <- err }()
	return done, ctx
}

func hostStreamMustClose(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2500 * time.Millisecond):
		t.Fatal("revoked idle SSE remained open")
	}
}

func hostScopedMutation(t *testing.T, instance *ServeRuntime, book scopedBook, suffix string) (relay.Correlation, *sessions.Handle) {
	t.Helper()
	c := relay.Correlation{RequestID: relay.RequestID("request-" + suffix), SessionID: book.Session, DeliveryID: relay.DeliveryID("delivery-" + suffix), Nonce: relay.Nonce("nonce-" + suffix), OperationID: relay.OperationID("operation-" + suffix)}
	handle, err := instance.registry.Enqueue(sessions.Request{Correlation: c, Kind: relay.KindMutation, Tool: "set_range", Payload: json.RawMessage(`{}`), Arguments: json.RawMessage(`{}`), Recovery: operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered), Deadline: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	return c, handle
}

func hostScopedResult(c relay.Correlation) string {
	body, _ := json.Marshal(map[string]any{"version": protocol.CurrentVersion, "id": c.RequestID, "session": c.SessionID, "nonce": c.Nonce, "delivery_id": c.DeliveryID, "operation_id": c.OperationID, "ok": true, "execution_state": "succeeded", "mutation_outcome": "applied", "retry_safe": false, "recovery": operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered), "result": map[string]any{"success": true, "scope": "range", "sheet": "Sheet1", "affected_range": "A1", "summary": "Updated Sheet1!A1", "restore_supported": false}})
	return string(body)
}

func hostRecoveryEnvelope(c relay.Correlation, connection string) map[string]any {
	return map[string]any{"version": protocol.CurrentVersion, "id": c.RequestID, "session": c.SessionID, "nonce": c.Nonce, "delivery_id": c.DeliveryID, "operation_id": c.OperationID, "connection_id": connection}
}

func hostSnapshotBody(c relay.Correlation, connection string) string {
	body := hostRecoveryEnvelope(c, connection)
	body["operation_kind"] = "set_range"
	body["snapshot_id"] = "snapshot-cutoff"
	body["snapshot"] = map[string]any{"version": 1, "sheet_id": "sheet-a", "address": "A1", "row_count": 1, "column_count": 1, "cells": [][]any{{map[string]any{"kind": "blank"}}}, "number_formats": [][]string{{"General"}}, "footprint": map[string]any{"contents": true, "number_format": false}}
	raw, _ := json.Marshal(body)
	return string(raw)
}

func TestScopedTransportRevokeClosesDependentBooksAndPreservesOperationsAcrossRestart(t *testing.T) {
	config, managed, instance, client, key := hostEnrollTransportFixture(t)
	otherKey := hostAnotherScopedKey(t, client, config.ProductionOrigin, 0x45)
	a := hostScopedBook(t, client, config.ProductionOrigin, key, "addin-a")
	b := hostScopedBook(t, client, config.ProductionOrigin, key, "addin-b")
	c := hostScopedBook(t, client, config.ProductionOrigin, otherKey, "addin-c")
	queuedBook := hostScopedBook(t, client, config.ProductionOrigin, key, "addin-queued")
	active, activeHandle := hostScopedMutation(t, instance, a, "active-cutoff")
	if _, err := instance.registry.Next(context.Background(), a.Session, "addin-a"); err != nil {
		t.Fatal(err)
	}
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RecoverySnapshotsPath, http.MethodPost, key, hostSnapshotBody(active, "addin-a"), 200)
	// No stream is opened for this book: its request must stay undispatched.
	queued, queuedHandle := hostScopedMutation(t, instance, queuedBook, "queued-cutoff")
	keys := map[string][]byte{}
	for _, file := range []string{"auth/pairing.json", "recovery/signing-keyring.json", "sessions/sessions.json"} {
		raw, err := os.ReadFile(filepath.Join(config.StateDirectory, file))
		if err != nil {
			t.Fatal(err)
		}
		keys[file] = raw
	}
	aDone, _ := hostScopedStream(t, client, config.ProductionOrigin, key, a, "addin-a")
	bDone, _ := hostScopedStream(t, client, config.ProductionOrigin, key, b, "addin-b")
	cDone, _ := hostScopedStream(t, client, config.ProductionOrigin, otherKey, c, "addin-c")
	adminRaw := hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentAdminStatusPath, http.MethodGet, "", hostTestPairingSecret(0x33), "", 200)
	var admin struct {
		Credentials []struct {
			Identity string `json:"identity"`
		} `json:"credentials"`
	}
	if err := json.Unmarshal(adminRaw, &admin); err != nil || len(admin.Credentials) != 2 {
		t.Fatal("owner credential status unavailable", err)
	}
	body, _ := json.Marshal(map[string]any{"version": 1, "identity": admin.Credentials[0].Identity})
	for _, done := range []<-chan error{aDone, bDone, cDone} {
		select {
		case <-done:
			t.Fatal("stream closed before revoke")
		default:
		}
	}
	hostBootstrapCall(t, client, config.ProductionOrigin, relay.EnrollmentRevokePath, http.MethodPost, string(body), hostTestPairingSecret(0x33), "", 200)
	for _, book := range instance.registry.Sessions() {
		if book.Workbook.ID == a.Session || book.Workbook.ID == b.Session || book.Workbook.ID == queuedBook.Session {
			if book.Connected || book.Queued != 0 || book.Active != 0 {
				t.Fatal("revoked book retained connection/work", book)
			}
		} else if book.Workbook.ID == c.Session && !book.Connected {
			t.Fatal("unrelated credential disconnected")
		}
	}
	hostStreamMustClose(t, aDone)
	hostStreamMustClose(t, bDone)
	select {
	case <-cDone:
		t.Fatal("unrelated SSE closed")
	default:
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := activeHandle.Wait(ctx); !errors.Is(err, sessions.ErrOutcomeUnknown) {
		t.Fatal("dispatched mutation not unknown", err)
	}
	if _, err := queuedHandle.Wait(ctx); !errors.Is(err, sessions.ErrSessionDisconnected) {
		t.Fatal("queued mutation not cancelled", err)
	}
	for _, correlation := range []relay.Correlation{active, queued} {
		status, err := instance.registry.OperationStatus(correlation.OperationID)
		if err != nil {
			t.Fatal(err)
		}
		if correlation == active {
			if status.Record.Execution != relay.ExecutionUnknown || status.Record.Recovery.SnapshotID != "snapshot-cutoff" {
				t.Fatal("unknown/recovery lost", status)
			}
		} else if status.Record.Execution != relay.ExecutionNotStarted || status.Record.Outcome != relay.MutationNotApplied {
			t.Fatal("queued work replayable/uncertain", status)
		}
	}
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodPost, key, hostScopedRegistrationBody("addin-reconnect", a.Resume), 401)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.ResultsPath, http.MethodPost, key, hostScopedResult(active), 401)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RecoverySnapshotsPath, http.MethodPost, key, hostSnapshotBody(active, "addin-a"), 401)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.OperationsPath+"/"+string(active.OperationID), http.MethodGet, hostTestPairingSecret(0x33), "", 200)
	for file, before := range keys {
		after, err := os.ReadFile(filepath.Join(config.StateDirectory, file))
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("revoke rewrote unrelated format/key", file, err)
		}
	}
	client.CloseIdleConnections()
	// Closing the surviving stream is ordinary transport cleanup, not revoke.
	if err := instance.registry.Disconnect(c.Session, "addin-c"); err != nil {
		t.Fatal(err)
	}
	hostStreamMustClose(t, cDone)
	// The existing drain waits its bounded timeout for an unresolved mutation
	// tombstone. Revoke has already made it UNKNOWN; shutdown must retain it.
	if err := instance.Shutdown(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("unknown mutation did not retain bounded drain semantics", err)
	}
	var err error
	config.Enrollment, err = setup.NewEnrollmentRegistry(managed.Enrollment, managed.Config, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	after := hostStartBootstrap(t, config)
	status, err := after.registry.OperationStatus(active.OperationID)
	if err != nil || status.Record.Execution != relay.ExecutionUnknown || status.Record.Recovery.SnapshotID != "snapshot-cutoff" {
		t.Fatal("restart lost uncertain outcome/recovery", err)
	}
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.OperationsPath+"/"+string(active.OperationID), http.MethodGet, hostTestPairingSecret(0x33), "", 200)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodPost, key, hostScopedRegistrationBody("addin-restart", a.Resume), 401)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodPost, otherKey, hostScopedRegistrationBody("addin-c-restart", c.Resume), 200)
	if len(after.registry.Sessions()) != 1 {
		t.Fatal("restart replayed revoked sessions")
	}
}

func TestScopedTransportOwnershipRejectsSessionHijackAndSurvivesRestart(t *testing.T) {
	config, managed, instance, client, key := hostEnrollTransportFixture(t)
	otherKey := hostAnotherScopedKey(t, client, config.ProductionOrigin, 0x45)
	book := hostScopedBook(t, client, config.ProductionOrigin, key, "addin-a")
	legacy := hostScopedBook(t, client, config.ProductionOrigin, hostTestPairingSecret(0x33), "legacy-a")
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodPost, otherKey, hostScopedRegistrationBody("hijack", book.Resume), 403)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodPost, key, hostScopedRegistrationBody("adopt", legacy.Resume), 403)
	query := url.Values{"session": {string(book.Session)}, "connection_id": {"addin-a"}}
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.EventsPath+"?"+query.Encode(), http.MethodGet, otherKey, "", 403)
	for _, snapshot := range instance.registry.Sessions() {
		if snapshot.Workbook.ID == book.Session && snapshot.Workbook.ConnectionID != "addin-a" {
			t.Fatal("denied hijack modified live session")
		}
	}
	correlation, handle := hostScopedMutation(t, instance, book, "ownership")
	if _, err := instance.registry.Next(context.Background(), book.Session, "addin-a"); err != nil {
		t.Fatal(err)
	}
	ack, _ := json.Marshal(map[string]any{"version": protocol.CurrentVersion, "id": correlation.RequestID, "session": book.Session, "nonce": correlation.Nonce, "delivery_id": correlation.DeliveryID, "operation_id": correlation.OperationID})
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.AcknowledgementsPath, http.MethodPost, otherKey, string(ack), 403)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.ResultsPath, http.MethodPost, otherKey, hostScopedResult(correlation), 403)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RecoverySnapshotsPath, http.MethodPost, otherKey, hostSnapshotBody(correlation, "addin-a"), 403)
	baseline := hostRecoveryEnvelope(correlation, "addin-a")
	baseline["operation_kind"] = "set_range"
	baseline["snapshot_id"] = "snapshot-cutoff"
	baseline["snapshot_digest"] = strings.Repeat("1", 64)
	baseline["footprint_digest"] = strings.Repeat("2", 64)
	var snapshotPayload map[string]any
	json.Unmarshal([]byte(hostSnapshotBody(correlation, "addin-a")), &snapshotPayload)
	baseline["baseline"] = snapshotPayload["snapshot"]
	baselineRaw, _ := json.Marshal(baseline)
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RecoveryBaselinesPath, http.MethodPost, otherKey, string(baselineRaw), 403)
	for _, path := range []string{relay.RecoveryRestoreAuthorizationsPath, relay.RecoveryRestoredPath} {
		body := hostRecoveryEnvelope(correlation, "addin-a")
		body["restore_token"] = "restore-v1.payload.signature"
		if path == relay.RecoveryRestoredPath {
			body["source_operation_id"] = "operation-source"
			body["snapshot_id"] = "snapshot-cutoff"
		}
		raw, _ := json.Marshal(body)
		hostAuthorityCall(t, client, config.ProductionOrigin, path, http.MethodPost, otherKey, string(raw), 403)
	}
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.ResultsPath, http.MethodPost, key, hostScopedResult(correlation), 204)
	if _, err := handle.Wait(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := instance.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	var err error
	config.Enrollment, err = setup.NewEnrollmentRegistry(managed.Enrollment, managed.Config, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	after := hostStartBootstrap(t, config)
	raw := hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodPost, key, hostScopedRegistrationBody("addin-new", book.Resume), 200)
	var resumed struct {
		Session relay.SessionID `json:"session"`
		Resumed bool            `json:"resumed"`
	}
	if json.Unmarshal(raw, &resumed) != nil || resumed.Session != book.Session || !resumed.Resumed {
		t.Fatal("restart lost exact binding")
	}
	if err := after.registry.Disconnect(book.Session, "addin-a"); err != nil {
		t.Fatal(err)
	}
	if after.registry.AuthorizeConnection(book.Session, "addin-new") != nil {
		t.Fatal("stale stream cleanup disconnected new connection")
	}
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodPost, hostTestPairingSecret(0x33), hostScopedRegistrationBody("legacy-new", legacy.Resume), 200)
}

func TestScopedTransportIdleSSEClosesOnProtectedStateLoss(t *testing.T) {
	for _, mode := range []string{"missing", "permissions"} {
		t.Run(mode, func(t *testing.T) {
			config, _, instance, client, key := hostEnrollTransportFixture(t)
			book := hostScopedBook(t, client, config.ProductionOrigin, key, "addin-a")
			done, _ := hostScopedStream(t, client, config.ProductionOrigin, key, book, "addin-a")
			file := filepath.Join(config.StateDirectory, "auth/bootstrap/enrollments.json")
			if mode == "missing" {
				if err := os.Rename(file, filepath.Join(filepath.Dir(config.StateDirectory), "retained-authority")); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Chmod(file, 0o644); err != nil {
				t.Fatal(err)
			}
			// No transport/admin call triggers the check: the host maintenance loop
			// must notice protected loss while SSE has no queued commands.
			hostStreamMustClose(t, done)
			if instance.registry.Sessions()[0].Connected {
				t.Fatal("uncertain scoped session remained connected")
			}
			hostAuthorityCall(t, client, config.ProductionOrigin, relay.RegistrationsPath, http.MethodGet, key, "", 503)
			hostAuthorityCall(t, client, config.ProductionOrigin, relay.SessionsPath, http.MethodGet, hostTestPairingSecret(0x33), "", 200)
		})
	}
}

func TestScopedTransportShutdownStillAcceptsDurableResultDuringDrain(t *testing.T) {
	config, _, instance, client, key := hostEnrollTransportFixture(t)
	book := hostScopedBook(t, client, config.ProductionOrigin, key, "addin-a")
	c, handle := hostScopedMutation(t, instance, book, "scoped-drain")
	if _, err := instance.registry.Next(context.Background(), book.Session, "addin-a"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- instance.Shutdown(ctx) }()
	for {
		_, err := instance.registry.Enqueue(sessions.Request{Kind: relay.KindRead, Correlation: relay.Correlation{RequestID: "probe", SessionID: book.Session, Nonce: "probe", DeliveryID: "probe"}, Deadline: time.Now().Add(-time.Minute)})
		if errors.Is(err, sessions.ErrClosed) {
			break
		}
		if !errors.Is(err, sessions.ErrRequestExpired) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("no drain boundary")
		case <-time.After(time.Millisecond):
		}
	}
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.ResultsPath, http.MethodPost, key, hostScopedResult(c), 204)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	status, err := instance.registry.OperationStatus(c.OperationID)
	if err != nil || status.Record.Execution != relay.ExecutionSucceeded || !status.ResultAvailable {
		t.Fatal("scoped result lost during drain", err)
	}
}

func TestScopedTransportFailedBindingNeverAcknowledgesResumeCredential(t *testing.T) {
	config, managed, before, client, key := hostEnrollTransportFixture(t)
	if err := before.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	client.CloseIdleConnections()
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatal("fixture requires an explicit TLS transport")
	}
	// Restart the connection pool as well as the server: a stale keep-alive
	// failure must not stand in for the injected binding publication failure.
	freshTransport := transport.Clone()
	freshTransport.DisableKeepAlives = true
	client = &http.Client{Transport: freshTransport, Timeout: client.Timeout}
	t.Cleanup(client.CloseIdleConnections)
	store := &hostFailedBindingStore{EnrollmentStore: managed.Enrollment}
	var err error
	config.Enrollment, err = setup.NewEnrollmentRegistry(store, managed.Config, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	instance := hostStartBootstrap(t, config)
	request, err := http.NewRequest(http.MethodPost, config.ProductionOrigin+relay.RegistrationsPath, strings.NewReader(hostScopedRegistrationBody("failed-binding", "")))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	response, requestErr := client.Do(request)
	if requestErr == nil {
		raw, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if response.StatusCode == 200 || bytes.Contains(raw, []byte("resume-v1.")) || bytes.Contains(raw, []byte(key)) {
			t.Fatal("failed publication exposed successful registration")
		}
	}
	// Native deadline cancellation may end the HTTP exchange instead of sending
	// an error body, but only after the intended publication hook ran exactly
	// once. A pre-dispatch HTTP failure is not coverage of this security path.
	if calls := store.publishes.Load(); calls != 1 {
		t.Fatalf("binding publication hook ran %d times, expected 1 (HTTP error: %v)", calls, requestErr)
	}
	// Either way, no session acknowledgement or live authority may escape.
	books := instance.registry.Sessions()
	if len(books) != 1 || books[0].Connected || books[0].Active != 0 {
		t.Fatal("unacknowledged workbook retained live authority", books)
	}
	if config.Enrollment.ValidateBearer(context.Background(), key) {
		t.Fatal("uncertain registry kept authenticating")
	}
	hostAuthorityCall(t, client, config.ProductionOrigin, relay.SessionsPath, http.MethodGet, hostTestPairingSecret(0x33), "", 200)
}
