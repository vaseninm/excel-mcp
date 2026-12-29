//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"strings"
	"testing"
)

func TestExpiredAnchorPublicationCodecRejectsUnknownFieldsInvalidProofsAndSecretData(t *testing.T) {
	state, _, now := expiredAnchorPublicationFixture(t)
	session, preview, digest := beginExpiredAnchorPublication(t, state, now)
	if result, err := StageApprovedExpiredAnchor(context.Background(), state, session, maintenanceChildChoice(preview.PlanID, digest)); err != nil || !result.BundleCommitted {
		t.Fatal(err)
	}
	record, _, err := readTLSAnchorPublication(state)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(record)
	if strings.Contains(string(raw), "BEGIN ") || strings.Contains(string(raw), "PRIVATE KEY") || strings.Contains(string(raw), "ssl-trust") {
		t.Fatal("receipt leaked secrets or fabricated trust")
	}
	for _, malformed := range []string{string(raw) + "{}", strings.Replace(string(raw), `"version":1`, `"unexpected":true,"version":1`, 1),
		strings.Replace(string(raw), `"source":{`, `"source":{"unexpected":true,`, 1), strings.Repeat(" ", MaxDocumentBytes+1) + string(raw)} {
		var rejected tlsAnchorPublication
		if decode(strings.NewReader(malformed), &rejected) == nil {
			t.Fatal("strict bounded receipt parser accepted unknown/trailing data")
		}
	}
	for name, mutate := range map[string]func(*tlsAnchorPublication){
		"version":                func(r *tlsAnchorPublication) { r.Version++ },
		"unknown-phase":          func(r *tlsAnchorPublication) { r.Phase = EffectUnknown },
		"source-stamp":           func(r *tlsAnchorPublication) { r.SourceStamp.SHA256 = strings.Repeat("a", 64) },
		"initial-stamp":          func(r *tlsAnchorPublication) { r.InitialStamp.SHA256 = strings.Repeat("a", 64) },
		"source-not-committed":   func(r *tlsAnchorPublication) { r.Source.Phase = EffectIntent },
		"foreign-installation":   func(r *tlsAnchorPublication) { r.Info.InstallationID = strings.Repeat("a", 32) },
		"same-fingerprint":       func(r *tlsAnchorPublication) { r.Info.CAFingerprint = r.Previous.Fingerprint },
		"old-anchor-still-valid": func(r *tlsAnchorPublication) { r.CreatedAt = r.Previous.NotAfter.Add(-1) },
		"wrong-user":             func(r *tlsAnchorPublication) { r.Previous.UserID++ },
		"broad-purpose":          func(r *tlsAnchorPublication) { r.Previous.Purpose = "all" },
		"foreign-hostname":       func(r *tlsAnchorPublication) { r.Previous.Hostname = "localhost" },
		"old-CA-path": func(r *tlsAnchorPublication) {
			r.Previous.Certificate.Path = path.Join(r.Source.Runtime.StateDir, "foreign/ca.pem")
		},
		"wrong-generation":      func(r *tlsAnchorPublication) { r.Generation++ },
		"missing-directory":     func(r *tlsAnchorPublication) { r.Directory = nil },
		"unsafe-directory-mode": func(r *tlsAnchorPublication) { r.Directory.Mode = 0o777 },
		"hash-only-file":        func(r *tlsAnchorPublication) { p := r.Files["ca.pem"]; p.Identity = ""; r.Files["ca.pem"] = p },
		"wrong-desired-file":    func(r *tlsAnchorPublication) { r.Desired["server-key.pem"] = strings.Repeat("a", 64) },
		"unsafe-file-mode":      func(r *tlsAnchorPublication) { p := r.Files["ca-key.pem"]; p.Mode = 0o644; r.Files["ca-key.pem"] = p },
		"reused-file-inode": func(r *tlsAnchorPublication) {
			p := r.Files["server-key.pem"]
			p.Identity = r.Files["ca.pem"].Identity
			r.Files["server-key.pem"] = p
		},
		"missing-file":         func(r *tlsAnchorPublication) { delete(r.Files, "server-key.pem") },
		"unknown-file":         func(r *tlsAnchorPublication) { r.Files["auth-key.pem"] = r.Files["ca.pem"] },
		"out-of-order-partial": func(r *tlsAnchorPublication) { r.Phase = EffectIntent; delete(r.Files, "ca.pem") },
	} {
		t.Run(name, func(t *testing.T) {
			var changed tlsAnchorPublication
			if decode(bytes.NewReader(raw), &changed) != nil {
				t.Fatal("clone receipt")
			}
			mutate(&changed)
			if changed.Validate(state.platform) == nil {
				t.Fatal("invalid immutable receipt accepted")
			}
		})
	}
}

func TestExpiredAnchorPublicationRechecksNativeConsentSourceAndStagingAtCheckpoints(t *testing.T) {
	for _, issue := range []string{"expiry-before-native-mkdir", "expiry-before-native-publish", "expiry-before-file", "cancel-before-file", "old-CA-after-file", "receipt-before-file", "extra-staged-file", "staged-file-replaced", "late-commit-expiry", "late-commit-source"} {
		t.Run(issue, func(t *testing.T) {
			state, before, now := expiredAnchorPublicationFixture(t)
			session, preview, digest := beginExpiredAnchorPublication(t, state, now)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			changed := false
			session.native.checkpoint = func(point string) error {
				if changed {
					return nil
				}
				trigger := "before-file"
				if issue == "expiry-before-native-mkdir" {
					trigger = "before-native-mkdir"
				}
				if issue == "expiry-before-native-publish" {
					trigger = "before-native-publish"
				}
				if issue == "old-CA-after-file" {
					trigger = "native-file:ca.pem"
				}
				if issue == "staged-file-replaced" {
					trigger = "before-publish"
				}
				if strings.HasPrefix(issue, "late-commit") {
					trigger = "committed"
				}
				if point != trigger {
					return nil
				}
				changed = true
				switch issue {
				case "expiry-before-file", "expiry-before-native-mkdir", "expiry-before-native-publish", "late-commit-expiry":
					*now = preview.ExpiresAt
				case "cancel-before-file":
					cancel()
				case "old-CA-after-file", "late-commit-source":
					repairReplaceFixture(t, before.Runtime.TLS.CA)
				case "receipt-before-file":
					repairReplaceFixture(t, path.Join(before.Runtime.StateDir, tlsAnchorPublicationFile))
				case "extra-staged-file":
					writeFixture(t, path.Join(before.Runtime.StateDir, tlsAnchorStageDirectory, "foreign-file"), []byte("preserve"))
				case "staged-file-replaced":
					repairReplaceFixture(t, path.Join(before.Runtime.StateDir, tlsAnchorStageDirectory, "server-key.pem"))
				}
				return nil
			}
			result, err := StageApprovedExpiredAnchor(ctx, state, session, maintenanceChildChoice(preview.PlanID, digest))
			late := strings.HasPrefix(issue, "late-commit")
			if err == nil || !changed || result.BundleCommitted != late || result.BundlePending == late {
				t.Fatal("changed source/consent ignored or misleading result", result, err)
			}
			current, err := state.Load()
			if err != nil || current.Runtime != before.Runtime {
				t.Fatal("failure selected new runtime", err)
			}
			if !late {
				if exists, _, err := session.native.files.presence(); err == nil && exists {
					t.Fatal("refusal published immutable directory")
				}
			}
		})
	}
}
