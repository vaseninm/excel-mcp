package setup

import "strconv"

// A syntax allowance is not ownership. Recovery admits only the selected
// generation's receipt after validation against protected anchor history.
func historicalAnchorTrustRemovalName(generation uint64) string {
	return "tls-anchor-" + strconv.FormatUint(generation, 10) + "-trust-removal.json"
}

func historicalAnchorTrustRemovalNameAllowed(name string) bool {
	const prefix, suffix = "tls-anchor-", "-trust-removal.json"
	if len(name) <= len(prefix)+len(suffix) || name[:len(prefix)] != prefix || name[len(name)-len(suffix):] != suffix {
		return false
	}
	text := name[len(prefix) : len(name)-len(suffix)]
	generation, err := strconv.ParseUint(text, 10, 64)
	return err == nil && generation >= 2 && strconv.FormatUint(generation, 10) == text
}
