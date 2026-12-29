package setup

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"testing"
)

// Independent fixture of the exact format shipped before the branding change.
func legacyManifestFixture(target ManifestTarget, revision uint16, secret EnrollmentSecret) ManifestXML {
	return ManifestXML{data: []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<OfficeApp xmlns="http://schemas.microsoft.com/office/appforoffice/1.1" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="TaskPaneApp">
  <Id>%s</Id>
  <Version>0.1.0.%d</Version>
  <ProviderName>Excel Live MCP contributors</ProviderName>
  <DefaultLocale>ru-RU</DefaultLocale>
  <DisplayName DefaultValue="Excel Live MCP"/>
  <Description DefaultValue="Local bridge between an MCP client and an open Excel workbook."/>
  <AppDomains><AppDomain>%s</AppDomain></AppDomains>
  <Hosts><Host Name="Workbook"/></Hosts>
  <DefaultSettings><SourceLocation DefaultValue="%s/taskpane.html#bootstrap=%s"/></DefaultSettings>
  <Permissions>ReadWriteDocument</Permissions>
</OfficeApp>
`, target.AddinID, revision, target.Origin, target.Origin, secret.Reveal()))}
}

// The format this product published before its pane could be hidden.
func plainPaneManifestFixture(target ManifestTarget, revision uint16, secret EnrollmentSecret) ManifestXML {
	return ManifestXML{data: []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<OfficeApp xmlns="http://schemas.microsoft.com/office/appforoffice/1.1" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:type="TaskPaneApp">
  <Id>%[1]s</Id>
  <Version>0.1.0.%[2]d</Version>
  <ProviderName>Excel Live MCP contributors</ProviderName>
  <DefaultLocale>ru-RU</DefaultLocale>
  <DisplayName DefaultValue="Excel MCP"/>
  <Description DefaultValue="Local bridge between an MCP client and an open Excel workbook."/>
  <IconUrl DefaultValue="%[3]s/assets/icons/excel-mcp-32.png"/>
  <HighResolutionIconUrl DefaultValue="%[3]s/assets/icons/excel-mcp-64.png"/>
  <AppDomains><AppDomain>%[3]s</AppDomain></AppDomains>
  <Hosts><Host Name="Workbook"/></Hosts>
  <DefaultSettings><SourceLocation DefaultValue="%[3]s/taskpane.html#bootstrap=%[4]s"/></DefaultSettings>
  <Permissions>ReadWriteDocument</Permissions>
</OfficeApp>
`, target.AddinID, revision, target.Origin, secret.Reveal()))}
}

func TestManifestBrandingIconsAndExactLegacyCompatibility(t *testing.T) {
	target, secret := pureManifestTarget(t), manifestSecret(t, 3)
	for _, revision := range []uint16{1, 7, 65535} {
		current, err := generateManifest(target, revision, secret)
		if err != nil {
			t.Fatal(err)
		}
		var parsed struct {
			Name struct {
				Value string `xml:"DefaultValue,attr"`
			} `xml:"DisplayName"`
			Icon struct {
				URL string `xml:"DefaultValue,attr"`
			} `xml:"IconUrl"`
			High struct {
				URL string `xml:"DefaultValue,attr"`
			} `xml:"HighResolutionIconUrl"`
		}
		if err := xml.Unmarshal(current.Bytes(), &parsed); err != nil || parsed.Name.Value != "Excel MCP" ||
			parsed.Icon.URL != target.Origin+"/assets/icons/excel-mcp-32.png" || parsed.High.URL != target.Origin+"/assets/icons/excel-mcp-64.png" {
			t.Fatal("incorrect branding or nonlocal icon URLs", err)
		}
		for _, material := range []ManifestXML{current, plainPaneManifestFixture(target, revision, secret), legacyManifestFixture(target, revision, secret)} {
			gotRevision, gotSecret, err := parseOwnedManifest(target, material)
			if err != nil || gotRevision != revision || gotSecret != secret {
				t.Fatal("known exact format not recognized", err)
			}
		}
	}
	current, _ := generateManifest(target, 1, secret)
	legacy := legacyManifestFixture(target, 1, secret)
	for name, raw := range map[string][]byte{
		"renamed-legacy-hybrid": bytes.ReplaceAll(legacy.Bytes(), []byte(`DefaultValue="Excel Live MCP"`), []byte(`DefaultValue="Excel MCP"`)),
		"foreign-icon":          bytes.ReplaceAll(current.Bytes(), []byte(target.Origin+"/assets/icons/excel-mcp-32.png"), []byte("https://foreign.test/icon.png")),
		"icon-query":            bytes.ReplaceAll(current.Bytes(), []byte("excel-mcp-32.png"), []byte("excel-mcp-32.png?key=unexpected")),
		"icon-fragment":         bytes.ReplaceAll(current.Bytes(), []byte("excel-mcp-64.png"), []byte("excel-mcp-64.png#unexpected")),
		"swapped-sizes":         bytes.ReplaceAll(current.Bytes(), []byte("excel-mcp-32.png"), []byte("excel-mcp-64.png")),
		"foreign-shared-pane":   bytes.ReplaceAll(current.Bytes(), []byte(target.Origin+"/taskpane.html?pane=shared"), []byte("https://foreign.test/taskpane.html?pane=shared")),
		"short-runtime":         bytes.ReplaceAll(current.Bytes(), []byte(`lifetime="long"`), []byte(`lifetime="short"`)),
		"foreign-legacy-id":     bytes.ReplaceAll(legacy.Bytes(), []byte(target.AddinID), []byte(strings.Repeat("0", len(target.AddinID)))),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := parseOwnedManifest(target, ManifestXML{data: raw}); err == nil {
				t.Fatal("modified or hybrid manifest accepted")
			}
		})
	}
}
