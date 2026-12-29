//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestSetupProgressSnapshotsAreOrderedPublicAndKeepSeparateSSL(t *testing.T) {
	session, preview, boundary, native, launchd := setupFirstBoundaryFixture(t)
	var steps []string
	boundary.progress = func(p SetupFirstProgress) error {
		steps = append(steps, p.Step)
		frame := SetupApplyResponse{Version: 1, Action: "apply", Stage: "progress", FirstInstall: true, PlanID: preview.PlanID, FirstProgress: &p,
			OwnershipPending: p.OwnershipPending, DirectoryPending: p.DirectoryPending}
		var output bytes.Buffer
		if err := WriteSetupApplyResponse(&output, frame); err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"PRIVATE KEY", InvitationPrefix, "pair-v1.", "snapshot", "password"} {
			if strings.Contains(output.String(), secret) {
				t.Fatal("progress exposed private data")
			}
		}
		if p.Step == "trust-consent" && (!p.RecoveryPrepared || p.SSLVerified || native.writes != 0 || launchd.bootstraps != 0) {
			t.Fatal("progress fabricated trust or effects")
		}
		return nil
	}
	response, err := session.apply(context.Background(), setupFirstEffects(preview), func(_ context.Context, ssl SetupApplyResponse) (SetupSSLTrustChoice, error) {
		if !reflect.DeepEqual(steps, []string{"private-preparation", "trust-consent"}) {
			t.Fatal("SSL prompt emitted out of order")
		}
		return setupFirstSSL(ssl), nil
	}, boundary)
	if err != nil || response.Stage != "configured-waiting-for-activation" || !reflect.DeepEqual(steps, []string{"private-preparation", "trust-consent", "ssl-trust", "service-files", "service-start", "manifest", "clients"}) {
		t.Fatal("ordered progress unavailable", err, steps)
	}
}

func TestSetupProgressWriterFailureStopsDependentsAndRetainsPreparation(t *testing.T) {
	for _, stopAt := range []string{"private-preparation", "trust-consent"} {
		t.Run(stopAt, func(t *testing.T) {
			session, preview, boundary, native, launchd := setupFirstBoundaryFixture(t)
			boundary.progress = func(p SetupFirstProgress) error {
				if p.Step == stopAt {
					return errors.New("DO-NOT-ECHO")
				}
				return nil
			}
			response, err := session.apply(context.Background(), setupFirstEffects(preview), func(context.Context, SetupApplyResponse) (SetupSSLTrustChoice, error) {
				t.Fatal("failed progress reached SSL consent")
				return SetupSSLTrustChoice{}, nil
			}, boundary)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || native.writes != 0 || launchd.bootstraps != 0 || response.FirstProgress == nil || response.FirstProgress.Step != stopAt {
				t.Fatal("failed progress did not stop safely", err)
			}
			_, statErr := os.Lstat(session.state.preview.Plan.Runtime.StateDir)
			if stopAt == "private-preparation" && !os.IsNotExist(statErr) || stopAt == "trust-consent" && (statErr != nil || !response.FirstProgress.RecoveryPrepared) {
				t.Fatal("retained preparation incorrectly reported", statErr)
			}
		})
	}
}

func TestSetupProgressRequestAndWriterRejectUntrustedShapes(t *testing.T) {
	request, err := ReadSetupReadRequest(strings.NewReader(`{"version":1,"discovery":{"clients":[]},"stream_progress":true}`))
	if err != nil || !request.StreamProgress {
		t.Fatal("opt-in progress unavailable", err)
	}
	if _, err := ReadSetupReadRequest(strings.NewReader(`{"version":1,"discovery":{"clients":[]},"stream_progress":1}`)); err == nil {
		t.Fatal("numeric progress accepted")
	}
	p := SetupFirstProgress{Step: "private-preparation"}
	frame := SetupApplyResponse{Version: 1, Action: "apply", Stage: "progress", FirstInstall: true, PlanID: "install-v1." + strings.Repeat("a", 32), FirstProgress: &p}
	if WriteSetupApplyResponse(&bytes.Buffer{}, frame) != nil {
		t.Fatal("public progress invalid")
	}
	for _, mode := range []string{"untagged", "missing-progress", "success-step", "error", "bad-dependency"} {
		bad := frame
		copy := p
		bad.FirstProgress = &copy
		switch mode {
		case "untagged":
			bad.FirstInstall = false
		case "missing-progress":
			bad.FirstProgress = nil
		case "success-step":
			copy.Step = "configured-waiting-for-activation"
		case "error":
			bad.ErrorCode = "SETUP_RECONCILE_REQUIRED"
		case "bad-dependency":
			copy.SSLVerified = true
		}
		var output bytes.Buffer
		if WriteSetupApplyResponse(&output, bad) == nil || output.Len() != 0 {
			t.Fatal("invalid progress published", mode)
		}
	}
}
