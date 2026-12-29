//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"io"
	"os"
	"path"
	"reflect"
	"testing"
	"time"
)

type ownedFilesEntropy func([]byte) (int, error)

func (reader ownedFilesEntropy) Read(data []byte) (int, error) { return reader(data) }

func uninstallBothOwnedFilesFixture(t *testing.T) (*PrivateState, Snapshot, *uninstallFilesServiceFixture, *time.Time) {
	t.Helper()
	state, before, _, observer, now := uninstallOwnedFilesFixture(t, ResourceManifest)
	platform := state.platform
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := NewLocalLaunchAgentFiles(before.Runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path.Dir(files.agent.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	journal, err := NewPrivateServiceEffectJournal(platform, nil, before)
	if err != nil {
		t.Fatal(err)
	}
	publication, err := InstallJournalledLaunchAgent(context.Background(), before, platform, files, journal, serviceFixtureID, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	before, _ = recordServiceFixtureOwnership(t, platform, before, publication.File, *now)
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	*now = now.Add(time.Minute)
	return state, before, observer, now
}

func TestUninstallOwnedFilesTwoResourcesUseOriginalConsentAndPreservePartialOutcome(t *testing.T) {
	for _, issue := range []string{"success", "second-file-edited", "second-native-failure", "consent-expired-after-first"} {
		t.Run(issue, func(t *testing.T) {
			state, before, observer, now := uninstallBothOwnedFilesFixture(t)
			session, preview, digest := beginOwnedFiles(t, state, observer, now)
			if len(preview.Items) != 2 || preview.Items[0].Kind != ResourceManifest || preview.Items[1].Kind != ResourceService {
				t.Fatal("unexpected two-resource preview")
			}
			firstDone := false
			session.native.checkpoint = func(point string) error {
				if point == string(ResourceManifest)+":ownership:committed" && !firstDone {
					firstDone = true
					if issue == "second-file-edited" {
						writeFixture(t, preview.Items[1].Path, []byte("edited service, preserve me"))
					}
					if issue == "consent-expired-after-first" {
						*now = preview.ExpiresAt
					}
				}
				if issue == "second-native-failure" && point == string(ResourceService)+":directory-prepared" {
					return io.EOF
				}
				return nil
			}
			result, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return *now }, distinctAdditionRandom())
			if !firstDone {
				t.Fatal("first resource was not reached", err)
			}
			switch issue {
			case "success":
				if err != nil || len(result.Quarantined) != 2 || result.Pending || result.OwnershipPending {
					t.Fatal("two-resource phase incomplete", result, err)
				}
			case "second-file-edited":
				if err != nil || len(result.Quarantined) != 1 || len(result.Retained) != 1 || result.Pending || result.OwnershipPending {
					t.Fatal("changed second resource did not preserve first result", result, err)
				}
				if raw, err := os.ReadFile(preview.Items[1].Path); err != nil || string(raw) != "edited service, preserve me" {
					t.Fatal("changed second file touched")
				}
			case "second-native-failure":
				if err == nil || len(result.Quarantined) != 1 || !result.Pending || result.OwnershipPending {
					t.Fatal("partial native outcome hidden", result, err)
				}
			case "consent-expired-after-first":
				// The first metadata receipt can commit before its final consent
				// check fails. It remains historical evidence, not full readiness.
				if err == nil || len(result.Quarantined) != 1 || result.Pending || !result.OwnershipPending {
					t.Fatal("late expiry was refreshed or hidden", result, err)
				}
			}
			after, loadErr := state.Load()
			if loadErr != nil {
				t.Fatal("complete private pair not readable", loadErr)
			}
			wantGeneration := before.Runtime.Generation + 1
			wantResources := []OwnedResource{before.Installation.Resources[1]}
			if issue == "success" {
				wantGeneration++
				wantResources = []OwnedResource{}
			}
			if after.Runtime.Generation != wantGeneration || !reflect.DeepEqual(after.Installation.Resources, wantResources) {
				t.Fatal("partial resource ownership was hidden or rewritten")
			}
		})
	}
}

func TestUninstallOwnedFilesEntropyCannotExtendTTLOrPartiallyAllocateEffects(t *testing.T) {
	for _, issue := range []string{"begin-expired", "begin-cancelled", "effect-expired", "effect-cancelled", "effect-collision", "second-id-eof", "second-id-duplicate"} {
		t.Run(issue, func(t *testing.T) {
			state, before, observer, now := uninstallBothOwnedFilesFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store, _ := NewPrivateFileEffectJournal(state)
			prior, _ := store.Load()
			reader := distinctAdditionRandom()
			calls := 0
			entropy := ownedFilesEntropy(func(data []byte) (int, error) {
				calls++
				if issue == "second-id-eof" && calls == 2 {
					return 0, io.EOF
				}
				if issue == "second-id-duplicate" {
					return bytes.NewReader(bytes.Repeat([]byte{7}, len(data))).Read(data)
				}
				if issue == "effect-collision" {
					return bytes.NewReader([]byte{0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf0, 0x12, 0x34, 0x56, 0x78, 0x9a, 0xbc, 0xde, 0xf1}).Read(data)
				}
				if issue == "begin-expired" || issue == "effect-expired" {
					*now = now.Add(15 * time.Minute)
				}
				if issue == "begin-cancelled" || issue == "effect-cancelled" {
					cancel()
				}
				return reader.Read(data)
			})
			if issue == "begin-expired" || issue == "begin-cancelled" {
				if session, _, _, err := BeginUninstallOwnedFiles(ctx, state, observer, func() time.Time { return *now }, entropy); err == nil || session != nil {
					t.Fatal("entropy refreshed begin consent")
				}
			} else {
				session, preview, digest := beginOwnedFiles(t, state, observer, now)
				if result, err := ApplyApprovedUninstallOwnedFiles(ctx, state, session, ownedFilesChoice(preview, digest), func() time.Time { return *now }, entropy); err == nil || len(result.Quarantined) != 0 || result.Pending || result.OwnershipPending {
					t.Fatal("late entropy caused partial effect", result, err)
				}
			}
			after, _ := store.Load()
			current, _ := state.Load()
			if !reflect.DeepEqual(prior, after) || !reflect.DeepEqual(current, before) {
				t.Fatal("entropy failure mutated receipts or ownership")
			}
			for _, resource := range before.Installation.Resources {
				if _, err := os.Stat(resource.Stamp.Path); err != nil {
					t.Fatal("entropy failure touched source", err)
				}
			}
		})
	}
}

func TestUninstallOwnedFilesPreflightsAllOwnershipHistorySlots(t *testing.T) {
	state, before, observer, now := uninstallBothOwnedFilesFixture(t)
	for before.Runtime.Generation < MaxPrivatePairHistory {
		*now = now.Add(time.Second)
		runtime, installation := nextPrivatePair(t, before, *now)
		var err error
		before, err = state.PublishJournalled(before, runtime, installation, *now)
		if err != nil {
			t.Fatal("fixture history fill", err)
		}
	}
	// One slot remains, but this preview needs two. Reject before BOTH files,
	// rather than discovering a predictable overflow after moving the second.
	session, preview, digest := beginOwnedFiles(t, state, observer, now)
	store, _ := NewPrivateFileEffectJournal(state)
	prior, _ := store.Load()
	result, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return *now }, distinctAdditionRandom())
	if err == nil || len(result.Quarantined) != 0 || result.Pending || result.OwnershipPending {
		t.Fatal("known ownership capacity failure caused native effects", result, err)
	}
	after, _ := store.Load()
	current, _ := state.Load()
	if !reflect.DeepEqual(prior, after) || !reflect.DeepEqual(current, before) {
		t.Fatal("capacity refusal mutated receipts")
	}
	for _, resource := range before.Installation.Resources {
		if _, err := os.Stat(resource.Stamp.Path); err != nil {
			t.Fatal("capacity refusal touched source", err)
		}
	}
}

func TestUninstallOwnedFilesNeverUsesRecordedForeignPathsAsTargets(t *testing.T) {
	state, before, source, observer, now := uninstallOwnedFilesFixture(t, ResourceService)
	foreign := path.Join(state.platform.HomeDir, "foreign-service.plist")
	writeFixture(t, foreign, source.Data)
	runtime, installation := nextPrivatePair(t, before, *now)
	installation.Resources = append([]OwnedResource(nil), installation.Resources...)
	installation.Resources[0].Stamp.Path = foreign
	var err error
	before, err = state.PublishJournalled(before, runtime, installation, *now)
	if err != nil {
		t.Fatal("foreign-path fixture metadata", err)
	}
	session, preview, digest := beginOwnedFiles(t, state, observer, now)
	if len(preview.Items) != 1 || preview.Items[0].State != "review-required" {
		t.Fatal("foreign recorded path was accepted")
	}
	result, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return *now }, distinctAdditionRandom())
	if err != nil || len(result.Retained) != 1 || len(result.Quarantined) != 0 {
		t.Fatal("foreign-path review was not retained", result, err)
	}
	for _, target := range []string{foreign, source.Target.Path} {
		if raw, err := os.ReadFile(target); err != nil || !bytes.Equal(raw, source.Data) {
			t.Fatal("foreign path or unrecorded original changed")
		}
	}
	after, _ := state.Load()
	if !reflect.DeepEqual(after, before) {
		t.Fatal("foreign path metadata adopted or forgotten")
	}
}

func TestUninstallOwnedFilesRetainsOtherOwnedResourcesAndClientConfig(t *testing.T) {
	state, before, _, observer, now := uninstallOwnedFilesFixture(t, ResourceManifest)
	foreign := path.Join(state.platform.HomeDir, ".claude.json")
	writeFixture(t, foreign, []byte(`{"unrelated":true}`))
	files := &LocalClientFiles{userID: state.platform.UserID, targets: map[ClientTarget]bool{{Path: foreign}: true}}
	file, err := files.Read(ClientTarget{Path: foreign})
	if err != nil {
		t.Fatal(err)
	}
	other := OwnedResource{Kind: ResourceClient, Client: ClientClaudeCode, Stamp: ResourceStamp{Path: foreign, Identity: file.Stamp.Identity, SHA256: file.Stamp.SHA256}}
	runtime, installation := nextPrivatePair(t, before, *now)
	installation.Resources = append(append([]OwnedResource(nil), installation.Resources...), other)
	before, err = state.PublishJournalled(before, runtime, installation, *now)
	if err != nil {
		t.Fatal(err)
	}
	session, preview, digest := beginOwnedFiles(t, state, observer, now)
	if len(preview.Items) != 1 || preview.Items[0].Kind != ResourceManifest {
		t.Fatal("file preview exposed another resource kind")
	}
	result, err := ApplyApprovedUninstallOwnedFiles(context.Background(), state, session, ownedFilesChoice(preview, digest), func() time.Time { return *now }, distinctAdditionRandom())
	if err != nil || len(result.Quarantined) != 1 || result.Pending || result.OwnershipPending {
		t.Fatal("isolated file removal incomplete", result, err)
	}
	after, err := state.Load()
	if err != nil || !reflect.DeepEqual(after.Installation.Resources, []OwnedResource{other}) {
		t.Fatal("file phase forgot another resource", err)
	}
	actual, err := files.Read(ClientTarget{Path: foreign})
	if err != nil || !sameClientFile(actual, file) {
		t.Fatal("file phase changed client config", err)
	}
}
