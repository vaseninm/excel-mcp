package setup

func resourceRepairReview(operation string) *SetupResourceReview {
	next := "Inspect the recorded outcome and request a fresh native resource preview; do not replay an uncertain write."
	switch operation {
	case "prepare-anchor", "continue-anchor-bundle", "approve-anchor-ssl", "classify-anchor-ssl", "select-anchor", "continue-anchor-selection":
		next = "Inspect protected CA publication, SSL and selection receipts and their predecessor lineage. Missing or changed provenance requires manual review; do not recreate the CA, alter trust or start the service from saved JSON."
	case "remove-historical-trust", "classify-historical-trust":
		next = "Keep the old CA and protected history. Classify an existing removal receipt with its exact historical_generation; removal needs a new independent preview, active replacement SSL and owner HTTPS."
	case "start-owned-anchor", "classify-service":
		next = "Classify the recorded service effect by effect_id before requesting another start. Missing owner/TLS/keyring proof or an unknown job requires manual review, not bootstrap."
	case "continue-early-manifest", "classify-enrollment", "continue-enrollment":
		next = "Classify unresolved enrollment first. Exact NotApplied publication can request continue-enrollment with fresh consent and proved staging (or no prepared/unknown files). Missing staging or a digest-only target requires review. Classify recorded manifest by effect_id before complete-recorded-file. Never reissue credentials or regenerate keys."
	case "classify-trust", "classify-client-directory", "classify-wef-directory":
		next = "Inspect the selected effect_id and retained native ACK. Absence can be NotApplied; presence without its ACK remains Unknown. Preserve the journal; do not repeat trust or mkdir automatically."
	case "missing-manifest", "complete-manifest-ownership":
		next = "Preserve WEF and enrollment. Classify pending manifest publication before completing ownership. Missing owned XML needs a fresh limited invite, not revocation of active Add-in credentials."
	}
	return &SetupResourceReview{Reason: "native-resource-proof-or-outcome-requires-review", NextAction: next, PreserveRecordedState: true}
}
