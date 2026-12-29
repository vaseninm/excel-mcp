package setup

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func manifestSecret(t *testing.T, value byte) EnrollmentSecret {
	t.Helper()
	secret, err := ParseInvitation(InvitationPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{value}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return secret
}

func manifestDocument(target ManifestTarget, secret EnrollmentSecret, now time.Time) EnrollmentDocument {
	return EnrollmentDocument{Version: ModelVersion, InstallationID: target.InstallationID, Origin: target.Origin, Sequence: 1, UpdatedAt: now,
		Invitations: []InvitationRecord{{Digest: enrollmentDigest(target.InstallationID, target.Origin, secret), Phase: InvitationPending, CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(MaxInvitationLifetime)}}, Credentials: []EnrollmentRecord{}}
}

func pureManifestTarget(t *testing.T) ManifestTarget {
	t.Helper()
	runtime := testRuntime()
	platform := testPlatform()
	target, err := ManagedManifest(runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	return target
}

func TestManifestStableIdentityExactOriginAndCanonicalXML(t *testing.T) {
	target := pureManifestTarget(t)
	secret := manifestSecret(t, 1)
	raw, err := generateManifest(target, 1, secret)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		ID      string   `xml:"Id"`
		Version string   `xml:"Version"`
		Domains []string `xml:"AppDomains>AppDomain"`
		Source  struct {
			URL string `xml:"DefaultValue,attr"`
		} `xml:"DefaultSettings>SourceLocation"`
	}
	if xml.Unmarshal(raw.Bytes(), &parsed) != nil || parsed.ID != target.AddinID || parsed.Version != "0.1.0.1" || !reflect.DeepEqual(parsed.Domains, []string{target.Origin}) || parsed.Source.URL != target.Origin+"/taskpane.html#bootstrap="+secret.Reveal() {
		t.Fatal("incorrect generated XML")
	}
	if strings.Contains(parsed.Source.URL, "?") || strings.Contains(string(raw.Bytes()), AddinCredentialPrefix) {
		t.Fatal("credential/query in generated XML")
	}
	revision, got, err := parseOwnedManifest(target, raw)
	if err != nil || revision != 1 || got != secret {
		t.Fatal("canonical XML did not roundtrip", err)
	}
	runtime := testRuntime()
	platform := testPlatform()
	runtime.Generation++
	runtime.Listen, runtime.Origin = "127.0.0.1:44557", "https://127.0.0.1:44557"
	changed, err := ManagedManifest(runtime, platform)
	if err != nil || changed.AddinID != target.AddinID || changed.Path != target.Path || changed.Origin == target.Origin {
		t.Fatal("identity tied to runtime generation", err)
	}
	runtime.InstallationID = "install-v1." + strings.Repeat("9", 32)
	other, err := ManagedManifest(runtime, platform)
	if err != nil || other.AddinID == target.AddinID || other.Path == target.Path {
		t.Fatal("installation identity collision", err)
	}
	for _, replacement := range []string{"<DefaultLocale>en-US</DefaultLocale>", "<DefaultLocale>ru-RU</DefaultLocale><Extra/>"} {
		tampered := ManifestXML{data: bytes.ReplaceAll(raw.Bytes(), []byte("<DefaultLocale>ru-RU</DefaultLocale>"), []byte(replacement))}
		if _, _, err := parseOwnedManifest(target, tampered); err == nil {
			t.Fatal("noncanonical owned XML accepted")
		}
	}
}

func TestManifestAttributeEscapingAndSecretRedaction(t *testing.T) {
	input := `https://fixture.test/?a="<&'b>&c=`
	var parsed struct {
		Value string `xml:"value,attr"`
	}
	if xml.Unmarshal([]byte(`<X value="`+manifestAttribute(input)+`"/>`), &parsed) != nil || parsed.Value != input {
		t.Fatal("XML attribute escaping failed")
	}
	secret := manifestSecret(t, 2)
	material, _ := generateManifest(pureManifestTarget(t), 2, secret)
	file := ManifestFile{Target: pureManifestTarget(t), XML: material}
	for _, value := range []any{material, file, []any{file, material, secret}} {
		for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			if strings.Contains(fmt.Sprintf(format, value), secret.Reveal()) || strings.Contains(fmt.Sprintf(format, value), "#bootstrap=") {
				t.Fatal("format leaked invitation")
			}
		}
		raw, _ := json.Marshal(value)
		if bytes.Contains(raw, []byte(secret.Reveal())) || bytes.Contains(raw, []byte("#bootstrap=")) {
			t.Fatal("JSON leaked invitation")
		}
	}
	copy := material.Bytes()
	copy[0] = 'X'
	if material.Bytes()[0] == 'X' {
		t.Fatal("material aliases caller bytes")
	}
	permanent, _ := ParseAddinCredential(AddinCredentialPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32)))
	for _, invalid := range []EnrollmentSecret{permanent, {}, {value: "invite-v1.invalid"}} {
		if _, err := generateManifest(pureManifestTarget(t), 1, invalid); err == nil {
			t.Fatal("non-invitation accepted")
		}
	}
	if _, err := generateManifest(pureManifestTarget(t), 0, secret); err == nil {
		t.Fatal("zero revision accepted")
	}
}

func TestManifestSecurityInvitationOnlyInTemporarySourceFragment(t *testing.T) {
	target := pureManifestTarget(t)
	invitation := manifestSecret(t, 7)
	permanent := AddinCredentialPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{8}, 32))
	owner := "pair-v1." + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
	for _, revision := range []uint16{1, 9, 65535} {
		material, err := generateManifest(target, revision, invitation)
		if err != nil {
			t.Fatal(err)
		}
		var parsed struct {
			Source struct {
				URL string `xml:"DefaultValue,attr"`
			} `xml:"DefaultSettings>SourceLocation"`
			Shared struct {
				URL string `xml:"DefaultValue,attr"`
			} `xml:"VersionOverrides>Resources>Urls>Url"`
		}
		if err := xml.Unmarshal(material.Bytes(), &parsed); err != nil {
			t.Fatal(err)
		}
		source, err := url.Parse(parsed.Source.URL)
		if err != nil || source.Scheme+"://"+source.Host != target.Origin || source.User != nil || source.Path != "/taskpane.html" || source.RawQuery != "" || source.ForceQuery || source.Fragment != "bootstrap="+invitation.Reveal() {
			t.Fatal("invitation must be confined to the exact local taskpane fragment")
		}
		// The hideable pane is the same local page and needs the same handoff.
		if parsed.Shared.URL != target.Origin+"/taskpane.html?pane=shared#bootstrap="+invitation.Reveal() {
			t.Fatal("shared pane must open the exact local taskpane")
		}
		raw := material.Bytes()
		if bytes.Count(raw, []byte(invitation.Reveal())) != 2 || bytes.Count(raw, []byte(InvitationPrefix)) != 2 || bytes.Contains(raw, []byte(AddinCredentialPrefix)) || bytes.Contains(raw, []byte("pair-v1.")) {
			t.Fatal("unexpected credential material in managed manifest")
		}
		withoutSource := bytes.ReplaceAll(raw, []byte(manifestAttribute(parsed.Source.URL)), nil)
		withoutSource = bytes.ReplaceAll(withoutSource, []byte(manifestAttribute(parsed.Shared.URL)), nil)
		if bytes.Contains(withoutSource, []byte(invitation.Reveal())) || bytes.Contains(withoutSource, []byte("#bootstrap=")) {
			t.Fatal("invitation appeared outside the two taskpane addresses")
		}
		// Exercise real logger formatting, including nested values; explicit
		// Bytes() access remains reserved for the owned WEF publication path.
		var output bytes.Buffer
		logger := log.New(&output, "", 0)
		file := ManifestFile{Target: target, XML: material}
		for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			logger.Printf(format, []any{file, material, invitation})
		}
		if output.Len() == 0 || strings.Contains(output.String(), invitation.Reveal()) || strings.Contains(output.String(), "#bootstrap=") {
			t.Fatal("manifest logger redaction failed")
		}
	}
	for _, raw := range []string{permanent, owner} {
		if _, err := generateManifest(target, 1, EnrollmentSecret{value: raw}); err == nil {
			t.Fatal("permanent credential accepted as a manifest invitation")
		}
	}
}

func TestManifestInvitationAuthorityAndExpiryBoundary(t *testing.T) {
	target := pureManifestTarget(t)
	secret := manifestSecret(t, 3)
	now := testNow()
	document := manifestDocument(target, secret, now)
	for _, fixture := range []struct {
		name string
		edit func(*EnrollmentDocument)
		at   time.Time
		ok   bool
	}{
		{"fresh", func(*EnrollmentDocument) {}, now, true},
		{"before-expiry", func(*EnrollmentDocument) {}, now.Add(MaxInvitationLifetime - time.Nanosecond), true},
		{"expiry", func(*EnrollmentDocument) {}, now.Add(MaxInvitationLifetime), false},
		{"future", func(*EnrollmentDocument) {}, now.Add(-time.Second), false},
		{"cancelled", func(d *EnrollmentDocument) { d.Invitations[0].Phase = InvitationCancelled }, now, false},
		{"wrong-installation", func(d *EnrollmentDocument) { d.InstallationID = "install-v1." + strings.Repeat("8", 32) }, now, false},
		{"wrong-origin", func(d *EnrollmentDocument) { d.Origin = "https://127.0.0.1:44444" }, now, false},
		{"wrong-digest", func(d *EnrollmentDocument) { d.Invitations[0].Digest = strings.Repeat("a", 64) }, now, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			current := cloneEnrollment(document)
			fixture.edit(&current)
			if manifestInvitationValid(target, current, secret, fixture.at) != fixture.ok {
				t.Fatal("authority check mismatch")
			}
		})
	}
}

func FuzzOwnedManifestCanonicalDecoder(f *testing.F) {
	runtime, platform := testRuntime(), testPlatform()
	target, err := ManagedManifest(runtime, platform)
	if err != nil {
		f.Fatal(err)
	}
	secret, err := ParseInvitation(InvitationPrefix + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	if err != nil {
		f.Fatal(err)
	}
	canonical, err := generateManifest(target, 1, secret)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(canonical.Bytes())
	f.Add(legacyManifestFixture(target, 1, secret).Bytes())
	f.Add([]byte(`<OfficeApp><Id>foreign</Id></OfficeApp>`))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > MaxDocumentBytes+1 {
			return
		}
		revision, parsed, err := parseOwnedManifest(target, ManifestXML{data: raw})
		if err != nil {
			return
		}
		material, err := generateManifest(target, revision, parsed)
		legacy := legacyManifestFixture(target, revision, parsed)
		if err != nil || revision == 0 || !bytes.Equal(material.Bytes(), raw) && !bytes.Equal(legacy.Bytes(), raw) {
			t.Fatal("noncanonical XML decoded as owned")
		}
	})
}
