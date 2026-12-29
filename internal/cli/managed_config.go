package cli

import (
	"errors"
	"flag"
	"path/filepath"

	"excel-mcp/internal/setup"
)

func hasConfig(flags *flag.FlagSet) bool {
	found := false
	flags.Visit(func(value *flag.Flag) { found = found || value.Name == "config" })
	return found
}

func managedOptions(flags *flag.FlagSet, filename string, use setup.RuntimeUse, deps dependencies, conflicts []string) (setup.ManagedRuntime, error) {
	conflicting := false
	flags.Visit(func(value *flag.Flag) {
		for _, name := range conflicts {
			conflicting = conflicting || value.Name == name
		}
	})
	if conflicting {
		return setup.ManagedRuntime{}, errors.New("--config cannot be combined with endpoint, state, TLS or asset overrides")
	}
	if filename == "" || !filepath.IsAbs(filename) || filepath.Clean(filename) != filepath.FromSlash(filename) {
		return setup.ManagedRuntime{}, setup.ErrInvalidModel
	}
	if deps.loadManagedRuntime == nil {
		return setup.ManagedRuntime{}, errors.New("managed runtime loader is unavailable")
	}
	managed, err := deps.loadManagedRuntime(filename, use)
	if err != nil {
		return setup.ManagedRuntime{}, err
	}
	if err := managed.Config.Validate(); err != nil {
		return setup.ManagedRuntime{}, err
	}
	return managed, nil
}

func configuredPairingSecret(configPath string, deps dependencies) string {
	// Managed commands ignore a legacy environment override: owner authority must
	// come from private installation state, never client arguments.
	if configPath != "" {
		return ""
	}
	return deps.getenv(pairingSecretEnvironment)
}
