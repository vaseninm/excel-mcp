package setup

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	ModelVersion     = 1
	MaxDocumentBytes = 64 * 1024
	maxResources     = 32
	maxChecks        = 32
)

var (
	ErrInvalidModel        = errors.New("invalid setup document")
	ErrUnsupportedVersion  = errors.New("unsupported setup document version")
	ErrUnsupportedPlatform = errors.New("setup is not supported on this system")
	ErrExpiredPlan         = errors.New("setup plan expired")
	ErrRandom              = errors.New("setup identity generation failed")
)

type Client string

const (
	ClientCodex         Client = "codex"
	ClientClaudeDesktop Client = "claude-desktop"
	ClientClaudeCode    Client = "claude-code"
	ClientGeminiCLI     Client = "gemini-cli"
	ClientAntigravity   Client = "antigravity"
	MaxSetupClients            = 5
)

func (client Client) valid() bool {
	return client == ClientCodex || client == ClientClaudeDesktop || client == ClientClaudeCode || client == ClientGeminiCLI || client == ClientAntigravity
}

// Platform is a discovery snapshot, not process-global configuration. Tests
// and the native launcher can supply explicit profile information.
type Platform struct {
	OS        string
	Arch      string
	HomeDir   string
	ConfigDir string
	UserID    int
}

func (platform Platform) Validate() error {
	if platform.OS != "darwin" && platform.OS != "windows" || (platform.Arch != "arm64" && platform.Arch != "amd64") {
		return ErrUnsupportedPlatform
	}
	valid := unixPath
	if platform.OS == "windows" {
		valid = windowsPath
	}
	if !valid(platform.HomeDir) || !valid(platform.ConfigDir) || platform.UserID <= 0 {
		return ErrInvalidModel
	}
	return nil
}

// ReadOnlyFS permits discovery/validation without giving them write authority.
// Effect adapters use a separate private-state boundary, not this interface.
type ReadOnlyFS interface {
	Lstat(string) (fs.FileInfo, error)
	Open(string) (fs.File, error)
}

type Environment struct {
	Platform Platform
	Files    ReadOnlyFS
	Clock    func() time.Time
	Random   io.Reader
}

// NewIdentity reads exactly 128 random bits. It is not an authentication token.
// Injected reader failures are redacted rather than exposing implementation
// exception text; callers must never regenerate an existing installation ID.
func NewIdentity(random io.Reader) (string, error) {
	if random == nil {
		random = rand.Reader
	}
	var bytes [16]byte
	if _, err := io.ReadFull(random, bytes[:]); err != nil {
		return "", ErrRandom
	}
	return "install-v1." + hex.EncodeToString(bytes[:]), nil
}

type TLSPaths struct {
	CA               string `json:"ca"`
	Certificate      string `json:"certificate"`
	PrivateKey       string `json:"private_key"`
	LeafGeneration   uint64 `json:"leaf_generation,omitempty"`
	AnchorGeneration uint64 `json:"anchor_generation,omitempty"`
}

// RuntimeConfig is the single endpoint/path source used by managed consumers.
// It carries no raw credential, invitation or cryptographic key material.
type RuntimeConfig struct {
	Version        int      `json:"version"`
	InstallationID string   `json:"installation_id"`
	Generation     uint64   `json:"generation"`
	AppBundle      string   `json:"app_bundle"`
	Executable     string   `json:"executable"`
	StateDir       string   `json:"state_dir"`
	Listen         string   `json:"listen"`
	Origin         string   `json:"origin"`
	TLS            TLSPaths `json:"tls"`
}

func (config RuntimeConfig) Validate() error {
	if err := version(config.Version); err != nil {
		return err
	}
	application, executable, valid := "Excel MCP.app", "Contents/MacOS/excel-live-mcp", unixPath
	if windowsPath(config.AppBundle) {
		application, executable, valid = "Excel MCP", WindowsProgram, windowsPath
	}
	if !identity(config.InstallationID) || config.Generation == 0 ||
		!valid(config.AppBundle) || path.Base(config.AppBundle) != application ||
		config.Executable != path.Join(config.AppBundle, executable) ||
		!valid(config.StateDir) || path.Base(config.StateDir) != "excel-live-mcp" {
		return ErrInvalidModel
	}
	host, portText, err := net.SplitHostPort(config.Listen)
	port, portErr := strconv.Atoi(portText)
	if err != nil || portErr != nil || host != "127.0.0.1" || port < 1024 || port > 65535 ||
		strconv.Itoa(port) != portText || config.Origin != "https://"+config.Listen {
		return ErrInvalidModel
	}
	anchorDirectory := path.Join(config.StateDir, "tls")
	if config.TLS.AnchorGeneration != 0 {
		if config.TLS.AnchorGeneration < 2 || config.TLS.AnchorGeneration > config.Generation {
			return ErrInvalidModel
		}
		anchorDirectory = path.Join(config.StateDir, tlsAnchorDirectoryName(config.TLS.AnchorGeneration))
	}
	leafDirectory := anchorDirectory
	if config.TLS.LeafGeneration != 0 {
		if config.TLS.LeafGeneration < 2 || config.TLS.LeafGeneration > config.Generation || config.TLS.LeafGeneration <= config.TLS.AnchorGeneration {
			return ErrInvalidModel
		}
		leafDirectory = path.Join(config.StateDir, tlsLeafDirectoryName(config.TLS.LeafGeneration))
	}
	if config.TLS.CA != path.Join(anchorDirectory, "ca.pem") ||
		config.TLS.Certificate != path.Join(leafDirectory, "server-chain.pem") ||
		config.TLS.PrivateKey != path.Join(leafDirectory, "server-key.pem") {
		return ErrInvalidModel
	}
	return nil
}

// ValidatePlatform binds syntax-checked paths to the locally discovered user.
// Filesystem ownership/symlink checks remain required before loading/applying.
func (config RuntimeConfig) ValidatePlatform(platform Platform) error {
	if err := platform.Validate(); err != nil {
		return err
	}
	if err := config.Validate(); err != nil {
		return err
	}
	if platform.OS == "windows" {
		if config.StateDir != path.Join(platform.ConfigDir, "excel-live-mcp") || config.AppBundle != WindowsApplicationDirectory(platform) {
			return ErrInvalidModel
		}
		return nil
	}
	if config.StateDir != path.Join(platform.ConfigDir, "excel-live-mcp") ||
		(config.AppBundle != "/Applications/Excel MCP.app" &&
			config.AppBundle != path.Join(platform.HomeDir, "Applications/Excel MCP.app")) {
		return ErrInvalidModel
	}
	return nil
}

type ResourceKind string

const (
	ResourceManifest ResourceKind = "excel-manifest"
	ResourceClient   ResourceKind = "client-config"
	ResourceService  ResourceKind = "launch-agent"
	ResourceTrust    ResourceKind = "ssl-trust"
)

// ResourceStamp records the content AND identity observed before/after an
// effect. It is not proof of ownership unless bound to trusted private state.
type ResourceStamp struct {
	Path     string `json:"path"`
	Identity string `json:"identity"`
	SHA256   string `json:"sha256"`
}

func (stamp ResourceStamp) Validate() error {
	if !installedPath(stamp.Path) || !safeLabel(stamp.Identity) || !digest(stamp.SHA256) {
		return ErrInvalidModel
	}
	return nil
}

type OwnedResource struct {
	Kind   ResourceKind  `json:"kind"`
	Client Client        `json:"client,omitempty"`
	Stamp  ResourceStamp `json:"stamp"`
}

func (resource OwnedResource) Validate() error {
	if !resourceKind(resource.Kind) || (resource.Kind == ResourceClient && !resource.Client.valid()) ||
		(resource.Kind != ResourceClient && resource.Client != "") {
		return ErrInvalidModel
	}
	return resource.Stamp.Validate()
}

type State string

const (
	StateNotTested         State = "not-tested"
	StateConflict          State = "conflict"
	StateNotConfigured     State = "not-configured"
	StateConfigured        State = "configured"
	StateWaitingRestart    State = "waiting-for-restart"
	StateWaitingWorkbook   State = "waiting-for-workbook"
	StateWaitingConnection State = "waiting-for-connection"
	StateVerified          State = "verified"
	StateRepairRequired    State = "repair-required"
	StateFailed            State = "failed"
)

type Installation struct {
	Version        int             `json:"version"`
	InstallationID string          `json:"installation_id"`
	Generation     uint64          `json:"generation"`
	RuntimeSHA256  string          `json:"runtime_sha256"`
	State          State           `json:"state"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	Resources      []OwnedResource `json:"resources"`
}

func (installation Installation) Validate() error {
	if err := version(installation.Version); err != nil {
		return err
	}
	if !identity(installation.InstallationID) || installation.Generation == 0 ||
		!digest(installation.RuntimeSHA256) || !state(installation.State) ||
		!timestamp(installation.CreatedAt) || !timestamp(installation.UpdatedAt) ||
		installation.UpdatedAt.Before(installation.CreatedAt) || len(installation.Resources) > maxResources {
		return ErrInvalidModel
	}
	seenPaths := make(map[string]bool)
	seenKinds := make(map[string]bool)
	for _, resource := range installation.Resources {
		if err := resource.Validate(); err != nil {
			return err
		}
		key := string(resource.Kind) + ":" + string(resource.Client)
		if seenPaths[resource.Stamp.Path] || seenKinds[key] {
			return ErrInvalidModel
		}
		seenPaths[resource.Stamp.Path], seenKinds[key] = true, true
	}
	return nil
}

type EffectKind string

const (
	EffectPrivateState EffectKind = "publish-private-state"
	EffectTLS          EffectKind = "prepare-tls"
	EffectTrust        EffectKind = "trust-ssl"
	EffectService      EffectKind = "start-service"
	EffectManifest     EffectKind = "install-manifest"
	EffectClient       EffectKind = "configure-client"
)

type PlannedEffect struct {
	Kind   EffectKind     `json:"kind"`
	Client Client         `json:"client,omitempty"`
	Before *ResourceStamp `json:"before,omitempty"`
}

// Plan is preview data, NEVER an executable action list. A syntactically valid
// externally supplied plan must still be locally replanned, conflict-checked
// and explicitly approved by the effect workflow.
type Plan struct {
	Version           int             `json:"version"`
	PlanID            string          `json:"plan_id"`
	BasedOnGeneration uint64          `json:"based_on_generation"`
	CreatedAt         time.Time       `json:"created_at"`
	ExpiresAt         time.Time       `json:"expires_at"`
	Runtime           RuntimeConfig   `json:"runtime"`
	Clients           []Client        `json:"clients"`
	Effects           []PlannedEffect `json:"effects"`
}

func (plan Plan) Validate(now time.Time) error {
	if err := version(plan.Version); err != nil {
		return err
	}
	if err := plan.Runtime.Validate(); err != nil {
		return err
	}
	if !identity(plan.PlanID) || plan.BasedOnGeneration == ^uint64(0) ||
		plan.Runtime.Generation != plan.BasedOnGeneration+1 ||
		!timestamp(plan.CreatedAt) || !timestamp(plan.ExpiresAt) ||
		!plan.ExpiresAt.After(plan.CreatedAt) || plan.ExpiresAt.Sub(plan.CreatedAt) > 15*time.Minute ||
		len(plan.Clients) > MaxSetupClients || len(plan.Effects) == 0 || len(plan.Effects) > 5+MaxSetupClients {
		return ErrInvalidModel
	}
	if !timestamp(now) || now.Before(plan.CreatedAt) || !now.Before(plan.ExpiresAt) {
		return ErrExpiredPlan
	}
	clients := make(map[Client]bool)
	for _, client := range plan.Clients {
		if !client.valid() || clients[client] {
			return ErrInvalidModel
		}
		clients[client] = true
	}
	seen := make(map[string]bool)
	for _, effect := range plan.Effects {
		if !effectKind(effect.Kind) || (effect.Kind == EffectClient && !clients[effect.Client]) ||
			(effect.Kind != EffectClient && effect.Client != "") {
			return ErrInvalidModel
		}
		key := string(effect.Kind) + ":" + string(effect.Client)
		if seen[key] {
			return ErrInvalidModel
		}
		seen[key] = true
		if effect.Before != nil {
			if err := effect.Before.Validate(); err != nil {
				return err
			}
		}
	}
	return nil
}

// Evidence is provenance, not a user-supplied explanation or raw exception.
// Client configuration, wizard stdio probe and actual connection are distinct.
type Evidence string

const (
	EvidenceNone          Evidence = "none"
	EvidenceConfiguration Evidence = "configuration"
	EvidenceSystemTrust   Evidence = "system-ssl-trust"
	EvidenceRelay         Evidence = "authenticated-relay"
	EvidenceExcel         Evidence = "authenticated-workbook"
	EvidenceStdioProbe    Evidence = "wizard-stdio-probe"
	EvidenceClient        Evidence = "labeled-client-connection"
)

type Check struct {
	Component  string     `json:"component"`
	Client     Client     `json:"client,omitempty"`
	State      State      `json:"state"`
	Evidence   Evidence   `json:"evidence"`
	ObservedAt *time.Time `json:"observed_at,omitempty"`
	NextAction string     `json:"next_action"`
	Code       string     `json:"code,omitempty"` // Fixed diagnostic classification, never a raw exception.
}

func (check Check) Validate() error {
	allowed := map[string]Evidence{
		"private-state": EvidenceConfiguration, "tls": EvidenceConfiguration,
		"trust": EvidenceSystemTrust, "relay": EvidenceRelay,
		"addin-assets": EvidenceRelay,
		"manifest":     EvidenceConfiguration, "workbook": EvidenceExcel,
		"client-config": EvidenceConfiguration, "client-command": EvidenceStdioProbe,
		"client-connection": EvidenceClient,
	}
	expected, found := allowed[check.Component]
	if check.Code == "ASSETS_OUTDATED" && (check.Component != "addin-assets" || check.State != StateWaitingRestart || check.Evidence != EvidenceNone || check.NextAction != "repair") {
		return ErrInvalidModel
	}
	if next, panel := map[string]string{"PANEL_REFUSED": "repeat-connection", "PANEL_RESTART": "save-and-restart-excel"}[check.Code]; panel &&
		(check.Component != "workbook" || check.State != StateWaitingWorkbook || check.Evidence != EvidenceNone || check.NextAction != next) {
		return ErrInvalidModel
	}
	clientCheck := strings.HasPrefix(check.Component, "client-")
	if !found || !state(check.State) || (clientCheck && !check.Client.valid()) ||
		(!clientCheck && check.Client != "") ||
		(check.Evidence != EvidenceNone && check.Evidence != expected) ||
		(check.State == StateVerified && check.Evidence != expected) ||
		!nextAction(check.NextAction) || !diagnosticCode(check.Code) {
		return ErrInvalidModel
	}
	if check.Evidence == EvidenceNone {
		if check.ObservedAt != nil {
			return ErrInvalidModel
		}
	} else if check.ObservedAt == nil || !timestamp(*check.ObservedAt) {
		return ErrInvalidModel
	}
	if check.Code == "MANIFEST_MISSING" && (check.Component != "manifest" || check.State != StateRepairRequired || check.Evidence != EvidenceNone || check.NextAction != "repair") {
		return ErrInvalidModel
	}
	if check.Code == "MANIFEST_OUTDATED" && (check.Component != "manifest" || check.State != StateConfigured || check.NextAction != "repeat-connection") {
		return ErrInvalidModel
	}
	return nil
}

func diagnosticCode(code string) bool {
	switch code {
	case "CLIENT_STATUS_INVALID", "CLIENT_STATUS_UNAVAILABLE", "RUNTIME_INVALID", "EFFECTS_PENDING", "CONFIG_INVALID", "CONFIG_UNAVAILABLE", "CLIENT_DISABLED", "TRANSPORT_CONFLICT", "RUNTIME_UNAVAILABLE", "COMMAND_CONFLICT", "ARGS_CONFLICT", "BINARY_UNAVAILABLE", "RUNTIME_MISSING", "STATE_BUSY", "STATE_ACCESS", "STATE_INVALID", "STATE_CHANGED", "STATE_UNAVAILABLE", "APPLICATION_LOCATION":
		return true
	case "", "CHECK_UNAVAILABLE", "CHECK_FAILED", "IDENTITY_CONFLICT", "CERTIFICATE_IMPORTED_ONLY", "NO_WORKBOOK", "NO_CLIENT_OBSERVATION", "MANIFEST_MISSING", "MANIFEST_OUTDATED", "ASSETS_OUTDATED", "PANEL_REFUSED", "PANEL_RESTART":
		return true
	default:
		return false
	}
}

type Report struct {
	Version        int       `json:"version"`
	InstallationID string    `json:"installation_id,omitempty"`
	Generation     uint64    `json:"generation"`
	GeneratedAt    time.Time `json:"generated_at"`
	Checks         []Check   `json:"checks"`
	// Workbooks is display data for the owner's window. It is no evidence: the
	// workbook check alone says whether Excel is connected.
	Workbooks []ReportWorkbook `json:"workbooks,omitempty"`
	// PanelRequest is an open panel waiting for the owner to confirm its code.
	// It is no evidence of a connection.
	PanelRequest *PanelRequest `json:"panel_request,omitempty"`
}

// PanelRequest names one waiting panel key by its digest, never the key, and
// carries the short code which that panel shows in Excel.
type PanelRequest struct {
	Identity string `json:"identity"`
	Code     string `json:"code"`
}

func (request PanelRequest) Validate() error {
	if !digest(request.Identity) || len(request.Code) != 4 || strings.Trim(request.Code, "0123456789") != "" {
		return ErrInvalidModel
	}
	return nil
}

// ReportWorkbook names one open book. It never carries a session or a path.
type ReportWorkbook struct {
	Name      string `json:"name"`
	Sheet     string `json:"sheet"`
	Connected bool   `json:"connected"`
}

const (
	maxReportWorkbooks    = 64
	maxReportWorkbookName = 120
)

func (book ReportWorkbook) Validate() error {
	for _, value := range []string{book.Name, book.Sheet} {
		if value == "" || displayText(value) != value {
			return ErrInvalidModel
		}
	}
	return nil
}

// displayText makes a workbook-controlled string safe to show on one line:
// no control or direction-changing characters, and a bounded length.
func displayText(value string) string {
	value = strings.Join(strings.Fields(strings.Map(func(character rune) rune {
		if unicode.IsControl(character) || unicode.Is(unicode.Zl, character) || unicode.Is(unicode.Zp, character) {
			return ' '
		}
		if character == utf8.RuneError || unicode.Is(unicode.Bidi_Control, character) {
			return -1
		}
		return character
	}, value)), " ")
	if runes := []rune(value); len(runes) > maxReportWorkbookName {
		value = strings.TrimSpace(string(runes[:maxReportWorkbookName-1])) + "…"
	}
	return value
}

func (report Report) Validate() error {
	if err := version(report.Version); err != nil {
		return err
	}
	if (report.InstallationID == "" && report.Generation != 0) ||
		(report.InstallationID != "" && (!identity(report.InstallationID) || report.Generation == 0)) ||
		!timestamp(report.GeneratedAt) || len(report.Checks) == 0 || len(report.Checks) > maxChecks || len(report.Workbooks) > maxReportWorkbooks {
		return ErrInvalidModel
	}
	for _, book := range report.Workbooks {
		if err := book.Validate(); err != nil {
			return err
		}
	}
	if report.PanelRequest != nil && report.PanelRequest.Validate() != nil {
		return ErrInvalidModel
	}
	seen := make(map[string]bool)
	for _, check := range report.Checks {
		if err := check.Validate(); err != nil {
			return err
		}
		key := check.Component + ":" + string(check.Client)
		if seen[key] || (check.ObservedAt != nil && check.ObservedAt.After(report.GeneratedAt)) {
			return ErrInvalidModel
		}
		seen[key] = true
	}
	return nil
}

func version(value int) error {
	if value != ModelVersion {
		return ErrUnsupportedVersion
	}
	return nil
}
func identity(value string) bool {
	return strings.HasPrefix(value, "install-v1.") && lowerHex(strings.TrimPrefix(value, "install-v1."), 32)
}
func digest(value string) bool { return lowerHex(value, 64) }
func lowerHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, character := range value {
		if !(character >= '0' && character <= '9') && !(character >= 'a' && character <= 'f') {
			return false
		}
	}
	return true
}
func timestamp(value time.Time) bool {
	return !value.IsZero() && value.Year() >= 2000 && value.Year() < 10000 && value.Location() == time.UTC
}
func safeLabel(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && !strings.ContainsRune("-_.:", c) {
			return false
		}
	}
	return true
}
func resourceKind(value ResourceKind) bool {
	return value == ResourceManifest || value == ResourceClient || value == ResourceService || value == ResourceTrust
}
func effectKind(value EffectKind) bool {
	return value == EffectPrivateState || value == EffectTLS || value == EffectTrust || value == EffectService || value == EffectManifest || value == EffectClient
}
func state(value State) bool {
	return value == StateNotTested || value == StateConflict || value == StateNotConfigured || value == StateConfigured || value == StateWaitingRestart ||
		value == StateWaitingWorkbook || value == StateWaitingConnection || value == StateVerified ||
		value == StateRepairRequired || value == StateFailed
}
func nextAction(value string) bool {
	switch value {
	case "none", "approve-setup", "approve-ssl-trust", "move-application", "save-and-restart-excel",
		"open-addin", "restart-client", "repeat-connection", "repair", "review-conflict":
		return true
	default:
		return false
	}
}
