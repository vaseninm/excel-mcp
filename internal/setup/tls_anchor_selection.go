package setup

import (
	"strconv"
	"strings"
)

const tlsAnchorSelectionFile = "tls-anchor-selection.json"

func tlsAnchorDirectoryName(generation uint64) string {
	return "tls-anchor-" + strconv.FormatUint(generation, 10)
}

func clearTLSMaterial(material *TLSMaterial) {
	if material != nil {
		for _, raw := range material.files() {
			clear(raw)
		}
	}
}

// Syntax is not selection authority. Only the protected native reader may
// accept this distinct transition; PublishJournalled remains same-anchor only.
func validAnchorPairShape(before RuntimeConfig, old Installation, next RuntimeConfig, installation Installation) bool {
	if next.TLS.AnchorGeneration <= before.TLS.AnchorGeneration || next.TLS.AnchorGeneration != next.Generation || next.TLS.LeafGeneration != 0 {
		return false
	}
	copy := next
	copy.TLS = before.TLS
	return validPrivatePairUpdate(before, old, copy, installation)
}

// First replacement keeps its legacy protected names. Every later replacement
// has distinct generation-bound receipt names, retaining all predecessor proofs.
func anchorReceiptName(kind string, generation uint64, scoped bool) string {
	if !scoped {
		return "tls-anchor-" + kind + ".json"
	}
	return "tls-anchor-" + strconv.FormatUint(generation, 10) + "-" + kind + ".json"
}

func anchorGenerationReceiptName(name string) bool {
	if ownedAnchorListenerReceiptName(name) {
		return true
	}
	for _, kind := range []string{"publication", "ssl-trust", "selection", "listener"} {
		prefix, suffix := "tls-anchor-", "-"+kind+".json"
		if len(name) <= len(prefix)+len(suffix) || name[:len(prefix)] != prefix || name[len(name)-len(suffix):] != suffix {
			continue
		}
		text := name[len(prefix) : len(name)-len(suffix)]
		generation, err := strconv.ParseUint(text, 10, 64)
		if err == nil && generation >= 2 && strconv.FormatUint(generation, 10) == text {
			return true
		}
	}
	return false
}

func ownedAnchorListenerName(config RuntimeConfig) string {
	return tlsAnchorDirectoryName(config.TLS.AnchorGeneration) + "-service-" + strconv.FormatUint(config.Generation, 10) + "-listener.json"
}

func ownedAnchorListenerReceiptName(name string) bool {
	parts := strings.Split(name, "-")
	if len(parts) != 6 || parts[0] != "tls" || parts[1] != "anchor" || parts[3] != "service" || parts[5] != "listener.json" {
		return false
	}
	root, a := strconv.ParseUint(parts[2], 10, 64)
	generation, b := strconv.ParseUint(parts[4], 10, 64)
	return a == nil && b == nil && (root == 0 || root >= 2) && generation >= 2 && generation >= root && strconv.FormatUint(root, 10) == parts[2] && strconv.FormatUint(generation, 10) == parts[4]
}

// Separate leaf receipt per selected anchor: a new root must never overwrite
// or reuse the original root's same-CA history. Low-level filename allowance
// alone does not establish ownership; callers validate the protected selector.
func tlsLeafJournalName(runtime RuntimeConfig) string {
	if runtime.TLS.AnchorGeneration == 0 {
		return tlsLeafPublicationFile
	}
	return "tls-anchor-" + strconv.FormatUint(runtime.TLS.AnchorGeneration, 10) + "-leaf-publication.json"
}

func anchorLeafJournalName(name string) bool {
	const prefix, suffix = "tls-anchor-", "-leaf-publication.json"
	if len(name) <= len(prefix)+len(suffix) || name[:len(prefix)] != prefix || name[len(name)-len(suffix):] != suffix {
		return false
	}
	text := name[len(prefix) : len(name)-len(suffix)]
	generation, err := strconv.ParseUint(text, 10, 64)
	return err == nil && generation >= 2 && strconv.FormatUint(generation, 10) == text
}
