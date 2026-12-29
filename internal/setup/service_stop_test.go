//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

type fakeStopLaunchd struct {
	fakeLaunchd
	stops    int
	stopHook func()
	stopErr  error
	keepJob  bool
}

func (adapter *fakeStopLaunchd) Bootout(ctx context.Context, before LaunchAgentStatus) error {
	if ctx.Err() != nil || !before.Ready || before.Service != adapter.observation {
		return ErrServiceConflict
	}
	adapter.stops++
	if !adapter.keepJob {
		adapter.observation = ServiceObservation{}
	}
	if adapter.stopHook != nil {
		adapter.stopHook()
	}
	return adapter.stopErr
}

func runningServiceStopFixture(t *testing.T) (Platform, Snapshot, *LocalLaunchAgentFiles, *PrivateServiceEffectJournal, func() time.Time, *fakeStopLaunchd, *fakeServiceIdentity) {
	platform, snapshot, files, journal, clock := installedServiceEffectFixture(t)
	adapter := &fakeStopLaunchd{fakeLaunchd: fakeLaunchd{observation: ServiceObservation{Loaded: true, ProcessID: 777}}}
	verifier := &fakeServiceIdentity{value: RelayIdentity{InstallationID: snapshot.Runtime.InstallationID, Generation: snapshot.Runtime.Generation, Origin: snapshot.Runtime.Origin, ProcessID: 777}}
	return platform, snapshot, files, journal, clock, adapter, verifier
}

func TestJournalledServiceStopRestartKeepsIdentityKeysAndExactPlist(t *testing.T) {
	platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
	before, err := files.Read(adapterAgent(t, snapshot, platform))
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string][]byte{}
	for _, directory := range []string{"auth", "recovery"} {
		folder := filepath.Join(snapshot.Runtime.StateDir, directory)
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(folder, "opaque-fixture-key")
		keys[name] = []byte("opaque-existing-" + directory)
		if err := os.WriteFile(name, keys[name], 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = state.Close(); err != nil {
		t.Fatal(err)
	}
	verifier.hook = func() {
		unlocked, err := OpenPrivateState(platform, nil, false)
		if err != nil {
			t.Fatal("private lock retained during stop TLS", err)
		}
		_ = unlocked.Close()
	}
	result, err := RestartJournalledLaunchAgent(context.Background(), snapshot, platform, files, adapter, verifier, journal, serviceEffectID("3"), serviceEffectID("4"), clock)
	if err != nil || !result.Start.Status.Ready || result.Stop.Status.Service.Loaded || adapter.stops != 1 || adapter.bootstraps != 1 {
		t.Fatal("restart", result, err)
	}
	loaded, err := journal.Snapshot()
	if err != nil || !reflect.DeepEqual(loaded, snapshot) {
		t.Fatal("restart changed protected identity/configuration", err)
	}
	after, err := files.Read(before.Agent)
	if err != nil || after.Proof != before.Proof {
		t.Fatal("restart rewrote plist", err)
	}
	for name, before := range keys {
		after, err := os.ReadFile(name)
		if err != nil || string(after) != string(before) {
			t.Fatal("restart regenerated auth/recovery material", err)
		}
	}
	effects := result.Start.Journal.Journal.Services
	if len(effects) != 3 || effects[1].Action != ServiceStop || effects[1].Phase != EffectCommitted || effects[2].Action != ServiceStart || effects[2].Phase != EffectCommitted {
		t.Fatal("restart did not retain separate receipts")
	}
}

func adapterAgent(t *testing.T, snapshot Snapshot, platform Platform) LaunchAgent {
	t.Helper()
	agent, err := ManagedLaunchAgent(snapshot.Runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	return agent
}

func TestJournalledServiceStopNeverActsOnForeignOrChangedEvidence(t *testing.T) {
	for _, mode := range []string{"foreign TLS PID", "foreign origin", "port occupant", "failed job", "PID changes after intent", "file changes after intent", "cancel after intent"} {
		t.Run(mode, func(t *testing.T) {
			platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fault := &faultServiceJournal{ServiceEffectJournalAccess: journal}
			switch mode {
			case "foreign TLS PID":
				verifier.value.ProcessID++
			case "foreign origin":
				verifier.value.Origin = "https://127.0.0.1:33018"
			case "port occupant":
				verifier.err = errors.New("foreign listener")
			case "failed job":
				adapter.observation = ServiceObservation{Loaded: true, LastExitStatus: 1}
			default:
				fault.hook = func(next FileEffectJournal) {
					if next.Services[len(next.Services)-1].Action != ServiceStop {
						return
					}
					switch mode {
					case "PID changes after intent":
						adapter.observation.ProcessID++
					case "file changes after intent":
						if err := os.Chmod(files.Agent().Path, 0o640); err != nil {
							t.Fatal(err)
						}
					case "cancel after intent":
						cancel()
					}
				}
			}
			if _, err := StopJournalledLaunchAgent(ctx, snapshot, platform, files, adapter, verifier, fault, serviceEffectID("3"), clock); err == nil || adapter.stops != 0 || adapter.bootstraps != 0 {
				t.Fatal("unverified service acted upon", err)
			}
		})
	}
}

func TestJournalledServiceStopLostReceiptBlocksRestartAndReconcilesReadOnly(t *testing.T) {
	for _, mode := range []string{"intent failed", "commit failed", "lost commit", "lost bootout", "timeout", "foreign replacement"} {
		t.Run(mode, func(t *testing.T) {
			platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
			fault := &faultServiceJournal{ServiceEffectJournalAccess: journal}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			switch mode {
			case "intent failed":
				fault.fail = 1
			case "commit failed", "lost commit", "foreign replacement":
				fault.fail, fault.lose = 2, mode == "lost commit"
			case "lost bootout":
				adapter.stopErr = ErrServiceUnavailable
			case "timeout":
				adapter.keepJob = true
				adapter.stopErr = context.DeadlineExceeded
			}
			if _, err := RestartJournalledLaunchAgent(ctx, snapshot, platform, files, adapter, verifier, fault, serviceEffectID("3"), serviceEffectID("4"), clock); err == nil || adapter.bootstraps != 0 {
				t.Fatal("restart ignored lost stop receipt", err)
			}
			if mode == "intent failed" {
				if adapter.stops != 0 {
					t.Fatal("stop preceded intent")
				}
				return
			}
			if mode != "lost commit" {
				if _, err := RestartJournalledLaunchAgent(context.Background(), snapshot, platform, files, adapter, verifier, journal, serviceEffectID("5"), serviceEffectID("6"), clock); !errors.Is(err, ErrServiceOutcome) {
					t.Fatal("pending stop blindly restarted", err)
				}
			}
			if mode == "foreign replacement" {
				adapter.observation = ServiceObservation{Loaded: true, ProcessID: 888}
			}
			_, decision, err := ReconcileJournalledServiceEffect(context.Background(), platform, files, adapter, verifier, journal, serviceEffectID("3"), clock())
			want := EffectCommitted
			if mode == "timeout" {
				want = EffectNotApplied
			} else if mode == "foreign replacement" {
				want = EffectUnknown
			}
			if err != nil || decision.Phase != want || decision.RetrySafe || adapter.stops != 1 || adapter.bootstraps != 0 {
				t.Fatal("reconcile", decision, err)
			}
		})
	}
}

func TestJournalledServiceRestartPreflightsFreshIDsBeforeStop(t *testing.T) {
	platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
	for _, ids := range [][2]string{{serviceEffectID("3"), serviceEffectID("3")}, {serviceEffectID("3"), serviceFixtureID}, {serviceFixtureID, serviceEffectID("3")}} {
		if _, err := RestartJournalledLaunchAgent(context.Background(), snapshot, platform, files, adapter, verifier, journal, ids[0], ids[1], clock); err == nil || adapter.stops != 0 {
			t.Fatal("bad restart IDs stopped service", err)
		}
	}
}

type stopPreflightJournal struct {
	ServiceEffectJournalAccess
	history FileEffectJournalSnapshot
}

func (journal stopPreflightJournal) Load() (FileEffectJournalSnapshot, error) {
	return journal.history, nil
}

func TestJournalledServiceRestartReservesBothHistorySlotsBeforeStop(t *testing.T) {
	platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
	history, err := journal.Load()
	if err != nil {
		t.Fatal(err)
	}
	entry := history.Journal.Services[0]
	history.Journal.Services = nil
	for i := 0; i < MaxFileEffects-1; i++ {
		copy := entry
		copy.ID = fmt.Sprintf("effect-v1.%032x", i+100)
		copy.CreatedAt = copy.UpdatedAt
		history.Journal.Services = append(history.Journal.Services, copy)
	}
	if err := history.Journal.Validate(); err != nil {
		t.Fatal(err)
	}
	full := stopPreflightJournal{journal, history}
	if _, err := RestartJournalledLaunchAgent(context.Background(), snapshot, platform, files, adapter, verifier, full, serviceEffectID("3"), serviceEffectID("4"), clock); err == nil || adapter.stops != 0 || adapter.bootstraps != 0 {
		t.Fatal("restart stopped service without capacity for both effects", err)
	}
}

func TestJournalledServiceRestartPreflightsTrustAndDirectoryIDsBeforeStop(t *testing.T) {
	for _, kind := range []string{"trust", "client-directory", "manifest-directory"} {
		for _, position := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/id-%d", kind, position), func(t *testing.T) {
				platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
				history, err := journal.Load()
				if err != nil {
					t.Fatal(err)
				}
				id := serviceEffectID("5")
				appendRestartPreflightReceipt(t, &history.Journal, kind, id)
				if err := history.Journal.Validate(); err != nil {
					t.Fatal(err)
				}
				before, err := files.Read(adapterAgent(t, snapshot, platform))
				if err != nil {
					t.Fatal(err)
				}
				ids := [2]string{serviceEffectID("3"), serviceEffectID("4")}
				ids[position] = id
				_, err = RestartJournalledLaunchAgent(context.Background(), snapshot, platform, files, adapter, verifier, stopPreflightJournal{journal, history}, ids[0], ids[1], clock)
				if !errors.Is(err, ErrStateConflict) || adapter.stops != 0 || adapter.bootstraps != 0 || verifier.calls != 0 {
					t.Fatal("ID conflict crossed native stop boundary", err)
				}
				after, err := files.Read(before.Agent)
				if err != nil || !reflect.DeepEqual(before, after) {
					t.Fatal("preflight changed plist", err)
				}
				unchanged, err := journal.Load()
				if err != nil || unchanged.Stamp != history.Stamp {
					t.Fatal("preflight changed journal", err)
				}
			})
		}
	}
}

func TestJournalledServiceRestartCountsBothDirectoryReceiptKindsBeforeStop(t *testing.T) {
	for _, kind := range []string{"client-directory", "manifest-directory"} {
		t.Run(kind, func(t *testing.T) {
			platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
			history, err := journal.Load()
			if err != nil {
				t.Fatal(err)
			}
			for i := history.Journal.effectCount(); i < MaxFileEffects-1; i++ {
				appendRestartPreflightReceipt(t, &history.Journal, kind, fmt.Sprintf("effect-v1.%032x", i+100))
			}
			if err := history.Journal.Validate(); err != nil {
				t.Fatal(err)
			}
			_, err = RestartJournalledLaunchAgent(context.Background(), snapshot, platform, files, adapter, verifier, stopPreflightJournal{journal, history}, serviceEffectID("3"), serviceEffectID("4"), clock)
			if !errors.Is(err, ErrInvalidModel) || adapter.stops != 0 || adapter.bootstraps != 0 || verifier.calls != 0 {
				t.Fatal("directory receipts ignored before stop", err)
			}
		})
	}
}

// Terminal receipts keep a valid typed history; no native resource is created.
func appendRestartPreflightReceipt(t *testing.T, journal *FileEffectJournal, kind, id string) {
	t.Helper()
	switch kind {
	case "trust":
		effect := testTrustEffect()
		effect.ID, effect.Target.InstallationID, effect.Phase = id, journal.InstallationID, EffectNotApplied
		effect.Target.NotBefore = journal.UpdatedAt.Add(-time.Minute)
		effect.Target.NotAfter = journal.UpdatedAt.Add(30 * 24 * time.Hour)
		effect.CreatedAt, effect.UpdatedAt, effect.Consent.Target = journal.UpdatedAt, journal.UpdatedAt, effect.Target
		effect.Consent.ApprovedAt = journal.UpdatedAt
		journal.Trusts = append(journal.Trusts, effect)
	case "client-directory":
		effect := directoryEffectModelFixture()
		effect.ID, effect.Phase, effect.CreatedAt, effect.UpdatedAt = id, EffectNotApplied, journal.UpdatedAt, journal.UpdatedAt
		journal.Directories = append(journal.Directories, effect)
	case "manifest-directory":
		effect := manifestDirectoryModelFixture()
		effect.ID, effect.InstallationID, effect.Phase = id, journal.InstallationID, EffectNotApplied
		effect.CreatedAt, effect.UpdatedAt = journal.UpdatedAt, journal.UpdatedAt
		journal.ManifestDirectories = append(journal.ManifestDirectories, effect)
	default:
		t.Fatal("unknown receipt kind")
	}
}

func TestJournalledServiceAlreadyStoppedIsReadOnlyNoop(t *testing.T) {
	platform, snapshot, files, journal, clock, adapter, verifier := runningServiceStopFixture(t)
	adapter.observation = ServiceObservation{}
	before, err := journal.Load()
	if err != nil {
		t.Fatal(err)
	}
	after, err := StopJournalledLaunchAgent(context.Background(), snapshot, platform, files, adapter, verifier, journal, serviceEffectID("3"), clock)
	if err != nil || after.Status.Service.Loaded || after.Journal.Stamp != before.Stamp || adapter.stops != 0 || verifier.calls != 0 {
		t.Fatal("already stopped job was mutated", err)
	}
}
