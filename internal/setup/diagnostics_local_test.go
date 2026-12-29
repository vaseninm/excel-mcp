//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	addinassets "excel-mcp/addin"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/protocol"
	"excel-mcp/internal/relay"
)

func diagnosticNativeFixture(t *testing.T, ip string) (*identityFixture, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	fixture := newIdentityFixture(t, ip)
	identityHandler := fixture.server.Config.Handler
	mode, requests := &atomic.Int32{}, &atomic.Int32{}
	fixture.server.Config.Handler = http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
		if request.URL.Path == relay.InstallationStatusPath {
			identityHandler.ServeHTTP(out, request)
			return
		}
		requests.Add(1)
		credential, err := auth.OpenExistingPairing(auth.PairingConfig{Directory: filepath.Join(fixture.snapshot.Runtime.StateDir, "auth")})
		if err != nil || !credential.ValidateBearer(request.Context(), strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")) {
			out.WriteHeader(401)
			return
		}
		if request.Method != http.MethodGet || request.URL.RawQuery != "" || request.ContentLength > 0 || request.Header.Get(relay.ClientLabelHeader) != "" {
			t.Error("diagnostics performed a mutation/registration or forwarded a client label")
			out.WriteHeader(400)
			return
		}
		switch mode.Load() {
		case 1:
			out.WriteHeader(401)
			out.Write([]byte("DO-NOT-ECHO"))
			return
		case 2:
			http.Redirect(out, request, fixture.server.URL+"/DO-NOT-ECHO", 302)
			return
		case 3:
			out.Write(bytes.Repeat([]byte{'x'}, MaxDocumentBytes+1))
			return
		case 4:
			out.Write([]byte(`{"version":"1.0.0","version":"1.0.0"}`))
			return
		case 5:
			out.Write([]byte(`{"version":"1.0.0","sessions":null}`))
			return
		case 6:
			out.Write([]byte(`{"version":"1.0.0","sessions":[{"session":"a","name":"DO-NOT-ECHO","active_sheet":"DO-NOT-ECHO"},{"session":"a","name":"DO-NOT-ECHO","active_sheet":"DO-NOT-ECHO"}]}`))
			return
		case 7:
			out.Write([]byte(`{"version":"1.0.0","sessions":[],"secret":"DO-NOT-ECHO"}`))
			return
		case 8:
			out.Write([]byte(`{"version":"1.0.0","sessions":[]} {}`))
			return
		case 9:
			out.Write([]byte{0xff})
			return
		}
		switch request.URL.Path {
		case relay.WorkbooksPath:
			if mode.Load() == 10 { // The service from before the update.
				out.WriteHeader(404)
				return
			}
			out.Write([]byte(`{"version":"1.0.0","workbooks":[{"name":"Budget\u202e\n2027.xlsx","active_sheet":"March","connected":true},{"name":"Stock.xlsx","active_sheet":"Rest","connected":false}]}`))
		case relay.EnrollmentAdminStatusPath:
			if mode.Load() == 10 { // The service from before the update.
				out.Write([]byte(`{"version":1,"sequence":3,"pending_invitation":true,"credentials":[]}`))
				return
			}
			out.Write([]byte(`{"version":1,"sequence":3,"pending_invitation":true,"panel_refused":true,"panel_request":{"identity":"` + strings.Repeat("a", 64) + `","code":"0421"},"credentials":[]}`))
		case relay.SessionsPath:
			json.NewEncoder(out).Encode(struct {
				Version  string                 `json:"version"`
				Sessions []relay.ControlSession `json:"sessions"`
			}{Version: protocol.CurrentVersion, Sessions: []relay.ControlSession{{Session: "session:fixture", Name: "DO-NOT-ECHO book", ActiveSheet: "DO-NOT-ECHO sheet"}}})
		case relay.ClientStatusPath:
			json.NewEncoder(out).Encode(relay.ClientStatus{Version: protocol.CurrentVersion, Connections: []relay.ClientObservation{{ClientConnectionID: "fixture-client", Label: "codex", LeaseUpdatedAt: time.Now().UTC()}}})
		default:
			if request.URL.Path == "/taskpane.html" || strings.HasPrefix(request.URL.Path, "/assets/") {
				files, err := addinassets.Files()
				if err != nil {
					out.WriteHeader(404)
					return
				}
				http.FileServer(http.FS(files)).ServeHTTP(out, request)
				return
			}
			t.Error("unexpected diagnostic endpoint", request.URL.Path)
			out.WriteHeader(404)
		}
	})
	return fixture, mode, requests
}

func TestDiagnosticAssetHTTPReadsAreBoundedAndNeverFollowRedirects(t *testing.T) {
	fixture := newIdentityFixture(t, "127.0.0.1")
	mode := 0
	fixture.server.Config.Handler = http.HandlerFunc(func(out http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/assets/panel.js" {
			t.Error("unexpected request")
			out.WriteHeader(400)
			return
		}
		switch mode {
		case 1:
			out.WriteHeader(404)
		case 2:
			http.Redirect(out, request, "https://example.invalid/", 302)
		case 3:
			out.Write(bytes.Repeat([]byte{'x'}, (2<<20)+1))
		default:
			out.Write(bytes.Repeat([]byte{'x'}, 70<<10))
		}
	})
	probe := LocalDiagnosticRelay{Platform: fixture.platform}
	for mode = 0; mode < 4; mode++ {
		raw, err := probe.read(context.Background(), fixture.snapshot.Runtime, "/assets/panel.js")
		if mode == 0 && (err != nil || len(raw) != 70<<10) || mode != 0 && err == nil || errors.Is(err, ErrDiagnosticAssetsOutdated) != (mode == 1) {
			t.Fatalf("mode %d: %v", mode, err)
		}
	}
	for _, endpoint := range []string{"/assets/../v1/commands", "/assets/panel.js?secret=x", "https://example.invalid/", "/assets/%2e%2e/x"} {
		if _, err := probe.read(context.Background(), fixture.snapshot.Runtime, endpoint); err == nil {
			t.Fatal("unsafe endpoint accepted")
		}
	}
}

func TestLocalDiagnosticsUseProtectedTLSOwnerGETAndNeverReportWorkbookPayload(t *testing.T) {
	fixture, mode, requests := diagnosticNativeFixture(t, "127.0.0.1")
	probe := LocalDiagnosticRelay{Platform: fixture.platform}
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("EXCEL_LIVE_MCP_PAIRING_SECRET", "DO-NOT-ECHO")
	ctx := context.Background()
	fingerprint, err := probe.TLS(ctx, fixture.snapshot.Runtime)
	if err != nil || !digest(fingerprint) {
		t.Fatal("private CA TLS verification", err)
	}
	if requests.Load() != 0 || fixture.requests.Load() != 0 {
		t.Fatal("TLS probe sent application traffic")
	}
	identity, err := probe.Identity(ctx, fixture.snapshot.Runtime)
	if err != nil || identity.ProcessID != fixture.status.ProcessID {
		t.Fatal("normal owner TLS identity", err)
	}
	books, err := probe.Workbooks(ctx, fixture.snapshot.Runtime)
	if err != nil || len(books) != 2 || !books[0].Connected || books[1].Connected {
		t.Fatal("bounded workbook overview", err)
	}
	if panel, err := probe.Panel(ctx, fixture.snapshot.Runtime); err != nil || !panel.Refused || !panel.Pending || panel.Request == nil || panel.Request.Code != "0421" {
		t.Fatal("panel refusal", err)
	}
	mode.Store(7)
	if _, err := probe.Panel(ctx, fixture.snapshot.Runtime); err == nil {
		t.Fatal("unbounded panel status accepted")
	}
	mode.Store(10)
	if panel, err := probe.Panel(ctx, fixture.snapshot.Runtime); err != nil || panel.Refused || !panel.Pending || panel.Request != nil {
		t.Fatal("an older service must stay readable", err)
	}
	books, err = probe.Workbooks(ctx, fixture.snapshot.Runtime)
	if err != nil || len(books) != 1 || books[0].Name != "DO-NOT-ECHO book" || !books[0].Connected {
		t.Fatal("an older service no longer names its books", err)
	}
	mode.Store(0)
	clients, err := probe.Clients(ctx, fixture.snapshot.Runtime)
	if err != nil || len(clients.Connections) != 1 || clients.Connections[0].Label != "codex" {
		t.Fatal("bounded labeled status", err)
	}
	discovery := Discovery{snapshot: &fixture.snapshot, Clients: []ClientDiscovery{{Client: ClientCodex}}}
	report, err := DiagnoseSetup(ctx, DiscoveryEnvironment{Environment: Environment{Platform: fixture.platform}}, discovery, DiagnosticObservers{})
	if err != nil {
		t.Fatal(err)
	}
	for _, component := range []string{"tls", "relay", "workbook"} {
		if diagnosticCheck(t, report, component, "").State != StateVerified {
			t.Fatal("missing actual authenticated observation", component)
		}
	}
	if diagnosticCheck(t, report, "trust", "").Code != "CHECK_FAILED" {
		t.Fatal("Go explicit CA became system trust")
	}
	if diagnosticCheck(t, report, "client-connection", ClientCodex).Evidence != EvidenceClient {
		t.Fatal("labeled observation missing")
	}
	if want := []ReportWorkbook{{Name: "Budget 2027.xlsx", Sheet: "March", Connected: true}, {Name: "Stock.xlsx", Sheet: "Rest"}}; !reflect.DeepEqual(report.Workbooks, want) {
		t.Fatalf("report workbooks = %+v", report.Workbooks)
	}
	raw, _ := json.Marshal(report)
	if strings.Contains(string(raw), "DO-NOT-ECHO") || strings.Contains(string(raw), "session:fixture") || strings.Contains(string(raw), "fixture-client") {
		t.Fatal("workbook/credential/connection payload serialized")
	}
	state, err := OpenPrivateState(fixture.platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	after, err := state.Load()
	if err != nil || !reflect.DeepEqual(after, fixture.snapshot) {
		t.Fatal("read-only diagnostics changed private state", err)
	}
}

func TestSetupStatusSharesStructuredDoctorWithoutRunningClientOrMutatingState(t *testing.T) {
	fixture, _, _ := diagnosticNativeFixture(t, "127.0.0.1")
	catalog := &discoveryCatalog{t: t, dir: t.TempDir(), files: map[string]string{}}
	catalog.app(fixture.snapshot.Runtime.AppBundle, "Contents/MacOS/excel-live-mcp")
	catalog.app("/Applications/Microsoft Excel.app", "Contents/MacOS/Microsoft Excel")
	environment := DiscoveryEnvironment{Environment: Environment{Platform: fixture.platform, Files: catalog}}
	response, err := RunSetupRead(context.Background(), "status", environment, SetupReadRequest{Version: ModelVersion,
		Discovery: DiscoveryRequest{AppBundle: fixture.snapshot.Runtime.AppBundle, Clients: []Client{}}}, nil)
	if err != nil || response.Report == nil || !response.Ready {
		t.Fatal("read-only setup status", err)
	}
	if diagnosticCheck(t, *response.Report, "workbook", "").Evidence != EvidenceExcel {
		t.Fatal("status lost authenticated workbook evidence")
	}
	// This Darwin fixture has no usable native trust boundary. The default
	// observer is attempted, but must not promote explicit-CA TLS to system trust.
	trust := diagnosticCheck(t, *response.Report, "trust", "")
	if trust.Code != "CHECK_FAILED" || trust.State != StateRepairRequired || trust.Evidence != EvidenceNone || trust.ObservedAt != nil {
		t.Fatal("status promoted unconfirmed native trust", trust)
	}
	var output bytes.Buffer
	if err := WriteSetupReadResponse(&output, response); err != nil || strings.Contains(output.String(), "DO-NOT-ECHO") {
		t.Fatal("bounded status JSON", err)
	}
	for _, filename := range []string{filepath.Join(fixture.snapshot.Runtime.StateDir, "setup"), filepath.Join(fixture.platform.HomeDir, ".codex")} {
		if _, err := os.Lstat(filename); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("status created setup/client resource")
		}
	}
}

func TestLocalDiagnosticsRejectResponsesWrongTLSAndForeignRuntimeWithoutWrites(t *testing.T) {
	fixture, mode, requests := diagnosticNativeFixture(t, "127.0.0.1")
	probe := LocalDiagnosticRelay{Platform: fixture.platform}
	ctx := context.Background()
	for scenario := int32(1); scenario <= 9; scenario++ {
		mode.Store(scenario)
		if _, err := probe.Workbooks(ctx, fixture.snapshot.Runtime); !errors.Is(err, ErrDiagnostic) {
			t.Fatal("invalid session evidence accepted", scenario, err)
		}
		if _, err := probe.Clients(ctx, fixture.snapshot.Runtime); !errors.Is(err, ErrDiagnostic) {
			t.Fatal("invalid client evidence accepted", scenario, err)
		}
	}
	count := requests.Load()
	foreign := fixture.snapshot.Runtime
	foreign.Generation++
	if _, err := probe.Workbooks(ctx, foreign); !errors.Is(err, ErrDiagnostic) || requests.Load() != count {
		t.Fatal("tampered runtime reached network")
	}
	if _, err := probe.read(ctx, fixture.snapshot.Runtime, relay.CommandsPath); !errors.Is(err, ErrDiagnostic) || requests.Load() != count {
		t.Fatal("arbitrary endpoint was executed")
	}
	other, _, _ := diagnosticNativeFixture(t, "127.0.0.2")
	if _, err := (LocalDiagnosticRelay{Platform: other.platform}).TLS(ctx, other.snapshot.Runtime); !errors.Is(err, ErrDiagnostic) {
		t.Fatal("incorrect SAN was accepted")
	}
}

func TestLocalDiagnosticManifestRequiresExactOwnedWEFProofWithoutActivationClaim(t *testing.T) {
	platform := statePlatform(t)
	runtime := stateRuntime(platform)
	wef := filepath.Join(platform.HomeDir, "Library/Containers/com.microsoft.Excel/Data/Documents/wef")
	if err := os.MkdirAll(wef, 0o700); err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(wef, "owned-fixture.xml")
	writeFixture(t, filename, []byte("DO-NOT-ECHO temporary invitation"))
	target := ClientTarget{Path: filename}
	files := &LocalClientFiles{userID: platform.UserID, targets: map[ClientTarget]bool{target: true}}
	file, err := files.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	resource := OwnedResource{Kind: ResourceManifest, Stamp: ResourceStamp{Path: filename, Identity: file.Stamp.Identity, SHA256: file.Stamp.SHA256}}
	probe := LocalDiagnosticManifest{Platform: platform}
	if err := probe.ObserveManifest(context.Background(), runtime, resource); err != nil {
		t.Fatal(err)
	}
	environment, discovery, relayProbe := diagnosticFixture(t)
	environment.Platform, discovery.snapshot.Runtime, relayProbe.runtime = platform, runtime, runtime
	relayProbe.identity = RelayIdentity{ProcessID: 777, InstallationID: runtime.InstallationID, Generation: runtime.Generation, Origin: runtime.Origin}
	discovery.snapshot.Installation.Resources = []OwnedResource{resource}
	report, err := DiagnoseSetup(context.Background(), environment, discovery, DiagnosticObservers{Relay: relayProbe})
	if err != nil {
		t.Fatal(err)
	}
	check := diagnosticCheck(t, report, "manifest", "")
	if check.State != StateConfigured || check.Evidence != EvidenceConfiguration || check.NextAction != "open-addin" {
		t.Fatal("file presence became Excel activation", check)
	}
	writeFixture(t, filename, []byte("DO-NOT-ECHO user edit"))
	if err := probe.ObserveManifest(context.Background(), runtime, resource); !errors.Is(err, ErrDiagnostic) {
		t.Fatal("changed owned manifest adopted")
	}
	current, err := os.ReadFile(filename)
	if err != nil || string(current) != "DO-NOT-ECHO user edit" {
		t.Fatal("diagnostics repaired/overwrote changed file", err)
	}
	report, err = DiagnoseSetup(context.Background(), environment, discovery, DiagnosticObservers{Relay: relayProbe})
	if err != nil || diagnosticCheck(t, report, "manifest", "").Code != "IDENTITY_CONFLICT" {
		t.Fatal("edited file was not retained as conflict", err)
	}
	if err := os.Remove(filename); err != nil {
		t.Fatal(err)
	}
	report, err = DiagnoseSetup(context.Background(), environment, discovery, DiagnosticObservers{Relay: relayProbe})
	check = diagnosticCheck(t, report, "manifest", "")
	if err != nil || report.Validate() != nil || check.Code != "MANIFEST_MISSING" || check.State != StateRepairRequired || check.NextAction != "repair" {
		t.Fatal("missing owned file not classified", check, err)
	}
	if _, err := os.Lstat(filename); !os.IsNotExist(err) {
		t.Fatal("status recreated missing file", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := probe.ObserveManifest(cancelled, runtime, resource); errors.Is(err, ErrDiagnosticManifestMissing) {
		t.Fatal("cancelled observation claimed absence")
	}
	if err := os.Symlink(filepath.Join(wef, "absent-target.xml"), filename); err != nil {
		t.Fatal(err)
	}
	if err := probe.ObserveManifest(context.Background(), runtime, resource); errors.Is(err, ErrDiagnosticManifestMissing) || !errors.Is(err, ErrDiagnostic) {
		t.Fatal("unsafe symlink claimed absence", err)
	}
	resource.Stamp.Path = runtime.TLS.CA
	if err := probe.ObserveManifest(context.Background(), runtime, resource); !errors.Is(err, ErrDiagnostic) {
		t.Fatal("non-WEF target read")
	}
}
