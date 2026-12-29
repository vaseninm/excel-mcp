//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestUninstallOwnedFileRecoveryRechecksEveryMetadataBoundary(t *testing.T) {
	for _, point := range []string{"recovery:before-publication", "recovery:record-prepared", "pair:runtime.json:prepared", "pair:installation.json:after", "pair:commit:after", "recovery:confirmed"} {
		for _, issue := range []string{"expiry", "cancel", "loaded-job", "retained-edit", "new-source", "bootstrap-edit", "pair-replaced", "journal-replaced"} {
			t.Run(point+"/"+issue, func(t *testing.T) {
				state, before, source, observer, now := ownedFileRecoveryFixture(t, ResourceService, "pair:intent")
				session, preview, digest := beginOwnedFileRecovery(t, state, observer, now)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				fired := false
				session.native.checkpoint = func(stage string) error {
					if fired || stage != point {
						return nil
					}
					fired = true
					switch issue {
					case "expiry":
						*now = preview.ExpiresAt
					case "cancel":
						cancel()
					case "loaded-job":
						observer.value = ServiceObservation{Loaded: true, ProcessID: 77}
					case "retained-edit":
						effect := session.native.review.effect
						writeFixture(t, path.Join(quarantineDirectory(effect.Path, effect.ID), quarantineRetainedName), []byte("owner edited retained file"))
					case "new-source":
						writeFixture(t, source.Target.Path, []byte("user's new file"))
					case "bootstrap-edit":
						writeFixture(t, path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile), []byte(`{}`))
					case "pair-replaced", "journal-replaced":
						target := path.Join(before.Runtime.StateDir, initialPublicationFile)
						if issue == "journal-replaced" {
							target = path.Join(before.Runtime.StateDir, "setup", journalFile)
						}
						raw, err := os.ReadFile(target)
						if err != nil || os.Rename(target, target+"-retained") != nil {
							t.Fatal("replacement fixture")
						}
						writeFixture(t, target, raw) // Same bytes, different native inode.
					}
					return nil
				}
				result, err := RecoverApprovedUninstallOwnedFile(ctx, state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
				if !fired || err == nil || result.Confirmed || !result.OwnershipPending || result.PublicationDispatched != (point != "recovery:before-publication") {
					t.Fatal("changed prerequisite ignored", point, fired, result, err)
				}
				if _, err := RecoverApprovedUninstallOwnedFile(context.Background(), state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return preview.CreatedAt }); err == nil {
					t.Fatal("uncertain recovery reused old consent")
				}
				if issue == "new-source" {
					if raw, err := os.ReadFile(source.Target.Path); err != nil || string(raw) != "user's new file" {
						t.Fatal("recovery changed new source")
					}
				} else if _, err := os.Stat(source.Target.Path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("metadata recovery restored native source")
				}
			})
		}
	}
}

func TestUninstallOwnedFileRecoverySlowDiscoveryAndEntropyNeverRefreshConsent(t *testing.T) {
	for _, issue := range []string{"entropy-expiry", "entropy-cancel", "entropy-rewind", "entropy-error", "slow-service"} {
		t.Run(issue, func(t *testing.T) {
			state, before, _, observer, now := ownedFileRecoveryFixture(t, ResourceManifest, "pair:intent")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			created := *now
			reader := ownedFilesEntropy(func(data []byte) (int, error) {
				switch issue {
				case "entropy-expiry":
					*now = created.Add(15 * time.Minute)
				case "entropy-cancel":
					cancel()
				case "entropy-rewind":
					*now = created.Add(-time.Second)
				case "entropy-error":
					return 0, errors.New("fixture entropy refused")
				}
				return bytes.NewReader(bytes.Repeat([]byte{7}, len(data))).Read(data)
			})
			var service UninstallServiceObserver = observer
			if issue == "slow-service" {
				service = ownedFileRecoverySlowService{observer: observer, after: func() { *now = created.Add(15 * time.Minute) }}
			}
			target := path.Join(before.Runtime.StateDir, initialPublicationFile)
			prior, _ := os.ReadFile(target)
			if session, _, _, err := BeginUninstallOwnedFileRecovery(ctx, state, service, func() time.Time { return *now }, reader); err == nil || session != nil {
				t.Fatal("discovery/entropy extended recovery consent")
			}
			actual, _ := os.ReadFile(target)
			if !bytes.Equal(prior, actual) {
				t.Fatal("failed preview wrote metadata")
			}
		})
	}
}

type ownedFileRecoverySlowService struct {
	observer UninstallServiceObserver
	after    func()
}

func (service ownedFileRecoverySlowService) Inspect(ctx context.Context, agent LaunchAgent) (ServiceObservation, error) {
	result, err := service.observer.Inspect(ctx, agent)
	service.after()
	return result, err
}

func TestUninstallOwnedFileRecoveryCopiedConcurrentSessionConfirmsOnlyOnce(t *testing.T) {
	state, _, _, observer, now := ownedFileRecoveryFixture(t, ResourceManifest, "pair:intent")
	session, preview, digest := beginOwnedFileRecovery(t, state, observer, now)
	copySession := *session
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, current := range []*UninstallOwnedFileRecoverySession{session, &copySession} {
		wg.Add(1)
		go func(current *UninstallOwnedFileRecoverySession) {
			defer wg.Done()
			_, err := RecoverApprovedUninstallOwnedFile(context.Background(), state, current, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
			results <- err
		}(current)
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatal("copied recovery session executed twice", successes)
	}
}

func TestUninstallOwnedFileRecoverySecondFreshApprovalDoesNotRepublishCommit(t *testing.T) {
	state, _, _, observer, now := ownedFileRecoveryFixture(t, ResourceManifest, "pair:intent")
	session, preview, digest := beginOwnedFileRecovery(t, state, observer, now)
	first, err := RecoverApprovedUninstallOwnedFile(context.Background(), state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
	if err != nil || !first.Confirmed || !first.PublicationDispatched {
		t.Fatal("first recovery", err)
	}
	before, _ := state.Load()
	session, preview, digest = beginOwnedFileRecovery(t, state, observer, now)
	second, err := RecoverApprovedUninstallOwnedFile(context.Background(), state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
	after, _ := state.Load()
	if err != nil || !second.Confirmed || second.PublicationDispatched || !reflect.DeepEqual(before, after) {
		t.Fatal("fresh confirmation rewrote committed pair", second, err)
	}
}
