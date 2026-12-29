//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

func expiredAnchorCandidateFixture(t *testing.T) (*PrivateState, Snapshot, TLSMaterialInfo, *time.Time) {
	t.Helper()
	platform := statePlatform(t)
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	before, err := state.InitializeJournalled(stateRuntime(platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewPrivateTLSMaterial(state)
	if err != nil {
		t.Fatal(err)
	}
	info, err := store.Initialize(testNow(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"auth", "recovery"} {
		if os.Mkdir(path.Join(before.Runtime.StateDir, folder), 0o700) != nil {
			t.Fatal("fixture keys")
		}
		writeFixture(t, path.Join(before.Runtime.StateDir, folder, "keep-key"), []byte("opaque existing "+folder+" fixture"))
	}
	now := info.CANotAfter
	return state, before, info, &now
}

func TestExpiredAnchorCandidateIsReadOnlyExactFingerprintAndZeroesMemoryOnClose(t *testing.T) {
	state, before, old, now := expiredAnchorCandidateFixture(t)
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	session, preview, digest, err := BeginExpiredAnchorCandidate(context.Background(), state, func() time.Time { return *now }, nil)
	if err != nil || session == nil || !digestValidForAnchorPreview(preview, digest) {
		t.Fatal("expired anchor candidate", err)
	}
	defer session.Close()
	if preview.Scope != "expired-initial-anchor-in-memory-candidate-only" || preview.Generation != before.Runtime.Generation || preview.Origin != before.Runtime.Origin ||
		preview.Previous.Fingerprint != old.CAFingerprint || preview.Candidate.CAFingerprint == old.CAFingerprint ||
		preview.Candidate.LeafNotAfter.Sub(preview.Candidate.LeafNotBefore) != TLSLeafValidity ||
		preview.CandidatePath != path.Join(before.Runtime.StateDir, "tls-anchor-2/ca.pem") || preview.ExpiresAt != preview.CreatedAt.Add(15*time.Minute) {
		t.Fatal("incorrect candidate identity, lifetime or scope")
	}
	material := session.native.material
	if info, err := ValidateTLSMaterial(material, *now); err != nil || info != preview.Candidate {
		t.Fatal("candidate crypto/profile invalid", err)
	}
	// The current runtime model still rejects such a selection until immutable
	// publication + exact SSL consent/history integration exists; JSON is not it.
	unpublished := before.Runtime
	unpublished.TLS.CA = preview.CandidatePath
	if unpublished.Validate() == nil {
		t.Fatal("candidate syntax enabled unproved runtime selection")
	}
	public, _ := json.Marshal(session)
	if strings.Contains(string(public), "BEGIN") || string(public) != `"expired anchor candidate session [PRIVATE KEYS REDACTED]"` {
		t.Fatal("candidate capability/material leaked")
	}
	preview.CandidatePath, preview.Candidate.CAFingerprint = "/foreign/ca.pem", strings.Repeat("a", 64)
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
	current, err := state.Load()
	if err != nil || !reflect.DeepEqual(current, before) {
		t.Fatal("candidate preparation selected a runtime", err)
	}
	for _, raw := range material.files() {
		if len(raw) == 0 {
			t.Fatal("candidate unexpectedly empty before close")
		}
	}
	if session.Close() != nil || !session.native.consumed || session.native.material != nil {
		t.Fatal("candidate close failed")
	}
	for _, raw := range material.files() {
		for _, value := range raw {
			if value != 0 {
				t.Fatal("candidate private material not cleared")
			}
		}
	}
	assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
}

func digestValidForAnchorPreview(preview ExpiredAnchorCandidatePreview, digest string) bool {
	raw, _ := json.Marshal(preview)
	return contentDigest(raw) == digest
}

func TestExpiredAnchorCandidateRefusesUnprovenUnexpiredStaleOrSlowInputsWithoutWrites(t *testing.T) {
	for _, issue := range []string{"unexpired-root", "leaf-expired-only", "CA-replaced", "CA-mode", "receipt-replaced-during-entropy", "pair-replaced-during-entropy", "expiry", "cancelled", "rewind", "entropy", "closed-state", "unsupported"} {
		t.Run(issue, func(t *testing.T) {
			state, before, info, now := expiredAnchorCandidateFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			random := &repairFixtureEntropy{reader: bytes.NewReader(append(bytes.Repeat([]byte{1}, 16), append(bytes.Repeat([]byte{2}, 16), bytes.Repeat([]byte{3}, 16)...)...))}
			clockCalls := 0
			clock := func() time.Time {
				clockCalls++
				if issue == "rewind" && clockCalls == 2 {
					return now.Add(time.Minute)
				}
				return *now
			}
			switch issue {
			case "unexpired-root":
				*now = info.CANotAfter.Add(-time.Second)
			case "leaf-expired-only":
				*now = info.LeafNotAfter.Add(time.Hour)
			case "CA-replaced":
				repairReplaceFixture(t, before.Runtime.TLS.CA)
			case "CA-mode":
				if os.Chmod(before.Runtime.TLS.CA, 0o644) != nil {
					t.Fatal("fixture CA mode")
				}
			case "entropy":
				random.fail = true
			case "closed-state":
				if state.Close() != nil {
					t.Fatal("close fixture state")
				}
			case "unsupported":
				state.platform.OS = "linux"
			case "expiry":
				random.after = func() { *now = info.CANotAfter.Add(15 * time.Minute) }
			case "cancelled":
				cancel()
			case "receipt-replaced-during-entropy", "pair-replaced-during-entropy":
				mutated := false
				random.after = func() {
					if mutated {
						return
					}
					mutated = true
					name := path.Join(before.Runtime.StateDir, tlsInitialFile)
					if issue == "pair-replaced-during-entropy" {
						name = path.Join(before.Runtime.StateDir, initialPublicationFile)
					}
					raw, err := os.ReadFile(name)
					if err != nil || os.Rename(name, path.Join(state.platform.HomeDir, "retained-proof-fixture")) != nil {
						t.Fatal("retain exact proof", err)
					}
					writeFixture(t, name, raw)
				}
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			session, _, _, err := BeginExpiredAnchorCandidate(ctx, state, clock, random)
			if err == nil || session != nil {
				t.Fatal("unsafe/stale candidate exposed")
			}
			if strings.Contains(issue, "during-entropy") {
				// Only the test's own substitution is permitted; compare to the
				// identical replacement snapshot after removing no resources.
				after := maintenanceFixtureTree(t, state.platform.HomeDir)
				for name, node := range prior {
					if path.Base(name) == tlsInitialFile && issue == "receipt-replaced-during-entropy" || path.Base(name) == initialPublicationFile && issue == "pair-replaced-during-entropy" {
						continue
					}
					actual := after[name]
					if !os.SameFile(node.info, actual.info) || !bytes.Equal(node.data, actual.data) {
						t.Fatal("candidate refusal changed unrelated data")
					}
				}
				if len(after) != len(prior)+1 {
					t.Fatal("candidate refusal wrote beyond test substitution")
				}
			} else {
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			}
		})
	}
}
