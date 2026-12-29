package auth

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOpenExistingPairingNeverCreatesLostState(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	if _, err := OpenExistingPairing(PairingConfig{Directory: directory, Random: errorReader{}}); !errors.Is(err, ErrPairingStateMissing) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("existing-only open created a directory")
	}
	if _, err := OpenPairing(PairingConfig{Directory: directory, Random: bytes.NewReader(bytes.Repeat([]byte{0x43}, 32))}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(directory, pairingStateName)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	credential, err := LoadPairingCredential(PairingConfig{Directory: directory})
	if err != nil {
		t.Fatal(err)
	}
	defer credential.Close()
	validator, err := OpenExistingPairing(PairingConfig{Directory: directory, Random: errorReader{}})
	if err != nil || validator.Source() != PairingSourcePersisted || !validator.ValidateBearer(context.Background(), credential.Reveal()) {
		t.Fatal("existing validator failed", err)
	}
	after, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("existing credential replaced", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenExistingPairing(PairingConfig{Directory: directory}); !errors.Is(err, ErrPairingStateMissing) {
		t.Fatal("lost credential regenerated", err)
	}
}
