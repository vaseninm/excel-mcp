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
	"runtime"
	"strings"
	"testing"
	"time"
)

// Full native old-key/trust history + an actually owned canonical plist.
// Every path and process adapter stays inside the temporary fixture.
func anchorSelectionFixture(t *testing.T) (*PrivateState, Snapshot, *ExpiredAnchorSelectionSession, ExpiredAnchorSelectionPreview, string, *anchorSSLHelperFixture, *uninstallFilesServiceFixture, *time.Time) {
	// Selection re-reserves the recorded endpoint after preparing CA history.
	// Give this fixture family an OS-selected endpoint so concurrent suites do
	// not contend for the preferred first-install port during that interval.
	return anchorSelectionFixtureAt(t, testNow(), true)
}

func anchorSelectionFixtureAt(t *testing.T, initialNow time.Time, ephemeral ...bool) (*PrivateState, Snapshot, *ExpiredAnchorSelectionSession, ExpiredAnchorSelectionPreview, string, *anchorSSLHelperFixture, *uninstallFilesServiceFixture, *time.Time) {
	return anchorSelectionFixtureWithHistoryAt(t, initialNow, false, ephemeral...)
}

func anchorSelectionFixtureWithHistoryAt(t *testing.T, initialNow time.Time, serviceHistory bool, ephemeral ...bool) (*PrivateState, Snapshot, *ExpiredAnchorSelectionSession, ExpiredAnchorSelectionPreview, string, *anchorSSLHelperFixture, *uninstallFilesServiceFixture, *time.Time) {
	t.Helper()
	platform, state, before, _, _, target := uninstallTrustFixtureAt(t, initialNow, ephemeral...)
	agent, err := ManagedLaunchAgent(before.Runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path.Dir(agent.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	files, _ := NewLocalLaunchAgentFiles(before.Runtime, platform)
	var file LaunchAgentFile
	if serviceHistory {
		if state.Close() != nil {
			t.Fatal("fixture unlock")
		}
		journal, err := NewPrivateServiceEffectJournal(platform, nil, before)
		if err != nil {
			t.Fatal(err)
		}
		publication, err := InstallJournalledLaunchAgent(context.Background(), before, platform, files, journal, serviceFixtureID, func() time.Time { return initialNow })
		if err != nil {
			t.Fatal("native service-file history", err)
		}
		file = publication.File
		state, err = OpenPrivateState(platform, nil, false)
		if err != nil {
			t.Fatal(err)
		}
	} else {
		plist, _ := LaunchAgentPlist(agent)
		writeFixture(t, agent.Path, plist)
		file, err = files.Read(agent)
		if err != nil {
			t.Fatal(err)
		}
	}
	config, installation := before.Runtime, before.Installation
	config.Generation++
	installation.Generation = config.Generation
	installation.Resources = append(append([]OwnedResource(nil), installation.Resources...), OwnedResource{Kind: ResourceService,
		Stamp: ResourceStamp{Path: agent.Path, Identity: file.Proof.Identity, SHA256: file.Proof.SHA256}})
	raw, _ := json.Marshal(config)
	installation.RuntimeSHA256 = contentDigest(raw)
	before, err = state.PublishJournalled(before, config, installation, initialNow)
	if err != nil {
		t.Fatal("owned service fixture", err)
	}
	leaf, _ := NewPrivateTLSLeafStore(state)
	if _, err := leaf.Renew(target.NotBefore.Add(26*24*time.Hour), nil); err != nil {
		t.Fatal(err)
	}
	before, err = state.Load()
	if err != nil {
		t.Fatal(err)
	}
	now := target.NotAfter
	if state.Close() != nil {
		t.Fatal("fixture unlock")
	}
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: platform, Expected: before.Runtime}, before.Runtime, func() time.Time { return now }, nil)
	if err != nil || registry.Initialize(context.Background()) != nil {
		t.Fatal("enrollment fixture", err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	publication, public, sha := beginExpiredAnchorPublication(t, state, &now)
	if result, err := StageApprovedExpiredAnchor(context.Background(), state, publication, maintenanceChildChoice(public.PlanID, sha)); err != nil || !result.BundleCommitted {
		t.Fatal(err)
	}
	helperPath := path.Join(before.Runtime.AppBundle, "Contents/MacOS", macTrustHelperName)
	if err := os.MkdirAll(path.Dir(helperPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(helperPath, []byte("selection helper fixture, never executed"), 0o700); err != nil {
		t.Fatal(err)
	}
	ssl, sslPreview, sslDigest, err := BeginExpiredAnchorSSLTrust(context.Background(), state, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ssl.Close() })
	writer := installAnchorSSLHelperFixture(t, ssl)
	if result, err := ApplyApprovedExpiredAnchorSSLTrust(context.Background(), state, ssl, anchorSSLChoice(sslPreview, sslDigest)); err != nil || !result.TrustCommitted {
		t.Fatal(err)
	}
	service := &uninstallFilesServiceFixture{agent: agent}
	prior := maintenanceFixtureTree(t, platform.HomeDir)
	session, preview, digest, err := BeginExpiredAnchorSelection(context.Background(), state, service, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal("selection preview", err)
	}
	assertMaintenanceFixtureTree(t, platform.HomeDir, prior)
	t.Cleanup(func() { _ = session.Close() })
	reader := installSelectionHelperFixture(t, session)
	reader.current = writer.current
	return state, before, session, preview, digest, reader, service, &now
}

func installSelectionHelperFixture(t *testing.T, session *ExpiredAnchorSelectionSession) *anchorSSLHelperFixture {
	t.Helper()
	return installAnchorSSLHelperFixture(t, &ExpiredAnchorSSLTrustSession{native: &expiredAnchorSSLTrustState{observer: session.native.observer}})
}

func anchorSelectionChoice(preview ExpiredAnchorSelectionPreview, digest string) ExpiredAnchorSelectionChoice {
	return ExpiredAnchorSelectionChoice{Version: ModelVersion, Action: "select-anchor", PlanID: preview.PlanID, PreviewSHA256: digest,
		Fingerprint: preview.SelectedFingerprint, ApproveSelection: true}
}

func TestExpiredAnchorSelectionPublishesExactPairPreservingHistoricalAuthorityAndKeys(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac observation gate")
	}
	state, before, session, preview, sha, helper, service, now := anchorSelectionFixture(t)
	prior := maintenanceFixtureTree(t, state.platform.HomeDir)
	choice := anchorSelectionChoice(preview, sha)
	preview.SelectedFingerprint, preview.Origin, preview.ExpiresAt = strings.Repeat("f", 64), "https://foreign", preview.ExpiresAt.AddDate(1, 0, 0)
	encoded, _ := json.Marshal(session)
	if string(encoded) != `"expired anchor selection session [INTERNAL]"` {
		t.Fatal("capability exposed")
	}
	var points []string
	session.native.checkpoint = func(point string) error {
		points = append(points, point)
		if session.native.lease != nil {
			listener, err := net.Listen("tcp4", before.Runtime.Listen)
			if listener != nil {
				_ = listener.Close()
			}
			if err == nil {
				t.Fatal("lost reserved endpoint at", point)
			}
		}
		return nil
	}
	result, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, session, choice)
	if err != nil || !result.SelectionCommitted || result.SelectionPending || !result.WaitingRestart || result.Cancelled {
		t.Fatal("selection", result, points, err)
	}
	if helper.writes != 0 || helper.calls < 10 || service.calls != 2*helper.calls {
		t.Fatal("missing fresh read-only prerequisites", helper.calls, service.calls, helper.writes)
	}
	current := result.Snapshot
	if current.Runtime.Generation != before.Runtime.Generation+1 || current.Runtime.TLS.AnchorGeneration != current.Runtime.Generation || current.Runtime.Listen != before.Runtime.Listen || current.Runtime.Origin != before.Runtime.Origin || current.Installation.State != StateWaitingRestart {
		t.Fatal("wrong selected scope")
	}
	after := maintenanceFixtureTree(t, state.platform.HomeDir)
	for name, old := range prior {
		if name == path.Join(before.Runtime.StateDir, runtimeFile) || name == path.Join(before.Runtime.StateDir, installationFile) || name == path.Join(before.Runtime.StateDir, initialPublicationFile) {
			continue
		}
		actual := after[name]
		if actual.info == nil || !os.SameFile(old.info, actual.info) || !bytes.Equal(old.data, actual.data) || old.info.Mode() != actual.info.Mode() {
			t.Fatal("changed retained resource", name)
		}
	}
	if len(after) != len(prior)+1 {
		t.Fatal("unrelated writes", len(after)-len(prior))
	}
	if session.native.lease.listener != nil {
		t.Fatal("lease retained after handoff result")
	}
	journal, err := readAnchorEffectJournalLocked(state, current)
	if err != nil || journal == nil || len(journal.Journal.Trusts) != 1 || journal.Journal.Trusts[0].Target.Certificate.Path != before.Runtime.TLS.CA {
		t.Fatal("old dispatch rebound", err)
	}
	if _, err := LoadManagedRuntime(path.Join(before.Runtime.StateDir, runtimeFile), state.platform, nil, RuntimeServe); err == nil {
		t.Fatal("installation lock should block a second open")
	}
	copy := *session
	if _, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, &copy, choice); err == nil {
		t.Fatal("copied approval replayed")
	}
	if _, _, _, err := BeginExpiredAnchorSelection(context.Background(), state, service, func() time.Time { return *now }, nil); err == nil {
		t.Fatal("committed root replayed as fresh selection")
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	for _, purpose := range []RuntimeUse{RuntimeServe, RuntimeMCP, RuntimeDoctor, RuntimeIdentity} {
		loaded, err := LoadManagedRuntime(path.Join(before.Runtime.StateDir, runtimeFile), state.platform, nil, purpose)
		if err != nil || loaded.Config != current.Runtime {
			t.Fatal("selected runtime", purpose, err)
		}
	}
}

func TestExpiredAnchorSelectionRefusesChangedConsentProofsLoadedServiceAndOccupiedPortWithoutWrites(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac observation gate")
	}
	for _, issue := range []string{"fingerprint", "digest", "plan", "cancel", "closed", "expiry", "owner", "keyring", "enrollment", "plist", "SSL-receipt", "SSL-native", "SSL-not-effective", "loaded-PID", "loaded-no-PID", "service-error", "occupied-port", "cancel-during-native", "expiry-during-native"} {
		t.Run(issue, func(t *testing.T) {
			state, before, session, preview, sha, helper, service, now := anchorSelectionFixture(t)
			choice := anchorSelectionChoice(preview, sha)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch issue {
			case "fingerprint":
				choice.Fingerprint = preview.PreviousFingerprint
			case "digest":
				choice.PreviewSHA256 = session.native.ssl.Effect.RuntimeSHA256
			case "plan":
				choice.PlanID = session.native.ssl.PlanID
			case "cancel":
				choice.Action, choice.ApproveSelection = "cancel", false
			case "closed":
				_ = session.Close()
			case "expiry":
				*now = preview.ExpiresAt
			case "owner":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "auth/pairing.json"))
			case "keyring":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json"))
			case "enrollment":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile))
			case "plist":
				repairReplaceFixture(t, service.agent.Path)
			case "SSL-receipt":
				repairReplaceFixture(t, path.Join(before.Runtime.StateDir, tlsAnchorSSLTrustFile))
			case "SSL-native":
				helper.current.Proof.RecordIdentity = "substituted:SSL"
			case "SSL-not-effective":
				helper.current.SystemSSLVerified = false
			case "loaded-PID":
				service.value = ServiceObservation{Loaded: true, ProcessID: 42}
			case "loaded-no-PID":
				service.value.Loaded = true
			case "service-error":
				service.err = ErrServiceUnavailable
			case "occupied-port":
				listener, err := net.Listen("tcp4", before.Runtime.Listen)
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
			case "cancel-during-native":
				helper.onCall = func(macTrustRequest) { cancel() }
			case "expiry-during-native":
				helper.onCall = func(macTrustRequest) { *now = preview.ExpiresAt }
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			result, err := ApplyApprovedExpiredAnchorSelection(ctx, state, session, choice)
			if issue == "cancel" {
				if err != nil || !result.Cancelled {
					t.Fatal("cancel", err)
				}
			} else if err == nil {
				t.Fatal("unproven prerequisite accepted", issue)
			}
			if strings.HasPrefix(issue, "loaded-") && !errors.Is(err, ErrServiceRepair) {
				t.Fatal("loaded service not manual review", err)
			}
			if issue == "occupied-port" && !errors.Is(err, ErrEndpointRepair) {
				t.Fatal("occupied installed endpoint did not require repair", err)
			}
			if result.SelectionCommitted || helper.writes != 0 {
				t.Fatal("unapproved side effect")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
		})
	}
}

func TestExpiredAnchorSelectionExactContinuationAcrossPrivateCheckpoints(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac observation gate")
	}
	for _, point := range []string{"selection:receipt-published", "selection:pair-intent", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:prepared", "pair:installation.json:after", "pair:commit:before", "pair:commit:after"} {
		t.Run(point, func(t *testing.T) {
			state, before, session, preview, sha, _, service, now := anchorSelectionFixture(t)
			reached := false
			session.native.checkpoint = func(actual string) error {
				if actual == point {
					reached = true
					return ErrStateDurability
				}
				return nil
			}
			result, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, session, anchorSelectionChoice(preview, sha))
			if !reached || !errors.Is(err, ErrStateDurability) || result.SelectionCommitted {
				t.Fatal("exact failure checkpoint not reached", point, reached, err)
			}
			recordFile, err := state.directory.Read(tlsAnchorSelectionFile)
			if err != nil {
				t.Fatal(err)
			}
			if point != "selection:receipt-published" && point != "pair:commit:after" {
				if _, err := state.Load(); err == nil {
					t.Fatal("pending root ordinary load succeeded")
				}
				if _, err := state.ResumePrivatePublication(*now); err == nil {
					t.Fatal("generic recovery gained root authority")
				}
			}
			*now = now.Add(16 * time.Minute)
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			continuation, fresh, digest, err := BeginExpiredAnchorSelectionContinuation(context.Background(), state, service, func() time.Time { return *now }, nil)
			if err != nil {
				t.Fatal("fresh continuation", point, err)
			}
			defer continuation.Close()
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			if fresh.Scope != "recorded-expired-anchor-runtime-selection-continuation-only" || fresh.PlanID == preview.PlanID || fresh.CreatedAt != *now || fresh.ExpiresAt != now.Add(15*time.Minute) {
				t.Fatal("wrong continuation scope")
			}
			helper := installSelectionHelperFixture(t, continuation)
			helper.current = macTrustedObservation(continuation.native.observer.target)
			completed, err := ApplyApprovedExpiredAnchorSelection(context.Background(), state, continuation, anchorSelectionChoice(fresh, digest))
			if err != nil || !completed.SelectionCommitted || !completed.WaitingRestart || completed.Snapshot.Runtime.Generation != before.Runtime.Generation+1 || helper.writes != 0 {
				t.Fatal("exact continuation", point, err)
			}
			retained, err := state.directory.Read(tlsAnchorSelectionFile)
			if err != nil || !reflect.DeepEqual(retained, recordFile) {
				t.Fatal("continuation rewrote original approval")
			}
		})
	}
}

func TestExpiredAnchorSelectionLateNativeChangesCannotFinishOrAcquireGenericAuthority(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac observation gate")
	}
	for _, issue := range []string{"SSL-after-receipt", "helper-before-runtime", "plist-before-runtime", "owner-before-runtime", "keyring-before-installation", "enrollment-before-installation", "loaded-after-runtime", "deadline-before-commit", "cancel-before-commit"} {
		t.Run(issue, func(t *testing.T) {
			state, before, session, preview, sha, helper, service, now := anchorSelectionFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			changed := false
			session.native.checkpoint = func(point string) error {
				if changed {
					return nil
				}
				switch {
				case issue == "SSL-after-receipt" && point == "selection:receipt-published":
					helper.current.Proof.RecordIdentity = "foreign:SSL"
					changed = true
				case issue == "helper-before-runtime" && point == "pair:runtime.json:prepared":
					repairReplaceFixture(t, session.native.proofs.Helper.Path)
					changed = true
				case issue == "plist-before-runtime" && point == "pair:runtime.json:prepared":
					repairReplaceFixture(t, service.agent.Path)
					changed = true
				case issue == "owner-before-runtime" && point == "pair:runtime.json:prepared":
					repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "auth/pairing.json"))
					changed = true
				case issue == "keyring-before-installation" && point == "pair:installation.json:prepared":
					repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json"))
					changed = true
				case issue == "enrollment-before-installation" && point == "pair:installation.json:prepared":
					repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile))
					changed = true
				case issue == "loaded-after-runtime" && point == "pair:runtime.json:after":
					service.value = ServiceObservation{Loaded: true, ProcessID: 88}
					changed = true
				case issue == "deadline-before-commit" && point == "pair:commit:before":
					*now = preview.ExpiresAt
					changed = true
				case issue == "cancel-before-commit" && point == "pair:commit:before":
					cancel()
					changed = true
				}
				return nil
			}
			result, err := ApplyApprovedExpiredAnchorSelection(ctx, state, session, anchorSelectionChoice(preview, sha))
			if err == nil || !changed || !result.SelectionPending || result.SelectionCommitted || helper.writes != 0 {
				t.Fatal("late change bypassed approved native checks", issue, err)
			}
			pair, _, err := readInitialPublication(state.directory, state.platform)
			if err != nil {
				t.Fatal(err)
			}
			if issue == "SSL-after-receipt" {
				current, err := state.Load()
				if err != nil || !reflect.DeepEqual(current, before) {
					t.Fatal("unapproved root intent published", err)
				}
				return
			}
			if pair.Phase != EffectIntent {
				t.Fatal("late change became committed")
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			if _, err := state.ResumePrivatePublication(*now); err == nil {
				t.Fatal("generic root resume bypassed native prerequisites")
			}
			assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			if strings.Contains(issue, "before-runtime") {
				actual, err := state.directory.(CheckpointStateDirectory).ReadProof(runtimeFile)
				if err != nil || actual != session.native.observer.publication.record.Source.PreparedRuntime.Proof {
					t.Fatal("runtime changed after failed before-rename check", err)
				}
			}
		})
	}
}

func TestExpiredAnchorSelectionPreviewAndContinuationRefuseSlowOrUnrecordedInputsReadOnly(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("fake Mac observation gate")
	}
	for _, issue := range []string{"slow-entropy", "entropy", "owner-during-entropy", "keyring-directory-during-entropy", "unknown-prepared", "missing-owner", "missing-keyring", "corrupt-owner", "corrupt-keyring"} {
		t.Run(issue, func(t *testing.T) {
			state, before, old, _, _, _, service, now := anchorSelectionFixture(t)
			_ = old.Close()
			random := &repairFixtureEntropy{reader: bytes.NewReader(bytes.Repeat([]byte{8}, 128))}
			switch issue {
			case "slow-entropy":
				random.after = func() { *now = now.Add(15 * time.Minute) }
			case "entropy":
				random.fail = true
			case "owner-during-entropy":
				random.after = func() { repairReplaceFixture(t, path.Join(before.Runtime.StateDir, "auth/pairing.json")) }
			case "keyring-directory-during-entropy":
				moved := false
				random.after = func() {
					if moved {
						return
					}
					if err := os.Rename(path.Join(before.Runtime.StateDir, "recovery"), path.Join(before.Runtime.StateDir, "recovery-retained-fixture")); err != nil {
						t.Fatal(err)
					}
					moved = true
				}
			case "unknown-prepared":
				writeFixture(t, path.Join(before.Runtime.StateDir, ".setup-publish-"+strings.Repeat("e", 32)), []byte("unrecorded native data"))
			case "missing-owner":
				if os.Rename(path.Join(before.Runtime.StateDir, "auth/pairing.json"), path.Join(before.Runtime.StateDir, "auth/pairing.json-retained")) != nil {
					t.Fatal("fixture rename")
				}
			case "missing-keyring":
				if os.Rename(path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json"), path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json-retained")) != nil {
					t.Fatal("fixture rename")
				}
			case "corrupt-owner":
				writeFixture(t, path.Join(before.Runtime.StateDir, "auth/pairing.json"), []byte("{}"))
			case "corrupt-keyring":
				writeFixture(t, path.Join(before.Runtime.StateDir, "recovery/signing-keyring.json"), []byte("{}"))
			}
			prior := maintenanceFixtureTree(t, state.platform.HomeDir)
			if session, _, _, err := BeginExpiredAnchorSelection(context.Background(), state, service, func() time.Time { return *now }, random); err == nil || session != nil {
				t.Fatal("unrecorded/invalid preview admitted", issue)
			}
			if issue == "keyring-directory-during-entropy" {
				if _, err := os.Lstat(path.Join(before.Runtime.StateDir, "recovery")); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("read-only selection recreated missing keyring directory", err)
				}
			} else if issue != "owner-during-entropy" {
				assertMaintenanceFixtureTree(t, state.platform.HomeDir, prior)
			}
			if _, _, _, err := BeginExpiredAnchorSelectionContinuation(context.Background(), state, service, func() time.Time { return *now }, nil); err == nil {
				t.Fatal("unrecorded selection continued")
			}
		})
	}
}
