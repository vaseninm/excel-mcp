package setup_test

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"

	"excel-mcp/internal/host"
	"excel-mcp/internal/relay"
	"excel-mcp/internal/setup"
	"excel-mcp/internal/winsetup"
)

// windowsMachine stands in for Windows itself; the private folder, the files,
// the certificates and the HTTPS service are real.
type windowsMachine struct {
	t       *testing.T
	engine  winsetup.Engine
	excel   winsetup.Excel
	environ map[string]string

	trusted  map[string]bool
	decline  bool
	prompts  int
	add      map[string]string // Excel's list of add-ins
	started  map[string]winsetup.Program
	noTasks  bool
	running  context.CancelFunc
	finished chan error
	starts   int
	ended    int
	steps    []string
}

func newWindowsMachine(t *testing.T) *windowsMachine {
	t.Helper()
	platform, backend := setup.PortableStateFixture(t)
	machine := &windowsMachine{t: t, excel: winsetup.Excel{Found: true, Version: "16.0.17928.20148"}, environ: map[string]string{},
		trusted: map[string]bool{}, add: map[string]string{}, started: map[string]winsetup.Program{}}
	folder := path.Join(platform.ConfigDir, "excel-live-mcp")
	machine.engine = winsetup.Engine{Platform: platform, Backend: backend, Files: winsetup.LocalFiles{}, Trust: machine, Autostart: (*windowsTasks)(machine),
		Manifests: (*windowsManifests)(machine), Machine: machine, Service: setup.LocalDiagnosticRelay{Platform: platform, Backend: backend},
		Endpoint: func(context.Context) (setup.EndpointCandidate, error) {
			listener, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				return setup.EndpointCandidate{}, err
			}
			address := listener.Addr().String()
			return setup.EndpointCandidate{Listen: address, Origin: "https://" + address}, listener.Close()
		},
		PortBusy: func(address string) bool {
			listener, err := net.Listen("tcp4", address)
			if err == nil {
				_ = listener.Close()
			}
			return err != nil
		},
		SetAside: func() error { return os.Rename(folder, folder+".unfinished") },
		Erase:    func() error { return os.RemoveAll(folder) },
		Now:      func() time.Time { return time.Now().UTC().Truncate(time.Second) },
		Progress: func(step string) { machine.steps = append(machine.steps, step) }, Wait: 10 * time.Second}
	t.Cleanup(func() { machine.kill() })
	application := setup.WindowsApplicationDirectory(platform)
	machine.write(path.Join(application, setup.WindowsProgram), "program")
	machine.write(path.Join(application, setup.WindowsServiceProgram), "program")
	return machine
}

func (machine *windowsMachine) write(name, text string) {
	machine.t.Helper()
	if err := os.MkdirAll(path.Dir(name), 0o700); err != nil {
		machine.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		machine.t.Fatal(err)
	}
}

func (machine *windowsMachine) read(name string) string {
	machine.t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil {
		machine.t.Fatal(err)
	}
	return string(raw)
}

func (machine *windowsMachine) Excel() winsetup.Excel          { return machine.excel }
func (machine *windowsMachine) WebView() bool                  { return true }
func (machine *windowsMachine) Environment(name string) string { return machine.environ[name] }
func (machine *windowsMachine) Program(string) bool            { return false }

func (machine *windowsMachine) Installed(fingerprint string) (bool, error) {
	return machine.trusted[fingerprint], nil
}

func (machine *windowsMachine) Add(certificate []byte) error {
	machine.prompts++
	if machine.decline {
		return winsetup.ErrDeclined
	}
	block, _ := pem.Decode(certificate)
	if block == nil {
		return errors.New("not a certificate")
	}
	sum := sha256.Sum256(block.Bytes)
	machine.trusted[hex.EncodeToString(sum[:])] = true
	return nil
}

func (machine *windowsMachine) Remove(fingerprint string) error {
	machine.prompts++
	if machine.decline {
		return winsetup.ErrDeclined
	}
	delete(machine.trusted, fingerprint)
	return nil
}

type windowsManifests windowsMachine

func (list *windowsManifests) Lookup(id string) (string, bool, error) {
	value, found := list.add[id]
	return value, found, nil
}
func (list *windowsManifests) Register(id, filename string) error {
	list.add[id] = filename
	return nil
}
func (list *windowsManifests) Unregister(id string) error { delete(list.add, id); return nil }

type windowsTasks windowsMachine

func (tasks *windowsTasks) Register(_ context.Context, method, name string, program winsetup.Program) error {
	if tasks.noTasks && method == setup.WindowsAutostartTask {
		return errors.New("forbidden by policy")
	}
	tasks.started[method+name] = program
	return nil
}

func (tasks *windowsTasks) Registered(_ context.Context, method, name string, program winsetup.Program) (bool, error) {
	found, ok := tasks.started[method+name]
	return ok && found.Executable == program.Executable && slices.Equal(found.Arguments, program.Arguments), nil
}

func (tasks *windowsTasks) Start(_ context.Context, method, name string, program winsetup.Program) error {
	if _, ok := tasks.started[method+name]; !ok {
		return errors.New("not registered")
	}
	return (*windowsMachine)(tasks).serve(program)
}

func (tasks *windowsTasks) End(context.Context, string, string) error {
	tasks.ended++
	(*windowsMachine)(tasks).kill()
	return nil
}

func (tasks *windowsTasks) Unregister(_ context.Context, method, name string) error {
	delete(tasks.started, method+name)
	return nil
}

// serve does what "excel-live-mcp-service.exe serve --config" does.
func (machine *windowsMachine) serve(program winsetup.Program) error {
	if len(program.Arguments) != 3 || program.Arguments[0] != "serve" || program.Arguments[1] != "--config" || !strings.HasSuffix(program.Executable, `\excel-live-mcp-service.exe`) {
		return errors.New("unexpected command")
	}
	filename, ok := setup.WindowsPath(program.Arguments[2])
	if !ok {
		return errors.New("unexpected settings path")
	}
	platform, backend := machine.engine.Platform, machine.engine.Backend
	managed, err := setup.LoadManagedRuntime(filename, platform, backend, setup.RuntimeServe)
	if err != nil {
		return err
	}
	certificates, err := setup.NewManagedTLSController(context.Background(), platform, backend, managed.Config, nil)
	if err != nil {
		return err
	}
	enrollment, err := setup.NewEnrollmentRegistry(managed.Enrollment, managed.Config, nil, nil)
	if err != nil {
		return err
	}
	assets := fstest.MapFS{"taskpane.html": {Data: []byte("<!doctype html><title>x</title>")}, "commands.html": {Data: []byte("<!doctype html><title>x</title>")}}
	runtime, err := host.NewServeRuntime(host.ServeConfig{Address: managed.Config.Listen, StateDirectory: managed.Config.StateDir, TLSConfig: certificates.TLSConfig(),
		CertificateRefresh: certificates.Refresh, Assets: assets, RequireExistingPairing: true, AllowStop: true, ProductionOrigin: managed.Config.Origin, Enrollment: enrollment,
		Installation: setup.ManagedIdentitySource{Started: managed.Config, Load: func() (setup.RuntimeConfig, error) {
			current, err := setup.LoadManagedRuntime(filename, platform, backend, setup.RuntimeIdentity)
			return current.Config, err
		}}})
	if err != nil {
		return err
	}
	if err := runtime.Start(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	machine.starts++
	machine.running, machine.finished = cancel, make(chan error, 1)
	finished := machine.finished
	go func() { finished <- runtime.Wait(ctx) }()
	return nil
}

func (machine *windowsMachine) kill() {
	if machine.running != nil {
		machine.running()
		<-machine.finished
		machine.running = nil
	}
}

func problemCode(err error) string {
	var problem *winsetup.Problem
	if errors.As(err, &problem) {
		return problem.Code
	}
	return ""
}

func TestWindowsInstallRepairAndUninstall(t *testing.T) {
	machine := newWindowsMachine(t)
	ctx, home := context.Background(), machine.engine.Platform.HomeDir
	codex, claude := path.Join(home, ".codex/config.toml"), path.Join(home, ".claude.json")
	desktop := path.Join(home, "AppData/Roaming/Claude/claude_desktop_config.json")
	machine.write(codex, "model = \"x\"\n")
	machine.write(claude, `{"projects":{"a":{}}}`)
	if err := os.MkdirAll(path.Dir(desktop), 0o700); err != nil {
		t.Fatal(err)
	}
	request := winsetup.ApplyRequest{Clients: []setup.Client{setup.ClientCodex, setup.ClientClaudeCode, setup.ClientClaudeDesktop}}

	if status := machine.engine.Status(ctx); status.State != "absent" || len(status.Problems) != 0 {
		t.Fatal("unexpected first status", status)
	}
	if err := machine.engine.Apply(ctx, request); problemCode(err) != "CERTIFICATE_CONSENT" || machine.prompts != 0 {
		t.Fatal("certificate was trusted without consent", err)
	}
	request.TrustCertificate, machine.decline = true, true
	if err := machine.engine.Apply(ctx, request); problemCode(err) != "CERTIFICATE_DECLINED" || machine.starts != 0 {
		t.Fatal("a declined certificate was ignored", err)
	}
	machine.decline = false
	if err := machine.engine.Apply(ctx, request); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(machine.steps[len(machine.steps)-7:], []string{"check", "private", "certificate", "service", "panel", "clients", "verify"}) {
		t.Fatal("unexpected steps", machine.steps)
	}
	status := machine.engine.Status(ctx)
	if status.State != "installed" || len(status.Problems) != 0 || !status.Certificate.Trusted {
		t.Fatal("installation is not complete", status)
	}
	for _, client := range status.Clients {
		if selected := slices.Contains(request.Clients, client.Client); client.Connected != selected || client.Issue != "" {
			t.Fatal("unexpected assistant", client)
		}
	}
	if !strings.Contains(machine.read(codex), `model = "x"`) || !strings.Contains(machine.read(codex), "excel-live-mcp.exe") ||
		!strings.Contains(machine.read(claude), `"projects"`) || !strings.Contains(machine.read(desktop), `Excel MCP\\excel-live-mcp.exe`) {
		t.Fatal("settings of an assistant are wrong")
	}

	// Nothing is left to do: no prompt, no restart, the same files.
	before, prompts, starts := []string{machine.read(codex), machine.read(claude), machine.read(desktop)}, machine.prompts, machine.starts
	if err := machine.engine.Apply(ctx, request); err != nil || machine.prompts != prompts || machine.starts != starts ||
		!slices.Equal(before, []string{machine.read(codex), machine.read(claude), machine.read(desktop)}) {
		t.Fatal("a second run changed something", err)
	}

	// Repair: the service, the registration, the manifest and one entry are gone.
	machine.kill()
	clear(machine.add)
	clear(machine.started)
	machine.write(desktop, "{}")
	manifests, err := filepath.Glob(path.Join(machine.engine.Platform.ConfigDir, "excel-live-mcp/addin/*.xml"))
	if err != nil || len(manifests) != 1 || os.Remove(manifests[0]) != nil {
		t.Fatal("manifest was not found", manifests, err)
	}
	if status := machine.engine.Status(ctx); status.State != "damaged" || !slices.Equal(status.Problems, []string{"SERVICE_AUTOSTART", "PANEL_REGISTER", "SERVICE_NOT_READY"}) {
		t.Fatal("damage was not seen", status)
	}
	if err := machine.engine.Apply(ctx, request); err != nil {
		t.Fatal(err)
	}
	if status := machine.engine.Status(ctx); status.State != "installed" || !strings.Contains(machine.read(manifests[0]), "<Version>0.1.0.2</Version>") {
		t.Fatal("not repaired", status)
	}

	// An update stops the service, and an assistant must not wake it meanwhile.
	ended := machine.ended
	if err := machine.engine.Stop(ctx); err != nil || machine.ended != ended {
		t.Fatal("the service did not stop by itself", err)
	}
	if _, started, err := machine.engine.Wake(ctx); err != nil || started {
		t.Fatal("a stopped service was woken", err)
	}
	for _, program := range machine.started { // A wake which was already on its way, or a new sign-in.
		if err := machine.serve(program); !errors.Is(err, setup.ErrServiceStopped) {
			t.Fatal("a stopped service started", err)
		}
	}
	if status := machine.engine.Status(ctx); status.State != "damaged" {
		t.Fatal("a stopped service looks complete", status)
	}
	if err := machine.engine.Apply(ctx, request); err != nil {
		t.Fatal(err)
	}
	machine.kill()
	if listen, started, err := machine.engine.Wake(ctx); err != nil || !started || listen == "" {
		t.Fatal("the service was not woken", err)
	}

	if err := machine.engine.Uninstall(ctx, false); err != nil {
		t.Fatal(err)
	}
	if len(machine.add) != 0 || len(machine.started) != 0 || len(machine.trusted) != 0 {
		t.Fatal("something was left behind", machine.add, machine.started, machine.trusted)
	}
	if strings.Contains(machine.read(codex)+machine.read(claude)+machine.read(desktop), "excel-live-mcp") || !strings.Contains(machine.read(codex), `model = "x"`) {
		t.Fatal("settings of an assistant were not restored")
	}
	if status := machine.engine.Status(ctx); status.State != "absent" {
		t.Fatal("still installed", status)
	}
	if err := machine.engine.Uninstall(ctx, false); err != nil {
		t.Fatal("a second uninstall failed", err)
	}
}

func TestWindowsPanelIsConnectedByItsCode(t *testing.T) {
	machine := newWindowsMachine(t)
	ctx := context.Background()
	if err := machine.engine.Apply(ctx, winsetup.ApplyRequest{TrustCertificate: true}); err != nil {
		t.Fatal(err)
	}
	runtime, _, certificate, err := setup.LoadInstallation(machine.engine.Platform, machine.engine.Backend, machine.engine.Now())
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certificate)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}, DisableKeepAlives: true}}
	body, _ := json.Marshal(map[string]any{"version": 1, "credential": setup.AddinCredentialPrefix + strings.Repeat("A", 43)})
	call, err := http.NewRequest(http.MethodPost, runtime.Origin+relay.PanelRequestPath, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	call.Header.Set("Content-Type", "application/json")
	call.Header.Set("Origin", runtime.Origin)
	response, err := client.Do(call)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	panel := machine.engine.Status(ctx).Panel
	if response.StatusCode != http.StatusOK || panel == nil {
		t.Fatal("the waiting panel is not shown", response.Status)
	}
	wrong := *panel
	wrong.Code = map[bool]string{true: "1111", false: "2222"}[panel.Code != "1111"]
	if err := machine.engine.Connect(ctx, wrong); problemCode(err) != "PANEL_CHANGED" {
		t.Fatal("a wrong code was accepted", err)
	}
	if err := machine.engine.Connect(ctx, *panel); err != nil {
		t.Fatal(err)
	}
	if machine.engine.Status(ctx).Panel != nil {
		t.Fatal("the panel still waits")
	}
}

func TestWindowsSetupLeavesForeignThingsAlone(t *testing.T) {
	machine := newWindowsMachine(t)
	ctx, home := context.Background(), machine.engine.Platform.HomeDir
	codex, gemini := path.Join(home, ".codex/config.toml"), path.Join(home, ".gemini/settings.json")
	foreign := "[mcp_servers.excel-live-mcp]\ncommand = \"other\"\n"
	machine.write(codex, foreign)
	machine.write(gemini, "{}")
	machine.noTasks = true
	request := winsetup.ApplyRequest{Clients: []setup.Client{setup.ClientCodex, setup.ClientGeminiCLI}, TrustCertificate: true}
	if err := machine.engine.Apply(ctx, request); problemCode(err) != "CLIENT_ENTRY_FOREIGN" || machine.read(codex) != foreign || !strings.Contains(machine.read(gemini), "excel-live-mcp") {
		t.Fatal("a foreign entry was changed, or it stopped the others", err)
	}
	for key := range machine.started {
		if !strings.HasPrefix(key, setup.WindowsAutostartRunKey) {
			t.Fatal("the other way to start was not used", key)
		}
	}
	// The user turns our entry off; it is theirs now.
	changed := strings.Replace(machine.read(gemini), `"args"`, `"trust":true,"args"`, 1)
	machine.write(gemini, changed)
	if err := machine.engine.Uninstall(ctx, false); problemCode(err) != "CLIENT_ENTRY_FOREIGN" || machine.read(gemini) != changed {
		t.Fatal("a changed entry was removed", err)
	}
	if len(machine.trusted) != 0 || len(machine.add) != 0 {
		t.Fatal("one entry kept everything else installed")
	}
	if err := machine.engine.Uninstall(ctx, true); err != nil || machine.read(gemini) != changed || machine.engine.Status(ctx).State != "absent" {
		t.Fatal("uninstall was not finished", err)
	}
}

func TestWindowsSetupKeepsATrustThatWasThereBefore(t *testing.T) {
	machine := newWindowsMachine(t)
	ctx := context.Background()
	if err := machine.engine.Apply(ctx, winsetup.ApplyRequest{}); problemCode(err) != "CERTIFICATE_CONSENT" {
		t.Fatal(err)
	}
	_, target, _, err := setup.LoadInstallation(machine.engine.Platform, machine.engine.Backend, machine.engine.Now())
	if err != nil {
		t.Fatal(err)
	}
	machine.trusted[target.Fingerprint] = true
	if err := machine.engine.Apply(ctx, winsetup.ApplyRequest{}); err != nil || machine.prompts != 0 {
		t.Fatal(err)
	}
	if err := machine.engine.Uninstall(ctx, false); err != nil || !machine.trusted[target.Fingerprint] {
		t.Fatal("removed a trust that setup had not added", err)
	}
}

func TestWindowsSetupStartsOverAfterAnUnfinishedCreation(t *testing.T) {
	machine := newWindowsMachine(t)
	folder := path.Join(machine.engine.Platform.ConfigDir, "excel-live-mcp")
	machine.write(path.Join(folder, "setup-publication.json"), "{")
	if err := machine.engine.Apply(context.Background(), winsetup.ApplyRequest{TrustCertificate: true}); err != nil {
		t.Fatal(err)
	}
	if machine.read(path.Join(folder+".unfinished", "setup-publication.json")) != "{" {
		t.Fatal("the unfinished folder was not kept")
	}
	// With a record the folder has been in use and is never set aside.
	machine.kill()
	machine.write(path.Join(folder, setup.WindowsRecordFile), "{")
	if err := machine.engine.Apply(context.Background(), winsetup.ApplyRequest{TrustCertificate: true}); problemCode(err) != "STATE_REVIEW" {
		t.Fatal("an unreadable record was replaced", err)
	}
}

func TestWindowsSetupRefusesBeforeChangingAnything(t *testing.T) {
	machine := newWindowsMachine(t)
	home, local := machine.engine.Platform.HomeDir, machine.engine.Platform.ConfigDir
	for _, folder := range []string{path.Join(home, "AppData/Roaming/Claude"), path.Join(local, "Packages/Claude_pzs8sxrjxfjjc/LocalCache/Roaming/Claude")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	desktop := winsetup.ApplyRequest{Clients: []setup.Client{setup.ClientClaudeDesktop}, TrustCertificate: true}
	check := func(request winsetup.ApplyRequest, code string) {
		t.Helper()
		if err := machine.engine.Apply(context.Background(), request); problemCode(err) != code {
			t.Fatal("unexpected result", err, code)
		}
		if machine.engine.Status(context.Background()).State != "absent" || machine.prompts != 0 {
			t.Fatal("something was changed", code)
		}
	}
	check(desktop, "CLIENT_CHOICE")
	desktop.ConfigPaths = map[setup.Client]string{setup.ClientClaudeDesktop: path.Join(home, "elsewhere.json")}
	check(desktop, "INVALID_REQUEST")
	check(winsetup.ApplyRequest{Clients: []setup.Client{setup.ClientCodex}}, "CLIENT_MISSING")
	machine.environ["CODEX_HOME"] = `\\server\share`
	if err := os.MkdirAll(path.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	check(winsetup.ApplyRequest{Clients: []setup.Client{setup.ClientCodex}}, "PROFILE_REVIEW")
	machine.excel.Version = "16.0.11929.20300"
	check(winsetup.ApplyRequest{}, "EXCEL_OLD")
	machine.excel = winsetup.Excel{}
	check(winsetup.ApplyRequest{}, "EXCEL_MISSING")

	machine.excel.Found = true
	desktop.ConfigPaths[setup.ClientClaudeDesktop] = path.Join(local, "Packages/Claude_pzs8sxrjxfjjc/LocalCache/Roaming/Claude/claude_desktop_config.json")
	if err := machine.engine.Apply(context.Background(), desktop); err != nil || !strings.Contains(machine.read(desktop.ConfigPaths[setup.ClientClaudeDesktop]), "excel-live-mcp") {
		t.Fatal("the chosen settings file was not used", err)
	}
	// The choice is remembered.
	desktop.ConfigPaths = nil
	if err := machine.engine.Apply(context.Background(), desktop); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsSetupTellsAnExpiredCertificateFromOtherDamage(t *testing.T) {
	machine := newWindowsMachine(t)
	ctx, request := context.Background(), winsetup.ApplyRequest{TrustCertificate: true}
	if err := machine.engine.Apply(ctx, request); err != nil {
		t.Fatal(err)
	}
	now := machine.engine.Now
	check := func(after time.Duration, code string) {
		t.Helper()
		machine.engine.Now = func() time.Time { return now().Add(after) }
		if err := machine.engine.Apply(ctx, request); problemCode(err) != code {
			t.Fatal("unexpected result", err, code)
		}
		if status := machine.engine.Status(ctx); !slices.Contains(status.Problems, code) {
			t.Fatal("unexpected status", status, code)
		}
	}
	check(400*24*time.Hour, "CERTIFICATE_EXPIRED")
	check(-48*time.Hour, "STATE_REVIEW")
	if err := os.Remove(path.Join(machine.engine.Platform.ConfigDir, "excel-live-mcp/tls/ca.pem")); err != nil {
		t.Fatal(err)
	}
	check(0, "STATE_REVIEW")
}
