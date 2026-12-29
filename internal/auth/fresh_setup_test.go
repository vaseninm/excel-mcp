package auth

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFreshPairingCreatesOnceAndRefusesExistingOrConfiguredAuthority(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	created, err := InitializeFreshPairing(PairingConfig{Directory: directory, Random: bytes.NewReader(bytes.Repeat([]byte{0x52}, 32))})
	if err != nil || created.Source() != PairingSourceGenerated {
		t.Fatal("fresh credential", err)
	}
	before, err := os.ReadFile(filepath.Join(directory, pairingStateName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InitializeFreshPairing(PairingConfig{Directory: directory, Random: errorReader{}}); !errors.Is(err, ErrPairingStateExists) {
		t.Fatal("existing credential adopted or entropy read", err)
	}
	if _, err := InitializeFreshPairing(PairingConfig{ConfiguredSecret: pairingSecretPrefix + rawURLBase64.EncodeToString(bytes.Repeat([]byte{1}, 32))}); !errors.Is(err, ErrInvalidPairingConfig) {
		t.Fatal("configured secret adopted as fresh")
	}
	after, _ := os.ReadFile(filepath.Join(directory, pairingStateName))
	if !bytes.Equal(before, after) {
		t.Fatal("existing pairing changed")
	}
	if _, err := OpenPairing(PairingConfig{Directory: directory, Random: errorReader{}}); err != nil {
		t.Fatal("legacy existing open changed", err)
	}
}

func TestFreshPairingRefusesConcurrentCreateWinnerWithoutChangingIt(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "auth")
	var winning []byte
	_, err := openPairingMode(PairingConfig{Directory: directory, Random: bytes.NewReader(bytes.Repeat([]byte{0x51}, 32))}, func(name string, _ []byte, mode os.FileMode) (bool, error) {
		if _, err := OpenPairing(PairingConfig{Directory: directory, Random: bytes.NewReader(bytes.Repeat([]byte{0x53}, 32))}); err != nil {
			t.Fatal(err)
		}
		winning, _ = os.ReadFile(name)
		return false, nil
	}, true)
	if !errors.Is(err, ErrPairingStateExists) {
		t.Fatal("concurrent winner adopted", err)
	}
	after, _ := os.ReadFile(filepath.Join(directory, pairingStateName))
	if len(winning) == 0 || !bytes.Equal(after, winning) {
		t.Fatal("winner overwritten")
	}
}

func TestFreshKeyringCreatesOnceAndRefusesExistingOrConcurrentSigner(t *testing.T) {
	for _, competing := range []bool{false, true} {
		directory := filepath.Join(t.TempDir(), "recovery")
		var before []byte
		if !competing {
			created, err := InitializeFreshKeyring(KeyringConfig{Directory: directory, Random: testKeyringRandom(0x51, 0x52)})
			if err != nil {
				t.Fatal(err)
			}
			created.Close()
			before, _ = os.ReadFile(filepath.Join(directory, keyringStateName))
			if _, err := InitializeFreshKeyring(KeyringConfig{Directory: directory, Random: errorReader{}}); !errors.Is(err, ErrKeyringStateExists) {
				t.Fatal("existing signer adopted or entropy consumed", err)
			}
		} else {
			_, err := openKeyringMode(KeyringConfig{Directory: directory, Random: testKeyringRandom(0x51, 0x52)}, true, func(name string, _ []byte, mode os.FileMode) (bool, error) {
				winner, err := InitializeKeyring(KeyringConfig{Directory: directory, Random: testKeyringRandom(0x53, 0x54)})
				if err != nil {
					t.Fatal(err)
				}
				winner.Close()
				before, _ = os.ReadFile(name)
				return false, nil
			}, atomicReplaceKeyringFile, true)
			if !errors.Is(err, ErrKeyringStateExists) {
				t.Fatal("concurrent signer adopted", err)
			}
		}
		after, _ := os.ReadFile(filepath.Join(directory, keyringStateName))
		if len(before) == 0 || !bytes.Equal(before, after) {
			t.Fatal("signing state changed")
		}
		legacy, err := OpenKeyring(KeyringConfig{Directory: directory, Random: errorReader{}})
		if err != nil {
			t.Fatal("existing-only startup changed", err)
		}
		legacy.Close()
	}
}
