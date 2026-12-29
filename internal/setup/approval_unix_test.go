//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func localApprovalFixture(t *testing.T, selected bool) (SetupPreview, Platform) {
	t.Helper()
	environment, request, _ := discoveryFixture(t)
	if !selected {
		request.Clients = []Client{}
	}
	preview, err := PreviewSetup(context.Background(), environment, request, &endpointBinderFixture{steps: []endpointBindStep{{listener: &endpointListenerFixture{address: PreferredManagedListen}}}})
	if err != nil {
		t.Fatal(err)
	}
	return preview, environment.Platform
}

func TestSetupApprovalOnlyLocallyDerivedPreviewAndJSONCannotRecreateCapability(t *testing.T) {
	for _, selected := range []bool{false, true} {
		preview, platform := localApprovalFixture(t, selected)
		before, err := os.ReadDir(platform.HomeDir)
		if err != nil {
			t.Fatal(err)
		}
		approval, err := ApproveSetupPreview(preview, platform, testNow())
		if err != nil || approval.validate(context.Background(), platform, testNow()) != nil {
			t.Fatal("native approval rejected", err)
		}
		raw, _ := json.Marshal(preview)
		var untrusted SetupPreview
		if json.Unmarshal(raw, &untrusted) != nil {
			t.Fatal("JSON fixture")
		}
		if _, err := ApproveSetupPreview(untrusted, platform, testNow()); err != ErrSetupApproval {
			t.Fatal("decoded preview granted effects, including empty client selection", err)
		}
		raw, _ = json.Marshal(approval)
		var reconstructed ApprovedSetupPreview
		_ = json.Unmarshal(raw, &reconstructed)
		if reconstructed.validate(context.Background(), platform, testNow()) != ErrSetupApproval {
			t.Fatal("serialized approval granted effects")
		}
		after, _ := os.ReadDir(platform.HomeDir)
		if len(before) != len(after) {
			t.Fatal("approval wrote private/client state")
		}
	}
}

func TestSetupApprovalRejectsTamperingAndKeepsIndependentCopies(t *testing.T) {
	for _, field := range []string{"runtime", "client-order", "effect", "application", "config-path", "directory", "raw-edit", "missing-native-data"} {
		t.Run(field, func(t *testing.T) {
			preview, platform := localApprovalFixture(t, true)
			approval, err := ApproveSetupPreview(preview, platform, testNow())
			if err != nil {
				t.Fatal(err)
			}
			before := cloneSetupPreview(approval.preview)
			switch field {
			case "runtime":
				preview.Plan.Runtime.Listen, preview.Plan.Runtime.Origin = "127.0.0.1:41027", "https://127.0.0.1:41027"
			case "client-order":
				preview.Plan.Clients[0], preview.Plan.Clients[1] = preview.Plan.Clients[1], preview.Plan.Clients[0]
			case "effect":
				preview.Plan.Effects[1].Kind = EffectClient
			case "application":
				preview.Discovery.App.Path = "/Applications/other.app"
			case "config-path":
				preview.Discovery.Clients[0].ConfigPath = "/private/tmp/config.toml"
			case "directory":
				preview.Discovery.Clients[0].NeedsDirectory = false
			case "raw-edit":
				edit := preview.edits[ClientCodex]
				edit.After[0] ^= 1
			case "missing-native-data":
				preview.edits = nil
			}
			if _, err := ApproveSetupPreview(preview, platform, testNow()); err != ErrSetupApproval {
				t.Fatal("tampered preview accepted", err)
			}
			if !reflect.DeepEqual(before, approval.preview) || approval.validate(context.Background(), platform, testNow()) != nil {
				t.Fatal("approval aliased caller data")
			}
		})
	}
}

func TestSetupApprovalRejectsExpiredCancelledForeignPlatformAndRedacts(t *testing.T) {
	preview, platform := localApprovalFixture(t, true)
	approval, err := ApproveSetupPreview(preview, platform, testNow())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	foreign := platform
	foreign.UserID++
	for _, err := range []error{
		approval.validate(ctx, platform, testNow()),
		approval.validate(context.Background(), foreign, testNow()),
		approval.validate(context.Background(), platform, preview.Plan.ExpiresAt),
		approval.validate(context.Background(), platform, testNow().Add(-time.Second)),
		(*ApprovedSetupPreview)(nil).validate(context.Background(), platform, testNow()),
	} {
		if err != ErrSetupApproval {
			t.Fatal("invalid approval context accepted", err)
		}
	}
	// Internal edit bytes are potentially unrelated client credentials; formatting
	// and JSON of the capability must not disclose them or raw preview internals.
	edit := approval.preview.edits[ClientCodex]
	edit.After = []byte("DO-NOT-ECHO-FIXTURE")
	approval.preview.edits[ClientCodex] = edit
	raw, _ := json.Marshal(approval)
	valueRaw, _ := json.Marshal(*approval)
	formatted := fmt.Sprintf("%v %+v %#v %s %v %+v %#v %s", approval, approval, approval, raw, *approval, *approval, *approval, valueRaw)
	if strings.Contains(formatted, "DO-NOT-ECHO-FIXTURE") || strings.Contains(formatted, platform.HomeDir) || strings.Contains(formatted, "install-v1.") {
		t.Fatal("approval capability formatting disclosed internal state")
	}
}
