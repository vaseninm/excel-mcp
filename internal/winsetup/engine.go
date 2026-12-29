// Package winsetup installs, checks, repairs and removes the product for one
// Windows user. The order of the steps and every decision live here and are
// tested on any system; the native calls stay behind small interfaces.
package winsetup

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"excel-mcp/internal/relay"
	"excel-mcp/internal/setup"
)

// Kind is what a path names, without following a link.
type Kind int

const (
	Missing Kind = iota
	File
	Directory
	Other
)

// Files reaches the settings of assistants and the program folder. Links are
// never followed.
type Files interface {
	Kind(name string) (Kind, error)
	Names(directory string) ([]string, error)
	// Read returns a regular file, or fs.ErrNotExist.
	Read(name string) ([]byte, error)
	// Replace writes atomically and keeps the file's access rights. It fails
	// with ErrChanged if the file is no longer before; nil means no file.
	Replace(name string, before, after []byte) error
	MakeDirectory(name string) error
}

// Trust is the current user's list of trusted certificate authorities. Windows
// itself asks the user before each change.
type Trust interface {
	Installed(fingerprint string) (bool, error)
	Add(certificate []byte) error
	Remove(fingerprint string) error
}

type Program struct {
	Executable string
	Arguments  []string
}

// Autostart starts the service at sign-in and keeps it apart from the
// assistants, which may end every process they have started.
type Autostart interface {
	Register(ctx context.Context, method, name string, program Program) error
	Registered(ctx context.Context, method, name string, program Program) (bool, error)
	Start(ctx context.Context, method, name string, program Program) error
	End(ctx context.Context, method, name string) error
	Unregister(ctx context.Context, method, name string) error
}

// Manifests is Excel's list of locally registered add-ins.
type Manifests interface {
	Lookup(addinID string) (filename string, found bool, err error)
	Register(addinID, filename string) error
	Unregister(addinID string) error
}

type Excel struct {
	Found   bool   `json:"found"`
	Version string `json:"version,omitempty"` // Empty when it cannot be told.
}

type Machine interface {
	Excel() Excel
	WebView() bool
	Environment(name string) string
	Program(name string) bool // Whether PATH has it.
}

type Service interface {
	Identity(context.Context, setup.RuntimeConfig) (setup.RelayIdentity, error)
	Panel(context.Context, setup.RuntimeConfig) (setup.DiagnosticPanelState, error)
	Workbooks(context.Context, setup.RuntimeConfig) ([]relay.ControlWorkbook, error)
	Approve(context.Context, setup.RuntimeConfig, setup.PanelRequest) error
	IssueInvitation(context.Context, setup.RuntimeConfig) (setup.EnrollmentSecret, error)
	Stop(context.Context, setup.RuntimeConfig) error
}

var (
	ErrChanged  = errors.New("the file changed meanwhile")
	ErrDeclined = errors.New("the user declined")
)

type Engine struct {
	Platform  setup.Platform
	Backend   setup.StateBackend
	Files     Files
	Trust     Trust
	Autostart Autostart
	Manifests Manifests
	Machine   Machine
	Service   Service
	Endpoint  func(context.Context) (setup.EndpointCandidate, error)
	PortBusy  func(listen string) bool
	// Probe starts the installed command the way an assistant does.
	Probe func(ctx context.Context, runtime setup.RuntimeConfig) error
	// SetAside renames the private folder; Erase deletes it, if it is there, and
	// every folder which was renamed before.
	SetAside func() error
	Erase    func() error
	Now      func() time.Time
	Progress func(step string)
	// Wait is how long a started service may take before it answers.
	Wait time.Duration
}

// Problem carries a stable code for the setup window, which has the wording.
type Problem struct {
	Code   string
	Client setup.Client
	Err    error
}

func (problem *Problem) Error() string {
	text := problem.Code
	if problem.Client != "" {
		text += " (" + string(problem.Client) + ")"
	}
	if problem.Err != nil {
		text += ": " + problem.Err.Error()
	}
	return text
}

func (problem *Problem) Unwrap() error { return problem.Err }

func failed(code string, err error) error { return clientFailed(code, "", err) }

func clientFailed(code string, client setup.Client, err error) error {
	if errors.Is(err, setup.ErrStateLocked) {
		code = "BUSY" // Nothing is wrong with the data; another program has it.
	}
	return &Problem{Code: code, Client: client, Err: err}
}

type ApplyRequest struct {
	Clients []setup.Client `json:"clients"`
	// ConfigPaths picks one of the offered settings files of an assistant.
	ConfigPaths map[setup.Client]string `json:"config_paths,omitempty"`
	// TrustCertificate is the user's explicit consent.
	TrustCertificate bool `json:"trust_certificate"`
}

func (engine Engine) records() setup.WindowsRecords {
	return setup.WindowsRecords{Platform: engine.Platform, Backend: engine.Backend}
}

func (engine Engine) step(name string) {
	if engine.Progress != nil {
		engine.Progress(name)
	}
}

// Apply brings the installation to the wanted state, whatever state it is in:
// a first installation, a repair and the end of an interrupted one are the same
// steps, and a step which is already done changes nothing.
func (engine Engine) Apply(ctx context.Context, request ApplyRequest) error {
	engine.step("check")
	if err := engine.prerequisites(); err != nil {
		return err
	}
	// Unclear settings are found before anything is changed.
	chosen, err := engine.chooseClients(request)
	if err != nil {
		return err
	}
	engine.step("private")
	runtime, target, certificate, err := engine.installation(ctx)
	if err != nil {
		return err
	}
	engine.step("certificate")
	if err := engine.trust(target.Fingerprint, certificate, request.TrustCertificate); err != nil {
		return err
	}
	engine.step("service")
	if err := engine.start(ctx, runtime); err != nil {
		return err
	}
	engine.step("panel")
	if err := engine.panel(ctx, runtime); err != nil {
		return err
	}
	engine.step("clients")
	var problems []error
	for _, client := range chosen {
		if err := engine.addClient(client, runtime); err != nil {
			problems = append(problems, err)
		}
	}
	engine.step("verify")
	if engine.Probe != nil {
		if err := engine.Probe(ctx, runtime); err != nil {
			problems = append(problems, failed("COMMAND_CHECK", err))
		}
	}
	return errors.Join(problems...)
}

// MinimumExcel is the first build with the shared runtime the panel needs.
const MinimumExcel = "16.0.12527"

func (engine Engine) prerequisites() error {
	excel := engine.Machine.Excel()
	if !excel.Found {
		return failed("EXCEL_MISSING", nil)
	}
	if excel.Version != "" && olderVersion(excel.Version, MinimumExcel) {
		return failed("EXCEL_OLD", nil)
	}
	application := setup.WindowsApplicationDirectory(engine.Platform)
	for _, name := range []string{setup.WindowsProgram, setup.WindowsServiceProgram} {
		if kind, err := engine.Files.Kind(path.Join(application, name)); err != nil || kind != File {
			return failed("PROGRAM_MISSING", err)
		}
	}
	return nil
}

func olderVersion(value, minimum string) bool {
	number := func(text string) []int {
		var parts []int
		for _, part := range strings.Split(text, ".") {
			value := 0
			for _, digit := range part {
				if digit < '0' || digit > '9' || value > 1<<24 {
					return nil
				}
				value = value*10 + int(digit-'0')
			}
			parts = append(parts, value)
		}
		return parts
	}
	have := number(value)
	return have != nil && slices.Compare(have, number(minimum)) < 0
}

func (engine Engine) installation(ctx context.Context) (setup.RuntimeConfig, setup.TrustTarget, []byte, error) {
	none := func(code string, err error) (setup.RuntimeConfig, setup.TrustTarget, []byte, error) {
		return setup.RuntimeConfig{}, setup.TrustTarget{}, nil, failed(code, err)
	}
	record, err := engine.records().Load()
	switch {
	case err == nil:
	case errors.Is(err, setup.ErrStateMissing) || engine.neverFinished():
		kind, kindErr := engine.Files.Kind(path.Join(engine.Platform.ConfigDir, "excel-live-mcp"))
		if kindErr != nil {
			return none("STATE_REVIEW", kindErr)
		}
		if kind != Missing {
			// The folder has no record, so nothing outside it was ever changed.
			if err := engine.SetAside(); err != nil {
				return none("STATE_REVIEW", err)
			}
		}
		endpoint, err := engine.Endpoint(ctx)
		if err != nil {
			return none("PORT_UNAVAILABLE", err)
		}
		if _, err := setup.NewWindowsInstallation(ctx, engine.Platform, engine.Backend, endpoint, engine.Now(), nil); err != nil {
			return none("STATE_CREATE", err)
		}
	default:
		return none("STATE_REVIEW", err)
	}
	runtime, target, certificate, err := setup.LoadInstallation(engine.Platform, engine.Backend, engine.Now())
	if err != nil && setup.RecoverPrivateState(engine.Platform, engine.Backend, engine.Now()) == nil {
		runtime, target, certificate, err = setup.LoadInstallation(engine.Platform, engine.Backend, engine.Now())
	}
	if err != nil {
		if errors.Is(err, setup.ErrCertificateExpired) {
			return none("CERTIFICATE_EXPIRED", err)
		}
		return none("STATE_REVIEW", err)
	}
	if record.Runtime.InstallationID != "" && record.Runtime.InstallationID != runtime.InstallationID {
		return none("STATE_REVIEW", nil)
	}
	return runtime, target, certificate, nil
}

// neverFinished: creation was cut off before even the lock or the record was
// written. A record that exists but cannot be read is something else.
func (engine Engine) neverFinished() bool {
	directory := path.Join(engine.Platform.ConfigDir, "excel-live-mcp")
	kind, err := engine.Files.Kind(directory)
	if err != nil || kind != Directory {
		return false
	}
	names, err := engine.Files.Names(directory)
	return err == nil && !slices.Contains(names, setup.WindowsRecordFile)
}

func (engine Engine) trust(fingerprint string, certificate []byte, consent bool) error {
	installed, err := engine.Trust.Installed(fingerprint)
	if err != nil {
		return failed("CERTIFICATE_STORE", err)
	}
	record, err := engine.records().Load()
	if err != nil {
		return failed("STATE_REVIEW", err)
	}
	known := record.Certificate != nil && record.Certificate.Fingerprint == fingerprint
	if installed && known {
		return nil
	}
	if !installed && !consent {
		return failed("CERTIFICATE_CONSENT", nil)
	}
	if err := engine.records().Update(func(record *setup.WindowsRecord) error {
		record.Certificate = &setup.WindowsCertificate{Fingerprint: fingerprint, Added: !installed}
		return nil
	}); err != nil {
		return failed("STATE_REVIEW", err)
	}
	if installed {
		return nil
	}
	if err := engine.Trust.Add(certificate); errors.Is(err, ErrDeclined) {
		return failed("CERTIFICATE_DECLINED", err)
	} else if err != nil {
		return failed("CERTIFICATE_STORE", err)
	}
	if installed, err := engine.Trust.Installed(fingerprint); err != nil || !installed {
		return failed("CERTIFICATE_STORE", err)
	}
	return nil
}

func serviceProgram(runtime setup.RuntimeConfig) Program {
	return Program{Executable: setup.NativePath(path.Join(runtime.AppBundle, setup.WindowsServiceProgram)),
		Arguments: []string{"serve", "--config", setup.NativePath(path.Join(runtime.StateDir, "runtime.json"))}}
}

// ServiceName is unique, because scheduled tasks of all users share one list.
func ServiceName(runtime setup.RuntimeConfig) string {
	return "Excel MCP " + strings.TrimPrefix(runtime.InstallationID, "install-v1.")
}

func (engine Engine) start(ctx context.Context, runtime setup.RuntimeConfig) error {
	name, program := ServiceName(runtime), serviceProgram(runtime)
	record, err := engine.records().Load()
	if err != nil {
		return failed("STATE_REVIEW", err)
	}
	registered := false
	if record.Autostart != "" {
		registered, err = engine.Autostart.Registered(ctx, record.Autostart, name, program)
		if err != nil {
			return failed("SERVICE_AUTOSTART", err)
		}
	}
	method := record.Autostart
	if !registered {
		// Policies of some companies forbid scheduled tasks.
		var problems []error
		for _, method = range []string{setup.WindowsAutostartTask, setup.WindowsAutostartRunKey} {
			if err := engine.records().Update(func(record *setup.WindowsRecord) error { record.Autostart = method; return nil }); err != nil {
				return failed("STATE_REVIEW", err)
			}
			err := engine.Autostart.Register(ctx, method, name, program)
			if err == nil {
				registered = true
				break
			}
			problems = append(problems, err)
		}
		if !registered {
			return failed("SERVICE_AUTOSTART", errors.Join(problems...))
		}
	}
	if record.Stopped {
		if err := engine.records().Update(func(record *setup.WindowsRecord) error { record.Stopped = false; return nil }); err != nil {
			return failed("STATE_REVIEW", err)
		}
	}
	if engine.healthy(ctx, runtime) {
		return nil
	}
	// Nobody answers for this installation, so whoever holds the port is a
	// stranger or a service that hangs.
	_ = engine.Autostart.End(ctx, method, name)
	if engine.PortBusy != nil && !engine.eventually(ctx, 5*time.Second, func() bool { return !engine.PortBusy(runtime.Listen) }) {
		return failed("SERVICE_PORT_BUSY", nil)
	}
	if err := engine.Autostart.Start(ctx, method, name, program); err != nil {
		return failed("SERVICE_START", err)
	}
	if !engine.eventually(ctx, engine.Wait, func() bool { return engine.healthy(ctx, runtime) }) {
		return failed("SERVICE_NOT_READY", ctx.Err())
	}
	return nil
}

// healthy reads the current generation: a certificate renewal advances it.
func (engine Engine) healthy(ctx context.Context, runtime setup.RuntimeConfig) bool {
	_, ok := engine.current(ctx, runtime)
	return ok
}

func (engine Engine) current(ctx context.Context, runtime setup.RuntimeConfig) (setup.RuntimeConfig, bool) {
	if loaded, _, _, err := setup.LoadInstallation(engine.Platform, engine.Backend, engine.Now()); err == nil {
		runtime = loaded
	}
	_, err := engine.Service.Identity(ctx, runtime)
	return runtime, err == nil
}

func (engine Engine) eventually(ctx context.Context, limit time.Duration, ready func() bool) bool {
	deadline := time.Now().Add(limit)
	for !ready() {
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(min(limit/10+time.Millisecond, 200*time.Millisecond)):
		}
	}
	return true
}

func (engine Engine) panel(ctx context.Context, runtime setup.RuntimeConfig) error {
	target, err := setup.ManagedManifest(runtime, engine.Platform)
	if err != nil {
		return failed("STATE_REVIEW", err)
	}
	record, err := engine.records().Load()
	if err != nil {
		return failed("STATE_REVIEW", err)
	}
	before, err := engine.Files.Read(target.Path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return failed("PANEL_FILE", err)
	}
	revision, own := setup.OwnManifest(target, before)
	if own && record.Manifest != nil && record.Manifest.Revision == revision {
		if registered, found, err := engine.Manifests.Lookup(target.AddinID); err == nil && found && registered == setup.NativePath(target.Path) {
			return nil
		}
	} else {
		runtime, _ := engine.current(ctx, runtime)
		invitation, err := engine.Service.IssueInvitation(ctx, runtime)
		if err != nil {
			return failed("PANEL_INVITATION", err)
		}
		if record.Manifest != nil {
			revision = max(revision, record.Manifest.Revision)
		}
		revision++
		raw, err := setup.WindowsManifestXML(target, revision, invitation)
		if err != nil {
			return failed("PANEL_FILE", err)
		}
		if err := engine.records().Update(func(record *setup.WindowsRecord) error {
			record.Manifest = &setup.WindowsManifest{AddinID: target.AddinID, Path: target.Path, Revision: revision}
			return nil
		}); err != nil {
			return failed("STATE_REVIEW", err)
		}
		if err := engine.write(target.Path, before, raw); err != nil {
			return failed("PANEL_FILE", err)
		}
	}
	if err := engine.Manifests.Register(target.AddinID, setup.NativePath(target.Path)); err != nil {
		return failed("PANEL_REGISTER", err)
	}
	return nil
}

func (engine Engine) write(name string, before, after []byte) error {
	if err := engine.makeDirectory(path.Dir(name)); err != nil {
		return err
	}
	return engine.Files.Replace(name, before, after)
}

func (engine Engine) makeDirectory(name string) error {
	kind, err := engine.Files.Kind(name)
	switch {
	case err != nil:
		return err
	case kind == Directory:
		return nil
	case kind != Missing || path.Dir(name) == name:
		return ErrChanged
	}
	if err := engine.makeDirectory(path.Dir(name)); err != nil {
		return err
	}
	return engine.Files.MakeDirectory(name)
}

// Connect lets in the one waiting panel whose code the user compared.
func (engine Engine) Connect(ctx context.Context, request setup.PanelRequest) error {
	runtime, _, _, err := setup.LoadInstallation(engine.Platform, engine.Backend, engine.Now())
	if err != nil {
		return failed("STATE_REVIEW", err)
	}
	if err := engine.Service.Approve(ctx, runtime, request); errors.Is(err, setup.ErrPanelChanged) {
		return failed("PANEL_CHANGED", err)
	} else if err != nil {
		return failed("PANEL_CONNECT", err)
	}
	return nil
}

// Wake starts the installed service for an assistant that found it stopped.
func (engine Engine) Wake(ctx context.Context) (listen string, started bool, err error) {
	record, err := engine.records().Load()
	if err != nil {
		return "", false, err
	}
	if record.Stopped || record.Autostart == "" {
		return record.Runtime.Listen, false, nil
	}
	err = engine.Autostart.Start(ctx, record.Autostart, ServiceName(record.Runtime), serviceProgram(record.Runtime))
	return record.Runtime.Listen, err == nil, err
}

// Stop ends the service and keeps it stopped until the next Apply, so that the
// installer can replace the program.
func (engine Engine) Stop(ctx context.Context) error {
	record, err := engine.records().Load()
	if errors.Is(err, setup.ErrStateMissing) || err != nil && engine.neverFinished() {
		return nil
	}
	if err != nil {
		return failed("STATE_REVIEW", err)
	}
	return engine.stop(ctx, record)
}

func (engine Engine) stop(ctx context.Context, record setup.WindowsRecord) error {
	if !record.Stopped {
		if err := engine.records().Update(func(record *setup.WindowsRecord) error { record.Stopped = true; return nil }); err != nil {
			return failed("STATE_REVIEW", err)
		}
	}
	free := func() bool { return engine.PortBusy == nil || !engine.PortBusy(record.Runtime.Listen) }
	if runtime, ok := engine.current(ctx, record.Runtime); ok {
		if err := engine.Service.Stop(ctx, runtime); err == nil && engine.eventually(ctx, 10*time.Second, func() bool { return !engine.healthy(ctx, runtime) && free() }) {
			return nil
		}
	}
	if record.Autostart != "" {
		if err := engine.Autostart.End(ctx, record.Autostart, ServiceName(record.Runtime)); err != nil {
			return failed("SERVICE_STOP", err)
		}
	}
	if !engine.eventually(ctx, 5*time.Second, func() bool { return !engine.healthy(ctx, record.Runtime) }) {
		return failed("SERVICE_STOP", nil)
	}
	return nil
}

// Uninstall undoes exactly what the record lists. It can be repeated after any
// failure; the record goes last, together with the private folder. An entry that
// the user has changed or that cannot be reached stops it before that, unless
// the user has agreed to keep such entries.
func (engine Engine) Uninstall(ctx context.Context, keepEntries bool) error {
	record, err := engine.records().Load()
	if errors.Is(err, setup.ErrStateMissing) || err != nil && engine.neverFinished() {
		// Also deletes what an interrupted erase has left.
		if err := engine.Erase(); err != nil {
			return failed("STATE_ERASE", err)
		}
		return nil
	}
	if err != nil {
		return failed("STATE_REVIEW", err)
	}
	engine.step("clients")
	var left []error
	for _, client := range record.Clients {
		if err := engine.removeClient(client, record.Runtime); err != nil {
			left = append(left, err)
		}
	}
	engine.step("panel")
	if record.Manifest != nil {
		if registered, found, err := engine.Manifests.Lookup(record.Manifest.AddinID); err != nil {
			return failed("PANEL_REGISTER", err)
		} else if found && registered == setup.NativePath(record.Manifest.Path) {
			if err := engine.Manifests.Unregister(record.Manifest.AddinID); err != nil {
				return failed("PANEL_REGISTER", err)
			}
		}
	}
	engine.step("service")
	if err := engine.stop(ctx, record); err != nil {
		return err
	}
	if record.Autostart != "" {
		// A crash between the two attempts to register can leave either one.
		for _, method := range []string{setup.WindowsAutostartTask, setup.WindowsAutostartRunKey} {
			if err := engine.Autostart.Unregister(ctx, method, ServiceName(record.Runtime)); err != nil {
				return failed("SERVICE_AUTOSTART", err)
			}
		}
	}
	engine.step("certificate")
	if record.Certificate != nil && record.Certificate.Added {
		installed, err := engine.Trust.Installed(record.Certificate.Fingerprint)
		if err == nil && installed {
			err = engine.Trust.Remove(record.Certificate.Fingerprint)
		}
		if errors.Is(err, ErrDeclined) {
			return failed("CERTIFICATE_DECLINED", err)
		}
		if err != nil {
			return failed("CERTIFICATE_STORE", err)
		}
	}
	if len(left) != 0 && !keepEntries {
		return errors.Join(left...) // The record is still needed for these.
	}
	engine.step("private")
	if err := engine.Erase(); err != nil {
		return failed("STATE_ERASE", err)
	}
	return nil
}
