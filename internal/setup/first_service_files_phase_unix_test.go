//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

func firstServiceFilesFixture(t *testing.T) (*ApprovedFirstSSLTrust, *EndpointLease, map[string][]byte) {
	t.Helper()
	environment, parent, prepared, lease, choice, protected := firstTrustFixture(t)
	approval, err := ApprovePreparedFirstSSLTrust(context.Background(), environment, parent, prepared, choice)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := applyApprovedFirstSSLTrust(context.Background(), approval, lease, firstTrustFixtureBoundary(&macTrustFixture{})); err != nil {
		t.Fatal(err)
	}
	// Only this fixture's Library anchor. The engine never creates shared
	// Home/Library recursively or changes existing directory permissions.
	if err := os.Mkdir(path.Join(environment.Platform.HomeDir, "Library"), 0o700); err != nil {
		t.Fatal(err)
	}
	return approval, lease, protected
}

func TestFirstLaunchAgentFilesPrepareReceiptsOwnershipWithoutStartingService(t *testing.T) {
	for _, existingDirectory := range []bool{false, true} {
		t.Run(map[bool]string{false: "new-directory", true: "shared-directory"}[existingDirectory], func(t *testing.T) {
			approval, lease, protected := firstServiceFilesFixture(t)
			before := approval.state.completed.Snapshot
			files, _ := NewLocalLaunchAgentFiles(before.Runtime, approval.state.environment.Platform)
			if existingDirectory {
				if err := os.Mkdir(path.Dir(files.Agent().Path), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			result, err := PrepareApprovedFirstLaunchAgentFiles(context.Background(), approval, lease)
			if err != nil || result.DirectoryPrepared == existingDirectory || !result.FileCommitted || result.DirectoryPending || result.FilePending || result.OwnershipPending || result.Snapshot.Runtime.Generation != before.Runtime.Generation+1 {
				t.Fatal("service file preparation failed", err)
			}
			if len(result.Snapshot.Installation.Resources) != 2 || result.Snapshot.Installation.Resources[1].Kind != ResourceService || result.Snapshot.Runtime.TLS != before.Runtime.TLS {
				t.Fatal("wrong service phase scope")
			}
			file, err := files.Read(files.Agent())
			expected, _ := LaunchAgentPlist(files.Agent())
			if err != nil || !bytes.Equal(file.Data, expected) || file.Proof.Mode != 0o600 {
				t.Fatal("wrong service plist", err)
			}
			state, _ := OpenPrivateState(approval.state.environment.Platform, nil, false)
			journal, _ := NewPrivateFileEffectJournal(state)
			loaded, err := journal.Load()
			_ = state.Close()
			want := 2
			if existingDirectory {
				want = 1
			}
			if err != nil || len(loaded.Journal.Services) != want || len(loaded.Journal.Effects)+len(loaded.Journal.Directories) != 0 {
				t.Fatal("journal scope escaped", err)
			}
			for _, effect := range loaded.Journal.Services {
				if effect.Phase != EffectCommitted || effect.Action == ServiceStart || effect.Action == ServiceStop {
					t.Fatal("preparation acquired startup/stop capability")
				}
			}
			if approval.state.serviceFiles == nil || !reflect.DeepEqual(*approval.state.serviceFiles, result) {
				t.Fatal("native continuation lost exact receipt")
			}
			if _, err := PrepareApprovedFirstLaunchAgentFiles(context.Background(), approval, lease); err == nil {
				t.Fatal("old continuation replayed")
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstLaunchAgentFilesRejectForeignExpiredOrUnpreparedAuthorityBeforeEffects(t *testing.T) {
	for _, mode := range []string{"zero", "not-completed", "closed-lease", "expired", "cancelled", "foreign-plist", "symlink-directory", "missing-library", "entropy-failure", "duplicate-identities"} {
		t.Run(mode, func(t *testing.T) {
			approval, lease, protected := firstServiceFilesFixture(t)
			environment := approval.state.environment
			files, _ := NewLocalLaunchAgentFiles(approval.state.completed.Snapshot.Runtime, environment.Platform)
			ctx := context.Background()
			switch mode {
			case "zero":
				approval = &ApprovedFirstSSLTrust{}
			case "not-completed":
				approval.state.completed = nil
			case "closed-lease":
				_ = lease.Close()
			case "expired":
				approval.state.environment.Clock = func() time.Time { return approval.state.parent.preview.Plan.ExpiresAt }
			case "cancelled":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			case "foreign-plist":
				if os.Mkdir(path.Dir(files.Agent().Path), 0o700) != nil {
					t.Fatal("fixture directory")
				}
				writeFixture(t, files.Agent().Path, []byte("foreign plist preserved"))
			case "symlink-directory":
				if os.Symlink(environment.Platform.HomeDir, path.Dir(files.Agent().Path)) != nil {
					t.Fatal("fixture symlink")
				}
			case "missing-library":
				if os.Remove(path.Join(environment.Platform.HomeDir, "Library")) != nil {
					t.Fatal("fixture exact empty anchor removal")
				}
			case "entropy-failure":
				approval.state.environment.Random = bytes.NewReader(nil)
			case "duplicate-identities":
				approval.state.environment.Random = bytes.NewReader(bytes.Repeat([]byte{3}, 32))
			}
			if _, err := PrepareApprovedFirstLaunchAgentFiles(ctx, approval, lease); err == nil {
				t.Fatal("unsafe service authority applied")
			}
			state, err := OpenPrivateState(environment.Platform, nil, false)
			if err != nil {
				t.Fatal("installation lock leaked", err)
			}
			journal, _ := NewPrivateFileEffectJournal(state)
			loaded, err := journal.Load()
			_ = state.Close()
			if err != nil || len(loaded.Journal.Services) != 0 {
				t.Fatal("rejected file phase created service intent", err)
			}
			checkPairProtected(t, protected)
		})
	}
}

func TestFirstLaunchAgentFilesInterruptedCheckpointsRetainProgressWithoutReplay(t *testing.T) {
	for _, stage := range []string{"before-service-files", "before-directory", "directory-committed", "before-file", "file-committed", "service-ownership-committed"} {
		t.Run(stage, func(t *testing.T) {
			approval, lease, protected := firstServiceFilesFixture(t)
			before := approval.state.completed.Snapshot
			boundary := firstServiceFilesBoundary{checkpoint: func(actual string) error {
				if actual == stage {
					return errors.New("DO-NOT-ECHO")
				}
				return nil
			}}
			result, err := prepareApprovedFirstLaunchAgentFiles(context.Background(), approval, lease, boundary)
			if err == nil || approval.state.serviceFiles != nil {
				t.Fatal("interrupted preparation reported completion")
			}
			wantFile := stage == "file-committed" || stage == "service-ownership-committed"
			if result.FileCommitted != wantFile || result.OwnershipPending != (stage == "file-committed") {
				t.Fatal("partial receipts lost/invented")
			}
			state, err := OpenPrivateState(approval.state.environment.Platform, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			after, err := state.Load()
			_ = state.Close()
			wantGeneration := before.Runtime.Generation
			if stage == "service-ownership-committed" {
				wantGeneration++
			}
			if err != nil || after.Runtime.Generation != wantGeneration {
				t.Fatal("ownership progress incorrect", err)
			}
			if _, err := PrepareApprovedFirstLaunchAgentFiles(context.Background(), approval, lease); err == nil {
				t.Fatal("interrupted preparation replayed")
			}
			checkPairProtected(t, protected)
		})
	}
}
