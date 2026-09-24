package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"excel-mcp/internal/relay"
)

var _ relay.BearerValidator = (*Pairing)(nil)

func TestOpenPairingGeneratesPersistsAndReuses(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	firstBytes := bytes.Repeat([]byte{0x3c}, pairingSecretBytes)
	first, err := OpenPairing(PairingConfig{Directory: directory, Random: bytes.NewReader(firstBytes)})
	if err != nil {
		t.Fatalf("OpenPairing(first): %v", err)
	}
	if first.Source() != PairingSourceGenerated {
		t.Fatalf("first source = %q, want %q", first.Source(), PairingSourceGenerated)
	}

	path := filepath.Join(directory, pairingStateName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var state pairingStateFile
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !validPairingSecret(state.Secret) {
		t.Fatal("persisted secret is invalid")
	}
	if !first.ValidateBearer(context.Background(), state.Secret) {
		t.Fatal("generated pairing rejected its persisted bearer")
	}
	if first.ValidateBearer(context.Background(), state.Secret+"x") {
		t.Fatal("generated pairing accepted wrong bearer")
	}
	assertOwnerOnly(t, directory, path)

	second, err := OpenPairing(PairingConfig{Directory: directory, Random: errorReader{}})
	if err != nil {
		t.Fatalf("OpenPairing(second): %v", err)
	}
	if second.Source() != PairingSourcePersisted {
		t.Fatalf("second source = %q, want %q", second.Source(), PairingSourcePersisted)
	}
	if !second.ValidateBearer(context.Background(), state.Secret) {
		t.Fatal("reopened pairing did not reuse persisted bearer")
	}
}

func TestOpenPairingConfiguredSecretWinsWithoutPersistence(t *testing.T) {
	configured := testPairingSecret(0x2a)
	pairing, err := OpenPairing(PairingConfig{ConfiguredSecret: configured})
	if err != nil {
		t.Fatalf("OpenPairing: %v", err)
	}
	if pairing.Source() != PairingSourceConfigured {
		t.Fatalf("source = %q, want %q", pairing.Source(), PairingSourceConfigured)
	}
	if !pairing.ValidateBearer(context.Background(), configured) {
		t.Fatal("configured bearer rejected")
	}
}

func TestConfiguredSecretOverridesPersistedStateWithoutChangingIt(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	persisted, err := OpenPairing(PairingConfig{
		Directory: directory,
		Random:    bytes.NewReader(bytes.Repeat([]byte{0x11}, pairingSecretBytes)),
	})
	if err != nil {
		t.Fatalf("OpenPairing(persisted): %v", err)
	}
	before, err := os.ReadFile(filepath.Join(directory, pairingStateName))
	if err != nil {
		t.Fatalf("ReadFile(before): %v", err)
	}

	configured := testPairingSecret(0x22)
	override, err := OpenPairing(PairingConfig{Directory: directory, ConfiguredSecret: configured})
	if err != nil {
		t.Fatalf("OpenPairing(configured): %v", err)
	}
	after, err := os.ReadFile(filepath.Join(directory, pairingStateName))
	if err != nil {
		t.Fatalf("ReadFile(after): %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("configured override changed persisted pairing state")
	}
	if !override.ValidateBearer(context.Background(), configured) {
		t.Fatal("configured override rejected")
	}
	var state pairingStateFile
	if err := json.Unmarshal(before, &state); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if override.ValidateBearer(context.Background(), state.Secret) {
		t.Fatal("configured override accepted persisted bearer")
	}
	if !persisted.ValidateBearer(context.Background(), state.Secret) {
		t.Fatal("original pairing no longer accepts persisted bearer")
	}
}

func TestOpenPairingRejectsInvalidConfigurationAndSecret(t *testing.T) {
	if _, err := OpenPairing(PairingConfig{}); !errors.Is(err, ErrInvalidPairingConfig) {
		t.Fatalf("missing directory error = %v", err)
	}
	for _, secret := range []string{"short", pairingSecretPrefix + "!", testPairingSecret(0x42) + "x"} {
		if _, err := OpenPairing(PairingConfig{ConfiguredSecret: secret}); !errors.Is(err, ErrInvalidPairingSecret) {
			t.Fatalf("secret %q error = %v", secret, err)
		}
	}
}

func TestOpenPairingFailsClosedOnRandomAndPersistenceErrors(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	if _, err := OpenPairing(PairingConfig{Directory: directory, Random: errorReader{}}); err == nil || !strings.Contains(err.Error(), "generate pairing secret") {
		t.Fatalf("random error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, pairingStateName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state after random failure: %v", err)
	}

	want := errors.New("disk unavailable")
	_, err := openPairing(
		PairingConfig{Directory: directory, Random: bytes.NewReader(bytes.Repeat([]byte{1}, pairingSecretBytes))},
		func(string, []byte, os.FileMode) (bool, error) { return false, want },
	)
	if !errors.Is(err, want) {
		t.Fatalf("persistence error = %v, want %v", err, want)
	}
	if _, err := os.Stat(filepath.Join(directory, pairingStateName)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state after persistence failure: %v", err)
	}
}

func TestConcurrentFirstOpenConvergesOnOneSecret(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	results := make(chan *Pairing, 2)
	errors := make(chan error, 2)

	var wait sync.WaitGroup
	for _, fill := range []byte{0x61, 0x72} {
		wait.Add(1)
		go func(fill byte) {
			defer wait.Done()
			pairing, err := OpenPairing(PairingConfig{
				Directory: directory,
				Random:    &barrierReader{fill: fill, ready: ready, release: release},
			})
			if err != nil {
				errors <- err
				return
			}
			results <- pairing
		}(fill)
	}
	<-ready
	<-ready
	close(release)
	wait.Wait()
	close(results)
	close(errors)
	for err := range errors {
		t.Fatalf("OpenPairing: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(directory, pairingStateName))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	var state pairingStateFile
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	count := 0
	for pairing := range results {
		count++
		if !pairing.ValidateBearer(context.Background(), state.Secret) {
			t.Fatal("concurrent opener did not converge on persisted bearer")
		}
	}
	if count != 2 {
		t.Fatalf("results = %d, want 2", count)
	}
}

func TestOpenPairingRejectsCorruptState(t *testing.T) {
	valid := testPairingSecret(0x33)
	cases := map[string]string{
		"invalid json":    "{",
		"unknown field":   fmt.Sprintf(`{"version":1,"secret":%q,"extra":true}`, valid),
		"multiple values": fmt.Sprintf(`{"version":1,"secret":%q} {}`, valid),
		"unknown version": fmt.Sprintf(`{"version":2,"secret":%q}`, valid),
		"invalid secret":  `{"version":1,"secret":"weak"}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			directory := filepath.Join(t.TempDir(), "auth")
			if err := os.Mkdir(directory, 0o700); err != nil {
				t.Fatalf("Mkdir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(directory, pairingStateName), []byte(content), 0o600); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			if _, err := OpenPairing(PairingConfig{Directory: directory}); !errors.Is(err, ErrPairingStateCorrupt) {
				t.Fatalf("error = %v, want ErrPairingStateCorrupt", err)
			}
		})
	}
}

func TestOpenPairingRejectsInsecurePaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows permission bits do not express owner-only ACLs")
	}
	t.Run("directory", func(t *testing.T) {
		directory := filepath.Join(t.TempDir(), "auth")
		if err := os.Mkdir(directory, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		if _, err := OpenPairing(PairingConfig{Directory: directory}); !errors.Is(err, ErrInsecurePermissions) {
			t.Fatalf("error = %v, want ErrInsecurePermissions", err)
		}
	})
	t.Run("file", func(t *testing.T) {
		directory := filepath.Join(t.TempDir(), "auth")
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		state := fmt.Sprintf(`{"version":1,"secret":%q}`, testPairingSecret(0x44))
		if err := os.WriteFile(filepath.Join(directory, pairingStateName), []byte(state), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		if _, err := OpenPairing(PairingConfig{Directory: directory}); !errors.Is(err, ErrInsecurePermissions) {
			t.Fatalf("error = %v, want ErrInsecurePermissions", err)
		}
	})
}

func TestOpenPairingRejectsSymlinkState(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation commonly requires elevated privileges on Windows")
	}
	directory := filepath.Join(t.TempDir(), "auth")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	target := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(target, []byte(`{"version":1,"secret":"ignored"}`), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Symlink(target, filepath.Join(directory, pairingStateName)); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if _, err := OpenPairing(PairingConfig{Directory: directory}); !errors.Is(err, ErrPairingStateCorrupt) {
		t.Fatalf("error = %v, want ErrPairingStateCorrupt", err)
	}
}

func TestValidateBearerRejectsNilAndNearMisses(t *testing.T) {
	secret := testPairingSecret(0x55)
	pairing, err := OpenPairing(PairingConfig{ConfiguredSecret: secret})
	if err != nil {
		t.Fatalf("OpenPairing: %v", err)
	}
	nearFirst := strings.Replace(secret, "V", "W", 1)
	nearLast := secret[:len(secret)-1] + "A"
	for _, token := range []string{"", "Bearer " + secret, nearFirst, nearLast} {
		if pairing.ValidateBearer(context.Background(), token) {
			t.Fatalf("accepted invalid token %q", token)
		}
	}
	var nilPairing *Pairing
	if nilPairing.ValidateBearer(context.Background(), secret) {
		t.Fatal("nil pairing accepted bearer")
	}
}

func TestPairingFormattingIsRedacted(t *testing.T) {
	secret := testPairingSecret(0x77)
	pairing, err := OpenPairing(PairingConfig{ConfiguredSecret: secret})
	if err != nil {
		t.Fatalf("OpenPairing: %v", err)
	}
	for _, formatted := range []string{
		fmt.Sprintf("%v", pairing),
		fmt.Sprintf("%+v", pairing),
		fmt.Sprintf("%#v", pairing),
	} {
		if strings.Contains(formatted, secret) || strings.Contains(formatted, fmt.Sprintf("%x", pairing.digest)) {
			t.Fatalf("formatted pairing exposed credential material: %s", formatted)
		}
		if !strings.Contains(formatted, "REDACTED") {
			t.Fatalf("formatted pairing is not explicitly redacted: %s", formatted)
		}
	}
	encoded, err := json.Marshal(pairing)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(encoded) != "{}" {
		t.Fatalf("JSON = %s, want {}", encoded)
	}
}

func TestLoadPairingCredentialAuthorizesWithoutExposingSecret(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	secret := testPairingSecret(0x68)
	if _, err := OpenPairing(PairingConfig{Directory: directory, Random: bytes.NewReader(bytes.Repeat([]byte{0x68}, pairingSecretBytes))}); err != nil {
		t.Fatal(err)
	}
	credential, err := LoadPairingCredential(PairingConfig{Directory: directory})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("GET", "https://localhost:3000/v1/sessions", nil)
	credential.Authorize(request)
	if got := request.Header.Get("Authorization"); got != "Bearer "+secret {
		t.Fatalf("authorization header = %q", got)
	}
	for _, formatted := range []string{fmt.Sprintf("%v", credential), fmt.Sprintf("%+v", credential), fmt.Sprintf("%#v", credential)} {
		if strings.Contains(formatted, secret) || !strings.Contains(formatted, "REDACTED") {
			t.Fatalf("credential formatting = %q", formatted)
		}
	}
	credential.Close()
	afterClose := httptest.NewRequest("GET", "https://localhost:3000/v1/sessions", nil)
	credential.Authorize(afterClose)
	if got := afterClose.Header.Get("Authorization"); got != "" {
		t.Fatalf("closed credential authorized request: %q", got)
	}
}

func TestPairingCredentialRevealRequiresExplicitCallAndStopsAfterClose(t *testing.T) {
	secret := testPairingSecret(0x6a)
	credential, err := LoadPairingCredential(PairingConfig{ConfiguredSecret: secret})
	if err != nil {
		t.Fatal(err)
	}
	if got := credential.Reveal(); got != secret {
		t.Fatal("explicit reveal returned the wrong credential")
	}
	if strings.Contains(fmt.Sprint(credential), secret) {
		t.Fatal("ordinary credential formatting revealed the secret")
	}
	credential.Close()
	if got := credential.Reveal(); got != "" {
		t.Fatal("closed credential revealed a secret")
	}
}

func TestLoadPairingCredentialNeverCreatesMissingState(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "missing")
	if _, err := LoadPairingCredential(PairingConfig{Directory: directory}); !errors.Is(err, ErrPairingStateMissing) {
		t.Fatalf("missing directory error = %v", err)
	}
	if _, err := os.Stat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("credential loader created state: %v", err)
	}
	configured := testPairingSecret(0x69)
	credential, err := LoadPairingCredential(PairingConfig{ConfiguredSecret: configured})
	if err != nil {
		t.Fatal(err)
	}
	defer credential.Close()
	request := httptest.NewRequest("GET", "https://localhost:3000", nil)
	credential.Authorize(request)
	if got := request.Header.Get("Authorization"); got != "Bearer "+configured {
		t.Fatalf("configured authorization = %q", got)
	}
}

func testPairingSecret(fill byte) string {
	return pairingSecretPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{fill}, pairingSecretBytes))
}

func assertOwnerOnly(t *testing.T, paths ...string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat(%s): %v", path, err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s mode = %o, want owner-only", path, info.Mode().Perm())
		}
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) {
	return 0, io.ErrUnexpectedEOF
}

type barrierReader struct {
	fill    byte
	ready   chan<- struct{}
	release <-chan struct{}
}

func (reader *barrierReader) Read(buffer []byte) (int, error) {
	reader.ready <- struct{}{}
	<-reader.release
	for index := range buffer {
		buffer[index] = reader.fill
	}
	return len(buffer), nil
}
