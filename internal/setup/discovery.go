package setup

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

var ErrDiscovery = errors.New("setup prerequisites or existing state require review; no resources were changed")

// Discovery has no execution, publication, trust, repair or credential capability.
// Overrides are an explicit inventory from the launcher, not ambient shell env.
type LocalReadOnlyFS struct{}

func (LocalReadOnlyFS) Lstat(name string) (fs.FileInfo, error) { return os.Lstat(name) }
func (LocalReadOnlyFS) Open(name string) (fs.File, error)      { return os.Open(name) }
func (LocalReadOnlyFS) Readlink(name string) (string, error)   { return os.Readlink(name) }

type DiscoveryClientReader interface {
	Read(ClientTarget) (ClientFileSnapshot, error)
}

type DiscoveryEnvironment struct {
	Environment
	StateBackend StateBackend
	ClientFiles  DiscoveryClientReader
	Diagnostics  DiagnosticObservers
}

type CodexProfileRequest struct {
	OverrideHome        string   `json:"override_home,omitempty"`
	ObservedOtherHomes  []string `json:"observed_other_homes,omitempty"`
	ConfirmedConfigFile string   `json:"confirmed_config_file,omitempty"`
}

type DiscoveryRequest struct {
	AppBundle            string                   `json:"app_bundle,omitempty"`
	ExcelBundle          string                   `json:"excel_bundle,omitempty"`
	CodexBundle          string                   `json:"codex_bundle,omitempty"`
	ClaudeDesktopBundle  string                   `json:"claude_desktop_bundle,omitempty"`
	Clients              []Client                 `json:"clients"`
	Codex                CodexProfileRequest      `json:"codex,omitempty"`
	ClaudeCode           ClaudeCodeProfileRequest `json:"claude_code,omitempty"`
	ClaudeCodeExecutable string                   `json:"claude_code_executable,omitempty"` // Confirmed observed location; never executed.
	GeminiCLI            GoogleProfileRequest     `json:"gemini_cli,omitempty"`
	GeminiExecutable     string                   `json:"gemini_executable,omitempty"`
	Antigravity          GoogleProfileRequest     `json:"antigravity,omitempty"`
	AntigravityBundle    string                   `json:"antigravity_bundle,omitempty"`
}

type PackageDiscovery struct {
	Path    string `json:"path,omitempty"`
	Present bool   `json:"present"`
	Issue   string `json:"issue,omitempty"`
}

type ClientDiscovery struct {
	Client          Client           `json:"client"`
	Application     PackageDiscovery `json:"application"`
	ConfigPath      string           `json:"config_path,omitempty"`
	ConfigPresent   bool             `json:"config_present"`
	NeedsDirectory  bool             `json:"needs_directory"`
	Directories     []string         `json:"create_directories,omitempty"`
	Issue           string           `json:"issue,omitempty"`
	file            ClientFileSnapshot
	profile         ClaudeCodeProfile
	googleProfile   GoogleClientProfile
	configuration   *Check
	owned           *OwnedClientEntry
	directoryAnchor clientDirectoryAnchor
}

// Only non-secret metadata is exported. Config bytes, parsed preferences and
// trusted private snapshots remain internal, never serialized into setup IPC.
type Discovery struct {
	App          PackageDiscovery  `json:"application"`
	Excel        PackageDiscovery  `json:"excel"`
	Clients      []ClientDiscovery `json:"clients"`
	PrivateIssue string            `json:"private_issue,omitempty"`
	privateCode  string
	snapshot     *Snapshot
	// Set only while this is the journal's single unfinished effect.
	unfinishedManifest *FileEffect
}

// Only an explicitly approved pairing uses this, after proving that the one
// unfinished manifest write never replaced the file. Every other pending or
// unknown effect still blocks planning.
func (discovery Discovery) readyToPair() bool {
	if discovery.PrivateIssue == "reconcile-effects" && discovery.unfinishedManifest != nil {
		discovery.PrivateIssue = ""
	}
	return discovery.ReadyToPlan()
}

func (discovery Discovery) ReadyToPlan() bool {
	if discovery.App.Issue != "" || !discovery.App.Present || discovery.Excel.Issue != "" || !discovery.Excel.Present || discovery.PrivateIssue != "" {
		return false
	}
	for _, client := range discovery.Clients {
		if client.Issue != "" || client.Application.Issue != "" || !client.Application.Present {
			return false
		}
	}
	return true
}

func singleUnfinishedManifest(journal FileEffectJournal) *FileEffect {
	var found *FileEffect
	pending := 0
	for index, effect := range journal.Effects {
		if effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict {
			pending++
			if effect.Phase == EffectIntent && effect.Kind == ResourceManifest && effect.Repair == nil && effect.Before.Exists && effect.Desired.Exists {
				found = &journal.Effects[index]
			}
		}
	}
	for _, effect := range journal.Services {
		if pendingService(effect) {
			pending++
		}
	}
	for _, effect := range journal.Trusts {
		if pendingTrust(effect) {
			pending++
		}
	}
	for _, effect := range journal.Directories {
		if pendingClientDirectory(effect) {
			pending++
		}
	}
	for _, effect := range journal.ManifestDirectories {
		if pendingManifestDirectory(effect) {
			pending++
		}
	}
	for _, effect := range journal.Quarantines {
		if pendingOwnedFileQuarantine(effect) {
			pending++
		}
	}
	if pending != 1 {
		return nil
	}
	return found
}

func DiscoverSetup(ctx context.Context, environment DiscoveryEnvironment, request DiscoveryRequest) (Discovery, error) {
	var result Discovery
	if ctx == nil || len(request.Clients) > MaxSetupClients {
		return result, ErrInvalidModel
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if err := environment.Platform.Validate(); err != nil {
		return result, err
	}
	selected := map[Client]bool{}
	for _, client := range request.Clients {
		if !client.valid() || selected[client] {
			return result, ErrInvalidModel
		}
		selected[client] = true
	}
	files := environment.Files
	if files == nil {
		files = LocalReadOnlyFS{}
	}
	platform := environment.Platform
	stable := []string{"/Applications/Excel MCP.app", path.Join(platform.HomeDir, "Applications/Excel MCP.app")}
	if request.AppBundle != "" && !slices.Contains(stable, request.AppBundle) {
		result.App = PackageDiscovery{Issue: "move-application"}
	} else {
		result.App = discoverPackage(files, stable, request.AppBundle, "Contents/MacOS/excel-live-mcp")
	}
	result.Excel = discoverPackage(files, []string{"/Applications/Microsoft Excel.app", path.Join(platform.HomeDir, "Applications/Microsoft Excel.app")}, request.ExcelBundle, "Contents/MacOS/Microsoft Excel")
	state, err := OpenPrivateState(platform, environment.StateBackend, false)
	if err == nil {
		loaded, loadErr := state.Load()
		if loadErr == nil {
			result.snapshot = &loaded
			journal, journalErr := NewPrivateFileEffectJournal(state)
			if journalErr == nil {
				stored, readErr := journal.Load()
				if readErr == nil {
					result.unfinishedManifest = singleUnfinishedManifest(stored.Journal)
					for _, effect := range stored.Journal.Effects {
						if effect.Phase == EffectIntent || effect.Phase == EffectUnknown || effect.Phase == EffectConflict {
							result.PrivateIssue = "reconcile-effects"
							break
						}
					}
					for _, effect := range stored.Journal.Services {
						if pendingService(effect) {
							result.PrivateIssue = "reconcile-effects"
						}
					}
					for _, effect := range stored.Journal.Trusts {
						if pendingTrust(effect) {
							result.PrivateIssue = "reconcile-effects"
						}
					}
					for _, effect := range stored.Journal.Directories {
						if pendingClientDirectory(effect) {
							result.PrivateIssue = "reconcile-effects"
						}
					}
					for _, effect := range stored.Journal.ManifestDirectories {
						if pendingManifestDirectory(effect) {
							result.PrivateIssue = "reconcile-effects"
						}
					}
				} else if !errors.Is(readErr, ErrStateMissing) {
					result.PrivateIssue = "private-state-conflict"
					result.privateCode = privateDiagnosticCode(readErr)
				}
			} else {
				result.PrivateIssue = "private-state-conflict"
				result.privateCode = privateDiagnosticCode(journalErr)
			}
		} else {
			result.PrivateIssue = "private-state-conflict"
			result.privateCode = privateDiagnosticCode(loadErr)
		}
		if err := state.Close(); err != nil {
			result.PrivateIssue = "private-state-conflict"
			result.privateCode = privateDiagnosticCode(err)
		}
	} else if !errors.Is(err, ErrStateMissing) {
		result.PrivateIssue = "private-state-conflict"
		result.privateCode = privateDiagnosticCode(err)
	}
	if result.PrivateIssue == "reconcile-effects" {
		result.privateCode = "EFFECTS_PENDING"
	}
	if result.snapshot != nil && result.App.Path != result.snapshot.Runtime.AppBundle {
		result.PrivateIssue = "application-location-conflict"
		result.privateCode = "APPLICATION_LOCATION"
	}
	for _, client := range request.Clients {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		found := ClientDiscovery{Client: client}
		switch client {
		case ClientCodex:
			found.Application = discoverDesktopClient(files, platform, client, request.CodexBundle)
			found.ConfigPath, err = discoverCodexProfile(platform, request.Codex)
		case ClientClaudeDesktop:
			found.Application = discoverPackage(files, []string{"/Applications/Claude.app", path.Join(platform.HomeDir, "Applications/Claude.app")}, request.ClaudeDesktopBundle, "")
			found.ConfigPath = path.Join(platform.ConfigDir, "Claude/claude_desktop_config.json")
			err = nil
		case ClientClaudeCode:
			if path.Base(request.ClaudeCodeExecutable) != "claude" {
				found.Application = PackageDiscovery{Issue: "confirm-executable"}
			} else {
				found.Application = discoverClaudeExecutable(files, request.ClaudeCodeExecutable, platform)
			}
			found.profile, err = DiscoverClaudeCodeProfile(platform, files, request.ClaudeCode)
			found.ConfigPath = found.profile.ConfigFile
			if err == nil && found.profile.ExclusiveManagedMCP {
				err = ErrClientRestricted
			}
		case ClientGeminiCLI:
			found.Application = discoverGoogleExecutable(files, request.GeminiExecutable, platform.UserID)
			found.googleProfile, err = DiscoverGoogleClientProfile(platform, files, client, request.GeminiCLI)
			found.ConfigPath = found.googleProfile.ConfigFile
		case ClientAntigravity:
			found.Application = discoverDesktopClient(files, platform, client, request.AntigravityBundle)
			found.googleProfile, err = DiscoverGoogleClientProfile(platform, files, client, request.Antigravity)
			found.ConfigPath = found.googleProfile.ConfigFile
		}
		if err != nil {
			found.Issue = "profile-review"
		} else {
			target := ClientTarget{Client: client, Path: found.ConfigPath}
			privateRoot := path.Join(platform.ConfigDir, "excel-live-mcp")
			if strings.HasPrefix(target.Path, privateRoot+"/") || result.App.Path != "" && strings.HasPrefix(target.Path, result.App.Path+"/") {
				found.Issue = "client-config-review"
				result.Clients = append(result.Clients, found)
				continue // A confirmed profile cannot turn app/private state into a client target.
			}
			found.file, found.NeedsDirectory, err = readDiscoveryClient(files, environment.ClientFiles, platform, target)
			found.ConfigPresent = found.file.Exists
			if err == nil && found.NeedsDirectory {
				found.Directories, found.directoryAnchor, err = discoverClientDirectories(files, path.Dir(target.Path), platform.UserID)
			}
			if err == nil {
				check := clientConfigurationStatus(found, result.snapshot, files)
				found.configuration = &check
				found.owned, err = discoveryOwnedClient(result.snapshot, found.file)
			}
			if err != nil {
				found.Issue = "client-config-review"
			}
		}
		result.Clients = append(result.Clients, found)
	}
	return result, nil
}

func discoverPackage(files ReadOnlyFS, candidates []string, confirmed, executable string) PackageDiscovery {
	if confirmed != "" {
		if !absolutePath(confirmed) || path.Ext(confirmed) != ".app" {
			return PackageDiscovery{Issue: "invalid-location"}
		}
		candidates = []string{confirmed}
	}
	var result PackageDiscovery
	for _, candidate := range candidates {
		info, err := discoveryPath(files, candidate)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil || !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return PackageDiscovery{Issue: "unsafe-location"}
		}
		if result.Present {
			return PackageDiscovery{Issue: "ambiguous-location"}
		}
		metadata, err := discoveryPath(files, path.Join(candidate, "Contents/Info.plist"))
		if err != nil || !metadata.Mode().IsRegular() || metadata.Size() < 0 || metadata.Size() > MaxClientConfigBytes {
			return PackageDiscovery{Issue: "invalid-package"}
		}
		if executable != "" {
			binary := discoverExecutable(files, path.Join(candidate, executable))
			if !binary.Present || binary.Issue != "" {
				return PackageDiscovery{Issue: "invalid-package"}
			}
		}
		result = PackageDiscovery{Path: candidate, Present: true}
	}
	if !result.Present {
		result.Issue = "not-installed"
	}
	return result
}

func discoverExecutable(files ReadOnlyFS, name string) PackageDiscovery {
	if name == "" {
		return PackageDiscovery{Issue: "confirm-executable"}
	}
	if !absolutePath(name) {
		return PackageDiscovery{Issue: "invalid-location"}
	}
	info, err := discoveryPath(files, name)
	if errors.Is(err, fs.ErrNotExist) {
		return PackageDiscovery{Issue: "not-installed"}
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return PackageDiscovery{Issue: "unsafe-location"}
	}
	return PackageDiscovery{Path: name, Present: true}
}

func discoverCodexProfile(platform Platform, request CodexProfileRequest) (string, error) {
	defaultHome := path.Join(platform.HomeDir, ".codex")
	homes := map[string]bool{defaultHome: true}
	if len(request.ObservedOtherHomes) > 8 {
		return "", ErrClientProfile
	}
	for _, home := range append(append([]string(nil), request.ObservedOtherHomes...), request.OverrideHome) {
		if home == "" {
			continue
		}
		if !absolutePath(home) {
			return "", ErrClientProfile
		}
		homes[home] = true
	}
	if request.ConfirmedConfigFile != "" {
		chosen := path.Dir(request.ConfirmedConfigFile)
		if !absolutePath(request.ConfirmedConfigFile) || path.Base(request.ConfirmedConfigFile) != "config.toml" || !homes[chosen] || request.OverrideHome != "" && chosen != request.OverrideHome {
			return "", ErrClientProfileAmbiguous
		}
		return request.ConfirmedConfigFile, nil
	}
	if request.OverrideHome != "" || len(homes) > 1 {
		return "", ErrClientProfileAmbiguous
	}
	return path.Join(defaultHome, "config.toml"), nil
}

func readDiscoveryClient(files ReadOnlyFS, reader DiscoveryClientReader, platform Platform, target ClientTarget) (ClientFileSnapshot, bool, error) {
	if target.Validate() != nil {
		return ClientFileSnapshot{}, false, ErrClientProfile
	}
	missing, err := discoveryClientParent(files, path.Dir(target.Path), platform.UserID)
	if err == nil && missing {
		return ClientFileSnapshot{Target: target}, true, nil
	}
	if err != nil {
		return ClientFileSnapshot{}, false, ErrClientProfile
	}
	if reader == nil {
		reader, err = NewLocalClientFiles(platform.UserID, []ClientTarget{target})
		if err != nil {
			return ClientFileSnapshot{}, false, err
		}
	}
	file, err := reader.Read(target)
	if err != nil || file.Target != target {
		return ClientFileSnapshot{}, false, ErrClientProfile
	}
	if _, err := ClientFileProof(file); err != nil {
		return ClientFileSnapshot{}, false, ErrClientProfile
	}
	return file, false, nil
}

// Directory-component symlinks are rejected too, including when the final
// config/parent is absent. Missing ancestors are diagnostic, never mkdir consent.
func discoveryPath(files ReadOnlyFS, name string) (fs.FileInfo, error) {
	if !absolutePath(name) {
		return nil, ErrClientProfile
	}
	parts := strings.Split(strings.TrimPrefix(name, "/"), "/")
	if len(parts) > 64 {
		return nil, ErrClientProfile
	}
	var info fs.FileInfo
	current := ""
	for index, part := range parts {
		current += "/" + part
		var err error
		info, err = files.Lstat(current)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 || index < len(parts)-1 && !info.IsDir() {
			return nil, ErrClientProfile
		}
	}
	return info, nil
}

func discoveryClientParent(files ReadOnlyFS, name string, uid int) (bool, error) {
	directories, _, err := discoverClientDirectories(files, name, uid)
	return len(directories) != 0, err
}

func discoverClientDirectories(files ReadOnlyFS, name string, uid int) ([]string, clientDirectoryAnchor, error) {
	if !absolutePath(name) {
		return nil, clientDirectoryAnchor{}, ErrClientProfile
	}
	parts := strings.Split(strings.TrimPrefix(name, "/"), "/")
	if len(parts) > 64 {
		return nil, clientDirectoryAnchor{}, ErrClientProfile
	}
	current := ""
	var previous fs.FileInfo
	previousPath := ""
	for index, part := range parts {
		current += "/" + part
		info, err := files.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) {
			if previous == nil || !discoveryDirectoryOwner(previous, uid, true) || previous.Mode().Perm()&0o200 == 0 {
				return nil, clientDirectoryAnchor{}, ErrClientProfile
			}
			anchor, err := discoveryClientDirectoryAnchor(previousPath, previous)
			if err != nil {
				return nil, clientDirectoryAnchor{}, err
			}
			directories := []string{current}
			for _, next := range parts[index+1:] {
				current += "/" + next
				directories = append(directories, current)
			}
			return directories, anchor, nil
		}
		if err != nil || !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 || info.Mode().Perm()&0o022 != 0 || !discoveryDirectoryOwner(info, uid, index == len(parts)-1) {
			return nil, clientDirectoryAnchor{}, ErrClientProfile
		}
		previous, previousPath = info, current
	}
	return nil, clientDirectoryAnchor{}, nil
}
