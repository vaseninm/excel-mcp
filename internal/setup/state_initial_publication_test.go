//go:build darwin || linux

package setup

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

type initialFailureBackend struct {
	stage string
	crash bool
}

func (backend initialFailureBackend) OpenPrivateDirectory(name string, uid int, create bool) (StateDirectory, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(name, uid, create)
	if err != nil {
		return nil, err
	}
	return &initialFailureDirectory{CheckpointStateDirectory: directory.(CheckpointStateDirectory), stage: backend.stage, crash: backend.crash}, nil
}

type initialFailureDirectory struct {
	CheckpointStateDirectory
	stage string
	crash bool
}

func (directory *initialFailureDirectory) fail() error {
	if directory.crash {
		os.Exit(93)
	}
	return ErrStateDurability
}
func (directory *initialFailureDirectory) Publish(name string, raw []byte, before *FileStamp) error {
	if name == initialPublicationFile {
		var record InitialPublication
		if json.Unmarshal(raw, &record) != nil {
			return ErrInvalidModel
		}
		newIntent := record.Phase == EffectIntent && record.PreparedRuntime == nil && record.PreparedInstallation == nil
		if directory.stage == "intent-before" && newIntent {
			return directory.fail()
		}
		if directory.stage == "commit-before" && record.Phase == EffectCommitted {
			return directory.fail()
		}
	}
	if err := directory.CheckpointStateDirectory.Publish(name, raw, before); err != nil {
		return err
	}
	if name == initialPublicationFile && directory.stage == "intent-after" {
		var record InitialPublication
		if json.Unmarshal(raw, &record) == nil && record.Phase == EffectIntent && record.PreparedRuntime == nil && record.PreparedInstallation == nil {
			return directory.fail()
		}
	}
	return nil
}
func (directory *initialFailureDirectory) PublishCheckpoint(name string, raw []byte, before *FileStamp, checkpoint StateFileCheckpoint) error {
	short := "runtime"
	if name == installationFile {
		short = "installation"
	}
	if directory.stage == short+"-before" {
		return directory.fail()
	}
	if err := directory.CheckpointStateDirectory.PublishCheckpoint(name, raw, before, func(prepared StatePreparedFile) error {
		if err := checkpoint(prepared); err != nil {
			return err
		}
		if directory.stage == short+"-prepared" {
			return directory.fail()
		}
		return nil
	}); err != nil {
		return err
	}
	if directory.stage == short+"-after" {
		return directory.fail()
	}
	return nil
}

func TestInitialJournalledPublicationAtomicVisibilityAndHealthyIdempotence(t *testing.T) {
	platform := statePlatform(t)
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	first, err := state.InitializeJournalled(stateRuntime(platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	record, rt, installation, err := state.InitialPublicationStatus()
	if err != nil || record.Phase != EffectCommitted || rt.Phase != EffectCommitted || installation.Phase != EffectCommitted || rt.RetrySafe || installation.RetrySafe {
		t.Fatal("unproven pair commit", err)
	}
	second, err := state.ResumeInitialPublication(testNow().Add(time.Second))
	if err != nil || first.RuntimeFile != second.RuntimeFile || first.InstallationFile != second.InstallationFile {
		t.Fatal("healthy resume republished private pair", err)
	}
	info, err := os.Lstat(filepath.Join(first.Runtime.StateDir, initialPublicationFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("intent not private")
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenPrivateState(platform, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := reopened.Load(); err != nil {
		t.Fatal(err)
	}
}

func TestCommittedPrivatePairSurvivesDarwinDeviceRenumbering(t *testing.T) {
	platform := statePlatform(t)
	state, err := OpenPrivateState(platform, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	before, err := state.InitializeJournalled(stateRuntime(platform), testNow())
	if err != nil {
		t.Fatal(err)
	}
	directory := state.directory.(CheckpointStateDirectory)
	record, stamp, err := readInitialPublication(directory, platform)
	if err != nil {
		t.Fatal(err)
	}
	observed := [2]FileProof{record.PreparedRuntime.Proof, record.PreparedInstallation.Proof}
	device, _, ok := splitPrivateFileIdentity(observed[0].Identity)
	if !ok {
		t.Fatal("expected native file identity")
	}
	oldDevice := "1"
	if device == oldDevice {
		oldDevice = "2"
	}
	for _, prepared := range []*StatePreparedFile{record.PreparedRuntime, record.PreparedInstallation} {
		_, inode, _ := splitPrivateFileIdentity(prepared.Proof.Identity)
		prepared.Proof.Identity = oldDevice + ":" + inode
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = directory.Publish(initialPublicationFile, raw, &stamp); err != nil {
		t.Fatal(err)
	}
	opened, err := state.Load()
	if err != nil || opened.RuntimeFile != before.RuntimeFile || opened.InstallationFile != before.InstallationFile {
		t.Fatal("committed pair no longer opens", err)
	}
	_, rt, inst, err := state.InitialPublicationStatus()
	if err != nil || rt.Phase != EffectCommitted || inst.Phase != EffectCommitted || rt.RetrySafe || inst.RetrySafe {
		t.Fatal("device renumbering classified as a pending write", err)
	}
	receipt, err := directory.Read(initialPublicationFile)
	if err != nil || receipt.Stamp.SHA256 != contentDigest(raw) {
		t.Fatal("read-only recovery rewrote the receipt", err)
	}
	for name, mutate := range map[string]func(*[2]FileProof){
		"different inode":    func(p *[2]FileProof) { p[0].Identity = p[1].Identity },
		"one device changed": func(p *[2]FileProof) { p[0] = record.PreparedRuntime.Proof },
		"changed content":    func(p *[2]FileProof) { p[0].SHA256 = contentDigest(nil) },
		"changed metadata":   func(p *[2]FileProof) { p[1].Mode = 0o640 },
	} {
		t.Run(name, func(t *testing.T) {
			changed := observed
			mutate(&changed)
			if matchesCommittedPrivatePair(platform, record, changed) {
				t.Fatal("accepted changed proof")
			}
		})
	}
	record.Phase = EffectIntent
	if matchesCommittedPrivatePair(platform, record, observed) {
		t.Fatal("accepted an uncommitted pair")
	}
}

func TestInitialPublicationInjectedFailuresKeepIdentityAndRecoverOnlyProvenPrivateFiles(t *testing.T) {
	for _, stage := range []string{"intent-before", "intent-after", "runtime-before", "runtime-prepared", "runtime-after", "installation-before", "installation-prepared", "installation-after", "commit-before"} {
		t.Run(stage, func(t *testing.T) {
			platform := statePlatform(t)
			state, err := OpenPrivateState(platform, initialFailureBackend{stage: stage}, true)
			if err != nil {
				t.Fatal(err)
			}
			runtime := stateRuntime(platform)
			if _, err := state.InitializeJournalled(runtime, testNow()); !errors.Is(err, ErrStateDurability) {
				t.Fatal("injection ignored", err)
			}
			if _, err := state.InitializeJournalled(runtime, testNow()); !errors.Is(err, ErrStateConflict) {
				t.Fatal("failed init regenerated identity", err)
			}
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
			if ordinary, err := OpenPrivateState(platform, nil, false); ordinary != nil || err == nil {
				if ordinary != nil {
					_ = ordinary.Close()
				}
				t.Fatal("partial intent became ordinary ready state")
			}
			recovery, err := OpenInitialPublicationRecovery(platform, nil)
			if stage == "intent-before" {
				if err == nil {
					_ = recovery.Close()
					t.Fatal("orphan lock adopted without ownership record")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer recovery.Close()
			record, _, _, err := recovery.InitialPublicationStatus()
			if err != nil || record.Runtime.InstallationID != runtime.InstallationID || record.Runtime.Origin != runtime.Origin {
				t.Fatal("record lost installation identity", err)
			}
			completed, err := recovery.ResumeInitialPublication(testNow().Add(time.Second))
			if err != nil || completed.Runtime.InstallationID != runtime.InstallationID || completed.Runtime.Origin != runtime.Origin || completed.Runtime.Generation != 1 {
				t.Fatal("private pair recovery failed", err)
			}
			if _, err := os.Lstat(filepath.Join(runtime.StateDir, "auth")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("recovery created authentication state")
			}
		})
	}
}

func TestInitialPublicationRecoveryRejectsSubstitutionUnknownResourcesAndCorruptIntent(t *testing.T) {
	for _, mode := range []string{"same-content-new-inode", "changed-content", "metadata", "corrupt-record", "manual-auth", "missing-committed-file"} {
		t.Run(mode, func(t *testing.T) {
			platform := statePlatform(t)
			backend := initialFailureBackend{stage: "runtime-after"}
			if mode == "missing-committed-file" {
				backend.stage = ""
			}
			state, err := OpenPrivateState(platform, backend, true)
			if err != nil {
				t.Fatal(err)
			}
			runtime := stateRuntime(platform)
			_, err = state.InitializeJournalled(runtime, testNow())
			if mode == "missing-committed-file" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil {
				t.Fatal("expected interruption")
			}
			if err := state.Close(); err != nil {
				t.Fatal(err)
			}
			filename := filepath.Join(runtime.StateDir, runtimeFile)
			switch mode {
			case "same-content-new-inode":
				data, err := os.ReadFile(filename)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filename, filepath.Join(platform.HomeDir, "runtime-fixture-retained")); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, filename, data)
			case "changed-content":
				writeFixture(t, filename, []byte(`{"do-not-log":"credential"}`))
			case "metadata":
				if err := os.Chmod(filename, 0o640); err != nil {
					t.Fatal(err)
				}
			case "corrupt-record":
				writeFixture(t, filepath.Join(runtime.StateDir, initialPublicationFile), []byte(`{"secret":"do-not-log"}`))
			case "manual-auth":
				if err := os.Mkdir(filepath.Join(runtime.StateDir, "auth"), 0o700); err != nil {
					t.Fatal(err)
				}
			case "missing-committed-file":
				if err := os.Rename(filename, filepath.Join(platform.HomeDir, "runtime-fixture-retained")); err != nil {
					t.Fatal(err)
				}
			}
			recovery, err := OpenInitialPublicationRecovery(platform, nil)
			if err == nil {
				defer recovery.Close()
				_, err = recovery.ResumeInitialPublication(testNow().Add(time.Second))
			}
			if err == nil || strings.Contains(err.Error(), "do-not-log") {
				t.Fatal("unsafe state was repaired or leaked", err)
			}
		})
	}
}

func TestInitialPublicationCrashHelper(t *testing.T) {
	stage := os.Getenv("EXCEL_SETUP_INITIAL_FIXTURE_CRASH")
	if stage == "" {
		return
	}
	uid, err := strconv.Atoi(os.Getenv("EXCEL_SETUP_FIXTURE_UID"))
	if err != nil {
		t.Fatal(err)
	}
	platform := Platform{OS: "darwin", Arch: runtime.GOARCH, HomeDir: os.Getenv("EXCEL_SETUP_FIXTURE_HOME"), ConfigDir: os.Getenv("EXCEL_SETUP_FIXTURE_CONFIG"), UserID: uid}
	state, err := OpenPrivateState(platform, initialFailureBackend{stage: stage, crash: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	_, err = state.InitializeJournalled(stateRuntime(platform), testNow())
	t.Fatal("crash helper returned", err)
}

func TestInitialPublicationRecoveryAfterActualProcessCrash(t *testing.T) {
	for _, stage := range []string{"intent-after", "runtime-prepared", "runtime-after", "installation-prepared", "installation-after", "commit-before"} {
		t.Run(stage, func(t *testing.T) {
			platform := statePlatform(t)
			binary, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			command := exec.Command(binary, "-test.run=^TestInitialPublicationCrashHelper$")
			command.Env = []string{"EXCEL_SETUP_INITIAL_FIXTURE_CRASH=" + stage, "EXCEL_SETUP_FIXTURE_HOME=" + platform.HomeDir, "EXCEL_SETUP_FIXTURE_CONFIG=" + platform.ConfigDir,
				"EXCEL_SETUP_FIXTURE_UID=" + strconv.Itoa(platform.UserID), "GORACE=atexit_sleep_ms=0"}
			output, err := command.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 93 {
				t.Fatalf("fixture did not crash: %v %s", err, output)
			}
			state, err := OpenInitialPublicationRecovery(platform, nil)
			if err != nil {
				t.Fatal("lock not released after crash", err)
			}
			defer state.Close()
			before, _, _, err := state.InitialPublicationStatus()
			if err != nil {
				t.Fatal(err)
			}
			completed, err := state.ResumeInitialPublication(testNow().Add(time.Second))
			if err != nil || completed.Runtime.InstallationID != before.Runtime.InstallationID || completed.Runtime.Origin != before.Runtime.Origin {
				t.Fatal("crash recovery changed identity", err)
			}
			names, err := state.directory.Names()
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range names {
				if statePreparedName(name) {
					t.Fatal("recorded staging file remained after recovery")
				}
			}
		})
	}
}
