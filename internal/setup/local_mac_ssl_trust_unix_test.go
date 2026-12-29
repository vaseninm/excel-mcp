//go:build darwin || linux

package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func helperFileFixture(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(root, "Contents", "MacOS", macTrustHelperName)
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte("trusted native fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	return filename
}

func TestMacTrustNativeProcessBoundaryBudgetEnvironmentAndRedaction(t *testing.T) {
	// A test-only child models native process I/O. Neither the
	// Swift helper nor any Keychain/launchd API is executed by this test.
	t.Setenv("PAIRING_SECRET", "fixture-secret-not-inherited")
	t.Setenv("DYLD_INSERT_LIBRARIES", "fixture-not-inherited")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"echo", "environment", "overflow", "stderr overflow", "native failure", "hang", "missing"} {
		t.Run(mode, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), macTrustHelperName)
			if mode != "missing" {
				// The link is only an execution fixture, not accepted by the
				// production executable-ownership adapter (which rejects links).
				if err := os.Link(binary, filename); err != nil {
					t.Fatal(err)
				}
			}
			// Match observe's production budget: an instrumented Go child can
			// take over three seconds to start/exit on macOS. The short hang
			// deadline below still checks cancellation independently.
			timeout := 8 * time.Second
			if mode == "hang" {
				timeout = 200 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			request := []byte(mode)
			started := time.Now()
			response, err := runMacTrustHelper(ctx, filename, request, false)
			switch mode {
			case "echo":
				if err != nil || !bytes.Equal(response, request) {
					t.Fatal("child stdin/stdout lost", err)
				}
			case "environment":
				if err != nil || string(response) != "PATH=/usr/bin:/bin:/usr/sbin:/sbin\nLC_ALL=C\n" {
					t.Fatal("child gained ambient inputs", err)
				}
			default:
				if !errors.Is(err, ErrTrustOutcome) || response != nil || strings.Contains(err.Error(), filename) || strings.Contains(err.Error(), "native-private-fixture") {
					t.Fatal("unbounded/failed native child became success or leaked native details", err)
				}
			}
			if time.Since(started) > timeout+time.Second {
				t.Fatal("child not bounded")
			}
		})
	}
	for _, request := range [][]byte{nil, bytes.Repeat([]byte("a"), MaxDocumentBytes+1)} {
		if _, err := runMacTrustHelper(context.Background(), "/fixture/"+macTrustHelperName, request, false); !errors.Is(err, ErrInvalidModel) {
			t.Fatal("invalid child request dispatched", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runMacTrustHelper(ctx, "/fixture/"+macTrustHelperName, []byte("public"), true); !errors.Is(err, ErrInvalidModel) {
		t.Fatal("cancelled child request dispatched", err)
	}
}

func init() {
	// Activation depends only on the exact test fixture executable name and
	// public stdin. No argument/environment override is added to production.
	if filepath.Base(os.Args[0]) != macTrustHelperName {
		return
	}
	if len(os.Args) != 1 {
		os.Exit(8)
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, MaxDocumentBytes+1))
	if err != nil {
		os.Exit(8)
	}
	switch string(raw) {
	case "echo":
		os.Stdout.Write(raw)
	case "environment":
		os.Stdout.WriteString(strings.Join(os.Environ(), "\n") + "\n")
	case "overflow":
		os.Stdout.Write(bytes.Repeat([]byte("x"), MaxDocumentBytes+1))
	case "stderr overflow":
		os.Stderr.Write(bytes.Repeat([]byte("x"), 16*1024+1))
	case "native failure":
		os.Stderr.WriteString("native-private-fixture")
		os.Exit(9)
	case "hang":
		time.Sleep(10 * time.Second)
	default:
		os.Exit(8)
	}
	os.Exit(0)
}

func TestMacTrustHelperIdentityAndUnsafeNativeExecutable(t *testing.T) {
	for _, mode := range []string{"normal", "group writable", "setuid", "symlink", "hardlink", "unsafe parent", "unsafe bundle", "replacement"} {
		t.Run(mode, func(t *testing.T) {
			filename := helperFileFixture(t)
			original, err := macTrustHelperStamp(filename, os.Getuid())
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "group writable":
				err = os.Chmod(filename, 0o720)
			case "setuid":
				err = os.Chmod(filename, os.ModeSetuid|0o700)
			case "symlink":
				other := filename + "-original"
				if err = os.Rename(filename, other); err == nil {
					err = os.Symlink(other, filename)
				}
			case "hardlink":
				err = os.Link(filename, filename+"-alias")
			case "unsafe parent":
				err = os.Chmod(filepath.Dir(filename), 0o777)
			case "unsafe bundle":
				err = os.Chmod(filepath.Dir(filepath.Dir(filepath.Dir(filename))), 0o777)
			case "replacement":
				if err = os.Rename(filename, filename+"-old"); err == nil {
					err = os.WriteFile(filename, []byte("trusted native fixture"), 0o700)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if mode == "setuid" {
				info, err := os.Lstat(filename)
				if err != nil {
					t.Fatal(err)
				}
				if info.Mode()&os.ModeSetuid == 0 {
					t.Skip("fixture filesystem clears setuid; stat predicate is tested independently")
				}
			}
			current, err := macTrustHelperStamp(filename, os.Getuid())
			if mode == "normal" && (err != nil || current != original) {
				t.Fatal("reading changed native executable proof", err)
			}
			if mode == "replacement" && (err != nil || current.Identity == original.Identity || current.SHA256 != original.SHA256) {
				t.Fatal("replacement identity not observed", current, err)
			}
			if mode != "normal" && mode != "replacement" && err == nil {
				t.Fatal("unsafe native executable accepted")
			}
		})
	}
}

func TestMacTrustHelperRejectsEveryPrivilegeBit(t *testing.T) {
	info := unix.Stat_t{Mode: unix.S_IFREG | 0o700, Uid: uint32(os.Getuid()), Nlink: 1, Size: 12}
	if !safeMacTrustHelperStat(info, os.Getuid()) {
		t.Fatal("safe fixture stat rejected")
	}
	for _, privilege := range []string{"setuid", "setgid", "sticky"} {
		unsafe := info
		switch privilege {
		case "setuid":
			unsafe.Mode |= 0o4000
		case "setgid":
			unsafe.Mode |= 0o2000
		case "sticky":
			unsafe.Mode |= 0o1000
		}
		if safeMacTrustHelperStat(unsafe, os.Getuid()) {
			t.Fatal("privilege bit accepted", privilege)
		}
	}
}

func TestLocalMacTrustBoundaryReadsOnlyPublicFilesAndBindsHelper(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("native constructor intentionally refuses non-Mac hosts")
	}
	for _, mode := range []string{"observe", "apply fixture", "locked observe", "locked ownership", "locked replaced helper", "locked replaced helper inode", "locked changed CA", "locked changed chain", "locked changed snapshot", "locked closed state", "locked nil state", "locked write refused", "replaced helper", "malformed reply", "wrong target", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			var platform Platform
			var state *PrivateState
			var snapshot Snapshot
			now := time.Now().UTC()
			if mode == "locked ownership" {
				environment, approval, lease := firstPreparationFixture(t)
				first, err := PrepareApprovedFirstInstallation(context.Background(), environment, approval, lease)
				_ = lease.Close()
				if err != nil {
					t.Fatal(err)
				}
				platform, snapshot, now = environment.Platform, first.Snapshot, environment.Clock()
			} else {
				var store *PrivateTLSMaterial
				platform, state, snapshot, store = privateTLSFixture(t)
				if _, err := store.Initialize(now, nil); err != nil {
					t.Fatal(err)
				}
				if err := state.Close(); err != nil {
					t.Fatal(err)
				}
			}
			target, err := LoadManagedTrustTarget(platform, nil, snapshot, now)
			if err != nil {
				t.Fatal(err)
			}
			// This fixture deliberately lacks both private keys. Trust setup must
			// never open them; only the two exact public certificate files are read.
			for _, name := range []string{"ca-key.pem", "server-key.pem"} {
				if err := os.Remove(filepath.Join(snapshot.Runtime.StateDir, "tls", name)); err != nil {
					t.Fatal(err)
				}
			}
			helper := filepath.Join(snapshot.Runtime.AppBundle, "Contents", "MacOS", macTrustHelperName)
			if err := os.MkdirAll(filepath.Dir(helper), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(helper, []byte("test native helper never executed"), 0o700); err != nil {
				t.Fatal(err)
			}
			native, err := NewLocalMacSSLTrustNative(platform, snapshot, target)
			if err != nil {
				t.Fatal(err)
			}
			lockedMode := strings.HasPrefix(mode, "locked ")
			var held *PrivateState
			if lockedMode {
				if mode == "locked ownership" {
					fixtureNative := &macTrustFixture{current: MacTrustObservation{Fingerprint: target.Fingerprint, UserID: target.UserID, Domain: target.Domain}}
					fixture, err := NewMacSSLTrustAdapter(platform, target, TrustConsent{Target: target, ApprovedAt: now}, func() time.Time { return now }, fixtureNative)
					if err != nil {
						t.Fatal(err)
					}
					journal, _ := NewPrivateTrustEffectJournal(platform, nil, snapshot, target)
					if _, err := ApplyJournalledSSLTrust(context.Background(), snapshot, platform, fixture, journal, TrustConsent{Target: target, ApprovedAt: now}, trustFixtureID, func() time.Time { return now }); err != nil {
						t.Fatal(err)
					}
				}
				held, err = OpenPrivateState(platform, nil, false)
				if err != nil {
					t.Fatal(err)
				}
				defer held.Close()
			}
			calls := 0
			native.run = func(_ context.Context, executable string, raw []byte, applying bool) ([]byte, error) {
				calls++
				var request macTrustRequest
				// DER fields are encoded as base64, not a JSON array. Production
				// requests are parsed by the strict Swift boundary, not decode().
				if json.Unmarshal(raw, &request) != nil || request.Target != target || len(request.CA) == 0 || len(request.Leaf) == 0 ||
					executable != helper || strings.Contains(string(raw), "PRIVATE KEY") || applying != (mode == "apply fixture") {
					t.Fatal("native request escaped its capability")
				}
				if applying && (request.Action != "apply_ssl" || request.Consent == nil || request.Before == nil) {
					t.Fatal("native authorisation lost exact approval")
				}
				if !applying && (request.Action != "observe" || request.Consent != nil || request.Before != nil) {
					t.Fatal("read gained write authority")
				}
				if mode == "replaced helper" || mode == "locked replaced helper" {
					if err := os.WriteFile(helper, []byte("changed native helper"), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "locked changed CA" {
					if err := os.WriteFile(snapshot.Runtime.TLS.CA, []byte("changed public certificate"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "locked changed chain" {
					if err := os.WriteFile(snapshot.Runtime.TLS.Certificate, []byte("changed public chain"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "locked changed snapshot" {
					if err := os.WriteFile(filepath.Join(snapshot.Runtime.StateDir, runtimeFile), []byte("changed private runtime"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "locked closed state" {
					if err := held.Close(); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "locked replaced helper inode" {
					if err := os.WriteFile(helper+".replacement", []byte("test native helper never executed"), 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(helper+".replacement", helper); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "malformed reply" {
					return []byte(`{"private":"native exception must not escape"}`), nil
				}
				observation := macTrustedObservation(target)
				return json.Marshal(macTrustResponse{Version: 1, Status: "ok", Observation: &observation})
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			requested := target
			if mode == "wrong target" {
				requested.Hostname = "localhost"
			}
			if mode == "cancelled" {
				cancel()
			}
			var observed MacTrustObservation
			if mode == "locked ownership" {
				adapter, err := NewMacSSLTrustAdapter(platform, target, TrustConsent{Target: target, ApprovedAt: now}, func() time.Time { return now }, native)
				if err != nil {
					t.Fatal(err)
				}
				owned, err := PublishCommittedTrustResource(ctx, held, snapshot, trustFixtureID, adapter, now)
				if err != nil || owned.Runtime.Generation != snapshot.Runtime.Generation+1 || len(owned.Installation.Resources) != 1 || owned.Installation.Resources[0].Kind != ResourceTrust || calls != 1 {
					t.Fatal("native fresh ownership observation reentered lock or lost receipt", err, calls)
				}
				return
			} else if mode == "locked nil state" {
				observed, err = native.observeTrustOwnership(ctx, target, nil)
			} else if mode == "locked write refused" {
				observed, err = native.callWithInstallationState(ctx, target, &TrustProof{}, &TrustConsent{Target: target, ApprovedAt: now}, held)
			} else if lockedMode {
				observed, err = native.observeTrustOwnership(ctx, target, held)
			} else if mode == "apply fixture" {
				observed, err = native.AuthorizeAndApplySSL(ctx, target, TrustProof{}, TrustConsent{Target: target, ApprovedAt: now})
			} else {
				observed, err = native.Observe(ctx, requested)
			}
			if mode == "observe" || mode == "apply fixture" || mode == "locked observe" {
				if err != nil || !observed.SystemSSLVerified || calls != 1 {
					t.Fatal(observed, err, calls)
				}
			} else if err == nil || strings.Contains(err.Error(), "private") {
				t.Fatal("changed/malformed native boundary became success", err)
			}
			if (mode == "cancelled" || mode == "wrong target" || mode == "locked nil state" || mode == "locked write refused") && calls != 0 {
				t.Fatal("invalid request invoked helper")
			}
			if mode == "replaced helper" && !errors.Is(err, ErrTrustOutcome) {
				t.Fatal("changed child provenance was not unknown", err)
			}
		})
	}
}
