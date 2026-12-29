//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type uninstallFilesServiceFixture struct {
	agent LaunchAgent
	value ServiceObservation
	err   error
	calls int
}

func (fixture *uninstallFilesServiceFixture) Inspect(ctx context.Context, agent LaunchAgent) (ServiceObservation, error) {
	fixture.calls++
	if ctx.Err() != nil || agent != fixture.agent {
		return ServiceObservation{}, ErrServiceUnavailable
	}
	return fixture.value, fixture.err
}

func uninstallOwnedFilesFixture(t *testing.T, kind ResourceKind) (*PrivateState, Snapshot, ClientFileSnapshot, *uninstallFilesServiceFixture, *time.Time) {
	t.Helper()
	state, snapshot, source, clock := ownedQuarantineFixture(t, kind)
	now := clock()
	platform := state.platform
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	store := PrivateEnrollmentStore{Platform: platform, Expected: snapshot.Runtime}
	registry, err := NewEnrollmentRegistry(store, snapshot.Runtime, func() time.Time { return now }, bytes.NewReader(bytes.Repeat([]byte{3}, 64)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path.Join(snapshot.Runtime.StateDir, "auth/bootstrap")); errors.Is(err, os.ErrNotExist) {
		if err := registry.Initialize(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if err := registry.CloseBootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	agent, _ := ManagedLaunchAgent(snapshot.Runtime, platform)
	now = now.Add(time.Minute)
	return state, snapshot, source, &uninstallFilesServiceFixture{agent: agent}, &now
}

func ownedFilesChoice(preview UninstallOwnedFilesPreview, digest string) SetupApplyChoice {
	return SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: digest, ApproveEffects: true}
}

func beginOwnedFiles(t *testing.T, state *PrivateState, observer UninstallServiceObserver, now *time.Time) (*UninstallOwnedFilesSession, UninstallOwnedFilesPreview, string) {
	t.Helper()
	session, preview, digest, err := BeginUninstallOwnedFiles(context.Background(), state, observer, func() time.Time { return *now }, distinctAdditionRandom())
	if err != nil {
		t.Fatal("begin owner file phase", err)
	}
	return session, preview, digest
}

func TestUninstallOwnedFilesQuarantinesThenForgetsExactlyOwnedResource(t *testing.T) {
	for _, kind := range []ResourceKind{ResourceService, ResourceManifest} {
		t.Run(string(kind), func(t *testing.T) {
			state, before, source, observer, now := uninstallOwnedFilesFixture(t, kind)
			closed, err := readClosedBootstrapProof(state.platform, before.Runtime)
			if err != nil {
				t.Fatal(err)
			}
			foreign := path.Join(path.Dir(source.Target.Path), "foreign.xml")
			writeFixture(t, foreign, []byte("foreign manifest"))
			session, preview, digest := beginOwnedFiles(t, state, observer, now)
			if len(preview.Items) != 1 || preview.Items[0].State != "owned-file" || preview.Scope != "owned-files-quarantine-only" {
				t.Fatal("missing bounded owned-file preview", preview)
			}
			result, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return *now }, distinctAdditionRandom())
			if err != nil || len(result.Quarantined) != 1 || len(result.Retained) != 0 || result.Pending || result.OwnershipPending || result.Cancelled || observer.calls < 10 {
				t.Fatal("owner file phase incomplete", result, err)
			}
			after, err := state.Load()
			if err != nil || after.Runtime.Generation != before.Runtime.Generation+1 || len(after.Installation.Resources) != len(before.Installation.Resources)-1 {
				t.Fatal("exact ownership update missing", err)
			}
			store, _ := NewPrivateFileEffectJournal(state)
			journal, err := store.Load()
			if err != nil || len(journal.Journal.Quarantines) != 1 {
				t.Fatal("quarantine receipt missing", err)
			}
			effect := journal.Journal.Quarantines[0]
			retained, err := os.ReadFile(path.Join(quarantineDirectory(effect.Path, effect.ID), quarantineRetainedName))
			if err != nil || !bytes.Equal(retained, source.Data) {
				t.Fatal("original quarantined bytes not retained", err)
			}
			if _, err := os.Stat(source.Target.Path); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("managed loadable source remains")
			}
			actual, err := readClosedBootstrapProof(state.platform, after.Runtime)
			if err != nil || !reflect.DeepEqual(actual, closed) {
				t.Fatal("file phase rewrote bootstrap", err)
			}
			if data, err := os.ReadFile(foreign); err != nil || string(data) != "foreign manifest" {
				t.Fatal("file phase changed foreign manifest")
			}
			for _, folder := range []string{"auth", "recovery"} {
				data, err := os.ReadFile(path.Join(before.Runtime.StateDir, folder, "quarantine-retained-key"))
				if err != nil || string(data) != "opaque "+folder+" fixture key" {
					t.Fatal("file phase changed retained keys")
				}
			}
		})
	}
}

func TestUninstallOwnedFilesRequiresClosedBootstrapAndStoppedOwnJob(t *testing.T) {
	for _, issue := range []string{"open-bootstrap", "missing-bootstrap", "changed-ledger", "changed-publication", "loaded-job", "invalid-job", "service-error"} {
		t.Run(issue, func(t *testing.T) {
			state, before, source, observer, now := uninstallOwnedFilesFixture(t, ResourceManifest)
			bootstrap := path.Join(before.Runtime.StateDir, "auth/bootstrap")
			switch issue {
			case "open-bootstrap":
				state.Close()
				open, snapshot, files, invitation := manifestEffectFixture(t)
				checks, _ := NewJournalledManifestCheckpoints(open, files.Target(), manifestEffectFixtureID, testNow)
				file, err := files.Install(context.Background(), snapshot, invitation, testNow, checks)
				if err != nil {
					t.Fatal(err)
				}
				before = ownJournalledManifestFixture(t, open, snapshot, file)
				state = open
				observer.agent, _ = ManagedLaunchAgent(before.Runtime, state.platform)
			case "missing-bootstrap":
				if err := os.Rename(bootstrap, bootstrap+"-retained"); err != nil {
					t.Fatal(err)
				}
			case "changed-ledger":
				writeFixture(t, path.Join(bootstrap, enrollmentFile), []byte(`{}`))
			case "changed-publication":
				writeFixture(t, path.Join(bootstrap, enrollmentPublicationFile), []byte(`{}`))
			case "loaded-job":
				observer.value = ServiceObservation{Loaded: true, ProcessID: 77}
			case "invalid-job":
				observer.value = ServiceObservation{ProcessID: 77}
			case "service-error":
				observer.err = io.EOF
			}
			store, _ := NewPrivateFileEffectJournal(state)
			prior, _ := store.Load()
			if session, _, _, err := BeginUninstallOwnedFiles(context.Background(), state, observer, func() time.Time { return *now }, distinctAdditionRandom()); err == nil || session != nil {
				t.Fatal("unproved prerequisites enabled removal")
			}
			after, _ := store.Load()
			if !reflect.DeepEqual(prior, after) {
				t.Fatal("failed prerequisite wrote journal")
			}
			if issue != "open-bootstrap" {
				data, err := os.ReadFile(source.Target.Path)
				if err != nil || !bytes.Equal(data, source.Data) {
					t.Fatal("failed prerequisite touched source")
				}
			}
		})
	}
}

func TestUninstallOwnedFilesChangedOrMissingFilesAreRetained(t *testing.T) {
	for _, when := range []string{"before-preview", "after-preview"} {
		for _, change := range []string{"content", "missing", "mode", "inode"} {
			t.Run(when+"/"+change, func(t *testing.T) {
				state, before, source, observer, now := uninstallOwnedFilesFixture(t, ResourceService)
				edit := func() {
					switch change {
					case "content":
						writeFixture(t, source.Target.Path, []byte("user edited service"))
					case "missing":
						if err := os.Rename(source.Target.Path, source.Target.Path+"-manual"); err != nil {
							t.Fatal(err)
						}
					case "mode":
						if err := os.Chmod(source.Target.Path, 0o644); err != nil {
							t.Fatal(err)
						}
					case "inode":
						if err := os.Rename(source.Target.Path, source.Target.Path+"-original"); err != nil {
							t.Fatal(err)
						}
						writeFixture(t, source.Target.Path, source.Data)
					}
				}
				if when == "before-preview" {
					edit()
				}
				session, preview, digest := beginOwnedFiles(t, state, observer, now)
				if when == "after-preview" {
					edit()
				}
				result, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return *now }, distinctAdditionRandom())
				if err != nil || len(result.Retained) != 1 || len(result.Quarantined) != 0 || result.Pending || result.OwnershipPending {
					t.Fatal("changed file was adopted/forgotten", result, err)
				}
				after, _ := state.Load()
				if !reflect.DeepEqual(before, after) {
					t.Fatal("retained file lost ownership metadata")
				}
			})
		}
	}
}

func TestUninstallOwnedFilesChoiceIsOneShotAndPreviewIsNotAuthority(t *testing.T) {
	for _, issue := range []string{"cancel", "decline", "wrong-id", "wrong-digest", "expired", "rewound", "cancelled", "json-session"} {
		t.Run(issue, func(t *testing.T) {
			state, before, source, observer, now := uninstallOwnedFilesFixture(t, ResourceService)
			session, preview, digest := beginOwnedFiles(t, state, observer, now)
			choice := ownedFilesChoice(preview, digest)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "decline":
				choice.ApproveEffects = false
			case "wrong-id":
				choice.PlanID = before.Runtime.InstallationID + "0"
			case "wrong-digest":
				choice.PreviewSHA256 = strings.Repeat("0", 64)
			case "expired":
				*now = preview.ExpiresAt
			case "rewound":
				*now = preview.CreatedAt.Add(-time.Second)
			case "cancelled":
				cancel()
			case "json-session":
				var decoded UninstallOwnedFilesSession
				if json.Unmarshal([]byte(`{}`), &decoded) != nil {
					t.Fatal("decode zero session")
				}
				session = &decoded
			}
			result, err := ApplyApprovedUninstallOwnedFiles(ctx, state, session, choice, func() time.Time { return *now }, distinctAdditionRandom())
			if issue == "cancel" || issue == "decline" {
				if err != nil || !result.Cancelled {
					t.Fatal("decline performed effects", err)
				}
			} else if err == nil {
				t.Fatal("invalid approval accepted")
			}
			if _, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return preview.CreatedAt }, distinctAdditionRandom()); err == nil {
				t.Fatal("old session was reusable")
			}
			if data, err := os.ReadFile(source.Target.Path); err != nil || !bytes.Equal(data, source.Data) {
				t.Fatal("bad approval changed source")
			}
			after, _ := state.Load()
			if !reflect.DeepEqual(after, before) {
				t.Fatal("bad approval changed private pair")
			}
		})
	}
}

func TestUninstallOwnedFilesFreshGuardsCoverNativeAndOwnershipCheckpoints(t *testing.T) {
	for _, point := range []string{"directory-prepared", "native-move-returned", "ownership:before-publication", "pair:runtime.json:after"} {
		for _, issue := range []string{"expiry", "cancel", "loaded-job", "ledger-edit"} {
			t.Run(point+"/"+issue, func(t *testing.T) {
				state, before, source, observer, now := uninstallOwnedFilesFixture(t, ResourceService)
				session, preview, digest := beginOwnedFiles(t, state, observer, now)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				fired := false
				session.native.checkpoint = func(stage string) error {
					if stage != string(ResourceService)+":"+point || fired {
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
					case "ledger-edit":
						writeFixture(t, path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile), []byte(`{}`))
					}
					return nil
				}
				result, err := ApplyApprovedUninstallOwnedFiles(ctx, state, session, ownedFilesChoice(preview, digest), func() time.Time { return *now }, distinctAdditionRandom())
				if !fired || err == nil {
					t.Fatal("checkpoint did not reject changed prerequisite", point, fired, result, err)
				}
				if point == "directory-prepared" {
					if data, err := os.ReadFile(source.Target.Path); err != nil || !bytes.Equal(data, source.Data) {
						t.Fatal("expired native preflight moved source")
					}
				} else if _, err := os.Stat(source.Target.Path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("moved source was replayed/restored")
				}
				if point == "ownership:before-publication" || point == "pair:runtime.json:after" {
					if !result.OwnershipPending || result.Pending || len(result.Quarantined) != 1 {
						t.Fatal("ownership uncertainty hidden", result)
					}
				}
				if _, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return preview.CreatedAt }, distinctAdditionRandom()); err == nil {
					t.Fatal("uncertain phase replayed")
				}
			})
		}
	}
}

func TestUninstallOwnedFilesPreviewCopyRedactionAndConcurrentConsumption(t *testing.T) {
	state, _, source, observer, now := uninstallOwnedFilesFixture(t, ResourceManifest)
	session, preview, digest := beginOwnedFiles(t, state, observer, now)
	preview.Items[0].Path = "/not-authority"
	preview.Items[0].State = "user-supplied"
	if session.native.preview.Items[0].Path != source.Target.Path {
		t.Fatal("preview alias changed native targets")
	}
	for _, value := range []string{fmt.Sprintf("%v", *session), fmt.Sprintf("%#v", *session)} {
		if strings.Contains(value, source.Target.Path) || strings.Contains(value, "bootstrap=") {
			t.Fatal("native session leaked")
		}
	}
	raw, _ := json.Marshal(session)
	if strings.Contains(string(raw), source.Target.Path) || strings.Contains(string(raw), "bootstrap=") {
		t.Fatal("JSON leaked native capability")
	}
	copySession := *session
	var wg sync.WaitGroup
	errors := make(chan error, 2)
	for _, current := range []*UninstallOwnedFilesSession{session, &copySession} {
		wg.Add(1)
		go func(current *UninstallOwnedFilesSession) {
			defer wg.Done()
			_, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, current, ownedFilesChoice(preview, digest), func() time.Time { return *now }, distinctAdditionRandom())
			errors <- err
		}(current)
	}
	wg.Wait()
	close(errors)
	successes := 0
	for err := range errors {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatal("copied approval did not apply exactly once", successes)
	}
}
