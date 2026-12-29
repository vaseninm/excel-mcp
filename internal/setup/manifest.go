package setup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"
)

var (
	ErrManifestConflict    = errors.New("Excel manifest ownership, identity or content requires review")
	ErrManifestUnavailable = errors.New("Excel manifest prerequisites or invitation are unavailable")
	ErrManifestOutcome     = errors.New("Excel manifest publication outcome needs reconciliation; do not retry blindly")
)

// A separate exact-path capability; neither a user-supplied URL nor an arbitrary
// WEF filename is accepted. The ID is public identity, not an authentication key.
type ManifestTarget struct {
	InstallationID string
	AddinID        string
	Path           string
	Origin         string
}

func ManagedManifest(runtime RuntimeConfig, platform Platform) (ManifestTarget, error) {
	if err := runtime.ValidatePlatform(platform); err != nil {
		return ManifestTarget{}, err
	}
	id := sha256.Sum256([]byte("excel-live-mcp/owned-addin-v1\n" + runtime.InstallationID))
	id[6], id[8] = id[6]&0x0f|0x80, id[8]&0x3f|0x80 // UUIDv8, RFC variant; deterministic public identity.
	h := hex.EncodeToString(id[:16])
	directory := path.Join(platform.HomeDir, "Library/Containers/com.microsoft.Excel/Data/Documents/wef")
	if platform.OS == "windows" {
		directory = path.Join(runtime.StateDir, windowsManifestDirectory)
	}
	return ManifestTarget{InstallationID: runtime.InstallationID, AddinID: h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:],
		Path: path.Join(directory, "excel-live-mcp-"+strings.TrimPrefix(runtime.InstallationID, "install-v1.")+".xml"), Origin: runtime.Origin}, nil
}

func (target ManifestTarget) valid() bool {
	if !identity(target.InstallationID) || !installedPath(target.Path) || path.Base(target.Path) != "excel-live-mcp-"+strings.TrimPrefix(target.InstallationID, "install-v1.")+".xml" {
		return false
	}
	endpoint := EndpointCandidate{Origin: target.Origin, Listen: strings.TrimPrefix(target.Origin, "https://")}
	id := sha256.Sum256([]byte("excel-live-mcp/owned-addin-v1\n" + target.InstallationID))
	id[6], id[8] = id[6]&0x0f|0x80, id[8]&0x3f|0x80
	h := hex.EncodeToString(id[:16])
	return endpoint.Validate() == nil && target.AddinID == h[:8]+"-"+h[8:12]+"-"+h[12:16]+"-"+h[16:20]+"-"+h[20:]
}

// Only an explicit Bytes call exposes the temporary invitation. Formatting,
// JSON and normal status/receipt fields cannot expose XML or its SourceLocation.
type ManifestXML struct{ data []byte }

func (ManifestXML) String() string   { return "[REDACTED Excel manifest]" }
func (ManifestXML) GoString() string { return "[REDACTED Excel manifest]" }
func (material ManifestXML) Format(state fmt.State, _ rune) {
	_, _ = io.WriteString(state, material.String())
}
func (ManifestXML) MarshalJSON() ([]byte, error) { return json.Marshal("[REDACTED Excel manifest]") }
func (material ManifestXML) Bytes() []byte       { return append([]byte(nil), material.data...) }

func manifestAttribute(value string) string {
	var escaped bytes.Buffer
	_ = xml.EscapeText(&escaped, []byte(value))
	return escaped.String()
}

// Revision advances only for an explicitly issued replacement invitation. It
// is independent of runtime/TLS generations; a bounded overflow is an error.
// manifestFormat lists every format this product has published. Earlier ones
// are only recognized, byte for byte; they are never written again.
type manifestFormat int

const (
	manifestCurrent   manifestFormat = iota // Pane can be hidden while its runtime keeps running.
	manifestPlainPane                       // Closing the pane ends the connection.
	manifestUnbranded                       // Before the Excel MCP name and icons.
)

// Excel ignores this whole block without SharedRuntime and uses the plain pane.
// The query only tells the page which of the two entries opened it.
const manifestSharedRuntime = `  <VersionOverrides xmlns="http://schemas.microsoft.com/office/taskpaneappversionoverrides" xsi:type="VersionOverridesV1_0">
    <Requirements>
      <bt:Sets DefaultMinVersion="1.1"><bt:Set Name="SharedRuntime" MinVersion="1.1"/></bt:Sets>
    </Requirements>
    <Hosts>
      <Host xsi:type="Workbook">
        <Runtimes><Runtime resid="Taskpane.Url" lifetime="long"/></Runtimes>
        <DesktopFormFactor>
          <FunctionFile resid="Taskpane.Url"/>
          <ExtensionPoint xsi:type="PrimaryCommandSurface">
            <OfficeTab id="TabHome">
              <Group id="ExcelMCP.Group">
                <Label resid="ExcelMCP.Label"/>
                <Icon>
                  <bt:Image size="16" resid="ExcelMCP.Icon16"/>
                  <bt:Image size="32" resid="ExcelMCP.Icon32"/>
                  <bt:Image size="80" resid="ExcelMCP.Icon80"/>
                </Icon>
                <Control xsi:type="Button" id="ExcelMCP.Show">
                  <Label resid="ExcelMCP.Label"/>
                  <Supertip>
                    <Title resid="ExcelMCP.Label"/>
                    <Description resid="ExcelMCP.Tip"/>
                  </Supertip>
                  <Icon>
                    <bt:Image size="16" resid="ExcelMCP.Icon16"/>
                    <bt:Image size="32" resid="ExcelMCP.Icon32"/>
                    <bt:Image size="80" resid="ExcelMCP.Icon80"/>
                  </Icon>
                  <Action xsi:type="ShowTaskpane">
                    <SourceLocation resid="Taskpane.Url"/>
                  </Action>
                </Control>
              </Group>
            </OfficeTab>
          </ExtensionPoint>
        </DesktopFormFactor>
      </Host>
    </Hosts>
    <Resources>
      <bt:Images>
        <bt:Image id="ExcelMCP.Icon16" DefaultValue="%[1]s/assets/icons/excel-mcp-16.png"/>
        <bt:Image id="ExcelMCP.Icon32" DefaultValue="%[1]s/assets/icons/excel-mcp-32.png"/>
        <bt:Image id="ExcelMCP.Icon80" DefaultValue="%[1]s/assets/icons/excel-mcp-80.png"/>
      </bt:Images>
      <bt:Urls>
        <bt:Url id="Taskpane.Url" DefaultValue="%[1]s/taskpane.html?pane=shared#bootstrap=%[2]s"/>
      </bt:Urls>
      <bt:ShortStrings>
        <bt:String id="ExcelMCP.Label" DefaultValue="Excel MCP"/>
      </bt:ShortStrings>
      <bt:LongStrings>
        <bt:String id="ExcelMCP.Tip" DefaultValue="Показать панель Excel MCP. Если свернуть панель, связь с книгой останется."/>
      </bt:LongStrings>
    </Resources>
  </VersionOverrides>
`

func generateManifest(target ManifestTarget, revision uint16, invitation EnrollmentSecret) (ManifestXML, error) {
	return renderManifest(target, revision, invitation, manifestCurrent)
}

// Every format still requires exact bytes and private ownership proof.
func renderManifest(target ManifestTarget, revision uint16, invitation EnrollmentSecret, format manifestFormat) (ManifestXML, error) {
	if !target.valid() || revision == 0 {
		return ManifestXML{}, ErrInvalidModel
	}
	if _, err := ParseInvitation(invitation.Reveal()); err != nil {
		return ManifestXML{}, ErrManifestUnavailable
	}
	source := target.Origin + "/taskpane.html#bootstrap=" + invitation.Reveal()
	if len(source) > 2018 {
		return ManifestXML{}, ErrInvalidModel
	}
	presentation := fmt.Sprintf(`  <DisplayName DefaultValue="Excel MCP"/>
  <Description DefaultValue="Local bridge between an MCP client and an open Excel workbook."/>
  <IconUrl DefaultValue="%s/assets/icons/excel-mcp-32.png"/>
  <HighResolutionIconUrl DefaultValue="%s/assets/icons/excel-mcp-64.png"/>`, manifestAttribute(target.Origin), manifestAttribute(target.Origin))
	if format == manifestUnbranded {
		presentation = `  <DisplayName DefaultValue="Excel Live MCP"/>
  <Description DefaultValue="Local bridge between an MCP client and an open Excel workbook."/>`
	}
	namespaces, overrides := "", ""
	if format == manifestCurrent {
		namespaces = ` xmlns:bt="http://schemas.microsoft.com/office/officeappbasictypes/1.0"`
		overrides = fmt.Sprintf(manifestSharedRuntime, manifestAttribute(target.Origin), manifestAttribute(invitation.Reveal()))
	}
	// Element names and order follow Microsoft's TaskPaneApp schema. These bytes
	// also identify installed manifests, so changing them needs a new format.
	// Generic assets never receive this installation's invitation.
	raw := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<OfficeApp xmlns="http://schemas.microsoft.com/office/appforoffice/1.1" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"%s xsi:type="TaskPaneApp">
  <Id>%s</Id>
  <Version>0.1.0.%d</Version>
  <ProviderName>Excel Live MCP contributors</ProviderName>
  <DefaultLocale>ru-RU</DefaultLocale>
%s
  <AppDomains><AppDomain>%s</AppDomain></AppDomains>
  <Hosts><Host Name="Workbook"/></Hosts>
  <DefaultSettings><SourceLocation DefaultValue="%s"/></DefaultSettings>
  <Permissions>ReadWriteDocument</Permissions>
%s</OfficeApp>
`, namespaces, manifestAttribute(target.AddinID), revision, presentation, manifestAttribute(target.Origin), manifestAttribute(source), overrides)
	return ManifestXML{data: []byte(raw)}, nil
}

// Read only our canonical generated format. XML parser output alone is never
// ownership: a private resource stamp and native file identity are also needed.
func parseOwnedManifest(target ManifestTarget, material ManifestXML) (uint16, EnrollmentSecret, error) {
	_, revision, secret, err := parseManifestFormat(target, material)
	return revision, secret, err
}

func parseManifestFormat(target ManifestTarget, material ManifestXML) (manifestFormat, uint16, EnrollmentSecret, error) {
	var parsed struct {
		ID       string `xml:"Id"`
		Version  string `xml:"Version"`
		Defaults struct {
			Source struct {
				URL string `xml:"DefaultValue,attr"`
			} `xml:"SourceLocation"`
		} `xml:"DefaultSettings"`
	}
	if len(material.data) > MaxDocumentBytes || xml.Unmarshal(material.data, &parsed) != nil || parsed.ID != target.AddinID || !strings.HasPrefix(parsed.Version, "0.1.0.") {
		return 0, 0, EnrollmentSecret{}, ErrManifestConflict
	}
	versionRaw := strings.TrimPrefix(parsed.Version, "0.1.0.")
	revision, err := strconv.ParseUint(versionRaw, 10, 16)
	if err != nil || revision == 0 || versionRaw != strconv.FormatUint(revision, 10) || !strings.HasPrefix(parsed.Defaults.Source.URL, target.Origin+"/taskpane.html#bootstrap=") {
		return 0, 0, EnrollmentSecret{}, ErrManifestConflict
	}
	secret, err := ParseInvitation(strings.TrimPrefix(parsed.Defaults.Source.URL, target.Origin+"/taskpane.html#bootstrap="))
	if err != nil {
		return 0, 0, EnrollmentSecret{}, ErrManifestConflict
	}
	for _, format := range []manifestFormat{manifestCurrent, manifestPlainPane, manifestUnbranded} {
		known, err := renderManifest(target, uint16(revision), secret, format)
		if err == nil && bytes.Equal(material.data, known.data) {
			return format, uint16(revision), secret, nil
		}
	}
	return 0, 0, EnrollmentSecret{}, ErrManifestConflict
}

func manifestInvitationValid(target ManifestTarget, document EnrollmentDocument, secret EnrollmentSecret, now time.Time) bool {
	if !target.valid() || document.Validate() != nil || document.InstallationID != target.InstallationID || document.Origin != target.Origin || !timestamp(now) || now.Before(document.UpdatedAt) {
		return false
	}
	if _, err := ParseInvitation(secret.Reveal()); err != nil {
		return false
	}
	want := enrollmentDigest(target.InstallationID, target.Origin, secret)
	for _, record := range document.Invitations {
		if record.Digest == want {
			return record.Phase == InvitationPending && !now.Before(record.CreatedAt) && now.Before(record.ExpiresAt)
		}
	}
	return false
}
