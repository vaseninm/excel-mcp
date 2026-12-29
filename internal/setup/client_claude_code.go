package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
)

var (
	ErrClientProfileAmbiguous = errors.New("client profile is ambiguous; confirm the user configuration file")
	ErrClientProfile          = errors.New("client user profile could not be safely discovered")
	ErrClientRestricted       = errors.New("client policy restricts user MCP configuration; permissions were not changed")
)

// Overrides is an explicit discovery snapshot, not an ambient environment read.
// A GUI may not inherit shell overrides. The exact user config for an override
// must be confirmed instead of guessing a default or modifying both profiles.
type ClaudeCodeProfileRequest struct {
	OverrideHome        string   `json:"override_home,omitempty"`
	ObservedOtherHomes  []string `json:"observed_other_homes,omitempty"`
	ConfirmedConfigFile string   `json:"confirmed_config_file,omitempty"`
}

type ClaudeCodeProfile struct {
	UserHome            string
	ConfigHome          string
	ConfigFile          string
	Confirmed           bool
	ExclusiveManagedMCP bool
	PolicyObserved      bool
}

func (profile ClaudeCodeProfile) validate() error {
	if !installedPath(profile.UserHome) || !installedPath(profile.ConfigHome) || !installedPath(profile.ConfigFile) ||
		(profile.ConfigFile != path.Join(profile.UserHome, ".claude.json") &&
			(!profile.Confirmed || profile.ConfigFile != path.Join(profile.ConfigHome, ".claude.json"))) {
		return ErrClientProfile
	}
	return nil
}

// DiscoverClaudeCodeProfile performs only bounded reads of known policy files
// and metadata; it never runs Claude, loads OAuth state, creates files or
// rewrites project/native permission settings. Symlink policy entries and
// identity changes between metadata/read are rejected. An
// unreadable/malformed policy is not interpreted as absence of restrictions.
func DiscoverClaudeCodeProfile(platform Platform, files ReadOnlyFS, request ClaudeCodeProfileRequest) (ClaudeCodeProfile, error) {
	if err := platform.Validate(); err != nil {
		return ClaudeCodeProfile{}, err
	}
	if files == nil || len(request.ObservedOtherHomes) > 8 {
		return ClaudeCodeProfile{}, ErrClientProfile
	}
	profile := ClaudeCodeProfile{UserHome: platform.HomeDir, ConfigHome: path.Join(platform.HomeDir, ".claude"), ConfigFile: path.Join(platform.HomeDir, ".claude.json")}
	homes := map[string]bool{profile.ConfigHome: true}
	if request.OverrideHome != "" {
		if !absolutePath(request.OverrideHome) {
			return ClaudeCodeProfile{}, ErrClientProfile
		}
		profile.ConfigHome = request.OverrideHome
		homes[request.OverrideHome] = true
	}
	for _, home := range request.ObservedOtherHomes {
		if !absolutePath(home) {
			return ClaudeCodeProfile{}, ErrClientProfile
		}
		homes[home] = true
	}
	if request.ConfirmedConfigFile != "" {
		if !absolutePath(request.ConfirmedConfigFile) || path.Base(request.ConfirmedConfigFile) != ".claude.json" {
			return ClaudeCodeProfile{}, ErrClientProfile
		}
		if request.ConfirmedConfigFile == path.Join(platform.HomeDir, ".claude.json") {
			// A discovered active override cannot be redirected to the default
			// profile merely because that default file also happens to exist.
			if request.OverrideHome != "" {
				return ClaudeCodeProfile{}, ErrClientProfileAmbiguous
			}
			profile.ConfigHome = path.Join(platform.HomeDir, ".claude")
		} else {
			chosenHome := path.Dir(request.ConfirmedConfigFile)
			if !homes[chosenHome] || (request.OverrideHome != "" && chosenHome != request.OverrideHome) {
				return ClaudeCodeProfile{}, ErrClientProfileAmbiguous
			}
			profile.ConfigHome = chosenHome
		}
		profile.ConfigFile, profile.Confirmed = request.ConfirmedConfigFile, true
	} else if request.OverrideHome != "" || len(homes) > 1 {
		return ClaudeCodeProfile{}, ErrClientProfileAmbiguous
	}
	if err := profile.validate(); err != nil {
		return ClaudeCodeProfile{}, err
	}
	if info, err := files.Lstat(profile.ConfigFile); err == nil {
		if !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > MaxClientConfigBytes {
			return ClaudeCodeProfile{}, ErrClientProfile
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return ClaudeCodeProfile{}, ErrClientProfile
	}
	// This system file is exclusive managed MCP, regardless of its contents.
	// Merely finding it never authorizes editing it or creating a workaround.
	managed := "/Library/Application Support/ClaudeCode/managed-mcp.json"
	if info, err := files.Lstat(managed); err == nil {
		if !info.Mode().IsRegular() {
			return ClaudeCodeProfile{}, ErrClientProfile
		}
		profile.ExclusiveManagedMCP = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return ClaudeCodeProfile{}, ErrClientProfile
	}
	for _, filename := range []string{
		"/Library/Application Support/ClaudeCode/managed-settings.json",
		path.Join(profile.ConfigHome, "settings.json"),
		path.Join(profile.ConfigHome, "remote-settings.json"),
	} {
		data, present, err := readClientPolicy(files, filename)
		if err != nil {
			return ClaudeCodeProfile{}, err
		}
		if !present {
			continue
		}
		fields, _ := jsonObject(data)
		// Policies are not evaluated as permission grants. Their presence is a
		// conservative diagnostic limitation until the client observes a real
		// connection; setup must not broaden allowlists or reset choices.
		for _, key := range []string{"allowedMcpServers", "deniedMcpServers", "managedMcpServers", "strictPluginOnlyCustomization", "allowManagedMcpServersOnly"} {
			if _, present := fields[key]; present {
				profile.PolicyObserved = true
			}
		}
	}
	return profile, nil
}

func readClientPolicy(files ReadOnlyFS, filename string) ([]byte, bool, error) {
	info, err := files.Lstat(filename)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > MaxClientConfigBytes {
		return nil, false, ErrClientProfile
	}
	file, err := files.Open(filename)
	if err != nil {
		return nil, false, ErrClientProfile
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !actual.Mode().IsRegular() || actual.Size() != info.Size() || !os.SameFile(info, actual) {
		return nil, false, ErrClientProfile
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxClientConfigBytes+1))
	if err != nil || validateClientJSON(data) != nil {
		return nil, false, ErrClientProfile
	}
	if _, err := jsonObject(data); err != nil {
		return nil, false, ErrClientProfile
	}
	return data, true, nil
}

func EditClaudeCode(before []byte, config RuntimeConfig, profile ClaudeCodeProfile, owned *OwnedClientEntry, remove bool) (ClientEdit, error) {
	if err := profile.validate(); err != nil {
		return ClientEdit{}, err
	}
	if profile.ExclusiveManagedMCP && !remove {
		return ClientEdit{}, ErrClientRestricted
	}
	if before != nil {
		if err := validateClientJSON(before); err != nil {
			return ClientEdit{}, err
		}
		root, err := jsonObject(before)
		if err != nil {
			return ClientEdit{}, err
		}
		if raw, present := root["projects"]; present {
			projects, err := jsonObject(raw)
			if err != nil {
				return ClientEdit{}, err
			}
			for _, raw := range projects {
				if err := validateClaudeProject(raw); err != nil {
					return ClientEdit{}, err
				}
			}
		}
	}
	return editClaudeJSON(before, config, ClientClaudeCode, owned, remove)
}

func validateClaudeProject(data []byte) error {
	project, err := jsonObject(data)
	if err != nil {
		return err
	}
	if raw, present := project["mcpServers"]; present {
		servers, err := jsonObject(raw)
		if err != nil {
			return err
		}
		for _, server := range servers {
			if err := validateServerJSON(server); err != nil {
				return err
			}
		}
	}
	for _, name := range []string{"disabledMcpServers", "enabledMcpServers", "disabledMcpjsonServers", "enabledMcpjsonServers", "allowedTools"} {
		if raw, present := project[name]; present {
			var values []json.RawMessage
			if json.Unmarshal(raw, &values) != nil || values == nil {
				return ErrClientConfig
			}
			for _, raw := range values {
				var value string
				if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
					return ErrClientConfig
				}
			}
		}
	}
	if raw, present := project["hasTrustDialogAccepted"]; present {
		var value bool
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &value) != nil {
			return ErrClientConfig
		}
	}
	return nil
}
