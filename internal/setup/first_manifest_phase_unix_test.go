//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func firstManifestFixture(t *testing.T, directory bool) (*ApprovedFirstSSLTrust, firstManifestBoundary, *LocalManifestFiles, map[string][]byte) {
	t.Helper()
	approval, lease, protected := firstServiceStartFixture(t)
	var requests atomic.Int32
	launchd := &firstStartLaunchdFixture{start: firstStartLocalRelay(t, approval, &requests)}
	service := firstStartFixtureBoundary(approval, launchd, nil)
	start, err := startApprovedFirstLaunchAgent(context.Background(), approval, lease, service)
	firstDiagnosticTrace(approval).serviceResult(start, err)
	if err != nil {
		t.Fatal(err)
	}
	files, err := NewLocalManifestFiles(approval.state.serviceStart.Snapshot.Runtime, approval.state.environment.Platform)
	if err != nil {
		t.Fatal(err)
	}
	// Fixture-only preexisting Office parent path. No implementation creates it.
	if err := os.MkdirAll(path.Dir(path.Dir(files.Target().Path)), 0o700); err != nil {
		t.Fatal(err)
	}
	if directory {
		if err := os.Mkdir(path.Dir(files.Target().Path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return approval, firstManifestBoundary{service: service}, files, protected
}

func TestFirstManifestNativeContinuationInitializesLedgerInvitationAndOnlyOwnedXML(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "new-wef", true: "shared-wef"}[existing], func(t *testing.T) {
			approval, boundary, files, protected := firstManifestFixture(t, existing)
			before := approval.state.serviceStart.Snapshot
			foreign := path.Join(path.Dir(files.Target().Path), "foreign.xml")
			if existing {
				writeFixture(t, foreign, []byte("unrelated fixture manifest"))
			}
			result, err := prepareApprovedFirstManifest(context.Background(), approval, boundary)
			if err != nil || !result.EnrollmentPrepared || result.EnrollmentPending || !result.InvitationIssued || result.InvitationPending || result.InvitationExpiry.IsZero() || result.DirectoryPrepared == existing || result.DirectoryPending || !result.ManifestCommitted || result.ManifestPending || result.OwnershipPending || result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 {
				t.Fatal("first manifest phase did not commit", err, result)
			}
			if approval.state.manifest == nil || !reflect.DeepEqual(*approval.state.manifest, result) || result.Snapshot.Runtime.TLS != before.Runtime.TLS || len(result.Snapshot.Installation.Resources) != 3 {
				t.Fatal("first manifest continuation changed scope or lost receipt")
			}
			file, err := files.Read(files.Target())
			revision, invitation, ownErr := ownedManifestFile(result.Snapshot, files.Target(), file)
			if err != nil || ownErr != nil || revision != 1 || file.Proof.Mode != 0o600 {
				t.Fatal("personalized XML not exactly owned", err, ownErr)
			}
			state, err := OpenPrivateState(approval.state.environment.Platform, nil, false)
			if err != nil {
				t.Fatal("manifest workflow leaked installation lock", err)
			}
			ledger, err := readManifestEnrollment(state)
			journal, _ := NewPrivateFileEffectJournal(state)
			loaded, journalErr := journal.Load()
			_ = state.Close()
			if err != nil || journalErr != nil || !manifestInvitationValid(files.Target(), ledger, invitation, approval.state.environment.Clock()) || len(ledger.Credentials) != 0 || len(loaded.Journal.Effects) != 1 || loaded.Journal.Effects[0].Phase != EffectCommitted || len(loaded.Journal.ManifestDirectories) != map[bool]int{false: 1, true: 0}[existing] {
				t.Fatal("first invitation/file/directory evidence invalid", err, journalErr)
			}
			public, _ := json.Marshal(result)
			journalBytes, _ := json.Marshal(loaded.Journal)
			ledgerBytes, _ := json.Marshal(ledger)
			for _, raw := range [][]byte{public, journalBytes, ledgerBytes} {
				if bytes.Contains(raw, []byte(invitation.Reveal())) || bytes.Contains(raw, []byte(InvitationPrefix)) || bytes.Contains(raw, []byte("bootstrap=")) {
					t.Fatal("invitation escaped XML/in-memory scope")
				}
			}
			if existing {
				data, err := os.ReadFile(foreign)
				if err != nil || string(data) != "unrelated fixture manifest" {
					t.Fatal("unrelated WEF manifest changed", err)
				}
			}
			if _, err := prepareApprovedFirstManifest(context.Background(), approval, boundary); err == nil {
				t.Fatal("old first manifest continuation replayed")
			}
			for _, client := range approval.state.parent.preview.Discovery.Clients {
				if _, err := os.Lstat(client.ConfigPath); !os.IsNotExist(err) {
					t.Fatal("manifest phase configured a selected client")
				}
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstManifestRefusesUnreadyForeignOrStaleAuthorityBeforeEnrollment(t *testing.T) {
	for _, mode := range []string{"zero", "not-started", "expired", "cancelled", "missing-documents", "symlink-wef", "foreign-owned-path", "stopped-service", "entropy-failure", "duplicate-ids"} {
		t.Run(mode, func(t *testing.T) {
			approval, boundary, files, protected := firstManifestFixture(t, true)
			original := approval
			ctx := context.Background()
			switch mode {
			case "zero":
				approval = &ApprovedFirstSSLTrust{}
			case "not-started":
				approval.state.serviceStart = nil
			case "expired":
				approval.state.environment.Clock = func() time.Time { return approval.state.parent.preview.Plan.ExpiresAt }
			case "cancelled":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "missing-documents":
				if os.Remove(path.Dir(files.Target().Path)) != nil || os.Remove(path.Dir(path.Dir(files.Target().Path))) != nil {
					t.Fatal("remove only fixture empty directories")
				}
			case "symlink-wef":
				name := path.Dir(files.Target().Path)
				if os.Rename(name, name+"-retained") != nil || os.Symlink(name+"-retained", name) != nil {
					t.Fatal("fixture WEF substitution")
				}
			case "foreign-owned-path":
				writeFixture(t, files.Target().Path, []byte("foreign XML at same name"))
			case "stopped-service":
				launchd, _ := boundary.service.launchd(approval.state.environment.Platform, approval.state.serviceStart.Snapshot)
				launchd.(*firstStartLaunchdFixture).status = ServiceObservation{}
			case "entropy-failure":
				approval.state.environment.Random = bytes.NewReader(nil)
			case "duplicate-ids":
				approval.state.environment.Random = bytes.NewReader(bytes.Repeat([]byte{3}, 32))
			}
			result, err := prepareApprovedFirstManifest(ctx, approval, boundary)
			if err == nil || result.EnrollmentPrepared || result.InvitationIssued || result.ManifestCommitted {
				t.Fatal("rejected first manifest issued/published", err)
			}
			if _, err := os.Lstat(path.Join(original.state.prepared.Snapshot.Runtime.StateDir, "auth/bootstrap")); !os.IsNotExist(err) {
				t.Fatal("preflight refusal initialized auth ledger")
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstManifestInterruptedStagesKeepDurableProgressWithoutReplay(t *testing.T) {
	for _, stage := range []string{"before-first-manifest", "before-enrollment", "enrollment-committed", "invitation-committed", "before-wef-directory", "wef-directory-committed", "before-manifest-file", "manifest-intent", "manifest-prepared", "manifest-receipt", "manifest-file-committed", "manifest-ownership-committed"} {
		t.Run(stage, func(t *testing.T) {
			approval, boundary, _, protected := firstManifestFixture(t, false)
			boundary.checkpoint = func(actual string) error {
				if actual == stage {
					return errors.New("DO-NOT-ECHO")
				}
				return nil
			}
			result, err := prepareApprovedFirstManifest(context.Background(), approval, boundary)
			if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || approval.state.manifest != nil {
				t.Fatal("partial manifest reported completion or leaked error", err)
			}
			wantIssued := stage != "before-first-manifest" && stage != "before-enrollment" && stage != "enrollment-committed"
			if result.InvitationIssued != wantIssued {
				t.Fatal("durable invitation progress hidden/invented")
			}
			if _, err := prepareApprovedFirstManifest(context.Background(), approval, boundary); err == nil {
				t.Fatal("partial first manifest replayed")
			}
			state, err := OpenPrivateState(approval.state.environment.Platform, nil, false)
			if err != nil {
				t.Fatal("installation lock leaked", err)
			}
			current, err := state.Load()
			_ = state.Close()
			wantGeneration := approval.state.serviceStart.Snapshot.Runtime.Generation
			if stage == "manifest-ownership-committed" {
				wantGeneration++
			}
			if err != nil || current.Runtime.Generation != wantGeneration {
				t.Fatal("durable manifest ownership lost/invented", err)
			}
			checkPairProtected(t, protected)
		})
	}
}
