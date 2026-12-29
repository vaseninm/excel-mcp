package setup

import (
	"path"
	"testing"
)

func TestAnchorSelectorSyntaxIsDistinctFromLeafAndGenericPairUpdate(t *testing.T) {
	before := testRuntime()
	next := before
	next.Generation = 2
	directory := path.Join(next.StateDir, tlsAnchorDirectoryName(2))
	next.TLS = TLSPaths{CA: path.Join(directory, "ca.pem"), Certificate: path.Join(directory, "server-chain.pem"), PrivateKey: path.Join(directory, "server-key.pem"), AnchorGeneration: 2}
	if next.Validate() != nil {
		t.Fatal("canonical anchor selector syntax refused")
	}
	for _, issue := range []string{"zero", "future", "old-leaf", "CA", "leaf", "key"} {
		copy := next
		switch issue {
		case "zero":
			copy.TLS.AnchorGeneration = 0
		case "future":
			copy.TLS.AnchorGeneration = 3
		case "old-leaf":
			copy.TLS.LeafGeneration = 2
		case "CA":
			copy.TLS.CA = before.TLS.CA
		case "leaf":
			copy.TLS.Certificate = before.TLS.Certificate
		case "key":
			copy.TLS.PrivateKey = before.TLS.PrivateKey
		}
		if copy.Validate() == nil {
			t.Fatal("mismatched selector accepted", issue)
		}
	}
	next.Generation, next.TLS.LeafGeneration = 3, 3
	next.TLS.Certificate = path.Join(next.StateDir, tlsLeafDirectoryName(3), "server-chain.pem")
	next.TLS.PrivateKey = path.Join(next.StateDir, tlsLeafDirectoryName(3), "server-key.pem")
	if next.Validate() != nil {
		t.Fatal("later same-anchor leaf syntax refused")
	}
	for _, name := range []string{"tls-anchor-0-leaf-publication.json", "tls-anchor-1-leaf-publication.json", "tls-anchor-02-leaf-publication.json", "../tls-anchor-2-leaf-publication.json", "tls-anchor-2-leaf-publication.json/other", "tls-anchor-18446744073709551616-leaf-publication.json"} {
		if anchorLeafJournalName(name) {
			t.Fatal("non-canonical low-level leaf name admitted", name)
		}
	}
	if !anchorLeafJournalName(tlsLeafJournalName(next)) || tlsLeafJournalName(before) != tlsLeafPublicationFile {
		t.Fatal("leaf namespace changed legacy scope")
	}
}
