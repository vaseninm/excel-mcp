//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

func setupPairFixture(t *testing.T) (DiscoveryEnvironment, SetupReadRequest, Snapshot, *EnrollmentRegistry, EnrollmentSecret, EnrollmentSecret, map[string][]byte) {
	t.Helper()
	environment, approval, lease := firstPreparationFixture(t)
	prepared, err := PrepareApprovedFirstInstallation(context.Background(), environment, approval, lease)
	if err != nil {
		t.Fatal(err)
	}
	_ = lease.Close()
	protected := firstPreparationProtectedFiles(t, prepared.Snapshot)
	request := SetupReadRequest{Version: ModelVersion, Discovery: cloneDiscoveryRequest(approval.preview.discoveryRequest)}
	request.Discovery.Clients = []Client{}
	registry, err := NewEnrollmentRegistry(PrivateEnrollmentStore{Platform: environment.Platform, Expected: prepared.Snapshot.Runtime}, prepared.Snapshot.Runtime, environment.Clock, nil)
	if err != nil || registry.Initialize(context.Background()) != nil {
		t.Fatal("fixture registry", err)
	}
	invitation, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	state, err := OpenPrivateState(environment.Platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	files, _ := NewLocalManifestFiles(prepared.Snapshot.Runtime, environment.Platform)
	if err := os.MkdirAll(path.Dir(files.Target().Path), 0o700); err != nil {
		t.Fatal(err)
	}
	id := "effect-v1.123456789abcdef0123456789abcde81"
	checkpoints, err := NewJournalledManifestCheckpoints(state, files.Target(), id, environment.Clock)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Install(context.Background(), prepared.Snapshot, invitation, environment.Clock, checkpoints); err != nil {
		t.Fatal(err)
	}
	owned, err := PublishCommittedFileResources(context.Background(), state, prepared.Snapshot, []string{id}, ResourceFileEvidence{Manifest: files}, environment.Clock())
	if err != nil || state.Close() != nil {
		t.Fatal(err)
	}
	credential, _ := ParseAddinCredential(AddinCredentialPrefix + strings.Repeat("c", 43))
	if err := registry.Redeem(context.Background(), invitation, credential); err != nil {
		t.Fatal(err)
	}
	pending, err := registry.Issue(context.Background(), MaxInvitationLifetime)
	if err != nil {
		t.Fatal(err)
	}
	return environment, request, owned, registry, credential, pending, protected
}

func pairChoice(response SetupPairResponse) SetupApplyChoice {
	return SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: response.PlanID, PreviewSHA256: response.PreviewSHA256, ApproveEffects: true}
}

func checkPairProtected(t *testing.T, protected map[string][]byte) {
	t.Helper()
	for name, before := range protected {
		after, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(after, before) {
			t.Fatal("pairing rotated protected keys/TLS", err)
		}
	}
}

func TestSetupPairNativePreviewAndApprovalRefreshOnlyInvitationManifest(t *testing.T) {
	environment, request, before, registry, credential, pending, protected := setupPairFixture(t)
	store := PrivateEnrollmentStore{Platform: environment.Platform, Expected: before.Runtime}
	ledger, _ := store.Load(context.Background())
	session, response, err := BeginSetupPair(context.Background(), environment, request)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := store.Load(context.Background())
	if !reflect.DeepEqual(ledger, again) {
		t.Fatal("preview issued/extended invitation")
	}
	var output bytes.Buffer
	if WriteSetupPairResponse(&output, response) != nil || strings.Contains(output.String(), pending.Reveal()) || strings.Contains(output.String(), credential.Reveal()) || strings.Contains(output.String(), "bootstrap=") {
		t.Fatal("preview leaked authority")
	}
	choice := pairChoice(response)
	response.Preview.ManifestPath = "/untrusted/not-executed.xml"
	result, err := session.Apply(context.Background(), choice)
	if err != nil || result.Stage != "invitation-configured" || !result.InvitationIssued || result.InvitationExpiry == nil || *result.InvitationExpiry != testNow().Add(MaxInvitationLifetime) {
		t.Fatal("refresh did not complete", result.Stage, err)
	}
	output.Reset()
	if WriteSetupPairResponse(&output, result) != nil || strings.Contains(output.String(), "verified") {
		t.Fatal("refresh overclaimed readiness")
	}
	current, _ := store.Load(context.Background())
	if current.Document.Sequence != ledger.Document.Sequence+1 || !reflect.DeepEqual(current.Document.Credentials, ledger.Document.Credentials) || current.Document.Invitations[len(current.Document.Invitations)-2].Phase != InvitationCancelled {
		t.Fatal("refresh changed active credentials or failed to replace pending")
	}
	if status, err := registry.Status(context.Background(), credential); err != nil || status != EnrollmentValid {
		t.Fatal("active identity was revoked", err)
	}
	state, _ := OpenPrivateState(environment.Platform, nil, false)
	after, err := state.Load()
	_ = state.Close()
	if err != nil || after.Runtime.Generation != before.Runtime.Generation+1 || after.Runtime.TLS != before.Runtime.TLS || after.Runtime.Origin != before.Runtime.Origin {
		t.Fatal("refresh changed runtime scope", err)
	}
	files, _ := NewLocalManifestFiles(after.Runtime, environment.Platform)
	file, _ := files.Read(files.Target())
	revision, invitation, err := ownedManifestFile(after, files.Target(), file)
	if err != nil || revision != 2 || !manifestInvitationValid(files.Target(), current.Document, invitation, testNow()) {
		t.Fatal("manifest not bound to the committed invitation", err)
	}
	if strings.Contains(output.String(), invitation.Reveal()) {
		t.Fatal("final output leaked invitation")
	}
	valueCopy := *session
	if _, err := valueCopy.Apply(context.Background(), choice); err == nil {
		t.Fatal("copied native session replayed issuance")
	}
	checkPairProtected(t, protected)
}

func TestSetupPairDeclineStaleOrForeignTargetNeverIssuesInvitation(t *testing.T) {
	for _, mode := range []string{"cancel", "decline", "bad-id", "bad-digest", "expiry", "backward-clock", "ctx", "edited-manifest", "changed-generation", "entropy-failure", "entropy-race-target", "entropy-race-expiry"} {
		t.Run(mode, func(t *testing.T) {
			environment, request, before, _, _, _, protected := setupPairFixture(t)
			store := PrivateEnrollmentStore{Platform: environment.Platform, Expected: before.Runtime}
			ledger, _ := store.Load(context.Background())
			session, response, err := BeginSetupPair(context.Background(), environment, request)
			if err != nil {
				t.Fatal(err)
			}
			choice := pairChoice(response)
			ctx := context.Background()
			files, _ := NewLocalManifestFiles(before.Runtime, environment.Platform)
			switch mode {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "decline":
				choice.ApproveEffects = false
			case "bad-id":
				choice.PlanID = "install-v1.123456789abcdef0123456789abcde86"
			case "bad-digest":
				choice.PreviewSHA256 = strings.Repeat("a", 64)
			case "expiry":
				session.state.environment.Clock = func() time.Time { return session.ExpiresAt() }
			case "backward-clock":
				session.state.environment.Clock = func() time.Time { return testNow().Add(-time.Second) }
			case "ctx":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "edited-manifest":
				writeFixture(t, files.Target().Path, []byte("foreign owner edit"))
			case "changed-generation":
				state, _ := OpenPrivateState(environment.Platform, nil, false)
				runtime, installation := nextPrivatePair(t, before, testNow())
				if _, err := state.PublishJournalled(before, runtime, installation, testNow()); err != nil {
					t.Fatal(err)
				}
				_ = state.Close()
			case "entropy-failure":
				session.state.environment.Random = bytes.NewReader(nil)
			case "entropy-race-target", "entropy-race-expiry":
				calls := 0
				session.state.environment.Random = pairRandomReader(func(buffer []byte) (int, error) {
					calls++
					if calls == 2 {
						if mode == "entropy-race-target" {
							writeFixture(t, files.Target().Path, []byte("concurrent edit before ledger publish"))
						} else {
							session.state.environment.Clock = func() time.Time { return session.ExpiresAt() }
						}
					}
					for index := range buffer {
						buffer[index] = byte(index + 71)
					}
					return len(buffer), nil
				})
			}
			result, err := session.Apply(ctx, choice)
			if mode == "cancel" || mode == "decline" {
				if err != nil || result.Stage != "cancelled" {
					t.Fatal("cancel failed", err)
				}
			} else if err == nil || result.InvitationIssued {
				t.Fatal("unsafe/stale preview issued invitation")
			}
			after, _ := store.Load(context.Background())
			if !reflect.DeepEqual(ledger, after) {
				t.Fatal("declined/stale/changed native prerequisites changed ledger")
			}
			checkPairProtected(t, protected)
		})
	}
}

type pairRandomReader func([]byte) (int, error)

func (reader pairRandomReader) Read(data []byte) (int, error) { return reader(data) }

func TestSetupPairInterruptedPhasesKeepTruthfulDurableProgressAndNeverReplay(t *testing.T) {
	for _, stage := range []string{"before-issue", "invitation-committed", "before-manifest", "manifest-intent", "manifest-prepared", "manifest-receipt", "manifest-committed", "ownership-committed"} {
		t.Run(stage, func(t *testing.T) {
			environment, request, before, _, credential, pending, protected := setupPairFixture(t)
			session, preview, err := BeginSetupPair(context.Background(), environment, request)
			if err != nil {
				t.Fatal(err)
			}
			session.state.checkpoint = func(actual string) error {
				if actual == stage {
					return errors.New("canary " + pending.Reveal() + credential.Reveal())
				}
				return nil
			}
			choice := pairChoice(preview)
			result, err := session.Apply(context.Background(), choice)
			if err == nil || strings.Contains(err.Error(), "canary") || strings.Contains(err.Error(), pending.Reveal()) || result.Stage != "failed" {
				t.Fatal("lost/redacted interruption", err)
			}
			var output bytes.Buffer
			if WriteSetupPairResponse(&output, result) != nil || strings.Contains(output.String(), pending.Reveal()) {
				t.Fatal("invalid partial report")
			}
			if result.InvitationIssued != (stage != "before-issue") || result.OwnershipPending != (stage == "manifest-committed") {
				t.Fatal("partial effects misreported", result)
			}
			if result.ManifestPending != (stage == "manifest-intent" || stage == "manifest-prepared" || stage == "manifest-receipt") {
				t.Fatal("dispatched manifest outcome hidden")
			}
			state, _ := OpenPrivateState(environment.Platform, nil, false)
			after, _ := state.Load()
			ledger, _ := readManifestEnrollment(state)
			_ = state.Close()
			wantGeneration := before.Runtime.Generation
			if stage == "ownership-committed" {
				wantGeneration++
			}
			if after.Runtime.Generation != wantGeneration || len(ledger.Invitations) != 2+map[bool]int{false: 0, true: 1}[result.InvitationIssued] {
				t.Fatal("durable progress lost or invented")
			}
			if _, err := session.Apply(context.Background(), choice); err == nil {
				t.Fatal("interrupted issuance automatically replayed")
			}
			for _, value := range []any{session, *session} {
				raw, _ := json.Marshal(value)
				if !strings.Contains(fmt.Sprintf("%+v %#v %s", value, value, raw), "[INTERNAL]") || strings.Contains(string(raw), "manifest") {
					t.Fatal("opaque session serialized private capability")
				}
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestSetupPairExpiryDuringManifestPreparationKeepsIntentWithoutPublish(t *testing.T) {
	for _, stage := range []string{"manifest-intent", "manifest-prepared"} {
		t.Run(stage, func(t *testing.T) {
			environment, request, before, _, _, _, protected := setupPairFixture(t)
			session, preview, err := BeginSetupPair(context.Background(), environment, request)
			if err != nil {
				t.Fatal(err)
			}
			files, _ := NewLocalManifestFiles(before.Runtime, environment.Platform)
			original, _ := files.Read(files.Target())
			session.state.checkpoint = func(actual string) error {
				if actual == stage {
					session.state.environment.Clock = func() time.Time { return session.ExpiresAt() }
				}
				return nil
			}
			result, err := session.Apply(context.Background(), pairChoice(preview))
			if err == nil || !result.InvitationIssued || !result.ManifestPending || result.OwnershipPending {
				t.Fatal("expiry did not stop publication", err)
			}
			after, _ := files.Read(files.Target())
			if after.Proof != original.Proof {
				t.Fatal("expired preview published XML")
			}
			state, _ := OpenPrivateState(environment.Platform, nil, false)
			journal, _ := NewPrivateFileEffectJournal(state)
			loaded, _ := journal.Load()
			last := loaded.Journal.Effects[len(loaded.Journal.Effects)-1]
			if last.Phase != EffectIntent {
				t.Fatal("expired publication lost durable intent")
			}
			_, decision, err := ReconcileJournalledManifestEffect(context.Background(), state, files, last.ID, session.ExpiresAt())
			_ = state.Close()
			if err != nil || decision.Phase != EffectNotApplied {
				t.Fatal("non-published intent could not be classified", err)
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestSetupPairMissingLedgerUnownedManifestAndUnsupportedEnvironmentDoNotInitialize(t *testing.T) {
	for _, mode := range []string{"missing-ledger", "foreign-manifest", "missing-manifest", "selected-client", "unsupported-platform"} {
		t.Run(mode, func(t *testing.T) {
			environment, request, before, _, _, _, protected := setupPairFixture(t)
			files, _ := NewLocalManifestFiles(before.Runtime, environment.Platform)
			switch mode {
			case "missing-ledger":
				if os.Remove(path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile)) != nil {
					t.Fatal("fixture ledger removal")
				}
			case "foreign-manifest":
				writeFixture(t, files.Target().Path, []byte("not owned"))
			case "missing-manifest":
				if os.Remove(files.Target().Path) != nil {
					t.Fatal("fixture manifest removal")
				}
			case "selected-client":
				request.Discovery.Clients = []Client{ClientCodex}
			case "unsupported-platform":
				environment.Platform.OS = "windows"
			}
			if session, result, err := BeginSetupPair(context.Background(), environment, request); err == nil || session != nil || result.Stage != "failed" {
				t.Fatal("broken/foreign state adopted")
			}
			if mode == "missing-ledger" {
				if _, err := os.Lstat(path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile)); !os.IsNotExist(err) {
					t.Fatal("preview regenerated missing ledger")
				}
			}
			checkPairProtected(t, protected)
		})
	}
	var zero SetupPairSession
	if result, err := zero.Apply(context.Background(), SetupApplyChoice{}); err == nil || result.InvitationIssued {
		t.Fatal("untrusted data constructed native pair authority")
	}
}
