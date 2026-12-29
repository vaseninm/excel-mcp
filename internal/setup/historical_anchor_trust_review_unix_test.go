//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type historicalAnchorReviewHelper struct {
	t             *testing.T
	facts         historicalAnchorTrustFacts
	old           MacTrustObservation
	current       MacTrustObservation
	oldCalls      int
	newCalls      int
	beforeObserve func(TrustTarget)
}

func (helper *historicalAnchorReviewHelper) run(ctx context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
	helper.t.Helper()
	var request macTrustRequest
	if ctx == nil || ctx.Err() != nil || applying || executable != helper.facts.proofs.Helper.Path ||
		json.Unmarshal(raw, &request) != nil || request.Action != "observe" || request.Before != nil || request.Consent != nil || request.RemovalConsent != nil ||
		bytes.Contains(raw, []byte("PRIVATE KEY")) || contentDigest(request.CA) != request.Target.Fingerprint || len(request.Leaf) == 0 {
		helper.t.Fatal("historical review expanded native authority")
	}
	if helper.beforeObserve != nil {
		helper.beforeObserve(request.Target)
	}
	var observed MacTrustObservation
	switch request.Target {
	case helper.facts.oldTarget:
		helper.oldCalls++
		if !bytes.Equal(request.CA, helper.facts.oldCA) || !bytes.Equal(request.Leaf, helper.facts.oldLeaf) {
			helper.t.Fatal("old trust was rebound to replacement certificate")
		}
		observed = helper.old
	case helper.facts.newTarget:
		helper.newCalls++
		if !bytes.Equal(request.CA, helper.facts.newCA) || !bytes.Equal(request.Leaf, helper.facts.newLeaf) {
			helper.t.Fatal("replacement did not use current leaf")
		}
		observed = helper.current
	default:
		helper.t.Fatal("unproved trust target")
	}
	return json.Marshal(macTrustResponse{Version: ModelVersion, Status: "ok", Observation: &observed})
}

func historicalAnchorReviewFixture(t *testing.T, start bool) (Platform, Snapshot, *historicalAnchorReviewHelper, historicalAnchorTrustBoundary, *firstStartLaunchdFixture) {
	t.Helper()
	platform, selected, _, boundary := anchorServiceFixture(t)
	launchd := boundary.launchd.(*firstStartLaunchdFixture)
	if start {
		var requests atomic.Int32
		launchd.start = anchorStartLocalRelay(t, platform, selected.Runtime, &requests)
		session, preview, sha := beginAnchorServiceFixture(t, platform, boundary, func() time.Time { return time.Now().UTC() })
		result, err := StartApprovedSelectedAnchorService(context.Background(), session, anchorStartChoice(preview, sha))
		if err != nil || !result.ServiceReady || !result.StartCommitted || !result.ListenerConsumed {
			t.Fatal("replacement start", err)
		}
	}
	facts, err := captureHistoricalAnchorTrust(context.Background(), platform, time.Now().UTC())
	if err != nil {
		t.Fatal("historical capture", err)
	}
	helper := historicalAnchorReviewHelperFor(t, facts)
	return platform, selected, helper, historicalAnchorTrustBoundary{service: launchd, run: helper.run}, launchd
}

func historicalAnchorReviewHelperFor(t *testing.T, facts historicalAnchorTrustFacts) *historicalAnchorReviewHelper {
	t.Helper()
	old := macTrustedObservation(facts.oldTarget)
	old.Proof, old.SystemSSLVerified = *facts.oldEffect.After, false // Expired CA is NOT current readiness.
	old.Proof.NarrowSSL = false
	current := macTrustedObservation(facts.newTarget)
	current.Proof = *facts.ssl.Effect.After
	current.Proof.NarrowSSL = false
	return &historicalAnchorReviewHelper{t: t, facts: facts, old: old, current: current}
}

func TestHistoricalAnchorSSLReviewProvesArchivedOwnershipAndReplacementWithoutEffects(t *testing.T) {
	platform, selected, helper, boundary, launchd := historicalAnchorReviewFixture(t, true)
	before := maintenanceFixtureTree(t, platform.HomeDir)
	review, err := observeHistoricalAnchorSSLTrust(context.Background(), platform, boundary)
	if err != nil || !review.ReplacementSSLVerified || !review.ReplacementServiceVerified || review.Item.State != "owned-ssl-record" ||
		review.Scope != "historical-anchor-ssl-removal-review-only" || review.InstallationID != selected.Runtime.InstallationID || review.Generation != selected.Runtime.Generation ||
		review.Item.Path != helper.facts.oldTarget.Certificate.Path || review.Item.Fingerprint != helper.facts.oldTarget.Fingerprint ||
		review.ReplacementFingerprint != helper.facts.newTarget.Fingerprint || review.Item.Path == selected.Runtime.TLS.CA ||
		!review.Item.NotAfter.Equal(helper.facts.oldTarget.NotAfter) || !review.Item.NotAfter.Before(review.ObservedAt) || helper.oldCalls != 2 || helper.newCalls != 2 || launchd.bootstraps != 1 {
		t.Fatal("historical review", review, helper.oldCalls, helper.newCalls, err)
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, before)
	raw, err := json.Marshal(review)
	if err != nil || bytes.Contains(raw, []byte("PRIVATE KEY")) || bytes.Contains(raw, []byte("record_identity")) || bytes.Contains(raw, []byte("record_sha256")) ||
		bytes.Contains(raw, []byte("certificate_identity")) || bytes.Contains(raw, []byte("rules")) || bytes.Contains(raw, []byte("runtime_sha256")) || bytes.Contains(raw, []byte("journal")) {
		t.Fatal("private history escaped display")
	}
	review.Item.Fingerprint, review.ReplacementSSLVerified = strings.Repeat("f", 64), false
	repeated, err := observeHistoricalAnchorSSLTrust(context.Background(), platform, boundary)
	if err != nil || repeated.Item.Fingerprint != helper.facts.oldTarget.Fingerprint || !repeated.ReplacementSSLVerified {
		t.Fatal("display metadata became authority", err)
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, before)
}

func TestHistoricalAnchorSSLReviewKeepsMissingEditedOrBroadOldEntriesForReview(t *testing.T) {
	platform, _, helper, boundary, launchd := historicalAnchorReviewFixture(t, true)
	old := helper.old
	for _, mode := range []string{"certificate-missing", "record-missing", "certificate-reimported", "record-edited", "broad-rule", "additional-rule", "foreign-domain"} {
		t.Run(mode, func(t *testing.T) {
			helper.old = old
			want := "review-required"
			switch mode {
			case "certificate-missing":
				helper.old.Proof, helper.old.Rules = TrustProof{}, nil
				want = "certificate-missing"
			case "record-missing":
				helper.old.Proof.RecordPresent, helper.old.Proof.RecordIdentity, helper.old.Proof.RecordSHA256 = false, "", ""
				helper.old.Rules = nil
				want = "record-missing"
			case "certificate-reimported":
				helper.old.Proof.CertificateIdentity = "native:other-import"
			case "record-edited":
				helper.old.Proof.RecordSHA256 = strings.Repeat("a", 64)
			case "broad-rule":
				helper.old.Rules = append([]MacTrustRule(nil), helper.old.Rules...)
				helper.old.Rules[0].OtherConstraints = true
			case "additional-rule":
				helper.old.Rules = append(append([]MacTrustRule(nil), helper.old.Rules...), MacTrustRule{Policy: "unsupported"})
			case "foreign-domain":
				helper.old.ForeignDomainRecord = true
			}
			before := maintenanceFixtureTree(t, platform.HomeDir)
			review, err := observeHistoricalAnchorSSLTrust(context.Background(), platform, boundary)
			if mode == "foreign-domain" {
				if err == nil || review.Item.State == "owned-ssl-record" {
					t.Fatal("foreign domain accepted")
				}
			} else if err != nil || review.Item.State != want || !review.ReplacementServiceVerified || !review.ReplacementSSLVerified {
				t.Fatal("old record adopted or hidden", review, err)
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, before)
			if launchd.bootstraps != 1 {
				t.Fatal("review started service")
			}
		})
	}
}

type historicalIdentityFixture struct {
	identity RelayIdentity
	err      error
	before   func()
}

func (fixture historicalIdentityFixture) Verify(context.Context, RuntimeConfig) (RelayIdentity, error) {
	if fixture.before != nil {
		fixture.before()
	}
	return fixture.identity, fixture.err
}

func TestHistoricalAnchorSSLReviewRequiresActualReplacementAndFreshProtectedProofs(t *testing.T) {
	for _, mode := range []string{"unloaded", "loaded-no-pid", "wrong-pid", "wrong-generation", "identity-error", "ssl-not-effective", "ssl-record-edited", "helper-inode", "owner-inode", "plist-inode", "cancelled", "clock-back", "late-old-record", "late-job-pid", "late-new-ssl", "late-final-job-pid"} {
		t.Run(mode, func(t *testing.T) {
			platform, selected, helper, boundary, launchd := historicalAnchorReviewFixture(t, false)
			// Only negative tests inject an identity; positive tests above use the
			// actual current-clock owner-authenticated HTTPS verifier and live FD.
			launchd.status = ServiceObservation{Loaded: true, ProcessID: os.Getpid()}
			identity := historicalIdentityFixture{identity: RelayIdentity{InstallationID: selected.Runtime.InstallationID, Generation: selected.Runtime.Generation, Origin: selected.Runtime.Origin, ProcessID: os.Getpid()}}
			ctx := context.Background()
			switch mode {
			case "unloaded":
				launchd.status = ServiceObservation{}
			case "loaded-no-pid":
				launchd.status.ProcessID = 0
			case "wrong-pid":
				identity.identity.ProcessID++
			case "wrong-generation":
				identity.identity.Generation++
			case "identity-error":
				identity.err = errors.New("unavailable")
			case "ssl-not-effective":
				helper.current.SystemSSLVerified = false
			case "ssl-record-edited":
				helper.current.Proof.RecordSHA256 = strings.Repeat("b", 64)
			case "helper-inode", "owner-inode", "plist-inode":
				filename := helper.facts.proofs.Helper.Path
				if mode == "owner-inode" {
					filename = path.Join(selected.Runtime.StateDir, "auth/pairing.json")
				} else if mode == "plist-inode" {
					filename = helper.facts.agent.Path
				}
				identity.before = func() {
					data, err := os.ReadFile(filename)
					info, statErr := os.Stat(filename)
					if err != nil || statErr != nil || os.Rename(filename, filename+".isolated-old") != nil {
						t.Fatal("fixture replacement", err)
					}
					if os.WriteFile(filename, data, info.Mode().Perm()) != nil {
						t.Fatal("fixture replacement write")
					}
				}
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "clock-back":
				now := time.Now().UTC()
				boundary.clock = func() time.Time { now = now.Add(-time.Second); return now }
			case "late-old-record":
				identity.before = func() { helper.old.Proof.RecordSHA256 = strings.Repeat("c", 64) }
			case "late-job-pid":
				identity.before = func() { launchd.status.ProcessID++ }
			case "late-new-ssl":
				helper.beforeObserve = func(target TrustTarget) {
					if target == helper.facts.oldTarget && helper.oldCalls == 1 {
						helper.current.SystemSSLVerified = false
					}
				}
			case "late-final-job-pid":
				helper.beforeObserve = func(target TrustTarget) {
					if target == helper.facts.newTarget && helper.newCalls == 1 {
						launchd.status.ProcessID++
					}
				}
			}
			boundary.verifier = identity
			before := maintenanceFixtureTree(t, platform.HomeDir)
			review, err := observeHistoricalAnchorSSLTrust(ctx, platform, boundary)
			if err == nil || review.ReplacementSSLVerified || review.ReplacementServiceVerified || review.Item.State == "owned-ssl-record" || launchd.bootstraps != 0 {
				t.Fatal("invalid replacement accepted", review, err)
			}
			if !strings.HasSuffix(mode, "-inode") {
				assertMaintenanceFixtureTree(t, platform.HomeDir, before)
			} else {
				after := maintenanceFixtureTree(t, platform.HomeDir)
				for name, original := range before {
					if name == helper.facts.proofs.Helper.Path || mode == "owner-inode" && name == path.Join(selected.Runtime.StateDir, "auth/pairing.json") || mode == "plist-inode" && name == helper.facts.agent.Path {
						continue
					}
					actual := after[name]
					if actual.info == nil || !os.SameFile(original.info, actual.info) || !reflect.DeepEqual(original.data, actual.data) {
						t.Fatal("review changed unrelated file", name)
					}
				}
			}
		})
	}
}

func TestHistoricalAnchorSSLReviewDoesNotBindOrChangeExpiredReplacement(t *testing.T) {
	platform, selected, _, boundary, _ := historicalAnchorReviewFixture(t, false)
	boundary.clock = func() time.Time { return time.Now().UTC().Add(TLSLeafValidity) }
	before := maintenanceFixtureTree(t, platform.HomeDir)
	if _, err := observeHistoricalAnchorSSLTrust(context.Background(), platform, boundary); err == nil {
		t.Fatal("historical certificate time substituted for replacement validity")
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, before)
	listener, err := net.Listen("tcp4", selected.Runtime.Listen)
	if err != nil {
		t.Fatal("read-only review retained a bind", err)
	}
	_ = listener.Close()
}

func TestHistoricalAnchorSSLReviewUsesRenewedSelectedLeafAndRetainsOldDispatchScope(t *testing.T) {
	// Keep the replacement anchor valid but make its initial leaf due now. No
	// TLS verifier, helper evaluation or active certificate uses a past clock.
	state, _, selection, preview, sha, _, _, _ := anchorSelectionFixtureAt(t, time.Now().UTC().Add(-(365+26)*24*time.Hour-2*time.Minute), true)
	selected, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, selection, anchorSelectionChoice(preview, sha))
	if err != nil {
		t.Fatal("selection", err)
	}
	platform := state.platform
	_ = state.Close()
	old, err := captureHistoricalAnchorTrust(context.Background(), platform, time.Now().UTC())
	if err != nil {
		t.Fatal("before renewal", err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	store, _ := NewPrivateTLSLeafStore(state)
	material, err := store.Renew(time.Now().UTC(), nil)
	clearTLSMaterial(material)
	if err != nil {
		t.Fatal("selected-root renewal", err)
	}
	current, err := state.Load()
	if err != nil || current.Runtime.TLS.AnchorGeneration != selected.Snapshot.Runtime.TLS.AnchorGeneration || current.Runtime.TLS.LeafGeneration == 0 {
		t.Fatal("renewed scope", err)
	}
	_ = state.Close()
	facts, err := captureHistoricalAnchorTrust(context.Background(), platform, time.Now().UTC())
	if err != nil || !bytes.Equal(facts.oldCA, old.oldCA) || !bytes.Equal(facts.oldLeaf, old.oldLeaf) || !reflect.DeepEqual(facts.oldEffect, old.oldEffect) ||
		!bytes.Equal(facts.newCA, old.newCA) || bytes.Equal(facts.newLeaf, old.newLeaf) {
		t.Fatal("leaf change rebound or forgot old dispatch", err)
	}
	helper := historicalAnchorReviewHelperFor(t, facts)
	listener, err := net.Listen("tcp4", current.Runtime.Listen)
	if err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	pid, err := serveAnchorFixtureTLS(t, listener, platform, current.Runtime, &requests)
	if err != nil {
		t.Fatal(err)
	}
	launchd := &firstStartLaunchdFixture{status: ServiceObservation{Loaded: true, ProcessID: pid}}
	before := maintenanceFixtureTree(t, platform.HomeDir)
	review, err := observeHistoricalAnchorSSLTrust(context.Background(), platform, historicalAnchorTrustBoundary{service: launchd, run: helper.run})
	if err != nil || !review.ReplacementSSLVerified || !review.ReplacementServiceVerified || review.Item.State != "owned-ssl-record" ||
		review.Generation != current.Runtime.Generation || requests.Load() == 0 || launchd.bootstraps != 0 {
		t.Fatal("renewed replacement review", review, err)
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, before)
}

func TestHistoricalAnchorSSLReviewNeverRecreatesMissingPrivateDirectories(t *testing.T) {
	for _, relative := range []string{"auth", "recovery", "auth/bootstrap"} {
		t.Run(relative, func(t *testing.T) {
			platform, selected, helper, boundary, launchd := historicalAnchorReviewFixture(t, false)
			directory := path.Join(selected.Runtime.StateDir, relative)
			if err := os.Rename(directory, directory+".isolated-retained"); err != nil {
				t.Fatal(err)
			}
			before := maintenanceFixtureTree(t, platform.HomeDir)
			if review, err := observeHistoricalAnchorSSLTrust(context.Background(), platform, boundary); err == nil || review.ReplacementSSLVerified || review.ReplacementServiceVerified {
				t.Fatal("missing private prerequisite accepted", err)
			}
			if _, err := os.Lstat(directory); !os.IsNotExist(err) || helper.oldCalls != 0 || helper.newCalls != 0 || launchd.bootstraps != 0 {
				t.Fatal("read-only review recreated or dispatched", err)
			}
			assertMaintenanceFixtureTree(t, platform.HomeDir, before)
		})
	}
}
