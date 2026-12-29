package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// An explicit discovery snapshot, never ambient child environment or write
// authority. Antigravity confirmation is limited to its two known user files.
type GoogleProfileRequest struct {
	OverrideHome        string   `json:"override_home,omitempty"`
	ObservedOtherHomes  []string `json:"observed_other_homes,omitempty"`
	ConfirmedConfigFile string   `json:"confirmed_config_file,omitempty"`
	SystemSettingsPath  string   `json:"system_settings_path,omitempty"`
	SystemDefaultsPath  string   `json:"system_defaults_path,omitempty"`
}

type GoogleClientProfile struct {
	Client       Client
	ConfigFile   string
	PolicySHA256 string
}

func DiscoverGoogleClientProfile(platform Platform, files ReadOnlyFS, client Client, request GoogleProfileRequest) (GoogleClientProfile, error) {
	if platform.Validate() != nil || files == nil || !googleClient(client) || len(request.ObservedOtherHomes) > 8 {
		return GoogleClientProfile{}, ErrClientProfile
	}
	profile := GoogleClientProfile{Client: client}
	if client == ClientAntigravity {
		if request.OverrideHome != "" || len(request.ObservedOtherHomes) != 0 || request.SystemSettingsPath != "" || request.SystemDefaultsPath != "" {
			return profile, ErrClientProfile
		}
		current := path.Join(platform.HomeDir, ".gemini/config/mcp_config.json")
		legacy := path.Join(platform.HomeDir, ".gemini/antigravity/mcp_config.json")
		present := make(map[string]bool)
		for _, name := range []string{current, legacy} {
			info, err := discoveryPath(files, name)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil || !info.Mode().IsRegular() {
				return profile, ErrClientProfile
			}
			present[name] = true
		}
		switch request.ConfirmedConfigFile {
		case current, legacy:
			profile.ConfigFile = request.ConfirmedConfigFile
		case "":
			if len(present) > 1 {
				return profile, ErrClientProfileAmbiguous
			}
			profile.ConfigFile = current
			if present[legacy] {
				profile.ConfigFile = legacy
			}
		default:
			return profile, ErrClientProfile
		}
		// Bind the observed set too: a newly appearing legacy/current profile
		// invalidates an earlier preview rather than selecting a different file.
		// Publishing our selected file legitimately changes its presence. Its
		// bytes/identity have separate native file proofs; only other profiles
		// belong to this ambiguity proof.
		delete(present, profile.ConfigFile)
		encoded, _ := json.Marshal(present)
		profile.PolicySHA256 = clientDigest(encoded)
		return profile, nil
	}
	homes := map[string]bool{platform.HomeDir: true}
	for _, home := range append(append([]string(nil), request.ObservedOtherHomes...), request.OverrideHome) {
		if home == "" {
			continue
		}
		if !absolutePath(home) {
			return profile, ErrClientProfile
		}
		homes[home] = true
	}
	home := platform.HomeDir
	if request.OverrideHome != "" {
		home = request.OverrideHome
	}
	profile.ConfigFile = path.Join(home, ".gemini/settings.json")
	if request.ConfirmedConfigFile != "" {
		chosen := path.Dir(path.Dir(request.ConfirmedConfigFile))
		if !homes[chosen] || request.ConfirmedConfigFile != path.Join(chosen, ".gemini/settings.json") || request.OverrideHome != "" && chosen != request.OverrideHome {
			return profile, ErrClientProfileAmbiguous
		}
		profile.ConfigFile = request.ConfirmedConfigFile
	} else if request.OverrideHome != "" || len(homes) > 1 {
		return profile, ErrClientProfileAmbiguous
	}
	settings := request.SystemSettingsPath
	if settings == "" {
		settings = "/Library/Application Support/GeminiCli/settings.json"
	}
	defaults := request.SystemDefaultsPath
	if defaults == "" {
		defaults = path.Join(path.Dir(settings), "system-defaults.json")
	}
	if !absolutePath(settings) || !absolutePath(defaults) {
		return profile, ErrClientProfile
	}
	var observed bytes.Buffer
	for _, name := range []string{defaults, settings} {
		data, present, err := readGooglePolicy(files, name)
		if err != nil {
			return profile, err
		}
		encoded, _ := json.Marshal(struct {
			Path    string
			Present bool
			Digest  string
		}{name, present, clientDigest(data)})
		observed.Write(encoded)
		if present {
			if err := googleMCPRestrictions(data); err != nil {
				return profile, err
			}
			root, _ := jsonObject(data)
			if servers, ok := root["mcpServers"]; ok {
				entries, err := jsonObject(servers)
				if err != nil {
					return profile, ErrClientProfile
				}
				if _, overridesOurs := entries[ManagedServerName]; overridesOurs {
					return profile, ErrClientRestricted
				}
			}
		}
	}
	profile.PolicySHA256 = clientDigest(observed.Bytes())
	return profile, nil
}

func readGooglePolicy(files ReadOnlyFS, filename string) ([]byte, bool, error) {
	info, err := discoveryPath(files, filename)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxClientConfigBytes || info.Size() < 0 {
		return nil, false, ErrClientProfile
	}
	file, err := files.Open(filename)
	if err != nil {
		return nil, false, ErrClientProfile
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) || actual.Size() != info.Size() || actual.Mode() != info.Mode() {
		return nil, false, ErrClientProfile
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxClientConfigBytes+1))
	if err != nil {
		return nil, false, ErrClientProfile
	}
	clean, err := googleJSON(data)
	if err != nil {
		return nil, false, ErrClientProfile
	}
	if _, err := jsonObject(clean); err != nil {
		return nil, false, ErrClientProfile
	}
	after, err := discoveryPath(files, filename)
	if err != nil || !os.SameFile(info, after) || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return nil, false, ErrClientProfile
	}
	return clean, true, nil
}

// Never enable a disabled/excluded server or change the client's approval mode.
// Unknown unrelated settings are preserved, not interpreted as commands.
func googleMCPRestrictions(data []byte) error {
	root, err := jsonObject(data)
	if err != nil {
		return ErrClientConfig
	}
	raw, ok := root["mcp"]
	if !ok {
		return nil
	}
	mcp, err := jsonObject(raw)
	if err != nil {
		return ErrClientConfig
	}
	if _, globalCommand := mcp["serverCommand"]; globalCommand {
		return ErrClientRestricted
	}
	for _, key := range []string{"allowed", "excluded"} {
		raw, exists := mcp[key]
		if !exists {
			continue
		}
		var names []string
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &names) != nil || names == nil {
			return ErrClientConfig
		}
		found := false
		for _, name := range names {
			found = found || name == ManagedServerName
		}
		if key == "allowed" && !found || key == "excluded" && found {
			return ErrClientRestricted
		}
	}
	return nil
}

func EditGeminiCLI(before []byte, config RuntimeConfig, owned *OwnedClientEntry, remove bool) (ClientEdit, error) {
	return editGoogleJSON(before, config, ClientGeminiCLI, owned, remove)
}

func EditAntigravity(before []byte, config RuntimeConfig, owned *OwnedClientEntry, remove bool) (ClientEdit, error) {
	return editGoogleJSON(before, config, ClientAntigravity, owned, remove)
}

// npm/Homebrew commonly expose gemini through a final executable symlink.
// Follow only a bounded explicitly observed chain, inspecting every parent and
// target without executing it. Config destinations still reject all symlinks;
// this is presence evidence, never an executable/argv capability for setup.
func discoverGoogleExecutable(files ReadOnlyFS, name string, uid int) PackageDiscovery {
	if name == "" {
		return PackageDiscovery{Issue: "confirm-executable"}
	}
	if !absolutePath(name) {
		return PackageDiscovery{Issue: "invalid-location"}
	}
	base := path.Base(name)
	if base != "gemini" && !((base == "index.js" || base == "gemini.js") && strings.Contains(name, "/@google/gemini-cli/")) {
		return PackageDiscovery{Issue: "invalid-location"}
	}
	original := name
	seen := make(map[string]bool)
	for step := 0; step < 8; step++ {
		if seen[name] {
			return PackageDiscovery{Issue: "unsafe-location"}
		}
		seen[name] = true
		if info, err := discoveryPath(files, path.Dir(name)); err != nil || !info.IsDir() || !discoveryDirectoryOwner(info, uid, false) {
			return PackageDiscovery{Issue: "unsafe-location"}
		}
		info, err := files.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			return PackageDiscovery{Issue: "not-installed"}
		}
		if err != nil || !discoveryDirectoryOwner(info, uid, false) {
			return PackageDiscovery{Issue: "unsafe-location"}
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
				return PackageDiscovery{Issue: "unsafe-location"}
			}
			return PackageDiscovery{Path: original, Present: true}
		}
		links, ok := files.(interface{ Readlink(string) (string, error) })
		if !ok {
			return PackageDiscovery{Issue: "confirm-executable"}
		}
		next, err := links.Readlink(name)
		if err != nil || next == "" {
			return PackageDiscovery{Issue: "unsafe-location"}
		}
		if !path.IsAbs(next) {
			next = path.Join(path.Dir(name), next)
		}
		if !absolutePath(next) {
			return PackageDiscovery{Issue: "unsafe-location"}
		}
		name = next
	}
	return PackageDiscovery{Issue: "unsafe-location"}
}
