//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"
)

func applySessionChoice(response SetupApplyResponse) SetupApplyChoice {
	return SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: response.PlanID, PreviewSHA256: response.PreviewSHA256, ApproveEffects: true}
}

func TestSetupApplySessionRetainsNativePreviewButPublicRoundTripHasNoCapability(t *testing.T) {
	for _, selected := range []bool{false, true} {
		environment, request, _, before, clock := additionFixture(t)
		if !selected {
			request.Clients = []Client{}
		}
		session, response, err := BeginSetupClientApply(context.Background(), environment, SetupReadRequest{Version: ModelVersion, Discovery: request})
		if err != nil || session == nil || response.Stage != "preview" || response.Preview == nil {
			t.Fatal("preview", err)
		}
		var display bytes.Buffer
		if err := WriteSetupApplyResponse(&display, response); err != nil {
			t.Fatal("public display does not match digest", err)
		}
		if _, err := ApproveSetupPreview(*response.Preview, environment.Platform, clock()); err != ErrSetupApproval {
			t.Fatal("display object granted native authority", err)
		}
		raw, err := json.Marshal(session)
		if err != nil || bytes.Contains(raw, []byte(before.Runtime.StateDir)) || strings.Contains(fmt.Sprintf("%#v %#v", session, *session), before.Runtime.InstallationID) {
			t.Fatal("session exposed native details", err)
		}
		// Mutating a caller's display cannot alter the session's approved scope.
		response.Preview.Plan.Runtime.Origin = "https://127.0.0.1:65530"
		if selected {
			response.Preview.Discovery.Clients[0].ConfigPath = "/untrusted/config.toml"
		}
		environment.Random = distinctAdditionRandom()
		session.state.environment.Random = distinctAdditionRandom()
		copyOfSession := *session
		completed, err := session.Apply(context.Background(), applySessionChoice(response))
		if err != nil || completed.Stage != "clients-configured" || completed.Report == nil || completed.Report.Generation < before.Runtime.Generation {
			t.Fatal("native session apply", err)
		}
		if err := WriteSetupApplyResponse(&display, completed); err != nil {
			t.Fatal(err)
		}
		for _, check := range completed.Report.Checks {
			if check.State == StateVerified || check.Evidence != EvidenceNone && check.Evidence != EvidenceConfiguration {
				t.Fatal("configuration fabricated client/host readiness")
			}
		}
		if _, err := session.Apply(context.Background(), applySessionChoice(response)); err != ErrSetupApproval {
			t.Fatal("native session reused")
		}
		if _, err := copyOfSession.Apply(context.Background(), applySessionChoice(response)); err != ErrSetupApproval {
			t.Fatal("value copy reused one-shot approval")
		}
	}
}

func TestSetupApplySessionRefusesTamperedExpiredCancelledAndChangedInputs(t *testing.T) {
	for _, failure := range []string{"plan-id", "digest", "bad-version", "unknown-action", "cancel", "decline", "expired", "changed-target", "context", "deserialized-session"} {
		t.Run(failure, func(t *testing.T) {
			environment, request, _, before, clock := additionFixture(t)
			request.Clients = []Client{ClientCodex}
			session, response, err := BeginSetupClientApply(context.Background(), environment, SetupReadRequest{Version: ModelVersion, Discovery: request})
			if err != nil {
				t.Fatal(err)
			}
			choice := applySessionChoice(response)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch failure {
			case "plan-id":
				choice.PlanID = "install-v1." + strings.Repeat("b", 32)
			case "digest":
				choice.PreviewSHA256 = strings.Repeat("b", 64)
			case "bad-version":
				choice.Version++
			case "unknown-action":
				choice.Action = "execute"
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "decline":
				choice.ApproveEffects = false
			case "expired":
				session.state.environment.Clock = func() time.Time { return testNow().Add(time.Hour) }
			case "changed-target":
				writeFixture(t, path.Join(environment.Platform.HomeDir, ".codex/config.toml"), []byte("# external preserved\n"))
			case "context":
				cancel()
			case "deserialized-session":
				session = &SetupClientApplySession{}
			}
			completed, err := session.Apply(ctx, choice)
			if failure == "cancel" || failure == "decline" {
				if err != nil || completed.Stage != "cancelled" {
					t.Fatal("cancel was not a clean no-op", err)
				}
			} else if err == nil || completed.Stage != "failed" {
				t.Fatal("unsafe session accepted", err)
			}
			var output bytes.Buffer
			if err := WriteSetupApplyResponse(&output, completed); err != nil {
				t.Fatal("unsafe error output", err)
			}
			state, err := OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			actual, _ := state.Load()
			_ = state.Close()
			if !reflect.DeepEqual(actual, before) {
				t.Fatal("refusal modified private state")
			}
			if failure != "changed-target" {
				if _, err := os.Lstat(path.Join(environment.Platform.HomeDir, ".codex/config.toml")); !os.IsNotExist(err) {
					t.Fatal("refusal wrote config")
				}
			}
			_ = clock
		})
	}
}

func TestSetupApplyChoiceIsStrictBoundedAndNeverAnExecutor(t *testing.T) {
	choice := SetupApplyChoice{Version: 1, Action: "approve-effects", PlanID: "install-v1." + strings.Repeat("a", 32), PreviewSHA256: strings.Repeat("b", 64), ApproveEffects: true}
	raw, _ := json.Marshal(choice)
	if _, err := ReadSetupApplyChoice(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1),
		strings.Replace(string(raw), `"action":`, `"Action":`, 1),
		strings.Replace(string(raw), `"action":`, `"secret":"DO-NOT-ECHO","action":`, 1),
		string(raw) + "\n" + string(raw),
		strings.Repeat("x", MaxDocumentBytes+1),
		`{"version":1,"command":"DO-NOT-ECHO","approve_effects":true}`,
	} {
		if _, err := ReadSetupApplyChoice(strings.NewReader(input)); err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
			t.Fatal("untrusted action accepted or echoed")
		}
	}
}
