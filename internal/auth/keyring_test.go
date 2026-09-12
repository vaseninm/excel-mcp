package auth

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestKeyringGeneratesPersistsSignsAndReopens(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	random := bytes.NewReader(bytes.Repeat([]byte{0x31}, keyIDRandomBytes+signingKeyBytes))
	first, err := InitializeKeyring(KeyringConfig{Directory: directory, Random: random})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(first.Close)
	if !validKeyID(first.ActiveKeyID()) {
		t.Fatalf("active key id = %q", first.ActiveKeyID())
	}
	payload := []byte(`{"session":"session-a","operation_id":"operation-a"}`)
	signature, err := first.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	if signature.Version != signatureVersion || signature.KeyID != first.ActiveKeyID() {
		t.Fatalf("signature = %+v", signature)
	}
	if err := first.Verify(payload, signature); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if err := first.Verify(append(append([]byte(nil), payload...), 'x'), signature); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("tampered payload error = %v", err)
	}

	path := filepath.Join(directory, keyringStateName)
	state := readKeyringStateForTest(t, path)
	if len(state.Keys) != 1 || state.Keys[0].State != KeyStateActive {
		t.Fatalf("state = %+v", state)
	}
	secret, err := base64.RawURLEncoding.DecodeString(state.Keys[0].Secret)
	if err != nil {
		t.Fatal(err)
	}
	wantMAC := hmac.New(sha256.New, secret)
	_, _ = wantMAC.Write([]byte(signatureDomain))
	_, _ = wantMAC.Write(payload)
	if signature.MAC != base64.RawURLEncoding.EncodeToString(wantMAC.Sum(nil)) {
		t.Fatal("signature is not HMAC-SHA256 over the supplied bytes")
	}
	assertOwnerOnly(t, directory, path)

	second, err := OpenKeyring(KeyringConfig{Directory: directory, Random: errorReader{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(second.Close)
	if second.ActiveKeyID() != first.ActiveKeyID() {
		t.Fatalf("reopened active key = %q, want %q", second.ActiveKeyID(), first.ActiveKeyID())
	}
	if err := second.Verify(payload, signature); err != nil {
		t.Fatalf("reopened Verify: %v", err)
	}
}

func TestKeyringRotationKeepsOldSignaturesVerificationOnly(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	random := testKeyringRandom(0x42, 0x43)
	keyring, err := InitializeKeyring(KeyringConfig{Directory: directory, Random: random})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(keyring.Close)
	oldID := keyring.ActiveKeyID()
	oldSignature, err := keyring.Sign([]byte("old payload"))
	if err != nil {
		t.Fatal(err)
	}
	newID, err := keyring.Rotate()
	if err != nil {
		t.Fatal(err)
	}
	if newID == oldID || keyring.ActiveKeyID() != newID {
		t.Fatalf("rotation active = %q, old %q", newID, oldID)
	}
	if err := keyring.Verify([]byte("old payload"), oldSignature); err != nil {
		t.Fatalf("old signature after rotation: %v", err)
	}
	newSignature, err := keyring.Sign([]byte("new payload"))
	if err != nil {
		t.Fatal(err)
	}
	if newSignature.KeyID != newID {
		t.Fatalf("new signature key = %q, want %q", newSignature.KeyID, newID)
	}

	states := make(map[KeyID]KeyState)
	for _, key := range keyring.Keys() {
		states[key.ID] = key.State
	}
	if states[oldID] != KeyStateVerificationOnly || states[newID] != KeyStateActive {
		t.Fatalf("states = %+v", states)
	}

	reopened, err := OpenKeyring(KeyringConfig{Directory: directory, Random: errorReader{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	if err := reopened.Verify([]byte("old payload"), oldSignature); err != nil {
		t.Fatalf("reopened old signature: %v", err)
	}
	if err := reopened.Verify([]byte("new payload"), newSignature); err != nil {
		t.Fatalf("reopened new signature: %v", err)
	}
}

func TestKeyringRevocationRequiresConfirmationAndDestroysOldMaterial(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	random := testKeyringRandom(0x53, 0x54)
	keyring, err := InitializeKeyring(KeyringConfig{Directory: directory, Random: random})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(keyring.Close)
	oldID := keyring.ActiveKeyID()
	oldSignature, err := keyring.Sign([]byte("snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	if err := keyring.Revoke(oldID, ConfirmSigningKeyRevocation); !errors.Is(err, ErrActiveSigningKeyCannotRevoke) {
		t.Fatalf("active revoke error = %v", err)
	}
	if _, err := keyring.Rotate(); err != nil {
		t.Fatal(err)
	}
	if err := keyring.Revoke(oldID, ""); !errors.Is(err, ErrRevocationConfirmationNeeded) {
		t.Fatalf("unconfirmed revoke error = %v", err)
	}
	if warning := RevocationWarning(oldID); !strings.Contains(warning, string(oldID)) || !strings.Contains(warning, "disables") {
		t.Fatalf("warning = %q", warning)
	}
	if err := keyring.Revoke(oldID, ConfirmSigningKeyRevocation); err != nil {
		t.Fatal(err)
	}
	if err := keyring.Verify([]byte("snapshot"), oldSignature); !errors.Is(err, ErrSigningKeyUnavailable) {
		t.Fatalf("revoked Verify error = %v", err)
	}
	state := readKeyringStateForTest(t, filepath.Join(directory, keyringStateName))
	for _, key := range state.Keys {
		if key.ID == oldID && (key.State != KeyStateRevoked || key.Secret != "") {
			t.Fatalf("revoked persisted key retained material: %+v", key)
		}
	}
	reopened, err := OpenKeyring(KeyringConfig{Directory: directory, Random: errorReader{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	if err := reopened.Verify([]byte("snapshot"), oldSignature); !errors.Is(err, ErrSigningKeyUnavailable) {
		t.Fatalf("reopened revoked Verify error = %v", err)
	}
}

func TestKeyringPersistenceFailureDisablesRuntimeUntilReopen(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	diskErr := errors.New("disk unavailable")
	random := testKeyringRandom(0x64, 0x65)
	keyring, err := openKeyring(
		KeyringConfig{Directory: directory, Random: random},
		true,
		atomicCreateKeyringFile,
		func(string, []byte, os.FileMode) error { return diskErr },
	)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(keyring.Close)
	if _, err := keyring.Rotate(); !errors.Is(err, diskErr) {
		t.Fatalf("Rotate error = %v", err)
	}
	if keyring.ActiveKeyID() != "" || len(keyring.Keys()) != 0 {
		t.Fatalf("failed persistence did not disable runtime: active=%q keys=%+v", keyring.ActiveKeyID(), keyring.Keys())
	}
	if _, err := keyring.Sign([]byte("payload")); !errors.Is(err, ErrSigningKeyUnavailable) {
		t.Fatalf("Sign after persistence failure = %v", err)
	}
	reopened, err := OpenKeyring(KeyringConfig{Directory: directory, Random: errorReader{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	if reopened.ActiveKeyID() == "" {
		t.Fatal("persisted pre-rotation keyring could not be reopened")
	}
}

func TestConcurrentKeyringFirstOpenConverges(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	results := make(chan *Keyring, 2)
	errorsChannel := make(chan error, 2)
	var wait sync.WaitGroup
	for _, fill := range []byte{0x71, 0x72} {
		wait.Add(1)
		go func(fill byte) {
			defer wait.Done()
			keyring, err := InitializeKeyring(KeyringConfig{Directory: directory, Random: &keyringBarrierReader{fill: fill, ready: ready, release: release}})
			if err != nil {
				errorsChannel <- err
				return
			}
			results <- keyring
		}(fill)
	}
	<-ready
	<-ready
	close(release)
	wait.Wait()
	close(results)
	close(errorsChannel)
	for err := range errorsChannel {
		t.Fatalf("OpenKeyring: %v", err)
	}
	var active KeyID
	count := 0
	for keyring := range results {
		count++
		if active == "" {
			active = keyring.ActiveKeyID()
		}
		if keyring.ActiveKeyID() != active {
			t.Fatalf("concurrent active keys differ: %q and %q", active, keyring.ActiveKeyID())
		}
		keyring.Close()
	}
	if count != 2 {
		t.Fatalf("results = %d, want 2", count)
	}
}

func TestOpenKeyringRejectsCorruptState(t *testing.T) {
	id := testKeyID(0x21)
	secret := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x22}, signingKeyBytes))
	validKey := fmt.Sprintf(`{"key_id":%q,"state":"active","secret":%q}`, id, secret)
	cases := map[string]string{
		"invalid json":       `{`,
		"unknown field":      fmt.Sprintf(`{"version":1,"active_key_id":%q,"keys":[%s],"extra":true}`, id, validKey),
		"duplicate property": fmt.Sprintf(`{"version":1,"version":1,"active_key_id":%q,"keys":[%s]}`, id, validKey),
		"multiple values":    fmt.Sprintf(`{"version":1,"active_key_id":%q,"keys":[%s]} {}`, id, validKey),
		"unknown version":    fmt.Sprintf(`{"version":2,"active_key_id":%q,"keys":[%s]}`, id, validKey),
		"duplicate key id":   fmt.Sprintf(`{"version":1,"active_key_id":%q,"keys":[%s,%s]}`, id, validKey, validKey),
		"active mismatch":    fmt.Sprintf(`{"version":1,"active_key_id":%q,"keys":[%s]}`, testKeyID(0x23), validKey),
		"invalid secret":     fmt.Sprintf(`{"version":1,"active_key_id":%q,"keys":[{"key_id":%q,"state":"active","secret":"weak"}]}`, id, id),
		"revoked secret":     fmt.Sprintf(`{"version":1,"active_key_id":%q,"keys":[%s,{"key_id":%q,"state":"revoked","secret":%q}]}`, id, validKey, testKeyID(0x24), secret),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "auth")
			if err := os.Mkdir(directory, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(directory, keyringStateName), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := OpenKeyring(KeyringConfig{Directory: directory}); !errors.Is(err, ErrKeyringStateCorrupt) {
				t.Fatalf("OpenKeyring error = %v", err)
			}
		})
	}
}

func TestOpenKeyringRejectsInsecureAndSymlinkPaths(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Run("directory permissions", func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "auth")
			if err := os.Mkdir(directory, 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := OpenKeyring(KeyringConfig{Directory: directory}); !errors.Is(err, ErrKeyringInsecurePermissions) {
				t.Fatalf("OpenKeyring error = %v", err)
			}
		})
		t.Run("file permissions", func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "auth")
			seed := bytes.NewReader(bytes.Repeat([]byte{0x34}, keyIDRandomBytes+signingKeyBytes))
			keyring, err := InitializeKeyring(KeyringConfig{Directory: directory, Random: seed})
			if err != nil {
				t.Fatal(err)
			}
			keyring.Close()
			path := filepath.Join(directory, keyringStateName)
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := OpenKeyring(KeyringConfig{Directory: directory}); !errors.Is(err, ErrKeyringInsecurePermissions) {
				t.Fatalf("OpenKeyring error = %v", err)
			}
		})
	}
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation commonly requires elevated privileges on Windows")
	}
	t.Run("symlink state", func(t *testing.T) {
		directory := filepath.Join(t.TempDir(), "auth")
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "outside.json")
		if err := os.WriteFile(target, []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(directory, keyringStateName)); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenKeyring(KeyringConfig{Directory: directory}); !errors.Is(err, ErrKeyringStateCorrupt) {
			t.Fatalf("OpenKeyring error = %v", err)
		}
	})
}

func TestKeyringFormattingAndCloseDoNotExposeSecrets(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	keyring, err := InitializeKeyring(KeyringConfig{
		Directory: directory,
		Random:    bytes.NewReader(bytes.Repeat([]byte{0x45}, keyIDRandomBytes+signingKeyBytes)),
	})
	if err != nil {
		t.Fatal(err)
	}
	state := readKeyringStateForTest(t, filepath.Join(directory, keyringStateName))
	signature, err := keyring.Sign([]byte("payload"))
	if err != nil {
		t.Fatal(err)
	}
	for _, formatted := range []string{
		fmt.Sprintf("%v", keyring),
		fmt.Sprintf("%+v", keyring),
		fmt.Sprintf("%#v", keyring),
		fmt.Sprintf("%v", signature),
		fmt.Sprintf("%#v", signature),
	} {
		if strings.Contains(formatted, state.Keys[0].Secret) || strings.Contains(formatted, signature.MAC) || !strings.Contains(formatted, "REDACTED") {
			t.Fatalf("unsafe formatting: %s", formatted)
		}
	}
	encodedKeyring, err := json.Marshal(keyring)
	if err != nil {
		t.Fatal(err)
	}
	if string(encodedKeyring) != "{}" {
		t.Fatalf("keyring JSON exposed internal fields: %s", encodedKeyring)
	}
	keyring.Close()
	if _, err := keyring.Sign([]byte("payload")); !errors.Is(err, ErrSigningKeyUnavailable) {
		t.Fatalf("Sign after Close error = %v", err)
	}
	if err := keyring.Verify([]byte("payload"), signature); !errors.Is(err, ErrSigningKeyUnavailable) {
		t.Fatalf("Verify after Close error = %v", err)
	}
}

func TestPairingCredentialChangesDoNotAffectSigningKeyring(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	keyring, err := InitializeKeyring(KeyringConfig{Directory: directory, Random: testKeyringRandom(0x81, 0x82)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(keyring.Close)
	payload := []byte("restore-token-payload")
	beforePairingChange, err := keyring.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}

	oldPairing, err := OpenPairing(PairingConfig{ConfiguredSecret: testPairingSecret(0x83)})
	if err != nil {
		t.Fatal(err)
	}
	newPairing, err := OpenPairing(PairingConfig{ConfiguredSecret: testPairingSecret(0x84)})
	if err != nil {
		t.Fatal(err)
	}
	if oldPairing.ValidateBearer(context.Background(), testPairingSecret(0x84)) || !newPairing.ValidateBearer(context.Background(), testPairingSecret(0x84)) {
		t.Fatal("pairing credential did not change independently")
	}
	if err := keyring.Verify(payload, beforePairingChange); err != nil {
		t.Fatalf("pairing change invalidated restore signature: %v", err)
	}

	rotatedID, err := keyring.Rotate()
	if err != nil {
		t.Fatal(err)
	}
	if rotatedID == beforePairingChange.KeyID {
		t.Fatal("signing rotation did not change key id")
	}
	if err := keyring.Verify(payload, beforePairingChange); err != nil {
		t.Fatalf("signing rotation invalidated old restore signature: %v", err)
	}
	if !newPairing.ValidateBearer(context.Background(), testPairingSecret(0x84)) {
		t.Fatal("signing rotation changed pairing credential")
	}
}

func TestMissingOrUnknownSigningKeyNeverBypassesVerification(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	first, err := InitializeKeyring(KeyringConfig{Directory: directory, Random: testKeyringRandom(0x91)})
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("snapshot")
	signature, err := first.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	if err := os.Remove(filepath.Join(directory, keyringStateName)); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenKeyring(KeyringConfig{Directory: directory, Random: testKeyringRandom(0x92)}); !errors.Is(err, ErrKeyringStateMissing) {
		t.Fatalf("open after state loss = %v, want missing state", err)
	}

	unknown := signature
	unknown.KeyID = testKeyID(0x93)
	available, err := InitializeKeyring(KeyringConfig{Directory: filepath.Join(t.TempDir(), "fresh"), Random: testKeyringRandom(0x94)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(available.Close)
	if err := available.Verify(payload, unknown); !errors.Is(err, ErrSigningKeyUnavailable) {
		t.Fatalf("unknown key verification = %v", err)
	}
	for name, malformed := range map[string]Signature{
		"version": {Version: 2, KeyID: available.ActiveKeyID(), MAC: signature.MAC},
		"key id":  {Version: signatureVersion, KeyID: "../key", MAC: signature.MAC},
		"mac":     {Version: signatureVersion, KeyID: available.ActiveKeyID(), MAC: "not-base64"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := available.Verify(payload, malformed); !errors.Is(err, ErrInvalidSignature) {
				t.Fatalf("Verify error = %v, want invalid signature", err)
			}
		})
	}
}

func readKeyringStateForTest(t *testing.T, path string) keyringStateFile {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state keyringStateFile
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func testKeyID(fill byte) KeyID {
	return KeyID(keyIDPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{fill}, keyIDRandomBytes)))
}

func testKeyringRandom(fills ...byte) io.Reader {
	data := make([]byte, 0, len(fills)*(keyIDRandomBytes+signingKeyBytes))
	for _, fill := range fills {
		data = append(data, bytes.Repeat([]byte{fill}, keyIDRandomBytes+signingKeyBytes)...)
	}
	return bytes.NewReader(data)
}

type keyringBarrierReader struct {
	fill    byte
	ready   chan<- struct{}
	release <-chan struct{}
	once    sync.Once
}

func (reader *keyringBarrierReader) Read(buffer []byte) (int, error) {
	reader.once.Do(func() {
		reader.ready <- struct{}{}
		<-reader.release
	})
	for index := range buffer {
		buffer[index] = reader.fill
	}
	return len(buffer), nil
}

var _ io.Reader = (*keyringBarrierReader)(nil)
