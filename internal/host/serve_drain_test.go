package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"excel-mcp/internal/operations"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/sessions"
)

func TestServeShutdownAcceptsDurableHTTPSResultDuringDrain(t *testing.T) {
	serverTLS, clientTLS := hostTestTLS(t)
	secret := hostTestPairingSecret(0x46)
	runtime, err := NewServeRuntime(ServeConfig{Address: "127.0.0.1:0", StateDirectory: hostTestState(t), TLSConfig: serverTLS, Assets: hostTestAssets(), PairingSecret: secret})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Shutdown(context.Background()) })
	book, _, err := runtime.registry.RegisterNew("connection-a", "A.xlsx", "Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	correlation := relay.Correlation{RequestID: "request-drain", SessionID: book.ID, DeliveryID: "delivery-drain", Nonce: "nonce-drain", OperationID: "operation-drain"}
	handle, err := runtime.registry.Enqueue(sessions.Request{Correlation: correlation, Kind: relay.KindMutation, Tool: "set_range", Payload: json.RawMessage(`{}`), Arguments: json.RawMessage(`{"operation_id":"operation-drain"}`), Deadline: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.registry.Next(context.Background(), book.ID, "connection-a"); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runtime.Shutdown(ctx) }()
	// Admission must be closed before testing the result POST. A deliberately
	// expired read observes this boundary without issuing any command/credential.
	for {
		_, err := runtime.registry.Enqueue(sessions.Request{Kind: relay.KindRead, Correlation: relay.Correlation{RequestID: "probe", SessionID: book.ID, Nonce: "probe", DeliveryID: "probe"}, Deadline: time.Now().Add(-time.Minute)})
		if errors.Is(err, sessions.ErrClosed) {
			break
		}
		if !errors.Is(err, sessions.ErrRequestExpired) {
			t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("shutdown never entered drain")
		case <-time.After(time.Millisecond):
		}
	}
	body, err := json.Marshal(map[string]any{
		"version": "1.0.0", "id": correlation.RequestID, "session": book.ID,
		"nonce": correlation.Nonce, "delivery_id": correlation.DeliveryID, "operation_id": correlation.OperationID,
		"ok": true, "execution_state": "succeeded", "mutation_outcome": "applied", "retry_safe": false,
		"recovery": operations.UnavailableRecovery(operations.RecoveryReasonSnapshotNotRegistered),
		"result":   map[string]any{"success": true, "scope": "range", "sheet": "Sheet1", "affected_range": "A1", "summary": "Updated Sheet1!A1", "restore_supported": false},
	})
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+runtime.Addr().String()+relay.ResultsPath, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+secret)
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: clientTLS}}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal("shutdown refused in-flight result POST", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatal("durable ACK", response.StatusCode)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := handle.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	status, err := runtime.registry.OperationStatus(correlation.OperationID)
	if err != nil || status.Record.Execution != relay.ExecutionSucceeded || !status.ResultAvailable {
		t.Fatal("accepted result lost during shutdown", err)
	}
}

func TestServeShutdownTimeoutRetainsUnknownRecoveryAndExistingKeys(t *testing.T) {
	serverTLS, _ := hostTestTLS(t)
	state := hostTestState(t)
	config := ServeConfig{Address: "127.0.0.1:0", StateDirectory: state, TLSConfig: serverTLS, Assets: hostTestAssets()}
	runtime, err := NewServeRuntime(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Shutdown(context.Background()) })
	keys := map[string][]byte{}
	for _, name := range []string{"auth/pairing.json", "recovery/signing-keyring.json"} {
		keys[name], err = os.ReadFile(filepath.Join(state, name))
		if err != nil {
			t.Fatal(err)
		}
	}
	book, credential, err := runtime.registry.RegisterNew("connection-a", "A.xlsx", "Sheet1")
	if err != nil {
		t.Fatal(err)
	}
	correlation := relay.Correlation{RequestID: "request-timeout", SessionID: book.ID, DeliveryID: "delivery-timeout", Nonce: "nonce-timeout", OperationID: "operation-timeout"}
	if _, err := runtime.registry.Enqueue(sessions.Request{Correlation: correlation, Kind: relay.KindMutation, Tool: "set_range", Payload: json.RawMessage(`{}`), Arguments: json.RawMessage(`{}`), Deadline: time.Now().Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.registry.Next(context.Background(), book.ID, "connection-a"); err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := runtime.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("pending work did not reach bounded shutdown", err)
	}
	after, err := NewServeRuntime(config)
	if err != nil {
		t.Fatal("restart lost private state", err)
	}
	defer after.Shutdown(context.Background())
	if _, err := after.registry.Resume(credential, "connection-b", "A.xlsx", "Sheet1"); err != nil {
		t.Fatal("session continuity lost", err)
	}
	status, err := after.registry.OperationStatus(correlation.OperationID)
	if err != nil || status.Record.Execution != relay.ExecutionUnknown || status.Record.Outcome != relay.MutationUnknown {
		t.Fatal("UNKNOWN lost on restart", status, err)
	}
	for name, before := range keys {
		current, err := os.ReadFile(filepath.Join(state, name))
		if err != nil || !bytes.Equal(current, before) {
			t.Fatal("shutdown/restart changed auth or recovery keys", name, err)
		}
	}
}
