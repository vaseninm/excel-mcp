//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// Native trust is represented solely by a fixture file in t.TempDir. This
// adapter has no shell/security/Keychain API, and is not linked into production.
type fileFixtureTrustAdapter struct {
	target   TrustTarget
	filename string
}

func (adapter fileFixtureTrustAdapter) Target() TrustTarget { return adapter.target }
func (adapter fileFixtureTrustAdapter) Observe(context.Context) (TrustProof, error) {
	data, err := os.ReadFile(adapter.filename)
	if errors.Is(err, os.ErrNotExist) {
		return TrustProof{}, nil
	}
	if err != nil {
		return TrustProof{}, err
	}
	var proof TrustProof
	if json.Unmarshal(data, &proof) != nil || !proof.valid() {
		return TrustProof{}, ErrInvalidModel
	}
	return proof, nil
}
func (adapter fileFixtureTrustAdapter) ApplySSL(ctx context.Context, before TrustProof) (TrustProof, error) {
	current, err := adapter.Observe(ctx)
	if err != nil || current != before {
		return TrustProof{}, ErrTrustConflict
	}
	after := trustedFixtureProof()
	data, _ := json.Marshal(after)
	file, err := os.OpenFile(adapter.filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return TrustProof{}, err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closed := file.Close()
	if err != nil {
		return TrustProof{}, err
	}
	if closed != nil {
		return TrustProof{}, closed
	}
	directory, err := os.Open(filepath.Dir(adapter.filename))
	if err != nil {
		return TrustProof{}, err
	}
	defer directory.Close()
	if err = directory.Sync(); err != nil {
		return TrustProof{}, err
	}
	return after, nil
}

type crashTrustJournal struct {
	TrustEffectJournalAccess
	stage string
}

func (journal crashTrustJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	phase := next.Trusts[len(next.Trusts)-1].Phase
	if journal.stage == "native" && phase == EffectCommitted {
		os.Exit(94)
	}
	published, err := journal.TrustEffectJournalAccess.Publish(before, next)
	if err == nil && journal.stage == "intent" && phase == EffectIntent {
		os.Exit(93)
	}
	if err == nil && journal.stage == "committed" && phase == EffectCommitted {
		os.Exit(95)
	}
	return published, err
}

func TestTrustEffectsCrashHelper(t *testing.T) {
	stage := os.Getenv("EXCEL_SETUP_TRUST_FIXTURE_STAGE")
	if stage == "" {
		return
	}
	userID, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_TRUST_FIXTURE_UID"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: os.Getenv("EXCEL_SETUP_TRUST_FIXTURE_HOME"), ConfigDir: os.Getenv("EXCEL_SETUP_TRUST_FIXTURE_HOME"), UserID: userID}
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	now, err := time.Parse(time.RFC3339Nano, os.Getenv("EXCEL_SETUP_TRUST_FIXTURE_TIME"))
	if err != nil {
		t.Fatal(err)
	}
	target, err := LoadManagedTrustTarget(platform, nil, snapshot, now)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := NewPrivateTrustEffectJournal(platform, nil, snapshot, target)
	if err != nil {
		t.Fatal(err)
	}
	adapter := fileFixtureTrustAdapter{target: target, filename: filepath.Join(platform.HomeDir, "native-trust.fixture.json")}
	_, err = ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, crashTrustJournal{TrustEffectJournalAccess: journal, stage: stage}, TrustConsent{Target: target, ApprovedAt: now}, trustFixtureID, func() time.Time { now = now.Add(time.Second); return now })
	t.Fatal("crash fixture unexpectedly returned", err)
}

func TestJournalledTrustRecoversAfterProcessExitAtEachDurableBoundary(t *testing.T) {
	for _, stage := range []string{"intent", "native", "committed"} {
		t.Run(stage, func(t *testing.T) {
			platform, snapshot, journal, _, consent, _ := trustEffectFixture(t)
			// Keep explicit sentinels for auth/recovery files; none is regenerated.
			for _, name := range []string{"auth", "recovery"} {
				root := filepath.Join(snapshot.Runtime.StateDir, name)
				if err := os.Mkdir(root, 0o700); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, filepath.Join(root, "fixture-retained"), []byte(name+":keep-exact"))
			}
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command(binary, "-test.run=^TestTrustEffectsCrashHelper$")
			command.Env = []string{"EXCEL_SETUP_TRUST_FIXTURE_STAGE=" + stage, "EXCEL_SETUP_TRUST_FIXTURE_HOME=" + platform.HomeDir,
				"EXCEL_SETUP_TRUST_FIXTURE_UID=" + strconv.Itoa(platform.UserID), "EXCEL_SETUP_TRUST_FIXTURE_TIME=" + consent.ApprovedAt.Format(time.RFC3339Nano), "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != map[string]int{"intent": 93, "native": 94, "committed": 95}[stage] {
				t.Fatalf("fixture did not crash at expected boundary: %v %s", err, output)
			}
			adapter := fileFixtureTrustAdapter{target: journal.Target(), filename: filepath.Join(platform.HomeDir, "native-trust.fixture.json")}
			current, err := adapter.Observe(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			loaded, decision, err := ReconcileJournalledTrustEffect(context.Background(), adapter, journal, trustFixtureID, consent.ApprovedAt.Add(time.Minute))
			wanted := map[string]EffectPhase{"intent": EffectNotApplied, "native": EffectUnknown, "committed": EffectCommitted}[stage]
			if err != nil || decision.Phase != wanted || decision.RetrySafe || len(loaded.Journal.Trusts) != 1 {
				t.Fatal(decision, err)
			}
			after, err := adapter.Observe(context.Background())
			if err != nil || current != after {
				t.Fatal("recovery rewrote native fixture", err)
			}
			for _, name := range []string{"auth", "recovery"} {
				data, err := os.ReadFile(filepath.Join(snapshot.Runtime.StateDir, name, "fixture-retained"))
				if err != nil || string(data) != name+":keep-exact" {
					t.Fatal("authentication/recovery changed", err)
				}
			}
			pair, err := journal.Snapshot()
			if err != nil || !reflect.DeepEqual(pair, snapshot) {
				t.Fatal("private pair changed during recovery", err)
			}
		})
	}
}
