package setup

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
)

// Desktop aliases retain the existing logical client/profile. Only the known
// new names need this additional identity check; no client code is executed.
func discoverDesktopClient(files ReadOnlyFS, platform Platform, client Client, confirmed string) PackageDiscovery {
	names := []string{"Codex.app", "ChatGPT.app"}
	alias, identity := "ChatGPT.app", "com.openai.codex"
	if client == ClientAntigravity {
		names = []string{"Antigravity.app", "Antigravity IDE.app", "Gemini.app"}
		alias, identity = "Gemini.app", "com.google.GeminiMacOS"
	}
	var candidates []string
	for _, name := range names {
		candidates = append(candidates, path.Join("/Applications", name), path.Join(platform.HomeDir, "Applications", name))
	}
	result := discoverPackage(files, candidates, confirmed, "")
	if result.Present && path.Base(result.Path) == alias && !aliasBundleIdentity(files, result.Path, identity, platform.UserID) {
		return PackageDiscovery{Issue: "invalid-package"}
	}
	return result
}

func aliasBundleIdentity(files ReadOnlyFS, bundle, expected string, uid int) bool {
	name := path.Join(bundle, "Contents/Info.plist")
	before, err := discoveryPath(files, name)
	if err != nil || !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > MaxClientConfigBytes || before.Mode().Perm()&0o022 != 0 || !discoveryDirectoryOwner(before, uid, false) {
		return false
	}
	file, err := files.Open(name)
	if err != nil {
		return false
	}
	opened, statErr := file.Stat()
	data, readErr := io.ReadAll(io.LimitReader(file, MaxClientConfigBytes+1))
	closeErr := file.Close()
	after, afterErr := discoveryPath(files, name)
	if statErr != nil || readErr != nil || closeErr != nil || afterErr != nil || len(data) > MaxClientConfigBytes ||
		!os.SameFile(before, opened) || !os.SameFile(before, after) || before.Size() != int64(len(data)) ||
		before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		return false
	}
	return bundleIdentifier(data) == expected
}

// Installed aliases currently ship XML plists. Unsupported/malformed formats
// require review, rather than guessing a product from its display name. Check
// depth and token count before decoding the flat top-level dictionary.
func bundleIdentifier(data []byte) string {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	depth, roots := 0, 0
	for tokens := 0; ; tokens++ {
		if tokens > 65536 {
			return ""
		}
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return ""
		}
		switch value := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
			}
			depth++
			if depth > 32 || value.Name.Space != "" {
				return ""
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(value)) != "" {
				return ""
			}
		}
	}
	if roots != 1 || depth != 0 {
		return ""
	}
	type entry struct {
		XMLName xml.Name
		Text    string `xml:",chardata"`
		Inner   string `xml:",innerxml"`
	}
	var plist struct {
		XMLName      xml.Name
		Dictionaries []struct {
			XMLName xml.Name
			Entries []entry `xml:",any"`
		} `xml:",any"`
	}
	if xml.Unmarshal(data, &plist) != nil || plist.XMLName.Local != "plist" || len(plist.Dictionaries) != 1 || plist.Dictionaries[0].XMLName.Local != "dict" {
		return ""
	}
	entries := plist.Dictionaries[0].Entries
	if len(entries)%2 != 0 {
		return ""
	}
	seen := map[string]bool{}
	identifier := ""
	for i := 0; i < len(entries); i += 2 {
		key, value := entries[i], entries[i+1]
		if key.XMLName.Local != "key" || strings.Contains(key.Inner, "<") || seen[key.Text] {
			return ""
		}
		seen[key.Text] = true
		if key.Text == "CFBundleIdentifier" {
			if value.XMLName.Local != "string" || strings.Contains(value.Inner, "<") || len(value.Text) > 128 {
				return ""
			}
			identifier = value.Text
		}
	}
	return identifier
}

var claudeNativeVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?$`)

func discoverClaudeExecutable(files ReadOnlyFS, name string, platform Platform) PackageDiscovery {
	info, err := files.Lstat(name)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		return discoverExecutable(files, name)
	}
	// A native installer link has one fixed entry point and one version-file
	// target. Other symlinks (including directory components) remain refused.
	if name != path.Join(platform.HomeDir, ".local/bin/claude") || !discoveryDirectoryOwner(info, platform.UserID, true) {
		return PackageDiscovery{Issue: "unsafe-location"}
	}
	links, ok := files.(interface{ Readlink(string) (string, error) })
	if !ok {
		return PackageDiscovery{Issue: "confirm-executable"}
	}
	target, err := links.Readlink(name)
	if err != nil || target == "" {
		return PackageDiscovery{Issue: "unsafe-location"}
	}
	if !path.IsAbs(target) {
		target = path.Join(path.Dir(name), target)
	}
	version := path.Base(target)
	if !absolutePath(target) || path.Dir(target) != path.Join(platform.HomeDir, ".local/share/claude/versions") || len(version) > 80 || !claudeNativeVersion.MatchString(version) {
		return PackageDiscovery{Issue: "unsafe-location"}
	}
	// Both paths have to retain safe parents; link mode bits themselves do not
	// describe target permissions. Require the native target to be owner-held.
	for _, directory := range []string{path.Dir(name), path.Dir(target)} {
		current := directory
		for current != "/" {
			parent, parentErr := files.Lstat(current)
			if parentErr != nil || !parent.IsDir() || parent.Mode()&fs.ModeSymlink != 0 || parent.Mode().Perm()&0o022 != 0 || !discoveryDirectoryOwner(parent, platform.UserID, false) {
				return PackageDiscovery{Issue: "unsafe-location"}
			}
			current = path.Dir(current)
		}
	}
	targetInfo, targetErr := files.Lstat(target)
	result := discoverExecutable(files, target)
	targetAfter, targetAfterErr := files.Lstat(target)
	after, afterErr := files.Lstat(name)
	freshTarget, readErr := links.Readlink(name)
	if !result.Present || targetErr != nil || targetAfterErr != nil || !os.SameFile(targetInfo, targetAfter) || targetInfo.Mode() != targetAfter.Mode() || !targetInfo.ModTime().Equal(targetAfter.ModTime()) || !discoveryDirectoryOwner(targetInfo, platform.UserID, true) || targetInfo.Mode().Perm()&0o022 != 0 ||
		afterErr != nil || readErr != nil || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
		return PackageDiscovery{Issue: "unsafe-location"}
	}
	if !path.IsAbs(freshTarget) {
		freshTarget = path.Join(path.Dir(name), freshTarget)
	}
	if freshTarget != target {
		return PackageDiscovery{Issue: "unsafe-location"}
	}
	return PackageDiscovery{Path: name, Present: true}
}
