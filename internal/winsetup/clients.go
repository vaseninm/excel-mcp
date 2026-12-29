package winsetup

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"

	"excel-mcp/internal/setup"
)

// ClientStatus describes one assistant without its settings.
type ClientStatus struct {
	Client  setup.Client `json:"client"`
	Present bool         `json:"present"`
	// ConfigPath is the settings file; with several candidates the user picks.
	ConfigPath string   `json:"config_path,omitempty"`
	Choices    []string `json:"choices,omitempty"`
	Connected  bool     `json:"connected"`
	Issue      string   `json:"issue,omitempty"`
}

var allClients = []setup.Client{setup.ClientClaudeDesktop, setup.ClientClaudeCode, setup.ClientCodex, setup.ClientGeminiCLI, setup.ClientAntigravity}

func (engine Engine) exists(name string) bool {
	kind, err := engine.Files.Kind(name)
	return err == nil && kind != Missing
}

func (engine Engine) discover(client setup.Client) ClientStatus {
	home, local := engine.Platform.HomeDir, engine.Platform.ConfigDir
	result := ClientStatus{Client: client}
	var candidates []string
	// A variable that moves a profile away counts only with a usable path.
	profile := func(variable, usual string) string {
		value := engine.Machine.Environment(variable)
		if value == "" {
			return usual
		}
		moved, ok := setup.WindowsPath(value)
		if !ok {
			result.Issue = "PROFILE_REVIEW"
			return usual
		}
		return moved
	}
	switch client {
	case setup.ClientCodex:
		directory := profile("CODEX_HOME", path.Join(home, ".codex"))
		candidates = []string{path.Join(directory, "config.toml")}
		result.Present = engine.exists(directory) || engine.Machine.Program("codex")
	case setup.ClientClaudeCode:
		filename, directory := path.Join(home, ".claude.json"), profile("CLAUDE_CONFIG_DIR", "")
		if directory != "" {
			filename = path.Join(directory, ".claude.json")
		}
		candidates = []string{filename}
		result.Present = engine.exists(filename) || engine.exists(path.Join(home, ".claude")) || engine.Machine.Program("claude")
		// A company that manages the list of servers has it exclusively.
		for _, base := range []string{"C:/Program Files/ClaudeCode", "C:/ProgramData/ClaudeCode"} {
			if engine.exists(path.Join(base, "managed-mcp.json")) {
				result.Issue = "MANAGED_BY_COMPANY"
			}
		}
	case setup.ClientGeminiCLI:
		filename := path.Join(home, ".gemini/settings.json")
		candidates = []string{filename}
		result.Present = engine.exists(filename) || engine.Machine.Program("gemini")
	case setup.ClientAntigravity:
		current, legacy := path.Join(home, ".gemini/config/mcp_config.json"), path.Join(home, ".gemini/antigravity/mcp_config.json")
		candidates = []string{current}
		switch {
		case engine.exists(current) && engine.exists(legacy):
			candidates = []string{current, legacy}
		case engine.exists(legacy):
			candidates = []string{legacy}
		}
		result.Present = engine.exists(path.Dir(current)) || engine.exists(path.Dir(legacy)) || engine.exists(path.Join(local, "Programs/Antigravity"))
	case setup.ClientClaudeDesktop:
		// The Store package keeps its own copy of the roaming folder, and newer
		// versions have moved the profile; only folders in use are offered.
		folders := []string{path.Join(home, "AppData/Roaming/Claude")}
		if roaming, ok := setup.WindowsPath(engine.Machine.Environment("APPDATA")); ok {
			folders[0] = path.Join(roaming, "Claude")
		}
		for _, name := range engine.names(path.Join(local, "Packages")) {
			if strings.HasPrefix(strings.ToLower(name), "claude_") {
				folders = append(folders, path.Join(local, "Packages", name, "LocalCache/Roaming/Claude"))
			}
		}
		for _, name := range engine.names(path.Join(local, "Claude-Data")) {
			if strings.HasPrefix(strings.ToLower(name), "claude_") {
				folders = append(folders, path.Join(local, "Claude-Data", name))
			}
		}
		for _, folder := range folders {
			if engine.exists(folder) {
				candidates = append(candidates, path.Join(folder, "claude_desktop_config.json"))
			}
		}
		result.Present = len(candidates) != 0
	}
	switch len(candidates) {
	case 0:
	case 1:
		result.ConfigPath = candidates[0]
	default:
		result.Choices = candidates
	}
	return result
}

func (engine Engine) names(directory string) []string {
	names, err := engine.Files.Names(directory)
	if err != nil {
		return nil
	}
	slices.Sort(names)
	return names
}

func (engine Engine) chooseClients(request ApplyRequest) ([]setup.WindowsClient, error) {
	record, err := engine.records().Load()
	if err != nil {
		record = setup.WindowsRecord{} // Apply reports the reason itself.
	}
	var result []setup.WindowsClient
	for _, client := range request.Clients {
		if !slices.Contains(allClients, client) || slices.ContainsFunc(result, func(other setup.WindowsClient) bool { return other.Client == client }) {
			return nil, failed("INVALID_REQUEST", nil)
		}
		found := engine.discover(client)
		filename := found.ConfigPath
		wanted := request.ConfigPaths[client]
		if wanted == "" {
			// The file chosen the first time stays chosen.
			for _, known := range record.Clients {
				if known.Client == client {
					wanted = known.Path
				}
			}
			if !slices.Contains(found.Choices, wanted) && wanted != filename {
				wanted = ""
			}
		}
		if wanted != "" {
			if wanted != filename && !slices.Contains(found.Choices, wanted) {
				return nil, &Problem{Code: "INVALID_REQUEST", Client: client}
			}
			filename = wanted
		}
		switch {
		case !found.Present:
			return nil, &Problem{Code: "CLIENT_MISSING", Client: client}
		case found.Issue != "":
			return nil, &Problem{Code: found.Issue, Client: client}
		case filename == "":
			return nil, &Problem{Code: "CLIENT_CHOICE", Client: client}
		}
		result = append(result, setup.WindowsClient{Client: client, Path: filename})
	}
	return result, nil
}

func clientCode(err error) string {
	switch {
	case errors.Is(err, setup.ErrClientCollision), errors.Is(err, setup.ErrClientOwnership):
		return "CLIENT_ENTRY_FOREIGN"
	case errors.Is(err, setup.ErrClientRestricted):
		return "CLIENT_RESTRICTED"
	case errors.Is(err, setup.ErrClientConfig), errors.Is(err, setup.ErrClientEditShape):
		return "CLIENT_FILE_UNREADABLE"
	case errors.Is(err, ErrChanged):
		return "CLIENT_FILE_CHANGED"
	}
	return "CLIENT_FILE"
}

// edit tries the recorded entry and, after a crash in the middle of a change,
// the one before it. Without either it can only add a new entry, and refuses to
// touch one that is not ours or that the user has changed.
func (engine Engine) edit(before []byte, runtime setup.RuntimeConfig, client setup.WindowsClient, remove bool) (setup.ClientEdit, error) {
	for _, entry := range []string{client.EntrySHA256, client.Previous} {
		if entry == "" {
			continue
		}
		owned := &setup.OwnedClientEntry{InstallationID: runtime.InstallationID, Client: client.Client, EntrySHA256: entry}
		edit, err := setup.EditClient(client.Client, before, runtime, engine.Platform, client.Path, owned, remove)
		if !errors.Is(err, setup.ErrClientOwnership) {
			return edit, err
		}
	}
	edit, err := setup.EditClient(client.Client, before, runtime, engine.Platform, client.Path, nil, false)
	if err == nil && remove {
		return setup.ClientEdit{After: before}, nil // Someone has removed it already.
	}
	return edit, err
}

func (engine Engine) read(name string) ([]byte, error) {
	raw, err := engine.Files.Read(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err == nil && raw == nil {
		raw = []byte{}
	}
	return raw, err
}

func (engine Engine) addClient(client setup.WindowsClient, runtime setup.RuntimeConfig) error {
	problem := func(code string, err error) error { return clientFailed(code, client.Client, err) }
	record, err := engine.records().Load()
	if err != nil {
		return problem("STATE_REVIEW", err)
	}
	for _, known := range record.Clients {
		if known.Client != client.Client {
			continue
		}
		if known.Path == client.Path {
			client = known
			break
		}
		// The user picked another settings file: leave nothing in the old one.
		if err := engine.removeClient(known, runtime); err != nil {
			return err
		}
	}
	before, err := engine.read(client.Path)
	if err != nil {
		return problem("CLIENT_FILE", err)
	}
	edit, err := engine.edit(before, runtime, client, false)
	if err != nil {
		return problem(clientCode(err), err)
	}
	if edit.EntrySHA256 != client.EntrySHA256 || client.Previous != "" {
		if edit.Changed && client.EntrySHA256 != "" && client.EntrySHA256 != edit.EntrySHA256 {
			client.Previous = client.EntrySHA256
		}
		client.EntrySHA256 = edit.EntrySHA256
		if err := engine.remember(client); err != nil {
			return problem("STATE_REVIEW", err)
		}
	}
	if !edit.Changed {
		return nil
	}
	if err := engine.publish(client, runtime, before, edit.After); err != nil {
		return problem(clientCode(err), err)
	}
	return nil
}

func (engine Engine) removeClient(client setup.WindowsClient, runtime setup.RuntimeConfig) error {
	problem := func(code string, err error) error { return clientFailed(code, client.Client, err) }
	before, err := engine.read(client.Path)
	if err != nil {
		return problem("CLIENT_FILE", err)
	}
	if before != nil {
		edit, err := engine.edit(before, runtime, client, true)
		if err != nil {
			return problem(clientCode(err), err)
		}
		if edit.Changed {
			if err := engine.publish(client, runtime, before, edit.After); err != nil {
				return problem(clientCode(err), err)
			}
		}
	}
	if err := engine.records().Update(func(record *setup.WindowsRecord) error {
		record.Clients = slices.DeleteFunc(record.Clients, func(known setup.WindowsClient) bool { return known.Client == client.Client })
		return nil
	}); err != nil {
		return problem("STATE_REVIEW", err)
	}
	return nil
}

func (engine Engine) remember(client setup.WindowsClient) error {
	return engine.records().Update(func(record *setup.WindowsRecord) error {
		record.Clients = slices.DeleteFunc(slices.Clone(record.Clients), func(known setup.WindowsClient) bool { return known.Client == client.Client })
		record.Clients = append(record.Clients, client)
		return nil
	})
}

// publish keeps a private copy of the settings before each change.
func (engine Engine) publish(client setup.WindowsClient, runtime setup.RuntimeConfig, before, after []byte) error {
	if before != nil {
		sum := sha256.Sum256(before)
		backup := path.Join(runtime.StateDir, "backups", string(client.Client)+"-"+hex.EncodeToString(sum[:8])+path.Ext(client.Path))
		if !engine.exists(backup) {
			if err := engine.write(backup, nil, before); err != nil {
				return err
			}
		}
	}
	return engine.write(client.Path, before, after)
}
