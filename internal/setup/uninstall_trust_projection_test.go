package setup

import (
	"reflect"
	"strings"
	"testing"
)

func TestUninstallSSLRecordProofAcceptsExactRuleWithoutReadinessVerdict(t *testing.T) {
	target := testTrustEffect().Target
	observed := macTrustedObservation(target)
	observed.SystemSSLVerified = false
	want := observed.Proof

	before := cloneMacObservation(observed)
	proof, err := uninstallSSLRecordProof(target, observed)
	if err != nil || proof != want || proof.NarrowSSL {
		t.Fatalf("record-removal proof should preserve raw facts without claiming readiness: proof=%+v err=%v", proof, err)
	}
	if !reflect.DeepEqual(observed, before) {
		t.Fatal("projection mutated native observation")
	}
}

func TestUninstallSSLRecordProofKeepsAbsentRecordAndCertificateAsMetadata(t *testing.T) {
	target := testTrustEffect().Target
	for name, proof := range map[string]TrustProof{
		"certificate and record absent":      {},
		"certificate present, record absent": {CertificatePresent: true, CertificateIdentity: "native:certificate"},
	} {
		t.Run(name, func(t *testing.T) {
			observed := MacTrustObservation{Fingerprint: target.Fingerprint, UserID: target.UserID, Domain: target.Domain, Proof: proof}
			before := cloneMacObservation(observed)
			projected, err := uninstallSSLRecordProof(target, observed)
			if err != nil || projected != proof || projected.NarrowSSL {
				t.Fatalf("absence was not kept as raw metadata: proof=%+v err=%v", projected, err)
			}
			if !reflect.DeepEqual(observed, before) {
				t.Fatal("projection mutated native observation")
			}
		})
	}
}

func TestUninstallSSLRecordProofRejectsBroadForeignAndMalformedEvidence(t *testing.T) {
	target := testTrustEffect().Target
	for name, mutate := range map[string]func(*MacTrustObservation){
		"empty broad rule array": func(value *MacTrustObservation) { value.Rules = nil },
		"extra policy":           func(value *MacTrustObservation) { value.Rules = append(value.Rules, MacTrustRule{Policy: "basic"}) },
		"wrong policy":           func(value *MacTrustObservation) { value.Rules[0].Policy = "basic" },
		"wrong server setting":   func(value *MacTrustObservation) { value.Rules[0].Server = false },
		"wrong hostname":         func(value *MacTrustObservation) { value.Rules[0].Hostname = "localhost" },
		"wrong result":           func(value *MacTrustObservation) { value.Rules[0].Result = "trustAsRoot" },
		"application bound":      func(value *MacTrustObservation) { value.Rules[0].ApplicationBound = true },
		"key usage bound":        func(value *MacTrustObservation) { value.Rules[0].KeyUsageBound = true },
		"allowed error":          func(value *MacTrustObservation) { value.Rules[0].AllowedError = true },
		"other constraints":      func(value *MacTrustObservation) { value.Rules[0].OtherConstraints = true },
		"foreign domain":         func(value *MacTrustObservation) { value.Domain = "system" },
		"foreign fingerprint":    func(value *MacTrustObservation) { value.Fingerprint = strings.Repeat("e", 64) },
		"foreign user":           func(value *MacTrustObservation) { value.UserID++ },
		"raw claimed narrow ssl": func(value *MacTrustObservation) { value.Proof.NarrowSSL = true },
		"malformed proof identity": func(value *MacTrustObservation) {
			value.Proof.CertificateIdentity = ""
		},
		"malformed record digest": func(value *MacTrustObservation) { value.Proof.RecordSHA256 = "bad" },
	} {
		t.Run(name, func(t *testing.T) {
			observed := macTrustedObservation(target)
			mutate(&observed)
			before := cloneMacObservation(observed)
			if _, err := uninstallSSLRecordProof(target, observed); err == nil {
				t.Fatal("unsafe trust observation accepted")
			}
			if !reflect.DeepEqual(observed, before) {
				t.Fatal("projection mutated rejected native observation")
			}
		})
	}
}
