package setup

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strings"
	"testing"
)

func TestMacTrustHelperStrictResponseBoundary(t *testing.T) {
	target := testTrustEffect().Target
	observation := macTrustedObservation(target)
	raw, err := json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &observation})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeMacTrustResponse(raw, target); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{
		strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1),
		strings.Replace(string(raw), `"version":1`, `"version":1,"shell":"forbidden"`, 1),
		strings.Replace(string(raw), `"user_id":501`, `"user_id":502`, 1),
		strings.Replace(string(raw), `"domain":"user"`, `"domain":"system"`, 1),
		strings.Replace(string(raw), `"narrow_ssl":false`, `"narrow_ssl":true`, 1),
		strings.Replace(string(raw), `"status":"ok"`, `"status":"unknown"`, 1),
		string(raw) + `{}`, strings.Repeat(" ", MaxDocumentBytes+1),
		`{"version":1,"status":"ok"}`, `{"version":2,"status":"ok"}`, `{"version":1,"status":"ready"}`,
	} {
		if _, err := decodeMacTrustResponse([]byte(invalid), target); err == nil {
			t.Fatal("invalid native reply accepted")
		}
	}
	for status, expected := range map[string]error{"conflict": ErrTrustConflict, "unknown": ErrTrustOutcome, "cancelled": ErrTrustOutcome, "unavailable": ErrTrustUnavailable} {
		raw, _ := json.Marshal(macTrustResponse{Version: ModelVersion, Status: status})
		if _, err := decodeMacTrustResponse(raw, target); !errors.Is(err, expected) {
			t.Fatal(status, err)
		}
	}
}

func TestMacTrustPublicBundleNoPrivateKeyRequirement(t *testing.T) {
	material, err := GenerateTLSMaterial(testRuntime().InstallationID, testNow(), nil)
	if err != nil {
		t.Fatal(err)
	}
	info, err := ValidateTLSMaterial(material, testNow())
	if err != nil {
		t.Fatal(err)
	}
	target := testTrustEffect().Target
	target.Fingerprint, target.Certificate.SHA256 = info.CAFingerprint, contentDigest(material.caPEM)
	target.NotBefore, target.NotAfter = info.CANotBefore, info.CANotAfter
	ca := StoredFile{Data: material.caPEM, Stamp: FileStamp{Identity: target.Certificate.Identity, SHA256: target.Certificate.SHA256}}
	chain := StoredFile{Data: material.chainPEM}
	caDER, leafDER, err := validateMacTrustPublicBundle(ca, chain, target)
	if err != nil || len(caDER) == 0 || len(leafDER) == 0 || bytes.Contains(caDER, []byte("PRIVATE KEY")) {
		t.Fatal(err)
	}
	for name, mutation := range map[string]func(*StoredFile, *StoredFile, *TrustTarget){
		"inode":       func(ca, chain *StoredFile, target *TrustTarget) { ca.Stamp.Identity = "native:replacement" },
		"digest":      func(ca, chain *StoredFile, target *TrustTarget) { ca.Stamp.SHA256 = strings.Repeat("e", 64) },
		"changed PEM": func(ca, chain *StoredFile, target *TrustTarget) { ca.Data = append([]byte(" \n"), ca.Data...) },
		"fingerprint": func(ca, chain *StoredFile, target *TrustTarget) { target.Fingerprint = strings.Repeat("e", 64) },
		"installation": func(ca, chain *StoredFile, target *TrustTarget) {
			target.InstallationID = "install-v1." + strings.Repeat("f", 32)
		},
		"empty chain": func(ca, chain *StoredFile, target *TrustTarget) { chain.Data = nil },
		"extra PEM": func(ca, chain *StoredFile, target *TrustTarget) {
			chain.Data = append(append([]byte{}, chain.Data...), ca.Data...)
		},
		"junk prefix": func(ca, chain *StoredFile, target *TrustTarget) { chain.Data = append([]byte("junk\n"), chain.Data...) },
		"oversized chain": func(ca, chain *StoredFile, target *TrustTarget) {
			chain.Data = bytes.Repeat([]byte("a"), MaxDocumentBytes+1)
		},
		"foreign purpose": func(ca, chain *StoredFile, target *TrustTarget) { target.Purpose = "basic" },
	} {
		t.Run(name, func(t *testing.T) {
			badCA, badChain, badTarget := ca, chain, target
			mutation(&badCA, &badChain, &badTarget)
			if _, _, err := validateMacTrustPublicBundle(badCA, badChain, badTarget); err == nil {
				t.Fatal("unbound public trust bundle accepted")
			}
		})
	}
	// The public-only adapter retains 3.1's separate-key requirement even when
	// a replacement leaf is correctly signed by this installation's CA.
	root, _ := x509.ParseCertificate(caDER)
	leaf, _ := x509.ParseCertificate(leafDER)
	keyDER, _ := tlsSinglePEM(material.caKeyPEM, "PRIVATE KEY")
	key, err := x509.ParsePKCS8PrivateKey(keyDER)
	if err != nil {
		t.Fatal(err)
	}
	reusedKeyLeaf, err := x509.CreateCertificate(rand.Reader, leaf, root, root.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	badChain := StoredFile{Data: append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: reusedKeyLeaf}), ca.Data...)}
	if _, _, err := validateMacTrustPublicBundle(ca, badChain, target); err == nil {
		t.Fatal("CA/server public key reuse accepted")
	}
}

func FuzzMacTrustHelperResponse(f *testing.F) {
	target := testTrustEffect().Target
	observation := macTrustedObservation(target)
	raw, _ := json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &observation})
	f.Add(raw)
	f.Add([]byte(`{"version":1,"status":"unknown"}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		observation, err := decodeMacTrustResponse(data, target)
		if err == nil {
			if _, err := macSSLTrustProof(target, observation); err != nil {
				t.Fatal("decoder accepted unbound native evidence")
			}
		}
	})
}
