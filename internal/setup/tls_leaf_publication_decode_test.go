package setup

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func tlsLeafIntentModelFixture() tlsLeafPublication {
	runtime := testRuntime()
	installation := testInstallation()
	raw, _ := json.Marshal(runtime)
	installation.RuntimeSHA256 = contentDigest(raw)
	installationRaw, _ := json.Marshal(installation)
	created := testNow().Add(25 * 24 * time.Hour)
	info := TLSMaterialInfo{Version: ModelVersion, InstallationID: runtime.InstallationID,
		CAFingerprint: strings.Repeat("a", 64), LeafFingerprint: strings.Repeat("b", 64),
		CANotBefore: testNow().Add(-5 * time.Minute), CANotAfter: testNow().AddDate(1, 0, 0).Add(-5 * time.Minute),
		LeafNotBefore: created.Add(-5 * time.Minute), LeafNotAfter: created.Add(-5 * time.Minute).Add(TLSLeafValidity)}
	return tlsLeafPublication{Version: ModelVersion, Before: tlsLeafBefore{
		Runtime: runtime, Installation: installation,
		RuntimeFile:      tlsLeafStamp{Identity: "native:runtime", SHA256: contentDigest(raw)},
		InstallationFile: tlsLeafStamp{Identity: "native:installation", SHA256: contentDigest(installationRaw)}},
		Leaf:  tlsLeafDirectoryRecord{Version: ModelVersion, InstallationID: runtime.InstallationID, Generation: 2, Info: info},
		Phase: EffectIntent, CreatedAt: created, UpdatedAt: created}
}

func TestTLSLeafPublicationCodecExactFieldsAndNoRawKeys(t *testing.T) {
	valid := tlsLeafIntentModelFixture()
	raw, _ := json.Marshal(valid)
	var decoded tlsLeafPublication
	if valid.Validate(testPlatform()) != nil || decode(bytes.NewReader(raw), &decoded) != nil || decoded.Validate(testPlatform()) != nil {
		t.Fatal("own explicitly tagged private receipt cannot round-trip")
	}
	for _, invalid := range [][]byte{
		bytes.Replace(raw, []byte(`"version":1`), []byte(`"Version":1`), 1),
		bytes.Replace(raw, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1),
		bytes.Replace(raw, []byte(`"before":{`), []byte(`"before":{"private_key":"DO-NOT-ECHO",`), 1),
		bytes.Replace(raw, []byte(`"runtime_file":{`), []byte(`"runtime_file":{"unknown":true,`), 1),
		bytes.Replace(raw, []byte(`"generation":2`), []byte(`"generation":2.0`), 1),
		append(bytes.Clone(raw), []byte(` {}`)...),
		bytes.Repeat([]byte(" "), MaxDocumentBytes+1),
	} {
		var candidate tlsLeafPublication
		if err := decode(bytes.NewReader(invalid), &candidate); err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
			t.Fatal("unsafe private receipt accepted or echoed")
		}
	}
}

func FuzzTLSLeafPublicationDecode(f *testing.F) {
	valid, _ := json.Marshal(tlsLeafIntentModelFixture())
	f.Add(valid)
	f.Add([]byte(`{"version":1,"before":{"private_key":"do-not-echo"}}`))
	f.Add([]byte(`{"version":1,"Version":1}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		var record tlsLeafPublication
		if decode(bytes.NewReader(data), &record) != nil || record.Validate(testPlatform()) != nil {
			return
		}
		encoded, err := json.Marshal(record)
		if err != nil || len(encoded) > MaxDocumentBytes {
			t.Fatal("valid receipt cannot be bounded encoded")
		}
		var roundTrip tlsLeafPublication
		if decode(bytes.NewReader(encoded), &roundTrip) != nil || roundTrip.Validate(testPlatform()) != nil {
			t.Fatal("accepted receipt cannot round-trip exactly")
		}
	})
}
