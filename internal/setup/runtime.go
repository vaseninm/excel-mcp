package setup

import (
	"errors"
	"path"
	"runtime"
	"strings"
)

type RuntimeUse string

const (
	RuntimeServe    RuntimeUse = "serve"
	RuntimeMCP      RuntimeUse = "mcp"
	RuntimeDoctor   RuntimeUse = "doctor"
	RuntimeIdentity RuntimeUse = "installation-identity"
)

type ManagedRuntime struct {
	Config       RuntimeConfig
	ManifestPath string
	// Only serve receives the protected capability; loading does not initialize
	// bootstrap state or return any credential contents.
	Enrollment EnrollmentStore
}

func CurrentPlatform() (Platform, error) {
	home, config, user, err := currentUserProfile()
	if err != nil {
		return Platform{}, ErrInvalidModel
	}
	platform := Platform{OS: runtime.GOOS, Arch: runtime.GOARCH, HomeDir: home, ConfigDir: config, UserID: user}
	if err := platform.Validate(); err != nil {
		return Platform{}, err
	}
	return platform, nil
}

// LoadManagedRuntime reads only the locally discovered private installation;
// arbitrary paths from a command line cannot redirect credential loading.
// It checks required private path components without returning key contents.
func LoadManagedRuntime(filename string, platform Platform, backend StateBackend, use RuntimeUse) (ManagedRuntime, error) {
	if err := platform.Validate(); err != nil {
		return ManagedRuntime{}, err
	}
	if filename != path.Join(platform.ConfigDir, "excel-live-mcp", runtimeFile) {
		return ManagedRuntime{}, ErrInvalidModel
	}
	if use != RuntimeServe && use != RuntimeMCP && use != RuntimeDoctor && use != RuntimeIdentity {
		return ManagedRuntime{}, ErrInvalidModel
	}
	store, err := OpenPrivateState(platform, backend, false)
	if err != nil {
		return ManagedRuntime{}, err
	}
	defer store.Close()
	snapshot, err := store.Load()
	if err != nil {
		return ManagedRuntime{}, err
	}
	files := []string{"auth/pairing.json", strings.TrimPrefix(snapshot.Runtime.TLS.CA, snapshot.Runtime.StateDir+"/")}
	if use == RuntimeIdentity {
		files = nil
	}
	if use == RuntimeServe {
		files = append(files, "recovery/signing-keyring.json", strings.TrimPrefix(snapshot.Runtime.TLS.Certificate, snapshot.Runtime.StateDir+"/"), strings.TrimPrefix(snapshot.Runtime.TLS.PrivateKey, snapshot.Runtime.StateDir+"/"))
	}
	if err := store.directory.CheckPrivateFiles(files); err != nil {
		return ManagedRuntime{}, err
	}
	if err := validateManagedTLSSelection(store, snapshot); err != nil {
		return ManagedRuntime{}, err
	}
	managed := ManagedRuntime{Config: snapshot.Runtime}
	if use == RuntimeServe {
		managed.Enrollment = PrivateEnrollmentStore{Platform: platform, Backend: backend, Expected: snapshot.Runtime}
	}
	for _, resource := range snapshot.Installation.Resources {
		if resource.Kind == ResourceManifest {
			managed.ManifestPath = resource.Stamp.Path
		}
	}
	if platform.OS == "windows" {
		// An assistant may have asked for a start just before the service was
		// stopped, and the user may sign in again during an update.
		if use == RuntimeServe {
			record, _, err := (WindowsRecords{Platform: platform}).read(store.directory)
			if err != nil && !errors.Is(err, ErrStateMissing) {
				return ManagedRuntime{}, err
			}
			if record.Stopped {
				return ManagedRuntime{}, ErrServiceStopped
			}
		}
		manifest, err := ManagedManifest(snapshot.Runtime, platform)
		if err != nil {
			return ManagedRuntime{}, err
		}
		managed.ManifestPath = manifest.Path
	}
	return managed, nil
}

// Only committed, installation-bound leaf selection may change a running
// service's scope. Callers must load current through the protected boundary;
// this comparison alone is not proof of publication or readiness.
func sameManagedRuntimeScope(started, current RuntimeConfig) bool {
	if started.Validate() != nil || current.Validate() != nil || current.Generation < started.Generation || current.TLS.CA != started.TLS.CA || current.TLS.AnchorGeneration != started.TLS.AnchorGeneration {
		return false
	}
	if current.TLS != started.TLS && current.TLS.LeafGeneration <= started.Generation {
		return false
	}
	started.Generation, started.TLS = current.Generation, current.TLS
	return started == current
}

// Metadata loading verifies native proofs/signatures at the selected leaf's
// recorded not-before, not wall-clock readiness. Serve's controller separately
// validates/renews against its current clock (including offline startup).
func validateManagedTLSSelection(state *PrivateState, snapshot Snapshot) error {
	record, _, err := readTLSLeafPublication(state)
	if errors.Is(err, ErrStateMissing) && snapshot.Runtime.TLS.LeafGeneration == 0 {
		if snapshot.Runtime.TLS.AnchorGeneration != 0 {
			var material *TLSMaterial
			material, err = selectedTLSAnchor(state, snapshot)
			clearTLSMaterial(material)
			return err
		}
		return nil // Preserve fixed-path/manual compatibility.
	}
	if err != nil {
		return err
	}
	if snapshot.Runtime.TLS.LeafGeneration == 0 {
		if record.Phase == EffectCommitted || record.Before.Runtime != snapshot.Runtime {
			return ErrStateConflict
		}
		return nil
	}
	anchor, err := initialTLSAnchor(state, snapshot)
	if err != nil {
		return err
	}
	verifyAt := record.Leaf.Info.LeafNotBefore
	if snapshot.Runtime.TLS.LeafGeneration != record.Leaf.Generation && len(record.History) > 0 {
		verifyAt = record.History[len(record.History)-1].Info.LeafNotBefore
	}
	_, err = loadSelectedTLSLeaf(state, snapshot, anchor, verifyAt)
	return err
}
