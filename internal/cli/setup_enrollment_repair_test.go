//go:build darwin || linux

package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"excel-mcp/internal/setup"
)

func TestSetupRepairCLIEnrollmentMetadataFramesPreserveAuthority(t *testing.T) {
	for _, cancelChoice := range []bool{false, true} {
		t.Run(map[bool]string{false: "classify", true: "cancel"}[cancelChoice], func(t *testing.T) {
			deps, _, before, retained := setupPairCLIFixture(t)
			publication := filepath.Join(before.Runtime.StateDir, "auth/bootstrap/enrollment-publication.json")
			data, err := os.ReadFile(publication)
			if err != nil {
				t.Fatal(err)
			}
			var record setup.EnrollmentPublication
			if json.Unmarshal(data, &record) != nil || record.Prepared == nil {
				t.Fatal("fixture publication")
			}
			// Model a lost final metadata commit after its exact native ACK.
			record.Phase = setup.EffectIntent
			data, _ = json.Marshal(record)
			if os.WriteFile(publication, data, 0600) != nil {
				t.Fatal("fixture phase")
			}
			authority := filepath.Join(before.Runtime.StateDir, "auth/bootstrap/enrollments.json")
			original, err := os.ReadFile(authority)
			if err != nil {
				t.Fatal(err)
			}
			originalInfo, err := os.Stat(authority)
			if err != nil {
				t.Fatal(err)
			}
			input, writer := io.Pipe()
			reader, output := io.Pipe()
			deps.setupInput = input
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			var stderr bytes.Buffer
			done := make(chan int, 1)
			go func() { done <- run(ctx, []string{"setup", "repair"}, output, &stderr, deps); output.Close() }()
			request := setup.SetupMaintenanceRequest{Version: setup.ModelVersion, Repair: &setup.SetupResourceRepairRequest{Operation: "classify-enrollment"}}
			if json.NewEncoder(writer).Encode(request) != nil {
				t.Fatal("request")
			}
			frames := bufio.NewReader(reader)
			line, err := frames.ReadBytes('\n')
			var preview setup.SetupMaintenanceResponse
			if err != nil || json.Unmarshal(line, &preview) != nil || preview.ResourcePreview == nil || preview.ResourcePreview.Scope != "recorded-enrollment-publication-metadata-only" {
				t.Fatal("enrollment CLI preview", err, stderr.String())
			}
			choice := setup.SetupResourceRepairChoice{Version: setup.ModelVersion, Kind: "effects", Action: "approve-effects", ApproveEffects: true, PlanID: preview.PlanID, PreviewSHA256: preview.PreviewSHA256}
			if cancelChoice {
				choice.Action, choice.ApproveEffects = "cancel", false
			}
			if json.NewEncoder(writer).Encode(choice) != nil {
				t.Fatal("choice")
			}
			writer.Close()
			line, err = frames.ReadBytes('\n')
			var result setup.SetupMaintenanceResponse
			if err != nil || json.Unmarshal(line, &result) != nil {
				t.Fatal("result frame", err)
			}
			if _, err = io.Copy(io.Discard, frames); err != nil {
				t.Fatal(err)
			}
			if code := <-done; code != 0 || result.Complete || !cancelChoice && (result.ResourceOutcome == nil || result.ResourceOutcome.Outcome != setup.EffectCommitted || result.ResourceOutcome.EffectPending) || cancelChoice && result.Stage != "cancelled" {
				t.Fatal("CLI metadata outcome", code, result.Stage, stderr.String())
			}
			now, err := os.ReadFile(authority)
			info, ierr := os.Stat(authority)
			if err != nil || ierr != nil || !bytes.Equal(now, original) || !os.SameFile(originalInfo, info) {
				t.Fatal("metadata classifier rewrote authority", err)
			}
			for name, expected := range retained {
				actual, err := os.ReadFile(name)
				if err != nil || !bytes.Equal(actual, expected) {
					t.Fatal("retained key/TLS changed", filepath.Base(name), err)
				}
			}
		})
	}
}
