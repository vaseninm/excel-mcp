package setup

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"

	addinassets "excel-mcp/addin"
)

var ErrDiagnosticAssetsOutdated = errors.New("served Add-in assets differ from this build")

// Assets are read-only readiness evidence, never permission to restart a job.
type DiagnosticAssetsObserver interface {
	ObserveAssets(context.Context, RuntimeConfig) error
}

type LocalDiagnosticAssets struct{ Relay LocalDiagnosticRelay }

func (probe LocalDiagnosticAssets) ObserveAssets(ctx context.Context, runtime RuntimeConfig) error {
	expected, err := addinassets.Files()
	if err != nil {
		return ErrDiagnostic
	}
	return compareDiagnosticAssets(ctx, expected, func(name string) ([]byte, error) {
		return probe.Relay.read(ctx, runtime, "/"+name)
	})
}

// Only local bundle resources are inspected; no URL is taken from served HTML.
// Bounds cover malformed fixtures/builds as well as remote response bodies.
func compareDiagnosticAssets(ctx context.Context, expected fs.FS, read func(string) ([]byte, error)) error {
	if ctx == nil || ctx.Err() != nil || expected == nil || read == nil {
		return ErrDiagnostic
	}
	names := []string{"taskpane.html", "assets/icons/excel-mcp-32.png", "assets/icons/excel-mcp-64.png"}
	seen := map[string]bool{}
	err := fs.WalkDir(expected, "assets", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || !fs.ValidPath(name) || ctx.Err() != nil {
			return ErrDiagnostic
		}
		if !entry.IsDir() {
			if !entry.Type().IsRegular() || len(names) >= 64 {
				return ErrDiagnostic
			}
			names = append(names, name)
		}
		return nil
	})
	if err != nil {
		return ErrDiagnostic
	}
	total := 0
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		info, err := fs.Stat(expected, name)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 2<<20 || ctx.Err() != nil {
			return ErrDiagnostic
		}
		total += int(info.Size())
		if total > 8<<20 || name != "taskpane.html" && !strings.HasPrefix(name, "assets/") {
			return ErrDiagnostic
		}
		want, err := fs.ReadFile(expected, name)
		if err != nil {
			return ErrDiagnostic
		}
		got, err := read(name)
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ErrDiagnostic
		}
		if !bytes.Equal(got, want) {
			return ErrDiagnosticAssetsOutdated
		}
	}
	return nil
}
