package setup

import (
	"path"
	"testing"
)

func leafSelection(runtime RuntimeConfig, generation uint64) RuntimeConfig {
	runtime.Generation = generation
	runtime.TLS.LeafGeneration = generation
	runtime.TLS.Certificate = path.Join(runtime.StateDir, tlsLeafDirectoryName(generation), "server-chain.pem")
	runtime.TLS.PrivateKey = path.Join(runtime.StateDir, tlsLeafDirectoryName(generation), "server-key.pem")
	return runtime
}

func TestTLSLeafSelectorRequiresOneExactPrivateGeneration(t *testing.T) {
	original := testRuntime()
	selected := leafSelection(original, 2)
	if selected.Validate() != nil || !sameManagedRuntimeScope(original, selected) {
		t.Fatal("valid optional selector rejected")
	}
	resourceUpdate := selected
	resourceUpdate.Generation++
	if resourceUpdate.Validate() != nil || !sameManagedRuntimeScope(selected, resourceUpdate) {
		t.Fatal("resource generation lost leaf scope")
	}
	for _, variant := range []string{"zero-selector", "one-selector", "future-selector", "split-key", "original-key", "CA-change", "generation-regression", "leaf-regression", "endpoint-change", "executable-change"} {
		t.Run(variant, func(t *testing.T) {
			candidate := selected
			switch variant {
			case "zero-selector":
				candidate.TLS.LeafGeneration = 0
			case "one-selector":
				candidate.TLS.LeafGeneration = 1
			case "future-selector":
				candidate.TLS.LeafGeneration = 3
			case "split-key":
				candidate.TLS.PrivateKey = path.Join(candidate.StateDir, tlsLeafDirectoryName(3), "server-key.pem")
			case "original-key":
				candidate.TLS.PrivateKey = original.TLS.PrivateKey
			case "CA-change":
				candidate.TLS.CA = path.Join(candidate.StateDir, tlsLeafDirectoryName(2), "ca.pem")
			case "generation-regression":
				candidate.Generation = 1
			case "leaf-regression":
				candidate = original
				candidate.Generation = 3
			case "endpoint-change":
				candidate.Listen = "127.0.0.1:3011"
				candidate.Origin = "https://" + candidate.Listen
			case "executable-change":
				candidate.AppBundle = "/Applications/Other Excel MCP.app"
				candidate.Executable = path.Join(candidate.AppBundle, "Contents/MacOS/excel-live-mcp")
			}
			if sameManagedRuntimeScope(selected, candidate) {
				t.Fatal("unsafe selection accepted as live scope")
			}
			if variant != "leaf-regression" && variant != "endpoint-change" && variant != "executable-change" && candidate.Validate() == nil {
				t.Fatal("invalid selector accepted by public model")
			}
		})
	}
}
