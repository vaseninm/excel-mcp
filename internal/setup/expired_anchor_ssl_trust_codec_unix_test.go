//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestExpiredAnchorSSLTrustStrictReceiptCodecAndNativeHistoryBinding(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac trust dispatch gate")
	}
	state, before, now := anchorSSLHistoryFixture(t)
	session, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	_ = installAnchorSSLHelperFixture(t, session)
	if result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, session, anchorSSLChoice(preview, sha)); err != nil || !result.TrustCommitted {
		t.Fatal(err)
	}
	publication, _, _ := readTLSAnchorPublication(state)
	record, stamp, err := readAnchorSSLTrustRecord(state, publication)
	if err != nil {
		t.Fatal(err)
	}
	valid, _ := json.Marshal(record)
	for _, issue := range []string{"unknown-field", "duplicate", "case-alias", "oversized", "version", "phase", "wrong-anchor", "publication-hash", "deadline", "acknowledgement", "missing-after", "missing-ack-time", "late-ack-time", "old-leaf-proof", "old-journal-hash", "old-journal-native-identity", "publication-native-metadata"} {
		t.Run(issue, func(t *testing.T) {
			var changed tlsAnchorSSLTrustRecord
			if decode(bytes.NewReader(valid), &changed) != nil {
				t.Fatal("canonical retained history failed codec")
			}
			var raw []byte
			switch issue {
			case "unknown-field":
				raw = append([]byte(`{"execute":"foreign",`), valid[1:]...)
			case "duplicate":
				raw = append([]byte(`{"version":1,`), valid[1:]...)
			case "case-alias":
				raw = bytes.Replace(valid, []byte(`"version":`), []byte(`"Version":`), 1)
			case "oversized":
				raw = append(bytes.Repeat([]byte(" "), MaxDocumentBytes), valid...)
			case "version":
				changed.Version++
			case "phase":
				changed.Effect.Phase = "active"
			case "wrong-anchor":
				changed.Effect.Target = publication.Previous
			case "publication-hash":
				changed.Publication.SHA256 = strings.Repeat("a", 64)
			case "deadline":
				changed.ExpiresAt = changed.ExpiresAt.Add(time.Second)
			case "acknowledgement":
				changed.NoConcurrentTrustEdits = false
			case "missing-after":
				changed.Effect.After = nil
			case "missing-ack-time":
				changed.AcknowledgedAt = nil
			case "late-ack-time":
				changed.AcknowledgedAt = &changed.ExpiresAt
			case "old-leaf-proof":
				changed.PreviousLeafProof.SHA256 = strings.Repeat("a", 64)
			case "old-journal-hash":
				changed.PreviousJournal.Stamp.SHA256 = strings.Repeat("a", 64)
			case "old-journal-native-identity":
				changed.PreviousJournal.Stamp.Identity = "foreign:native-journal"
			case "publication-native-metadata":
				changed.Publication.MetadataSHA256 = strings.Repeat("a", 64)
			}
			if raw == nil {
				raw, _ = json.Marshal(changed)
			}
			if issue == "oversized" {
				prior := maintenanceFixtureTree(t, state.platform.HomeDir)
				var rejected tlsAnchorSSLTrustRecord
				if decode(bytes.NewReader(raw), &rejected) == nil || state.directory.Publish(tlsAnchorSSLTrustFile, raw, &stamp) == nil {
					t.Fatal("oversized history bypassed codec/private publication boundary")
				}
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
				return
			}
			if err := state.directory.Publish(tlsAnchorSSLTrustFile, raw, &stamp); err != nil {
				t.Fatal("fixture receipt substitution", err)
			}
			file, err := state.directory.Read(tlsAnchorSSLTrustFile)
			if err != nil {
				t.Fatal(err)
			}
			stamp = file.Stamp
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			fresh, _, _, err := BeginExpiredAnchorSSLTrustReconciliation(context.Background(), state, func() time.Time { return *now }, nil)
			if err == nil || fresh != nil {
				t.Fatal("unproven retained receipt became native capability", issue)
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			current, err := state.Load()
			if err != nil || !reflect.DeepEqual(current, before) {
				t.Fatal("invalid receipt changed active installation", err)
			}
			if err := state.directory.Publish(tlsAnchorSSLTrustFile, valid, &stamp); err != nil {
				t.Fatal("restore fixture receipt", err)
			}
			_, stamp, err = readAnchorSSLTrustRecord(state, publication)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestExpiredAnchorSSLTrustPublicationCheckpointsRevalidateBeforeEveryNativeWrite(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native Mac trust dispatch gate")
	}
	for _, point := range []string{"receipt-prepared", "trust-intent", "before-native-apply_ssl", "native-trust-verified", "trust-committed"} {
		t.Run(point, func(t *testing.T) {
			state, _, now := anchorTrustReviewFixture(t)
			session, preview, sha, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return *now }, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			helper := installAnchorSSLHelperFixture(t, session)
			changed := false
			session.native.checkpoint = func(at string) error {
				if at == point && !changed {
					changed = true
					repairReplaceFixture(t, path.Join(state.platform.ConfigDir, "excel-live-mcp", tlsAnchorPublicationFile))
				}
				return nil
			}
			result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, session, anchorSSLChoice(preview, sha))
			if err == nil || !changed || helper.writes > 1 {
				t.Fatal("checkpoint source substitution accepted or replayed", result, err)
			}
			if point == "receipt-prepared" || point == "trust-intent" || point == "before-native-apply_ssl" {
				if helper.writes != 0 || result.TrustCommitted {
					t.Fatal("changed source reached native write")
				}
			} else if helper.writes != 1 || result.TrustCommitted != (point == "trust-committed") {
				t.Fatal("late receipt truth was lost")
			}
		})
	}
}
