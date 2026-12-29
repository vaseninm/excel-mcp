//go:build darwin || linux

package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"excel-mcp/tests/setup/certfixtures"
)

const trustFixtureID = "effect-v1.abcdef0123456789abcdef0123456789"

type fixtureTrustAdapter struct {
	mu                       sync.Mutex
	target                   TrustTarget
	proof                    TrustProof
	writes                   int
	observeError, applyError error
	partialImport            bool
	hook                     func(TrustProof)
}

func (adapter *fixtureTrustAdapter) Target() TrustTarget { return adapter.target }
func (adapter *fixtureTrustAdapter) Observe(context.Context) (TrustProof, error) {
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	return adapter.proof, adapter.observeError
}
func (adapter *fixtureTrustAdapter) ApplySSL(ctx context.Context, before TrustProof) (TrustProof, error) {
	adapter.mu.Lock()
	defer adapter.mu.Unlock()
	if ctx.Err() != nil || before != adapter.proof {
		return TrustProof{}, ErrTrustConflict
	}
	if adapter.hook != nil {
		adapter.hook(before)
	}
	adapter.writes++
	if adapter.applyError != nil {
		if adapter.partialImport {
			adapter.proof = TrustProof{CertificatePresent: true, CertificateIdentity: "certificate:partial-import"}
		}
		return TrustProof{}, adapter.applyError
	}
	after := trustedFixtureProof()
	if before.CertificatePresent {
		after.CertificateIdentity = before.CertificateIdentity
	}
	adapter.proof = after
	return after, nil
}

func trustedFixtureProof() TrustProof {
	return TrustProof{CertificatePresent: true, CertificateIdentity: "certificate:fixture", RecordPresent: true,
		RecordIdentity: "trust:fixture", RecordSHA256: strings.Repeat("d", 64), NarrowSSL: true}
}

func trustEffectFixture(t *testing.T) (Platform, Snapshot, *PrivateTrustEffectJournal, *fixtureTrustAdapter, TrustConsent, func() time.Time) {
	t.Helper()
	platform, state, snapshot := newState(t)
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	now := testNow().Add(time.Hour)
	bundle, err := certfixtures.New(now)
	if err != nil {
		t.Fatal(err)
	}
	diagnostic := filepath.Join(platform.HomeDir, "diagnostic-fixture")
	if err = bundle.WriteNew(diagnostic); err != nil {
		t.Fatal(err)
	}
	ca, err := os.ReadFile(filepath.Join(diagnostic, "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Dir(snapshot.Runtime.TLS.CA), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, snapshot.Runtime.TLS.CA, ca)
	target, err := LoadManagedTrustTarget(platform, nil, snapshot, now)
	if err != nil {
		t.Fatal(err)
	}
	journal, err := NewPrivateTrustEffectJournal(platform, nil, snapshot, target)
	if err != nil {
		t.Fatal(err)
	}
	consent := TrustConsent{Target: target, ApprovedAt: now}
	return platform, snapshot, journal, &fixtureTrustAdapter{target: target}, consent, func() time.Time { now = now.Add(time.Second); return now }
}

type faultTrustJournal struct {
	TrustEffectJournalAccess
	calls, fail int
	lose        bool
	hook        func(FileEffectJournal)
}

func (journal *faultTrustJournal) Publish(before *FileEffectJournalSnapshot, next FileEffectJournal) (FileEffectJournalSnapshot, error) {
	journal.calls++
	if journal.hook != nil {
		journal.hook(next)
	}
	if journal.calls == journal.fail && !journal.lose {
		return FileEffectJournalSnapshot{}, ErrStateDurability
	}
	after, err := journal.TrustEffectJournalAccess.Publish(before, next)
	if err == nil && journal.calls == journal.fail && journal.lose {
		return FileEffectJournalSnapshot{}, ErrStateDurability
	}
	return after, err
}

func TestJournalledTrustDurableBoundariesAndObservationOnlyRecovery(t *testing.T) {
	for _, mode := range []string{"normal", "intent failure", "lost intent", "commit failure", "lost commit", "native failure", "native denied"} {
		t.Run(mode, func(t *testing.T) {
			platform, snapshot, journal, adapter, consent, clock := trustEffectFixture(t)
			fault := &faultTrustJournal{TrustEffectJournalAccess: journal}
			switch mode {
			case "intent failure":
				fault.fail = 1
			case "lost intent":
				fault.fail, fault.lose = 1, true
			case "commit failure":
				fault.fail = 2
			case "lost commit":
				fault.fail, fault.lose = 2, true
			case "native failure", "native denied":
				adapter.applyError = errors.New("private native password exception")
				adapter.partialImport = mode == "native failure"
			}
			adapter.hook = func(before TrustProof) {
				loaded, err := journal.Load()
				if err != nil || len(loaded.Journal.Trusts) != 1 || loaded.Journal.Trusts[0].Phase != EffectIntent || loaded.Journal.Trusts[0].Before != before {
					t.Fatal("native effect preceded durable intent", err)
				}
				if _, err := journal.Snapshot(); err != nil {
					t.Fatal("installation lock held across native effect", err)
				}
			}
			result, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, fault, consent, trustFixtureID, clock)
			if (mode == "normal") != (err == nil) || err != nil && strings.Contains(err.Error(), "password") {
				t.Fatal(mode, err)
			}
			if mode == "intent failure" {
				if adapter.writes != 0 {
					t.Fatal("failed intent performed native effect")
				}
				if _, err := journal.Load(); !errors.Is(err, ErrStateMissing) {
					t.Fatal(err)
				}
				return
			}
			want := EffectCommitted
			if mode == "commit failure" || mode == "native failure" {
				want = EffectUnknown
			}
			if mode == "lost intent" || mode == "native denied" {
				want = EffectNotApplied
			}
			writes := adapter.writes
			current := adapter.proof
			loaded, decision, err := ReconcileJournalledTrustEffect(context.Background(), adapter, journal, trustFixtureID, clock())
			if err != nil || decision.Phase != want || decision.RetrySafe || loaded.Journal.Trusts[0].Phase != want {
				t.Fatal("incorrect native outcome", decision, err)
			}
			if adapter.writes != writes || adapter.proof != current {
				t.Fatal("reconciliation replayed or undid native effect")
			}
			again, err := journal.Load()
			if err != nil || again.Stamp != loaded.Stamp {
				t.Fatal("reconciliation was not durable", err)
			}
			if mode == "normal" && (result.Journal == nil || result.Journal.Journal.Trusts[0].After == nil) {
				t.Fatal("native receipt missing")
			}
			if want == EffectUnknown {
				_, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, journal, consent, serviceEffectID("b"), clock)
				if err != ErrTrustOutcome || adapter.writes != writes {
					t.Fatal("pending native effect bypassed", err)
				}
			}
		})
	}
}

func TestJournalledTrustConsentCancellationExistingRecordsAndRedaction(t *testing.T) {
	for _, mode := range []string{"missing approval", "foreign fingerprint", "foreign user", "all purposes", "invalid snapshot", "expired", "cancelled", "native read failure", "import only", "broad existing", "healthy existing", "cancel after intent"} {
		t.Run(mode, func(t *testing.T) {
			platform, snapshot, journal, adapter, consent, clock := trustEffectFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var access TrustEffectJournalAccess = journal
			switch mode {
			case "missing approval":
				consent = TrustConsent{}
			case "foreign fingerprint":
				consent.Target.Fingerprint = strings.Repeat("e", 64)
			case "foreign user":
				consent.Target.UserID++
			case "all purposes":
				consent.Target.Purpose = "all"
			case "invalid snapshot":
				snapshot.Installation.RuntimeSHA256 = strings.Repeat("e", 64)
			case "expired":
				clock = func() time.Time { return consent.Target.NotAfter }
			case "cancelled":
				cancel()
			case "native read failure":
				adapter.observeError = errors.New("sensitive native detail")
			case "import only":
				adapter.proof = TrustProof{CertificatePresent: true, CertificateIdentity: "certificate:existing"}
			case "broad existing":
				adapter.proof = trustedFixtureProof()
				adapter.proof.NarrowSSL = false
			case "healthy existing":
				adapter.proof = trustedFixtureProof()
			case "cancel after intent":
				access = &faultTrustJournal{TrustEffectJournalAccess: journal, hook: func(FileEffectJournal) { cancel() }}
			}
			result, err := ApplyJournalledSSLTrust(ctx, snapshot, platform, adapter, access, consent, trustFixtureID, clock)
			if mode == "import only" {
				if err != nil || result.Unchanged || adapter.writes != 1 || !result.Proof.NarrowSSL || result.Proof.CertificateIdentity != "certificate:existing" {
					t.Fatal("import treated as trust", err)
				}
			} else if mode == "healthy existing" {
				if err != nil || !result.Unchanged || adapter.writes != 0 || result.Journal != nil {
					t.Fatal("healthy trust adopted or rewritten", err)
				}
			} else if err == nil || adapter.writes != 0 || strings.Contains(err.Error(), "sensitive") {
				t.Fatal("invalid consent/state performed native effect", err)
			}
		})
	}
}

func TestTrustJournalRetainsChangedTargetsReceiptsAndHistory(t *testing.T) {
	for _, mode := range []string{"changed setting", "changed native identity", "removed record", "partial import", "foreign settings", "replacement CA", "redirected CA", "unsafe CA", "changed pair"} {
		t.Run(mode, func(t *testing.T) {
			platform, snapshot, journal, adapter, consent, clock := trustEffectFixture(t)
			access := TrustEffectJournalAccess(journal)
			if mode == "partial import" || mode == "foreign settings" {
				access = &faultTrustJournal{TrustEffectJournalAccess: journal, fail: 1, lose: true}
			}
			_, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, access, consent, trustFixtureID, clock)
			if err != nil && mode != "partial import" && mode != "foreign settings" {
				t.Fatal(err)
			}
			switch mode {
			case "changed setting":
				adapter.proof.RecordSHA256 = strings.Repeat("f", 64)
			case "changed native identity":
				adapter.proof.RecordIdentity = "trust:replacement"
			case "removed record":
				adapter.proof.RecordPresent, adapter.proof.RecordIdentity, adapter.proof.RecordSHA256, adapter.proof.NarrowSSL = false, "", "", false
			case "partial import":
				adapter.proof = TrustProof{CertificatePresent: true, CertificateIdentity: "certificate:partially-imported"}
			case "foreign settings":
				adapter.proof = trustedFixtureProof()
				adapter.proof.NarrowSSL = false
			case "replacement CA", "redirected CA":
				data, err := os.ReadFile(snapshot.Runtime.TLS.CA)
				if err != nil {
					t.Fatal(err)
				}
				replacement := filepath.Join(filepath.Dir(snapshot.Runtime.TLS.CA), "fixture-retained-ca.pem")
				writeFixture(t, replacement, data)
				if mode == "replacement CA" {
					err = os.Rename(replacement, snapshot.Runtime.TLS.CA)
				} else {
					if err = os.Rename(snapshot.Runtime.TLS.CA, filepath.Join(platform.HomeDir, "retained-ca.pem")); err == nil {
						err = os.Symlink(replacement, snapshot.Runtime.TLS.CA)
					}
				}
				if err != nil {
					t.Fatal(err)
				}
			case "unsafe CA":
				if err := os.Chmod(snapshot.Runtime.TLS.CA, 0o644); err != nil {
					t.Fatal(err)
				}
			case "changed pair":
				state, err := OpenPrivateState(platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				runtime, installation := snapshot.Runtime, snapshot.Installation
				runtime.Generation++
				installation.Generation++
				raw, _ := json.Marshal(runtime)
				installation.RuntimeSHA256, installation.UpdatedAt = contentDigest(raw), clock()
				if _, err := state.Publish(snapshot, runtime, installation); err != nil {
					t.Fatal(err)
				}
				if err := state.Close(); err != nil {
					t.Fatal(err)
				}
			}
			writes, before := adapter.writes, adapter.proof
			loaded, decision, err := ReconcileJournalledTrustEffect(context.Background(), adapter, journal, trustFixtureID, clock())
			if mode == "replacement CA" || mode == "redirected CA" || mode == "unsafe CA" || mode == "changed pair" {
				if err == nil {
					t.Fatal("replaced protected target was accepted")
				}
			} else {
				want := EffectConflict
				if mode == "partial import" {
					want = EffectUnknown
				}
				if err != nil || decision.Phase != want || decision.RetrySafe {
					t.Fatal(decision, err)
				}
				if mode != "partial import" && mode != "foreign settings" && loaded.Journal.Trusts[0].After == nil {
					t.Fatal("verified receipt discarded")
				}
			}
			if before != adapter.proof || writes != adapter.writes {
				t.Fatal("later native change overwritten")
			}
		})
	}
}

func TestTrustJournalRejectsTamperedCASConsentAndCrossNamespaceChanges(t *testing.T) {
	platform, snapshot, journal, adapter, consent, clock := trustEffectFixture(t)
	_, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, &faultTrustJournal{TrustEffectJournalAccess: journal, fail: 1, lose: true}, consent, trustFixtureID, clock)
	if err != ErrStateDurability {
		t.Fatal(err)
	}
	before, err := journal.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, mutation := range []func(*TrustEffect){
		func(e *TrustEffect) { e.Target.Fingerprint = strings.Repeat("e", 64) },
		func(e *TrustEffect) { e.Consent.ApprovedAt = e.Consent.ApprovedAt.Add(-time.Hour) },
		func(e *TrustEffect) {
			e.Before.CertificatePresent, e.Before.CertificateIdentity = true, "unrecorded:cert"
		},
		func(e *TrustEffect) { e.RuntimeSHA256 = strings.Repeat("e", 64) },
	} {
		next := before.Journal
		next.Sequence++
		next.UpdatedAt = clock()
		next.Trusts = append([]TrustEffect(nil), next.Trusts...)
		mutation(&next.Trusts[0])
		next.Trusts[0].UpdatedAt = next.UpdatedAt
		if _, err := journal.Publish(&before, next); err == nil {
			t.Fatal("immutable trust intent changed")
		}
	}
	next := before.Journal
	next.Sequence++
	next.UpdatedAt = clock()
	next.Trusts = nil
	if _, err := journal.Publish(&before, next); err == nil {
		t.Fatal("trust history discarded")
	}
	next = before.Journal
	next.Sequence++
	next.UpdatedAt = clock()
	next.Trusts = append([]TrustEffect(nil), next.Trusts...)
	next.Trusts[0].Phase, next.Trusts[0].UpdatedAt = EffectNotApplied, next.UpdatedAt
	after, err := journal.Publish(&before, next)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Publish(&before, next); err != ErrStateConflict {
		t.Fatal("stale journal accepted", err)
	}
	retry := after.Journal
	retry.Sequence++
	retry.UpdatedAt = clock()
	retry.Trusts = append([]TrustEffect(nil), retry.Trusts...)
	retry.Trusts[0].Phase, retry.Trusts[0].UpdatedAt = EffectIntent, retry.UpdatedAt
	if _, err := journal.Publish(&after, retry); err == nil {
		t.Fatal("terminal intent replayed")
	}
	final, err := journal.Load()
	if err != nil || !reflect.DeepEqual(final.Journal, after.Journal) {
		t.Fatal("rejected mutation changed history", err)
	}
}

func TestTrustClientServiceHistoryCoexistenceAndWholeConfigPreservation(t *testing.T) {
	platform, snapshot, journal, adapter, consent, clock := trustEffectFixture(t)
	publication, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, journal, consent, trustFixtureID, clock)
	if err != nil {
		t.Fatal(err)
	}
	trust := publication.Journal.Journal.Trusts[0]
	state, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	target := ClientTarget{Client: ClientCodex, Path: filepath.Join(platform.HomeDir, "config.toml")}
	writeFixture(t, target.Path, []byte("# preserved\nmodel = 'user-owned'\n"))
	files, err := NewLocalClientFiles(platform.UserID, []ClientTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	before, err := files.Read(target)
	if err != nil {
		t.Fatal(err)
	}
	edit, err := EditCodex(before.Data, snapshot.Runtime, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	backups, err := NewPrivateClientBackups(state)
	if err != nil {
		t.Fatal(err)
	}
	client, err := ApplyJournalledClientEdit(files, backups, store, snapshot.Runtime, before, edit, serviceEffectID("c"), clock)
	if err != nil || len(client.Journal.Journal.Trusts) != 1 || !reflect.DeepEqual(trust, client.Journal.Journal.Trusts[0]) {
		t.Fatal("client erased trust history", err)
	}
	if err = state.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(filepath.Join(platform.HomeDir, "Library"), 0o700); err != nil {
		t.Fatal(err)
	}
	agentFiles, err := NewLocalLaunchAgentFiles(snapshot.Runtime, platform)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = PrepareJournalledLaunchAgentDirectory(context.Background(), snapshot, platform, agentFiles, journal, serviceEffectID("d"), clock); err != nil {
		t.Fatal(err)
	}
	if _, err = InstallJournalledLaunchAgent(context.Background(), snapshot, platform, agentFiles, journal, serviceEffectID("e"), clock); err != nil {
		t.Fatal(err)
	}
	loaded, err := journal.Load()
	if err != nil || len(loaded.Journal.Services) != 2 || len(loaded.Journal.Effects) != 1 || !reflect.DeepEqual(trust, loaded.Journal.Trusts[0]) {
		t.Fatal("service erased prior histories", err)
	}
	// External edits are left intact while recovery records the conflict. Neither
	// the trust nor client backup can become a whole-configuration restore.
	later := []byte("# externally changed\nmodel = 'preserve-later'\n")
	writeFixture(t, target.Path, later)
	state, err = OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	store, err = NewPrivateFileEffectJournal(state)
	if err != nil {
		t.Fatal(err)
	}
	backups, err = NewPrivateClientBackups(state)
	if err != nil {
		t.Fatal(err)
	}
	_, decision, err := ReconcileJournalledClientEffect(files, backups, store, serviceEffectID("c"), clock())
	if err != nil || decision.Phase != EffectConflict || decision.RetrySafe {
		t.Fatal(decision, err)
	}
	if err = state.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target.Path)
	if err != nil || string(data) != string(later) {
		t.Fatal("whole config clobbered", err)
	}
	loaded, err = journal.Load()
	if err != nil || len(loaded.Journal.Services) != 2 || !reflect.DeepEqual(trust, loaded.Journal.Trusts[0]) {
		t.Fatal("recovery erased other evidence", err)
	}
}

func TestTrustJournalConcurrentMastersAndFreshApprovedRetry(t *testing.T) {
	platform, snapshot, journal, adapter, consent, clock := trustEffectFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	adapter.hook = func(TrustProof) { close(entered); <-release }
	finished := make(chan error, 1)
	go func() {
		_, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, journal, consent, trustFixtureID, clock)
		finished <- err
	}()
	<-entered
	other, err := NewPrivateTrustEffectJournal(platform, nil, snapshot, journal.Target())
	if err != nil {
		t.Fatal(err)
	}
	_, err = ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, other, consent, serviceEffectID("f"), func() time.Time { return consent.ApprovedAt.Add(time.Minute) })
	if err != ErrTrustOutcome {
		t.Fatal("second master bypassed pending intent", err)
	}
	close(release)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	if adapter.writes != 1 {
		t.Fatal("duplicate trust mutation")
	}
	// A failed intent may be classified, but a retry must use a fresh effect ID
	// and target-matching explicit consent rather than resetting the old record.
	platform, snapshot, journal, adapter, consent, clock = trustEffectFixture(t)
	_, err = ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, &faultTrustJournal{TrustEffectJournalAccess: journal, fail: 1, lose: true}, consent, trustFixtureID, clock)
	if err != ErrStateDurability {
		t.Fatal(err)
	}
	_, decision, err := ReconcileJournalledTrustEffect(context.Background(), adapter, journal, trustFixtureID, clock())
	if err != nil || decision.Phase != EffectNotApplied || decision.RetrySafe {
		t.Fatal(decision, err)
	}
	consent.ApprovedAt = clock()
	result, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, journal, consent, serviceEffectID("f"), clock)
	if err != nil || len(result.Journal.Journal.Trusts) != 2 || result.Journal.Journal.Trusts[0].Phase != EffectNotApplied || adapter.writes != 1 {
		t.Fatal("fresh approved retry failed", err)
	}
}

func TestTrustJournalSharedCapacityStopsBeforeNativeMutation(t *testing.T) {
	platform, snapshot, journal, adapter, consent, clock := trustEffectFixture(t)
	for i := 0; i < MaxFileEffects; i++ {
		// Distinct IDs and existing terminal records fill the shared bounded log.
		id := "effect-v1." + fmt.Sprintf("%032x", i+1)
		_, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, &faultTrustJournal{TrustEffectJournalAccess: journal, fail: 1, lose: true}, consent, id, clock)
		if err != ErrStateDurability {
			t.Fatal(i, err)
		}
		_, decision, err := ReconcileJournalledTrustEffect(context.Background(), adapter, journal, id, clock())
		if err != nil || decision.Phase != EffectNotApplied {
			t.Fatal(i, decision, err)
		}
	}
	before, err := journal.Load()
	if err != nil {
		t.Fatal(err)
	}
	_, err = ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, journal, consent, trustFixtureID, clock)
	if err == nil || adapter.writes != 0 {
		t.Fatal("capacity checked after mutation", err)
	}
	after, err := journal.Load()
	if err != nil || after.Stamp != before.Stamp {
		t.Fatal("full history pruned or rewritten", err)
	}
}

func TestTrustNativeCASPreservesConcurrentRecordAndRejectsOldClassification(t *testing.T) {
	platform, snapshot, journal, adapter, consent, clock := trustEffectFixture(t)
	foreign := trustedFixtureProof()
	foreign.NarrowSSL = false
	foreign.RecordIdentity = "trust:external-writer"
	fault := &faultTrustJournal{TrustEffectJournalAccess: journal, hook: func(FileEffectJournal) { adapter.proof = foreign }}
	_, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, fault, consent, trustFixtureID, clock)
	if err != ErrTrustConflict || adapter.writes != 0 || adapter.proof != foreign {
		t.Fatal("concurrent native writer clobbered", err)
	}
	_, decision, err := ReconcileJournalledTrustEffect(context.Background(), adapter, journal, trustFixtureID, clock())
	if err != nil || decision.Phase != EffectConflict || decision.RetrySafe {
		t.Fatal(decision, err)
	}
	// Once a terminal not-applied intent has a later retry, old reconciliation
	// cannot reinterpret the current record as evidence for that obsolete intent.
	platform, snapshot, journal, adapter, consent, clock = trustEffectFixture(t)
	_, err = ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, &faultTrustJournal{TrustEffectJournalAccess: journal, fail: 1, lose: true}, consent, trustFixtureID, clock)
	if err != ErrStateDurability {
		t.Fatal(err)
	}
	if _, _, err = ReconcileJournalledTrustEffect(context.Background(), adapter, journal, trustFixtureID, clock()); err != nil {
		t.Fatal(err)
	}
	consent.ApprovedAt = clock()
	if _, err = ApplyJournalledSSLTrust(context.Background(), snapshot, platform, adapter, journal, consent, serviceEffectID("f"), clock); err != nil {
		t.Fatal(err)
	}
	before, err := journal.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = ReconcileJournalledTrustEffect(context.Background(), adapter, journal, trustFixtureID, clock()); err != ErrStateConflict {
		t.Fatal("superseded intent reinterpreted", err)
	}
	after, err := journal.Load()
	if err != nil || after.Stamp != before.Stamp {
		t.Fatal("old recovery modified new evidence", err)
	}
}
