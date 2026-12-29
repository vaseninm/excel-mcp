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
	"slices"
	"sort"
	"sync"
	"time"

	"excel-mcp/internal/auth"
	"excel-mcp/internal/operations"
	"excel-mcp/internal/sessions"
	"golang.org/x/sys/unix"
)

type recoveryEraseFile struct {
	name      string
	directory *localStateDirectory
	file      *os.File
	before    FileStamp
	erased    bool
}
type recoveryEraseDirectory struct {
	directory *localStateDirectory
	names     []string
}
type RecoveryEraseSession struct{ native *recoveryEraseState }
type recoveryEraseState struct {
	mu          sync.Mutex
	state       *PrivateState
	before      Snapshot
	bootstrap   closedBootstrapProof
	journal     FileEffectJournalSnapshot
	service     UninstallServiceObserver
	agent       LaunchAgent
	root        *localStateDirectory
	serve       *os.File
	serveStamp  FileStamp
	directories []recoveryEraseDirectory
	files       []recoveryEraseFile
	preview     RecoveryErasePreview
	digest      string
	observedAt  time.Time
	consumed    bool
	checkpoint  func(string) error
}

func (*RecoveryEraseSession) String() string                 { return "recovery erase session [INTERNAL]" }
func (s *RecoveryEraseSession) GoString() string             { return s.String() }
func (s *RecoveryEraseSession) MarshalJSON() ([]byte, error) { return json.Marshal(s.String()) }

// Only the installation-derived current recovery formats are eligible. All
// descriptors are anchored and retained. Unknown files, orphan bodies, an
// active relay, pending effects or an earlier erase attempt prevent dispatch.
// No generic path/file list is accepted from a caller or the JSON boundary.
func BeginRecoveryEraseConsent(ctx context.Context, state *PrivateState, service UninstallServiceObserver, clock func() time.Time, random io.Reader) (*RecoveryEraseSession, RecoveryErasePreview, string, error) {
	var preview RecoveryErasePreview
	if ctx == nil || ctx.Err() != nil || state == nil || clock == nil {
		return nil, preview, "", ErrSetupApproval
	}
	created := clock()
	if !timestamp(created) {
		return nil, preview, "", ErrSetupApproval
	}
	before, err := state.Load()
	if err != nil {
		return nil, preview, "", err
	}
	for _, resource := range before.Installation.Resources {
		if resource.Kind == ResourceService || resource.Kind == ResourceManifest || resource.Kind == ResourceClient || resource.Kind == ResourceTrust {
			return nil, preview, "", ErrResourceReceipt
		}
	}
	bootstrap, err := readClosedBootstrapProof(state.platform, before.Runtime)
	store, storeErr := NewPrivateFileEffectJournal(state)
	if err != nil || storeErr != nil {
		return nil, preview, "", ErrResourceReceipt
	}
	journal, err := store.Load()
	if err != nil || unresolvedUninstallJournal(journal.Journal) {
		return nil, preview, "", ErrResourceReceipt
	}
	if record, _, err := readSSLTrustRemoval(state); err == nil && record.Phase != EffectCommitted || err != nil && !errors.Is(err, ErrStateMissing) {
		return nil, preview, "", ErrResourceReceipt
	}
	state.mu.Lock()
	root, local := state.directory.(*localStateDirectory)
	_, priorErr := state.directory.Read(recoveryErasureFile)
	state.mu.Unlock()
	if !local || !errors.Is(priorErr, ErrStateMissing) {
		return nil, preview, "", ErrResourceReceipt
	}
	agent, err := ManagedLaunchAgent(before.Runtime, state.platform)
	if err != nil {
		return nil, preview, "", err
	}
	if service == nil {
		service, err = NewLocalLaunchd(before.Runtime, state.platform)
	}
	if err != nil || service == nil {
		return nil, preview, "", ErrServiceUnavailable
	}
	if created.Before(before.Installation.UpdatedAt) || created.Before(journal.Journal.UpdatedAt) || created.Before(bootstrap.ledger.Document.UpdatedAt) {
		return nil, preview, "", ErrSetupApproval
	}
	s := &recoveryEraseState{state: state, before: before, bootstrap: bootstrap, journal: journal, service: service, agent: agent, root: root, observedAt: created}
	success := false
	defer func() {
		if !success {
			_ = s.Close()
		}
	}()
	// Preview does not create a lock. A missing/unsafe relay lock cannot prove
	// quiescence; an active/legacy writer sharing this state must release it.
	fd, err := unix.Openat(int(root.file.Fd()), "serve.lock", unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, preview, "", ErrStateLocked
	}
	s.serve = os.NewFile(uintptr(fd), "recovery-erase-serve-barrier")
	if s.serveStamp, err = root.fileStamp(s.serve); err != nil || unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return nil, preview, "", ErrStateLocked
	}
	count, size, err := s.loadInventory()
	if err != nil {
		return nil, preview, "", err
	}
	id, err := NewIdentity(random)
	if err != nil {
		return nil, preview, "", err
	}
	preview = RecoveryErasePreview{Version: ModelVersion, Scope: "owned-recovery-data-only", PlanID: id, InstallationID: before.Runtime.InstallationID,
		CreatedAt: created, ExpiresAt: created.Add(15 * time.Minute), Files: count, Bytes: size,
		Warnings: []string{"restore-signing-and-verification-will-be-lost", "operation-status-results-and-resume-identities-will-be-lost", "workbook-snapshots-and-backups-are-not-erased", "no-forensic-wipe-guarantee", "empty-private-file-shells-and-installation-metadata-remain"}}
	s.preview = preview
	if s.guard(ctx, clock, nil) != nil {
		return nil, RecoveryErasePreview{}, "", ErrResourceReceipt
	}
	raw, _ := json.Marshal(preview)
	s.digest = contentDigest(raw)
	public := preview
	public.Warnings = slices.Clone(preview.Warnings)
	success = true
	return &RecoveryEraseSession{native: s}, public, s.digest, nil
}

func (session *RecoveryEraseSession) Close() error {
	if session == nil || session.native == nil {
		return nil
	}
	return session.native.Close()
}
func (s *recoveryEraseState) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeLocked()
}
func (s *recoveryEraseState) closeLocked() error {
	s.consumed = true
	for _, f := range s.files {
		_ = f.file.Close()
	}
	for _, d := range s.directories {
		_ = d.directory.Close()
	}
	if s.serve != nil {
		_ = s.serve.Close()
		s.serve = nil
	}
	return nil
}

func (s *recoveryEraseState) openDirectory(relative string) (*localStateDirectory, error) {
	directory, err := (LocalStateBackend{}).OpenPrivateDirectory(path.Join(s.before.Runtime.StateDir, relative), s.state.platform.UserID, false)
	if err != nil {
		return nil, err
	}
	d := directory.(*localStateDirectory)
	names, err := d.Names()
	if err != nil {
		_ = d.Close()
		return nil, err
	}
	sort.Strings(names)
	s.directories = append(s.directories, recoveryEraseDirectory{directory: d, names: names})
	return d, nil
}

func (s *recoveryEraseState) openFile(directory *localStateDirectory, name string) ([]byte, error) {
	fd, err := unix.Openat(int(directory.file.Fd()), name, unix.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrUnsafePath
	}
	file := os.NewFile(uintptr(fd), "owned-recovery-erase-file")
	stamp, data, err := readEraseFile(directory, file)
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	validator := json.NewDecoder(bytes.NewReader(data))
	if uniqueJSON(validator, 0) != nil {
		_ = file.Close()
		return nil, ErrStateCorrupt
	}
	if _, err := validator.Token(); err != io.EOF {
		_ = file.Close()
		return nil, ErrStateCorrupt
	}
	s.files = append(s.files, recoveryEraseFile{name: name, directory: directory, file: file, before: stamp})
	return data, nil
}

func (s *recoveryEraseState) loadInventory() (int, int64, error) {
	keyDir, err := s.openDirectory("recovery")
	if err == nil {
		if !slices.Equal(s.directories[len(s.directories)-1].names, []string{"signing-keyring.json"}) {
			return 0, 0, ErrResourceReceipt
		}
		data, err := s.openFile(keyDir, "signing-keyring.json")
		if err != nil || auth.ValidateRecoveryKeyringForErase(data) != nil {
			return 0, 0, ErrStateCorrupt
		}
	} else if !errors.Is(err, ErrStateMissing) {
		return 0, 0, err
	}
	operationDir, err := s.openDirectory("operations")
	if err == nil {
		names := s.directories[len(s.directories)-1].names
		if !slices.Equal(names, []string{"operations.json"}) && !slices.Equal(names, []string{"operations.json", "results"}) {
			return 0, 0, ErrResourceReceipt
		}
		data, err := s.openFile(operationDir, "operations.json")
		if err != nil {
			return 0, 0, err
		}
		validation, err := operations.ValidateRecoveryLedgerForErase(data)
		if err != nil {
			return 0, 0, ErrStateCorrupt
		}
		bodyDir, err := s.openDirectory("operations/results")
		if err == nil {
			if !slices.Equal(s.directories[len(s.directories)-1].names, validation.BodyNames()) {
				return 0, 0, ErrResourceReceipt
			}
			for _, name := range validation.BodyNames() {
				data, err := s.openFile(bodyDir, name)
				if err != nil || validation.ValidateBody(name, data) != nil {
					return 0, 0, ErrStateCorrupt
				}
			}
		} else if !errors.Is(err, ErrStateMissing) || len(validation.BodyNames()) != 0 {
			return 0, 0, ErrResourceReceipt
		}
	} else if !errors.Is(err, ErrStateMissing) {
		return 0, 0, err
	}
	resumeDir, err := s.openDirectory("sessions")
	if err == nil {
		if !slices.Equal(s.directories[len(s.directories)-1].names, []string{"sessions.json"}) {
			return 0, 0, ErrResourceReceipt
		}
		data, err := s.openFile(resumeDir, "sessions.json")
		if err != nil || sessions.ValidateResumeRegistryForErase(data) != nil {
			return 0, 0, ErrStateCorrupt
		}
	} else if !errors.Is(err, ErrStateMissing) {
		return 0, 0, err
	}
	if len(s.files) > 120 {
		return 0, 0, ErrResourceReceipt
	}
	var size int64
	for _, f := range s.files {
		info, err := f.file.Stat()
		if err != nil {
			return 0, 0, ErrStateIO
		}
		size += info.Size()
	}
	return len(s.files), size, nil
}

func readEraseFile(directory *localStateDirectory, file *os.File) (FileStamp, []byte, error) {
	stamp, err := directory.fileStamp(file)
	if err != nil {
		return FileStamp{}, nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return FileStamp{}, nil, ErrStateIO
	}
	data, err := io.ReadAll(io.LimitReader(file, MaxDocumentBytes+1))
	if err != nil || len(data) > MaxDocumentBytes {
		return FileStamp{}, nil, ErrStateCorrupt
	}
	stamp.SHA256 = contentDigest(data)
	return stamp, data, nil
}

func (s *recoveryEraseState) guard(ctx context.Context, clock func() time.Time, expectedReceipt *FileStamp) error {
	if s.guardFiles(ctx, clock, expectedReceipt) != nil {
		return ErrResourceReceipt
	}
	job, err := s.service.Inspect(ctx, s.agent)
	if err != nil || !job.valid() || job.Loaded {
		return ErrServiceUnavailable
	}
	return s.guardFiles(ctx, clock, expectedReceipt)
}

func (s *recoveryEraseState) guardFiles(ctx context.Context, clock func() time.Time, expectedReceipt *FileStamp) error {
	now := clock()
	if ctx.Err() != nil || !timestamp(now) || now.Before(s.observedAt) || !now.Before(s.preview.ExpiresAt) {
		return ErrSetupApproval
	}
	s.observedAt = now
	current, err := s.state.Load()
	closed, closedErr := readClosedBootstrapProof(s.state.platform, s.before.Runtime)
	store, storeErr := NewPrivateFileEffectJournal(s.state)
	if err != nil || closedErr != nil || storeErr != nil || !reflect.DeepEqual(current, s.before) || !reflect.DeepEqual(closed, s.bootstrap) {
		return ErrResourceReceipt
	}
	journal, err := store.Load()
	if err != nil || !reflect.DeepEqual(journal, s.journal) {
		return ErrResourceReceipt
	}
	if err := s.root.validateDirectory(); err != nil {
		return err
	}
	var stat unix.Stat_t
	if s.serve == nil || unix.Fstatat(int(s.root.file.Fd()), "serve.lock", &stat, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		fmt.Sprintf("%d:%d", stat.Dev, stat.Ino) != s.serveStamp.Identity || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Nlink != 1 || stat.Uid != uint32(s.state.platform.UserID) || stat.Mode&0o7777 != 0o600 {
		return ErrStateLocked
	}
	for _, d := range s.directories {
		names, err := d.directory.Names()
		sort.Strings(names)
		if err != nil || !slices.Equal(names, d.names) {
			return ErrResourceReceipt
		}
	}
	// Absence proofs are pinned too; a directory cannot appear after preview.
	for _, relative := range []string{"recovery", "operations", "operations/results", "sessions"} {
		found := false
		for _, d := range s.directories {
			found = found || d.directory.path == path.Join(s.before.Runtime.StateDir, relative)
		}
		if !found {
			if _, err := os.Lstat(path.Join(s.before.Runtime.StateDir, relative)); !errors.Is(err, os.ErrNotExist) {
				return ErrResourceReceipt
			}
		}
	}
	for _, f := range s.files {
		stamp, _, err := readEraseFile(f.directory, f.file)
		expected := f.before
		if f.erased {
			expected.SHA256 = contentDigest(nil)
		}
		if err != nil || stamp != expected || unix.Fstatat(int(f.directory.file.Fd()), f.name, &stat, unix.AT_SYMLINK_NOFOLLOW) != nil ||
			fmt.Sprintf("%d:%d", stat.Dev, stat.Ino) != expected.Identity {
			return ErrResourceReceipt
		}
	}
	s.state.mu.Lock()
	receipt, receiptErr := s.state.directory.Read(recoveryErasureFile)
	s.state.mu.Unlock()
	if expectedReceipt == nil && !errors.Is(receiptErr, ErrStateMissing) || expectedReceipt != nil && (receiptErr != nil || receipt.Stamp != *expectedReceipt) {
		return ErrResourceReceipt
	}
	after := clock()
	if ctx.Err() != nil || !timestamp(after) || after.Before(now) || !after.Before(s.preview.ExpiresAt) {
		return ErrResourceReceipt
	}
	s.observedAt = after
	return nil
}

func EraseApprovedRecovery(ctx context.Context, state *PrivateState, session *RecoveryEraseSession, choice RecoveryEraseChoice, clock func() time.Time) (RecoveryEraseResult, error) {
	var result RecoveryEraseResult
	if session == nil || session.native == nil {
		return result, ErrSetupApproval
	}
	s := session.native
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.consumed {
		return result, ErrSetupApproval
	}
	s.consumed = true
	defer s.closeLocked()
	if ctx == nil || state != s.state || clock == nil || choice.Validate() != nil || choice.PlanID != s.preview.PlanID || choice.PreviewSHA256 != s.digest {
		return result, ErrSetupApproval
	}
	if choice.Action == "cancel" || !choice.ApproveErase {
		result.Cancelled = true
		return result, nil
	}
	if s.guard(ctx, clock, nil) != nil {
		return result, ErrResourceReceipt
	}
	record := recoveryErasureRecord{Version: ModelVersion, ID: s.preview.PlanID, InstallationID: s.before.Runtime.InstallationID, Generation: s.before.Runtime.Generation,
		RuntimeSHA256: s.before.Installation.RuntimeSHA256, Phase: EffectIntent, CreatedAt: s.observedAt, UpdatedAt: s.observedAt, Files: []recoveryErasureEntry{}, Erased: []string{}}
	for _, f := range s.files {
		relative := path.Join(stringsRelative(s.before.Runtime.StateDir, f.directory.path), f.name)
		record.Files = append(record.Files, recoveryErasureEntry{Path: relative, Before: recoveryErasureProof{Identity: f.before.Identity, SHA256: f.before.SHA256}})
	}
	publish := func(before *FileStamp) (FileStamp, error) {
		raw, err := json.Marshal(record)
		if err != nil || len(raw) > MaxDocumentBytes {
			return FileStamp{}, ErrInvalidModel
		}
		state.mu.Lock()
		defer state.mu.Unlock()
		if err := state.directory.Publish(recoveryErasureFile, raw, before); err != nil {
			return FileStamp{}, err
		}
		file, err := state.directory.Read(recoveryErasureFile)
		if err != nil || !bytes.Equal(file.Data, raw) {
			return FileStamp{}, ErrStateDurability
		}
		return file.Stamp, nil
	}
	result.Pending = true
	stamp, err := publish(nil)
	if err != nil {
		return result, err
	}
	for index := range s.files {
		if s.checkpoint != nil && s.checkpoint("before-file") != nil || s.guard(ctx, clock, &stamp) != nil {
			return result, ErrResourceReceipt
		}
		f := &s.files[index]
		// Operate on the retained, proven inode, never unlink a possibly
		// substituted pathname. Empty shells deliberately prevent silent key
		// regeneration. This is logical erasure, NOT an SSD/backup secure wipe.
		if f.file.Truncate(0) != nil {
			return result, ErrStateDurability
		}
		f.erased = true
		result.FilesErased++
		if f.file.Sync() != nil || s.checkpoint != nil && s.checkpoint("file-erased") != nil || s.guard(ctx, clock, &stamp) != nil {
			return result, ErrStateDurability
		}
		record.Erased = append(record.Erased, record.Files[index].Path)
		record.UpdatedAt = s.observedAt
		stamp, err = publish(&stamp)
		if err != nil {
			return result, err
		}
	}
	if s.guard(ctx, clock, &stamp) != nil {
		return result, ErrResourceReceipt
	}
	record.Phase, record.UpdatedAt = EffectCommitted, s.observedAt
	stamp, err = publish(&stamp)
	if err != nil || s.guard(ctx, clock, &stamp) != nil {
		return result, ErrStateDurability
	}
	result.Committed, result.Pending = true, false
	return result, nil
}

func stringsRelative(root, directory string) string {
	return directory[len(root)+1:] // Both are fixed derived, validated paths.
}
