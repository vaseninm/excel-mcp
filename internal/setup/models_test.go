package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"
	"time"
)

func testPlatform() Platform {
	return Platform{OS: "darwin", Arch: "arm64", HomeDir: "/Users/Иван Петров", ConfigDir: "/Users/Иван Петров/Library/Application Support", UserID: 501}
}

func testRuntime() RuntimeConfig {
	return RuntimeConfig{
		Version: ModelVersion, InstallationID: "install-v1." + strings.Repeat("a", 32), Generation: 1,
		AppBundle:  "/Users/Иван Петров/Applications/Excel MCP.app",
		Executable: "/Users/Иван Петров/Applications/Excel MCP.app/Contents/MacOS/excel-live-mcp",
		StateDir:   "/Users/Иван Петров/Library/Application Support/excel-live-mcp",
		Listen:     "127.0.0.1:3000", Origin: "https://127.0.0.1:3000",
		TLS: TLSPaths{
			CA:          "/Users/Иван Петров/Library/Application Support/excel-live-mcp/tls/ca.pem",
			Certificate: "/Users/Иван Петров/Library/Application Support/excel-live-mcp/tls/server-chain.pem",
			PrivateKey:  "/Users/Иван Петров/Library/Application Support/excel-live-mcp/tls/server-key.pem",
		},
	}
}

func testNow() time.Time { return time.Date(2026, 10, 1, 1, 0, 0, 0, time.UTC) }

func testInstallation() Installation {
	return Installation{
		Version: ModelVersion, InstallationID: testRuntime().InstallationID, Generation: 1,
		RuntimeSHA256: strings.Repeat("b", 64), State: StateConfigured,
		CreatedAt: testNow(), UpdatedAt: testNow(),
		Resources: []OwnedResource{{Kind: ResourceManifest, Stamp: testStamp()}},
	}
}

func testStamp() ResourceStamp {
	return ResourceStamp{Path: "/Users/Иван Петров/Library/Containers/com.microsoft.Excel/Data/Documents/wef/excel-live-mcp.xml", Identity: "addin-id-123", SHA256: strings.Repeat("c", 64)}
}

func testPlan() Plan {
	return Plan{Version: ModelVersion, PlanID: "install-v1." + strings.Repeat("d", 32), CreatedAt: testNow(),
		ExpiresAt: testNow().Add(10 * time.Minute), Runtime: testRuntime(),
		Clients: []Client{ClientCodex, ClientClaudeDesktop, ClientClaudeCode},
		Effects: []PlannedEffect{{Kind: EffectPrivateState}, {Kind: EffectClient, Client: ClientCodex}},
	}
}

func testReport() Report {
	now := testNow()
	return Report{Version: ModelVersion, InstallationID: testRuntime().InstallationID, Generation: 1,
		GeneratedAt: now, Checks: []Check{
			{Component: "relay", State: StateVerified, Evidence: EvidenceRelay, ObservedAt: &now, NextAction: "none"},
			{Component: "workbook", State: StateWaitingWorkbook, Evidence: EvidenceNone, NextAction: "open-addin"},
			{Component: "client-command", Client: ClientCodex, State: StateVerified, Evidence: EvidenceStdioProbe, ObservedAt: &now, NextAction: "none"},
			{Component: "client-connection", Client: ClientCodex, State: StateWaitingConnection, Evidence: EvidenceNone, NextAction: "restart-client"},
		}}
}

func encoded(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestModelsRoundTrip(t *testing.T) {
	runtime := testRuntime()
	if err := runtime.ValidatePlatform(testPlatform()); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRuntime(strings.NewReader(encoded(t, runtime))); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadInstallation(strings.NewReader(encoded(t, testInstallation()))); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPlan(strings.NewReader(encoded(t, testPlan())), testNow()); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadReport(strings.NewReader(encoded(t, testReport()))); err != nil {
		t.Fatal(err)
	}
}

func TestRuntimeValidation(t *testing.T) {
	cases := map[string]func(*RuntimeConfig){
		"unknown version":    func(c *RuntimeConfig) { c.Version = 2 },
		"missing ID":         func(c *RuntimeConfig) { c.InstallationID = "" },
		"uppercase ID":       func(c *RuntimeConfig) { c.InstallationID = strings.ToUpper(c.InstallationID) },
		"generation zero":    func(c *RuntimeConfig) { c.Generation = 0 },
		"relative state":     func(c *RuntimeConfig) { c.StateDir = "./excel-live-mcp" },
		"traversal":          func(c *RuntimeConfig) { c.AppBundle = "/Users/a/../Applications/Excel MCP.app" },
		"wrong executable":   func(c *RuntimeConfig) { c.Executable = "/usr/bin/sh" },
		"argument injection": func(c *RuntimeConfig) { c.Executable += " --help" },
		"state root":         func(c *RuntimeConfig) { c.StateDir = "/" },
		"key outside state":  func(c *RuntimeConfig) { c.TLS.PrivateKey = "/tmp/server-key.pem" },
		"key equals cert":    func(c *RuntimeConfig) { c.TLS.PrivateKey = c.TLS.Certificate },
		"public IP":          func(c *RuntimeConfig) { c.Listen = "0.0.0.0:3000"; c.Origin = "https://" + c.Listen },
		"localhost":          func(c *RuntimeConfig) { c.Listen = "localhost:3000"; c.Origin = "https://" + c.Listen },
		"IPv6":               func(c *RuntimeConfig) { c.Listen = "[::1]:3000"; c.Origin = "https://" + c.Listen },
		"zero port":          func(c *RuntimeConfig) { c.Listen = "127.0.0.1:0"; c.Origin = "https://" + c.Listen },
		"privileged port":    func(c *RuntimeConfig) { c.Listen = "127.0.0.1:443"; c.Origin = "https://" + c.Listen },
		"huge port":          func(c *RuntimeConfig) { c.Listen = "127.0.0.1:65536"; c.Origin = "https://" + c.Listen },
		"padded port":        func(c *RuntimeConfig) { c.Listen = "127.0.0.1:03000"; c.Origin = "https://" + c.Listen },
		"HTTP":               func(c *RuntimeConfig) { c.Origin = "http://127.0.0.1:3000" },
		"origin mismatch":    func(c *RuntimeConfig) { c.Origin = "https://localhost:3000" },
		"origin credentials": func(c *RuntimeConfig) { c.Origin = "https://secret@127.0.0.1:3000" },
		"origin query":       func(c *RuntimeConfig) { c.Origin += "?secret=private" },
		"origin slash":       func(c *RuntimeConfig) { c.Origin += "/" },
		"origin fragment":    func(c *RuntimeConfig) { c.Origin += "#secret" },
		"path newline":       func(c *RuntimeConfig) { c.AppBundle += "\n" },
		"path NUL":           func(c *RuntimeConfig) { c.StateDir += "\x00" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			value := testRuntime()
			change(&value)
			if err := value.Validate(); err == nil {
				t.Fatal("unsafe runtime accepted")
			}
		})
	}
}

func TestPlatformBinding(t *testing.T) {
	for _, change := range []func(*Platform){
		func(p *Platform) { p.OS = "windows" }, func(p *Platform) { p.Arch = "386" },
		func(p *Platform) { p.HomeDir = "relative" }, func(p *Platform) { p.ConfigDir = "/tmp/../" },
		func(p *Platform) { p.UserID = 0 }, func(p *Platform) { p.HomeDir = "/Users/other" },
		func(p *Platform) { p.ConfigDir = "/Users/other/Library/Application Support" },
	} {
		platform := testPlatform()
		change(&platform)
		if err := testRuntime().ValidatePlatform(platform); err == nil {
			t.Fatal("foreign/unsupported profile accepted")
		}
	}
	value := testRuntime()
	value.AppBundle = "/Applications/Excel MCP.app"
	value.Executable = value.AppBundle + "/Contents/MacOS/excel-live-mcp"
	if err := value.ValidatePlatform(testPlatform()); err != nil {
		t.Fatal(err)
	}
}

func TestInstallationValidation(t *testing.T) {
	for _, change := range []func(*Installation){
		func(v *Installation) { v.Version = 0 }, func(v *Installation) { v.InstallationID = "fake" },
		func(v *Installation) { v.Generation = 0 }, func(v *Installation) { v.RuntimeSHA256 = "bad" },
		func(v *Installation) { v.State = "connected" }, func(v *Installation) { v.CreatedAt = time.Time{} },
		func(v *Installation) { v.UpdatedAt = v.CreatedAt.Add(-time.Second) },
		func(v *Installation) { v.Resources = append(v.Resources, v.Resources[0]) },
		func(v *Installation) { v.Resources[0].Client = ClientCodex },
		func(v *Installation) { v.Resources[0].Kind = ResourceClient },
		func(v *Installation) { v.Resources[0].Kind = "arbitrary-effect" },
		func(v *Installation) { v.Resources[0].Stamp.Identity = "private error text" },
		func(v *Installation) { v.Resources[0].Stamp.SHA256 = strings.Repeat("A", 64) },
		func(v *Installation) { v.Resources = make([]OwnedResource, maxResources+1) },
	} {
		value := testInstallation()
		change(&value)
		if err := value.Validate(); err == nil {
			t.Fatal("invalid installation accepted")
		}
	}
}

func TestPlanValidation(t *testing.T) {
	for _, change := range []func(*Plan){
		func(p *Plan) { p.Version = 2 }, func(p *Plan) { p.PlanID = "untrusted" },
		func(p *Plan) { p.BasedOnGeneration = 1 }, func(p *Plan) { p.BasedOnGeneration = ^uint64(0) },
		func(p *Plan) { p.ExpiresAt = p.CreatedAt }, func(p *Plan) { p.ExpiresAt = p.CreatedAt.Add(16 * time.Minute) },
		func(p *Plan) { p.Clients = []Client{"unknown"} }, func(p *Plan) { p.Clients = []Client{ClientCodex, ClientCodex} },
		func(p *Plan) { p.Clients = []Client{ClientClaudeCode} }, func(p *Plan) { p.Effects = nil },
		func(p *Plan) { p.Effects[0].Kind = "exec-shell" }, func(p *Plan) { p.Effects[0].Client = ClientCodex },
		func(p *Plan) { p.Effects = append(p.Effects, p.Effects[0]) },
		func(p *Plan) { p.Effects[0].Before = &ResourceStamp{} },
	} {
		value := testPlan()
		change(&value)
		if err := value.Validate(testNow()); err == nil {
			t.Fatal("invalid plan accepted")
		}
	}
	for _, now := range []time.Time{testNow().Add(-time.Second), testPlan().ExpiresAt, testPlan().ExpiresAt.Add(time.Second)} {
		if err := testPlan().Validate(now); !errors.Is(err, ErrExpiredPlan) {
			t.Fatalf("expired/future plan: %v", err)
		}
	}
}

func TestReportEvidenceIsNotInterchangeable(t *testing.T) {
	for _, change := range []func(*Report){
		func(r *Report) { r.Version = 2 }, func(r *Report) { r.InstallationID = "" },
		func(r *Report) { r.Generation = 0 }, func(r *Report) { r.Checks = nil },
		func(r *Report) { r.Checks = append(r.Checks, r.Checks[0]) },
		func(r *Report) { r.Checks[0].Evidence = EvidenceConfiguration },
		func(r *Report) { r.Checks[0].ObservedAt = nil },
		func(r *Report) { future := r.GeneratedAt.Add(time.Second); r.Checks[0].ObservedAt = &future },
		func(r *Report) { r.Checks[1].State = StateVerified },
		func(r *Report) { r.Checks[1].Evidence = EvidenceStdioProbe },
		func(r *Report) { r.Checks[2].Evidence = EvidenceClient },
		func(r *Report) { r.Checks[3].State = StateVerified; r.Checks[3].Evidence = EvidenceStdioProbe },
		func(r *Report) { r.Checks[3].Client = "unknown" },
		func(r *Report) { r.Checks[0].NextAction = "send secret to somewhere" },
	} {
		value := testReport()
		change(&value)
		if err := value.Validate(); err == nil {
			t.Fatal("misleading report accepted")
		}
	}
}

func TestMissingManifestCodeHasNarrowShape(t *testing.T) {
	check := Check{Component: "manifest", State: StateRepairRequired, Evidence: EvidenceNone, NextAction: "repair", Code: "MANIFEST_MISSING"}
	if err := check.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Check){
		func(c *Check) { c.Component = "relay" },
		func(c *Check) { c.State = StateNotConfigured },
		func(c *Check) { c.NextAction = "review-conflict" },
		func(c *Check) { now := testNow(); c.Evidence = EvidenceConfiguration; c.ObservedAt = &now },
	} {
		invalid := check
		change(&invalid)
		if invalid.Validate() == nil {
			t.Fatal("broad missing-file classification accepted")
		}
	}
}

func TestStrictBoundedDecodingAndRedaction(t *testing.T) {
	valid := encoded(t, testRuntime())
	for _, data := range []string{
		"", "null", "[]", valid + valid,
		strings.Replace(valid, `"version":1`, `"version":1,"version":2`, 1),
		strings.Replace(valid, `"version":1`, `"version":1,"Version":1`, 1),
		strings.Replace(valid, `"version":1`, `"version":1,"ver\u0073ion":1`, 1),
		strings.Replace(valid, `"tls":{`, `"tls":{"secret":"do-not-echo",`, 1),
		strings.Replace(valid, `"ca":`, `"CA":`, 1),
		strings.Replace(valid, `"version":1`, `"version":1,"do-not-echo":true`, 1),
		strings.Replace(valid, `"generation":1`, `"generation":-1`, 1),
		strings.Replace(valid, `"generation":1`, `"generation":1.1`, 1),
		strings.Replace(valid, `"generation":1`, `"generation":18446744073709551616`, 1),
		strings.Repeat(" ", MaxDocumentBytes) + valid,
		strings.Replace(valid, "Excel MCP.app", "Excel\xffMCP.app", 1),
		`{"untrusted":` + strings.Repeat("[", 33) + "0" + strings.Repeat("]", 33) + "}",
	} {
		_, err := ReadRuntime(strings.NewReader(data))
		if err == nil {
			t.Fatal("invalid JSON accepted")
		}
		if strings.Contains(err.Error(), "do-not-echo") || strings.Contains(err.Error(), "untrusted") {
			t.Fatal("input exposed in error")
		}
	}
	_, err := ReadRuntime(failedReader{})
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("reader error: %v", err)
	}
	if _, err := ReadRuntime(nil); !errors.Is(err, ErrInvalidModel) {
		t.Fatal(err)
	}
	for _, input := range []string{
		strings.Replace(encoded(t, testPlan()), `"kind":"publish-private-state"`, `"kind":"publish-private-state","raw_secret":"do-not-echo"`, 1),
		strings.Replace(encoded(t, testPlan()), `"kind":"publish-private-state"`, `"Kind":"publish-private-state"`, 1),
	} {
		if _, err := ReadPlan(strings.NewReader(input), testNow()); !errors.Is(err, ErrInvalidModel) {
			t.Fatalf("nested plan unknown accepted: %v", err)
		}
	}
}

type failedReader struct{}

func (failedReader) Read([]byte) (int, error) { return 0, errors.New("private implementation detail") }

type readOnlyFake struct{ calls int }

func (f *readOnlyFake) Lstat(string) (fs.FileInfo, error) { f.calls++; return nil, fs.ErrNotExist }
func (f *readOnlyFake) Open(string) (fs.File, error)      { f.calls++; return nil, fs.ErrNotExist }

func TestInjectableBoundariesAndIdentity(t *testing.T) {
	files := &readOnlyFake{}
	environment := Environment{Platform: testPlatform(), Files: files, Clock: testNow, Random: bytes.NewReader(bytes.Repeat([]byte{0x42}, 16))}
	id, err := NewIdentity(environment.Random)
	if err != nil || id != "install-v1."+strings.Repeat("42", 16) {
		t.Fatalf("identity: %q %v", id, err)
	}
	if environment.Clock() != testNow() {
		t.Fatal("clock not injected")
	}
	if files.calls != 0 {
		t.Fatal("model validation accessed filesystem")
	}
	for _, reader := range []io.Reader{bytes.NewReader(make([]byte, 15)), failedReader{}} {
		if _, err := NewIdentity(reader); !errors.Is(err, ErrRandom) || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
	first, err := NewIdentity(nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewIdentity(nil)
	if err != nil {
		t.Fatal(err)
	}
	if first == second || !identity(first) || !identity(second) {
		t.Fatal("random identity not unique/canonical")
	}
}
