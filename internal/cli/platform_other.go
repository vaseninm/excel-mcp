//go:build !windows

package cli

func platformDependencies(deps dependencies) dependencies { return deps }
