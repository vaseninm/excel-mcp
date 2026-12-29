package setup

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"testing"
	"time"
)

func TestTLSLeafRenewalWindowHealthyReuseAndOfflineExpiry(t *testing.T) {
	original := tlsMaterialFixture(t)
	before := map[string][]byte{}
	for name, data := range original.files() {
		before[name] = bytes.Clone(data)
	}
	info, err := ValidateTLSMaterial(original, testNow())
	if err != nil {
		t.Fatal(err)
	}
	boundary := info.LeafNotAfter.Add(-TLSLeafRenewBefore)
	for _, at := range []time.Time{testNow(), boundary.Add(-time.Nanosecond)} {
		observed, due, err := TLSLeafRenewalDue(original, at)
		if err != nil || due || observed != info {
			t.Fatal("healthy source incorrectly due", err)
		}
		next, err := RenewTLSMaterial(original, at, bytes.NewReader(nil))
		if err != nil || next != original {
			t.Fatal("healthy source changed or consumed failing entropy", err)
		}
	}
	for _, at := range []time.Time{boundary, info.LeafNotAfter, info.LeafNotAfter.Add(90 * 24 * time.Hour)} {
		_, due, err := TLSLeafRenewalDue(original, at)
		if err != nil || !due {
			t.Fatal("renewal window/offline source not accepted", err)
		}
		next, err := RenewTLSMaterial(original, at, nil)
		if err != nil {
			t.Fatal(err)
		}
		renewed, err := ValidateTLSMaterial(next, at)
		if err != nil || renewed.CAFingerprint != info.CAFingerprint || renewed.LeafFingerprint == info.LeafFingerprint ||
			!renewed.LeafNotAfter.After(info.LeafNotAfter) || renewed.LeafNotAfter.Sub(renewed.LeafNotBefore) != TLSLeafValidity ||
			!bytes.Equal(next.caPEM, original.caPEM) || !bytes.Equal(next.caKeyPEM, original.caKeyPEM) || bytes.Equal(next.serverKeyPEM, original.serverKeyPEM) {
			t.Fatal("renewal changed anchor or failed to replace only leaf/key", err)
		}
		for name, data := range original.files() {
			if !bytes.Equal(data, before[name]) {
				t.Fatal("renewal mutated its source", name)
			}
		}
	}
	if _, err := ValidateTLSMaterial(original, info.LeafNotAfter); err != ErrTLSMaterial {
		t.Fatal("ordinary validation started accepting an expired source", err)
	}
}

func mustTLSLeafBlock(t *testing.T, material *TLSMaterial) *pem.Block {
	t.Helper()
	block, _ := pem.Decode(material.chainPEM)
	if block == nil {
		t.Fatal("invalid fixture")
	}
	return block
}

type failingTLSRenewalEntropy struct{}

func (failingTLSRenewalEntropy) Read([]byte) (int, error) {
	return 0, errors.New("private fixture entropy diagnostic must not escape")
}

func TestTLSLeafRenewalRejectsCorruptionEntropyAndSerialReuse(t *testing.T) {
	original := tlsMaterialFixture(t)
	info, _ := ValidateTLSMaterial(original, testNow())
	at := info.LeafNotAfter.Add(-TLSLeafRenewBefore)
	caDER, _ := tlsSinglePEM(original.caPEM, "CERTIFICATE")
	ca, _ := x509.ParseCertificate(caDER)
	leaf, _ := x509.ParseCertificate(mustTLSLeafBlock(t, original).Bytes)
	for _, source := range []io.Reader{bytes.NewReader(nil), failingTLSRenewalEntropy{},
		bytes.NewReader(ca.SerialNumber.FillBytes(make([]byte, 16))), bytes.NewReader(leaf.SerialNumber.FillBytes(make([]byte, 16)))} {
		if next, err := RenewTLSMaterial(original, at, source); next != nil || err != ErrTLSRandom {
			t.Fatal("entropy failure/reused serial was accepted or leaked", err)
		}
	}
	other := tlsMaterialFixture(t)
	for _, change := range []func(*TLSMaterial){
		func(m *TLSMaterial) { m.caPEM = nil }, func(m *TLSMaterial) { m.caKeyPEM = nil },
		func(m *TLSMaterial) { m.serverKeyPEM = nil }, func(m *TLSMaterial) { m.chainPEM = nil },
		func(m *TLSMaterial) { m.caKeyPEM = other.caKeyPEM }, func(m *TLSMaterial) { m.serverKeyPEM = other.serverKeyPEM },
		func(m *TLSMaterial) { m.chainPEM = []byte("private invalid fixture") },
	} {
		copy := *original
		change(&copy)
		if next, err := RenewTLSMaterial(&copy, at, nil); next != nil || err != ErrTLSMaterial {
			t.Fatal("corrupt source was repaired or leaked", err)
		}
	}
	for _, now := range []time.Time{time.Time{}, info.LeafNotBefore.Add(-time.Second), info.CANotAfter, info.CANotAfter.Add(time.Second)} {
		if next, err := RenewTLSMaterial(original, now, nil); next != nil || err != ErrTLSMaterial {
			t.Fatal("future/invalid clock/expired anchor accepted", err)
		}
	}
}

func TestTLSLeafRenewalClampsToAnchorAndRequiresRepairWhenCannotExtend(t *testing.T) {
	original := tlsMaterialFixture(t)
	info, _ := ValidateTLSMaterial(original, testNow())
	at := info.CANotAfter.Add(-20 * 24 * time.Hour)
	next, err := RenewTLSMaterial(original, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	renewed, err := ValidateTLSMaterial(next, at)
	if err != nil || renewed.LeafNotAfter != info.CANotAfter || renewed.LeafNotAfter.Sub(renewed.LeafNotBefore) > TLSLeafValidity ||
		!bytes.Equal(next.caPEM, original.caPEM) || !bytes.Equal(next.caKeyPEM, original.caKeyPEM) {
		t.Fatal("root-limited renewal was not bounded", err)
	}
	if duplicate, err := RenewTLSMaterial(next, renewed.LeafNotAfter.Add(-TLSLeafRenewBefore), bytes.NewReader(nil)); duplicate != nil || err != ErrTLSMaterial {
		t.Fatal("root-limited leaf was blindly reissued", err)
	}
}
