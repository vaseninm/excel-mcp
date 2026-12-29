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

func ownedFileRecoveryFixture(t *testing.T, kind ResourceKind, point string) (*PrivateState, Snapshot, ClientFileSnapshot, *uninstallFilesServiceFixture, *time.Time) {
	t.Helper()
	state, before, source, observer, now := uninstallOwnedFilesFixture(t, kind)
	foreign := path.Join(state.platform.HomeDir, ".claude.json")
	writeFixture(t, foreign, []byte(`{"unrelated":true}`))
	files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{{Path: foreign}: true}}
	file, err := files.Read(ClientTarget{Path: foreign})
	if err != nil {
		t.Fatal(err)
	}
	runtime, installation := nextPrivatePair(t, before, *now)
	other := OwnedResource{Kind: ResourceClient, Client: ClientClaudeCode, Stamp: ResourceStamp{Path: foreign, Identity: file.Stamp.Identity, SHA256: file.Stamp.SHA256}}
	installation.Resources = append(append([]OwnedResource(nil), installation.Resources...), other)
	before, err = state.PublishJournalled(before, runtime, installation, *now)
	if err != nil {
		t.Fatal(err)
	}
	session, preview, digest := beginOwnedFiles(t, state, observer, now)
	fired := false
	session.native.checkpoint = func(stage string) error {
		if stage == string(kind)+":"+point {
			fired = true
			return errors.New("DO-NOT-ECHO")
		}
		return nil
	}
	result, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return *now }, distinctAdditionRandom())
	if !fired || err == nil || len(result.Quarantined) != 1 || !result.OwnershipPending || strings.Contains(err.Error(), "DO-NOT-ECHO") {
		t.Fatal("metadata interruption fixture", fired, result, err)
	}
	platform := state.platform
	if state.Close() != nil {
		t.Fatal("close interrupted writer")
	}
	state, err = OpenPrivatePublicationRecovery(platform, nil)
	if err != nil {
		t.Fatal("reopen exact recovery lock", err)
	}
	t.Cleanup(func() { _ = state.Close() })
	*now = now.Add(time.Hour) // Old file-action consent has expired, never renewed.
	return state, before, source, observer, now
}

func beginOwnedFileRecovery(t *testing.T, state *PrivateState, observer UninstallServiceObserver, now *time.Time) (*UninstallOwnedFileRecoverySession, UninstallOwnedFileRecoveryPreview, string) {
	t.Helper()
	session, preview, digest, err := BeginUninstallOwnedFileRecovery(context.Background(), state, observer, func() time.Time { return *now }, distinctAdditionRandom())
	if err != nil {
		t.Fatal("begin metadata-only recovery", err)
	}
	return session, preview, digest
}

func ownedFileRecoveryChoice(preview UninstallOwnedFileRecoveryPreview, digest string) SetupApplyChoice {
	return SetupApplyChoice{Version: ModelVersion, Action: "approve-effects", PlanID: preview.PlanID, PreviewSHA256: digest, ApproveEffects: true}
}

func TestUninstallOwnedFileRecoveryResumesOnlyRecordedPairAcrossEveryCheckpoint(t *testing.T) {
	for _, kind := range []ResourceKind{ResourceService, ResourceManifest} {
		for _, point := range []string{"pair:intent", "pair:runtime.json:prepared", "pair:runtime.json:after", "pair:installation.json:prepared", "pair:installation.json:after", "pair:commit:before", "pair:commit:after", "ownership:committed"} {
			t.Run(string(kind)+"/"+point, func(t *testing.T) {
				state, before, source, observer, now := ownedFileRecoveryFixture(t, kind, point)
				session, preview, digest := beginOwnedFileRecovery(t, state, observer, now)
				review := session.native.review
				if preview.Scope != "recorded-owned-file-metadata-only" || preview.Generation != before.Runtime.Generation+1 || preview.Item.Path != source.Target.Path {
					t.Fatal("incorrect bounded recovery preview")
				}
				if review.pair.Phase == EffectIntent {
					if _, err := state.Load(); err == nil {
						t.Fatal("pending metadata leaked ordinary runtime authority")
					}
				}
				result, err := RecoverApprovedUninstallOwnedFile(context.Background(), state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
				if err != nil || !result.Confirmed || result.OwnershipPending || result.Cancelled || result.PublicationDispatched != (review.pair.Phase == EffectIntent) {
					t.Fatal("recorded metadata recovery incomplete", result, err)
				}
				after, err := state.Load()
				if err != nil || after.Runtime != review.pair.Runtime || !reflect.DeepEqual(after.Installation, review.pair.Installation) || !reflect.DeepEqual(after.Installation.Resources, []OwnedResource{before.Installation.Resources[1]}) {
					t.Fatal("recovery changed generation or unrelated ownership", err)
				}
				store, _ := NewPrivateFileEffectJournal(state)
				journal, err := store.Load()
				if err != nil || !reflect.DeepEqual(journal, review.journal) {
					t.Fatal("metadata recovery rewrote quarantine/history", err)
				}
				closed, err := readClosedBootstrapProof(state.platform, after.Runtime)
				if err != nil || !reflect.DeepEqual(closed, review.bootstrap) {
					t.Fatal("recovery rewrote bootstrap", err)
				}
				retained := path.Join(quarantineDirectory(source.Target.Path, review.effect.ID), quarantineRetainedName)
				if raw, err := os.ReadFile(retained); err != nil || !bytes.Equal(raw, source.Data) {
					t.Fatal("recovery touched quarantined file")
				}
				if _, err := os.Stat(source.Target.Path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("recovery replayed/restored native source")
				}
				if raw, err := os.ReadFile(before.Installation.Resources[1].Stamp.Path); err != nil || string(raw) != `{"unrelated":true}` {
					t.Fatal("recovery changed client config")
				}
				for _, folder := range []string{"auth", "recovery"} {
					if raw, err := os.ReadFile(path.Join(before.Runtime.StateDir, folder, "quarantine-retained-key")); err != nil || string(raw) != "opaque "+folder+" fixture key" {
						t.Fatal("recovery rotated retained keys")
					}
				}
			})
		}
	}
}

func TestUninstallOwnedFileRecoveryRefusesUnknownQuarantineAndUnrelatedUpdates(t *testing.T) {
	for _, issue := range []string{"unrecorded-pair", "unknown-quarantine", "changed-retained", "new-source", "changed-journal", "changed-bootstrap", "unrelated-pair", "substituted-runtime", "loaded-job", "invalid-job", "service-error"} {
		t.Run(issue, func(t *testing.T) {
			point := "pair:runtime.json:after"
			if issue == "unrecorded-pair" {
				point = "ownership:before-publication"
			}
			state, before, source, observer, now := ownedFileRecoveryFixture(t, ResourceManifest, point)
			state.mu.Lock()
			pair, _, err := readInitialPublication(state.directory, state.platform)
			state.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			journalPath := path.Join(before.Runtime.StateDir, "setup", journalFile)
			rawJournal, _ := os.ReadFile(journalPath)
			journal, err := ReadFileEffectJournal(bytes.NewReader(rawJournal))
			if err != nil {
				t.Fatal(err)
			}
			effect := journal.Quarantines[0]
			switch issue {
			case "unknown-quarantine":
				journal.Quarantines[0].Phase, journal.Quarantines[0].After = EffectUnknown, nil
				raw, _ := json.Marshal(journal)
				writeFixture(t, journalPath, raw)
			case "changed-retained":
				writeFixture(t, path.Join(quarantineDirectory(effect.Path, effect.ID), quarantineRetainedName), []byte("user edit"))
			case "new-source":
				writeFixture(t, source.Target.Path, []byte("new user file"))
			case "changed-journal":
				writeFixture(t, journalPath, []byte(`{}`))
			case "changed-bootstrap":
				writeFixture(t, path.Join(before.Runtime.StateDir, "auth/bootstrap", enrollmentFile), []byte(`{}`))
			case "unrelated-pair":
				pair.Installation.State = StateFailed
				raw, _ := json.Marshal(pair)
				writeFixture(t, path.Join(before.Runtime.StateDir, initialPublicationFile), raw)
			case "substituted-runtime":
				target := path.Join(before.Runtime.StateDir, runtimeFile)
				raw, err := os.ReadFile(target)
				if err != nil || os.Rename(target, target+"-original") != nil {
					t.Fatal("fixture replacement")
				}
				writeFixture(t, target, raw)
			case "loaded-job":
				observer.value = ServiceObservation{Loaded: true, ProcessID: 77}
			case "invalid-job":
				observer.value = ServiceObservation{ProcessID: 77}
			case "service-error":
				observer.err = errors.New("DO-NOT-ECHO")
			}
			priorPair, _ := os.ReadFile(path.Join(before.Runtime.StateDir, initialPublicationFile))
			priorJournal, _ := os.ReadFile(journalPath)
			if session, _, _, err := BeginUninstallOwnedFileRecovery(context.Background(), state, observer, func() time.Time { return *now }, distinctAdditionRandom()); err == nil || session != nil || strings.Contains(err.Error(), "DO-NOT-ECHO") {
				t.Fatal("unproved recovery enabled", err)
			}
			actualPair, _ := os.ReadFile(path.Join(before.Runtime.StateDir, initialPublicationFile))
			actualJournal, _ := os.ReadFile(journalPath)
			if !bytes.Equal(priorPair, actualPair) || !bytes.Equal(priorJournal, actualJournal) {
				t.Fatal("failed recovery discovery wrote receipts")
			}
		})
	}
}

func TestUninstallOwnedFileRecoveryCorrelationTTLAndConsentAreOneShot(t *testing.T) {
	for _, issue := range []string{"cancel", "decline", "wrong-id", "wrong-digest", "expired", "rewound", "cancelled", "json-session"} {
		t.Run(issue, func(t *testing.T) {
			state, before, _, observer, now := ownedFileRecoveryFixture(t, ResourceService, "pair:intent")
			session, preview, digest := beginOwnedFileRecovery(t, state, observer, now)
			choice := ownedFileRecoveryChoice(preview, digest)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch issue {
			case "cancel":
				choice.Action, choice.ApproveEffects = "cancel", false
			case "decline":
				choice.ApproveEffects = false
			case "wrong-id":
				choice.PlanID += "0"
			case "wrong-digest":
				choice.PreviewSHA256 = strings.Repeat("0", 64)
			case "expired":
				*now = preview.ExpiresAt
			case "rewound":
				*now = preview.CreatedAt.Add(-time.Second)
			case "cancelled":
				cancel()
			case "json-session":
				var decoded UninstallOwnedFileRecoverySession
				if json.Unmarshal([]byte(`{}`), &decoded) != nil {
					t.Fatal("zero JSON session")
				}
				session = &decoded
			}
			root := path.Join(before.Runtime.StateDir, initialPublicationFile)
			prior, _ := os.ReadFile(root)
			result, err := RecoverApprovedUninstallOwnedFile(ctx, state, session, choice, func() time.Time { return *now })
			if issue == "cancel" || issue == "decline" {
				if err != nil || !result.Cancelled {
					t.Fatal("declined recovery dispatched", result, err)
				}
			} else if err == nil {
				t.Fatal("invalid recovery approval accepted")
			}
			if result.PublicationDispatched || result.Confirmed {
				t.Fatal("bad approval performed recovery")
			}
			if _, err := RecoverApprovedUninstallOwnedFile(context.Background(), state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return preview.CreatedAt }); err == nil {
				t.Fatal("old recovery approval reusable")
			}
			actual, _ := os.ReadFile(root)
			if !bytes.Equal(actual, prior) {
				t.Fatal("bad approval changed private pair")
			}
		})
	}
}

func TestUninstallOwnedFileRecoveryPreviewAndSessionExposeNoNativeAuthority(t *testing.T) {
	state, _, source, observer, now := ownedFileRecoveryFixture(t, ResourceManifest, "pair:intent")
	session, preview, digest := beginOwnedFileRecovery(t, state, observer, now)
	preview.Item.Path, preview.Scope = "/foreign/path", "file-move"
	if session.native.preview.Item.Path != source.Target.Path || session.native.preview.Scope != "recorded-owned-file-metadata-only" {
		t.Fatal("preview edit changed native authority")
	}
	for _, value := range []string{fmt.Sprintf("%v", *session), fmt.Sprintf("%#v", *session)} {
		if strings.Contains(value, source.Target.Path) || strings.Contains(value, "bootstrap=") {
			t.Fatal("native session leaked")
		}
	}
	raw, _ := json.Marshal(session)
	if strings.Contains(string(raw), source.Target.Path) || strings.Contains(string(raw), "bootstrap=") {
		t.Fatal("JSON exposed capability")
	}
	result, err := RecoverApprovedUninstallOwnedFile(context.Background(), state, session, ownedFileRecoveryChoice(preview, digest), func() time.Time { return *now })
	if err != nil || !result.Confirmed {
		t.Fatal("public metadata edits became effect authority", err)
	}
}
